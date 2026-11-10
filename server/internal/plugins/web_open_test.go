package plugins

import (
	"encoding/json"
	"testing"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// TestWebOpen_RequiresApproval 校验 web_open 被标记为需人工批准（HITL），
// 且归属 browser-open 插件，并在该插件启用时可被模型选用。
func TestWebOpen_RequiresApproval(t *testing.T) {
	reg := agent.NewToolRegistry()
	reg.Register("browser-open", agent.Tool{
		Name: "web_open", NeedsApproval: true,
	}, webOpenExecutor)

	if !reg.RequiresApproval("web_open") {
		t.Error("web_open 应标记为需人工批准（HITL）")
	}
	if reg.OwnerOf("web_open") != "browser-open" {
		t.Errorf("web_open 应归属 browser-open 插件，got:%q", reg.OwnerOf("web_open"))
	}

	// 仅当 browser-open 被启用时工具才暴露给模型
	tools := reg.ToolsFor([]string{"browser-open"})
	found := false
	for _, tt := range tools {
		if tt.Name == "web_open" {
			found = true
		}
	}
	if !found {
		t.Error("browser-open 启用时 web_open 应出现在可用工具中")
	}
	if len(reg.ToolsFor([]string{"core-chat"})) != 0 {
		t.Error("browser-open 未启用时 web_open 不应暴露")
	}
}

// TestWebOpen_OnlyAcceptsHttpHttps 校验非 http/https 协议被拒绝（白名单）。
func TestWebOpen_OnlyAcceptsHttpHttps(t *testing.T) {
	for _, raw := range []string{
		"", "  ",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"ftp://example.com/x",
		"about:blank",
		"data:text/html,<script>alert(1)</script>",
		"https://", // 缺主机名
	} {
		if _, err := validateWebURL(raw); err == nil {
			t.Errorf("应拒绝非法 URL %q", raw)
		}
	}

	// 合法 http/https 应通过
	for _, raw := range []string{
		"https://example.com",
		"http://192.168.1.10:8080/quality?q=1&page=2",
		"https://内网主机/质检",
	} {
		if _, err := validateWebURL(raw); err != nil {
			t.Errorf("合法 http(s) URL %q 不应被拒绝: %v", raw, err)
		}
	}
}

// TestWebOpen_NilContextRejected 校验未经受管上下文（绕过 loop）调用时被拒绝。
func TestWebOpen_NilContextRejected(t *testing.T) {
	out, err := webOpenExecutor(nil, json.RawMessage(`{"url":"https://example.com"}`))
	if err == nil {
		if m, _ := out.(map[string]any); m == nil {
			t.Error("nil 上下文应被拒绝")
		}
	}
}

// TestWebOpen_ApprovalKey 校验授权键按 URL 精确匹配且归一化稳定。
func TestWebOpen_ApprovalKey(t *testing.T) {
	p := WebOpen{}
	k1, h1 := p.ApprovalKey("web_open", json.RawMessage(`{"url":"  https://example.com "}`))
	k2, _ := p.ApprovalKey("web_open", json.RawMessage(`{"url":"https://example.com"}`))
	if k1 == "" || k1 != k2 {
		t.Errorf("授权键应归一化且稳定: got1=%q got2=%q", k1, k2)
	}
	if h1 == "" {
		t.Error("应生成人类可读摘要")
	}
	// 非法协议不应生成有效授权键（会被 loop 拒绝）
	kb, _ := p.ApprovalKey("web_open", json.RawMessage(`{"url":"file:///etc/passwd"}`))
	if kb == "web_open:file:///etc/passwd" {
		t.Error("非法 URL 不应生成有效授权键")
	}
}
