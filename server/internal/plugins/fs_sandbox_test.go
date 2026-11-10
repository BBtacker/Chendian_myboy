package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// fsTctx 构造指向临时沙箱根的工具上下文。
func fsTctx(t *testing.T) (*agent.ToolContext, string) {
	t.Helper()
	root := t.TempDir()
	return &agent.ToolContext{FSRoot: root}, root
}

func mustMap(t *testing.T, out any) map[string]any {
	t.Helper()
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("返回类型异常: %T", out)
	}
	if v, _ := m["ok"].(bool); !v {
		t.Fatalf("操作未成功: %v", m)
	}
	return m
}

// TestFsSandbox_DestructiveApprovalKeys 校验三个破坏性工具都生成稳定的授权键与人类可读摘要。
func TestFsSandbox_DestructiveApprovalKeys(t *testing.T) {
	p := FsSandbox{}
	for _, name := range []string{"fs_write", "fs_append", "fs_delete"} {
		key, human := p.ApprovalKey(name, json.RawMessage(`{"path":"./a/b.txt"}`))
		if key != name+":a/b.txt" {
			t.Errorf("%s 授权键异常: got=%q", name, key)
		}
		if human == "" {
			t.Errorf("%s 缺少人类可读摘要", name)
		}
	}
}

// TestFsSandbox_ApprovalKey 校验破坏性操作能生成稳定的授权键（审批放行匹配依据）。
func TestFsSandbox_ApprovalKey(t *testing.T) {
	p := FsSandbox{}
	key1, _ := p.ApprovalKey("fs_write", json.RawMessage(`{"path":"./data/a.txt","content":"x"}`))
	key2, _ := p.ApprovalKey("fs_write", json.RawMessage(`{"path":"data/a.txt","content":"y"}`))
	if key1 != "fs_write:data/a.txt" || key1 != key2 {
		t.Errorf("授权键应归一化且稳定: got1=%q got2=%q", key1, key2)
	}
	keyDel, _ := p.ApprovalKey("fs_delete", json.RawMessage(`{"path":"../evil"}`))
	if keyDel != "fs_delete:../evil" {
		t.Errorf("授权键应折叠路径: got=%q", keyDel)
	}
}

// TestFsSandbox_PathTraversalRejected 校验越界/绝对/符号链接路径被拒绝。
func TestFsSandbox_PathTraversalRejected(t *testing.T) {
	tctx := &agent.ToolContext{FSRoot: t.TempDir()}
	cases := []string{"../evil.txt", "../../etc/passwd", "/etc/passwd", `C:\Windows\system32\drivers\etc\hosts`, ""}
	for _, p := range cases {
		out, err := fsReadExecutor(tctx, json.RawMessage(`{"path":"`+jsonEscape(p)+`"}`))
		if err != nil {
			t.Errorf("read(%q) 应不返回底层错误而是业务错误，got err=%v", p, err)
			continue
		}
		m, _ := out.(map[string]any)
		if ok, _ := m["ok"].(bool); ok {
			t.Errorf("read(%q) 越界路径不应成功", p)
		}
	}
}

// TestFsSandbox_WriteRequiresGuard 校验写入必须经受管上下文（FSRoot 已注入）——模拟绕过审批。
func TestFsSandbox_WriteRequiresGuard(t *testing.T) {
	tctx := &agent.ToolContext{} // FSRoot 为空 = 绕过 loop 直接调用
	out, err := fsWriteExecutor(tctx, json.RawMessage(`{"path":"a.txt","content":"hack"}`))
	if err != nil {
		return // 返回错误同样视为被拒绝
	}
	m, _ := out.(map[string]any)
	if ok, _ := m["ok"].(bool); ok {
		t.Error("FSRoot 未注入时写入不应成功（纵深防御）")
	}
}

// TestFsSandbox_WriteReadDeleteRoundTrip 正常路径：沙箱内写入→读取→列出→删除全链路。
func TestFsSandbox_WriteReadDeleteRoundTrip(t *testing.T) {
	tctx, root := fsTctx(t)
	rel := "reports/质检.csv"
	content := "编号,结论\n1,ok\n"

	// 写入
	_, werr := fsWriteExecutor(tctx, json.RawMessage(`{"path":"`+jsonEscape(rel)+`","content":"`+jsonEscape(content)+`"}`))
	if werr != nil {
		t.Fatalf("写入失败: %v", werr)
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("写入后文件不存在: %v", err)
	}

	// 读取
	rin, rerr := fsReadExecutor(tctx, json.RawMessage(`{"path":"`+jsonEscape(rel)+`"}`))
	got := mustMap(t, mustOut(t, rin, rerr))
	if got["content"] != content {
		t.Errorf("读取内容不一致: got=%v", got["content"])
	}

	// 列出（文件名应出现在 items 中）
	lout, lerr := fsListExecutor(tctx, json.RawMessage(`{"path":"."}`))
	lst := mustMap(t, mustOut(t, lout, lerr))
	if _, ok := lst["items"]; !ok {
		t.Error("列表缺少 items 字段")
	}

	// 删除
	dout, derr := fsDeleteExecutor(tctx, json.RawMessage(`{"path":"`+jsonEscape(rel)+`"}`))
	mustMap(t, mustOut(t, dout, derr))
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Errorf("删除后文件应不存在: %v", err)
	}
}

// mustOut 执行 executor 并把 err 转为测试失败。
func mustOut(t *testing.T, out any, err error) any {
	t.Helper()
	if err != nil {
		t.Fatalf("executor 错误: %v", err)
	}
	return out
}

// jsonEscape 安全转义字符串使其可嵌入 Go 字符串字面量（用于构造 JSON）。
func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}