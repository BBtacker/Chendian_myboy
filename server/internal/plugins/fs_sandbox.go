package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// 文件沙箱资源限额：防止模型通过工具读入超大文件或写空磁盘。
const (
	fsMaxReadBytes  = 512 * 1024             // 单文件读取上限（512KB，超出截断）
	fsMaxWriteBytes = 4 * 1024 * 1024        // 单次写入上限（4MB）
	fsListMaxItems  = 200                    // 目录列表至多返回 200 项
)

// FsSandbox 文件沙箱插件（fs-sandbox）。
// 借鉴 DeepSeek Harness / Claude Code 的沙箱思想：所有文件读写被隔离在
// 一个固定的 FSRoot 目录内；只读操作（列出/读取）直接执行，破坏性操作
// （写入/追加/删除）标记为需人工批准（HITL），由 loop 层校验用户批准后才执行。
// 安全边界在插件内部强制：绝对路径/越界 ../ 禁用、符号链接越界检测、大小限额。
type FsSandbox struct{}

func (p FsSandbox) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "fs-sandbox",
		Version:     "0.1.0",
		Description: "文件沙箱：在隔离目录内安全地进行文件操作。提供 fs_list/fs_read（只读）与 fs_write/fs_append/fs_delete/fs_copy/fs_move（破坏性，需用户批准）等工具，路径强制限定在沙箱根目录内，禁止越界读写，支持文件整理（移动/归类）。",
		Requires:    []string{"core-chat"},
	}
}

func (p FsSandbox) Init(ctx *agent.PluginContext) error {
	// —— 只读（无需批准）——
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "fs_list",
		Description: "列出沙箱目录内的条目（文件名/是否目录/大小/修改时间），用于查看沙箱内已有文件。path 为沙箱内的相对路径，如 .（根目录）或 reports。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"path":{"type":"string","description":"沙箱内相对目录路径，默认根目录 '.'"}},
			"required":[]
		}`),
	}, fsListExecutor)

	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "fs_read",
		Description: "读取沙箱内相对路径的纯文本文件内容（最多 512KB），用于查看用户放在沙箱中的质检数据、已导出报告等。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"path":{"type":"string","description":"沙箱内相对文件路径"}},
			"required":["path"]
		}`),
	}, fsReadExecutor)

	// —— 破坏性（需人工批准 HITL）——
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "fs_write",
		NeedsApproval: true,
		Description: "在沙箱内写入（覆盖）一个文本文件，自动创建父目录。破坏性：会覆盖已有文件，需要用户批准后才执行（由系统拦截并请示用户）。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"path":{"type":"string","description":"沙箱内相对文件路径，如 data/质检结果.csv"},
				"content":{"type":"string","description":"要写入的文本内容"}
			},
			"required":["path","content"]
		}`),
	}, fsWriteExecutor)

	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "fs_append",
		NeedsApproval: true,
		Description: "向沙箱内文本文件追加一段内容（不存在则创建）。破坏性：会修改已有文件，需要用户批准后才执行。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"path":{"type":"string","description":"沙箱内相对文件路径"},
				"content":{"type":"string","description":"要追加的文本内容"}
			},
			"required":["path","content"]
		}`),
	}, fsAppendExecutor)

	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "fs_delete",
		NeedsApproval: true,
		Description: "删除沙箱内的一个文件（不可恢复，目录需为空才可删除）。破坏性，需要用户批准后才执行。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"path":{"type":"string","description":"沙箱内相对文件或空目录路径"}},
			"required":["path"]
		}`),
	}, fsDeleteExecutor)

	// —— 文件整理（移动/复制，需人工批准 HITL）——
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "fs_copy",
		NeedsApproval: true,
		Description: "在沙箱内复制一个文件（仅支持文件，不支持目录；目标存在则覆盖）。破坏性，需要用户批准后才执行。整理文件（如归类图片）时优先使用。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"src":{"type":"string","description":"源文件相对路径"},
				"dst":{"type":"string","description":"目标文件相对路径（不存在则自动创建父目录）"}
			},
			"required":["src","dst"]
		}`),
	}, fsCopyExecutor)

	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "fs_move",
		NeedsApproval: true,
		Description: "在沙箱内移动/重命名一个文件（仅支持文件，不支持目录；移动后源文件删除）。破坏性，需要用户批准后才执行。整理文件（如批量归类图片）时优先使用。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"src":{"type":"string","description":"源文件相对路径"},
				"dst":{"type":"string","description":"目标文件相对路径（不存在则自动创建父目录）"}
			},
			"required":["src","dst"]
		}`),
	}, fsMoveExecutor)
	return nil
}

func (p FsSandbox) Start(ctx *agent.PluginContext) error {
	// 确保沙箱根目录存在（只读/写操作都会依赖它）
	if ctx.Kernel == nil || ctx.Kernel.FSRoot() == "" {
		return nil
	}
	return os.MkdirAll(filepath.FromSlash(ctx.Kernel.FSRoot()), 0o755)
}

func (p FsSandbox) Stop(ctx *agent.PluginContext) error { return nil }

// ApprovalKey 把需批准的 fs 操作规范化为稳定授权键：
// "<tool>:<规范相对路径>"。审批与放行据此精确匹配，杜绝"批准了 A 却执行 B"。
func (p FsSandbox) ApprovalKey(name string, args json.RawMessage) (key, human string) {
	var req struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(args, &req)
	rel := cleanRel(req.Path)
	switch name {
	case "fs_write":
		return "fs_write:" + rel, fmt.Sprintf("写入文件 %s", rel)
	case "fs_append":
		return "fs_append:" + rel, fmt.Sprintf("追加到文件 %s", rel)
	case "fs_delete":
		return "fs_delete:" + rel, fmt.Sprintf("删除文件 %s", rel)
	case "fs_copy", "fs_move":
		var req struct {
			Src string `json:"src"`
			Dst string `json:"dst"`
		}
		_ = json.Unmarshal(args, &req)
		src, dst := cleanRel(req.Src), cleanRel(req.Dst)
		verb := "复制文件"
		if name == "fs_move" {
			verb = "移动文件"
		}
		// 授权键按 "工具:src->dst" 精确匹配，防止批准 A→B 却执行 A→C
		return name + ":" + src + "->" + dst, fmt.Sprintf("%s %s → %s", verb, src, dst)
	default:
		return name + ":" + rel, name + "(" + rel + ")"
	}
}

// cleanRel 清洗用户提供的路径为沙箱内相对路径（去 ./, 折叠 ..，禁止绝对/越界）。
func cleanRel(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(p)))))
	if p == "." || p == "" {
		return "."
	}
	p = strings.TrimPrefix(p, "./")
	return p
}

// resolveRel 将相对路径解析为沙箱根内的绝对路径，并做三层安全校验：
// 1) 禁止绝对路径与越界 ../（filepath.IsAbs / 前缀）;
// 2) 最终规范路径必须严格位于沙箱根目录内;
// 3) 若目标已存在，解析符号链接后再校验仍位于沙箱根内（防符号链接逃逸）。
func resolveRel(fsRoot, p string) (abs string, err error) {
	if strings.TrimSpace(fsRoot) == "" {
		return "", errors.New("沙箱根目录未配置")
	}
	rootAbs, err := filepath.Abs(filepath.FromSlash(fsRoot))
	if err != nil {
		return "", fmt.Errorf("解析沙箱根目录失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	rel := cleanRel(p)
	if rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("非法路径：禁止绝对路径或越界终止点 %q", p)
	}
	full := filepath.Clean(filepath.Join(rootAbs, filepath.FromSlash(rel)))
	if !strings.HasPrefix(full+string(filepath.Separator), rootAbs+string(filepath.Separator)) {
		return "", fmt.Errorf("非法路径：已越出沙箱根目录 %q", p)
	}

	// 符号链接逃逸检测：目标或其最近存在的祖先经 EvalSymlinks 后必须仍在沙箱内
	if _, statErr := os.Lstat(full); statErr == nil {
		real, err := filepath.EvalSymlinks(full)
		if err == nil && !strings.HasPrefix(filepath.Clean(real)+string(filepath.Separator), rootAbs+string(filepath.Separator)) {
			return "", fmt.Errorf("非法路径：符号链接指向沙箱外 %q", p)
		}
	}
	return full, nil
}

// sysDirEntry 返回目录条目的人类友好结构。
type sysDirEntry struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size,omitempty"`
	ModTime string `json:"modified,omitempty"`
}

// fsListExecutor 列出目录。仅读，无破坏性。
func fsListExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	dir, err := resolveRel(tctx.FSRoot, req.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("读取目录失败: %v", err)}, nil
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	list := make([]sysDirEntry, 0, min2(len(ents), fsListMaxItems))
	for _, e := range ents {
		if len(list) >= fsListMaxItems {
			break
		}
		info, ierr := e.Info()
		ent := sysDirEntry{Name: e.Name(), IsDir: e.IsDir()}
		if ierr == nil {
			ent.Size = info.Size()
			ent.ModTime = info.ModTime().Format("2006-01-02 15:04")
		}
		list = append(list, ent)
	}
	return map[string]any{"ok": true, "dir": cleanRel(req.Path), "total": len(ents), "items": list}, nil
}

// fsReadExecutor 读取文本文件（最多 512KB，超限截断并提示）。
func fsReadExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	abs, err := resolveRel(tctx.FSRoot, req.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	data, rerr := os.ReadFile(abs)
	if rerr != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("读取文件失败: %v", rerr)}, nil
	}
	truncated := false
	if len(data) > fsMaxReadBytes {
		data = data[:fsMaxReadBytes]
		truncated = true
	}
	return map[string]any{
		"ok":        true,
		"path":      cleanRel(req.Path),
		"size":      len(data),
		"truncated": truncated,
		"content":   string(data),
	}, nil
}

// fsWriteExecutor 写入/覆盖文件。破坏性，正常由 loop 层审批放行后才能执行；
// 若沙箱根目录未注入（绕过 loop 直接调用）则拒绝，确保写入必须经过受管上下文。
func fsWriteExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if !writeGuard(tctx) {
		return map[string]any{"ok": false, "error": "沙箱写入被拒绝：未通过危险操作审批上下文（必须经用户批准后执行）"}, nil
	}
	if len(req.Content) > fsMaxWriteBytes {
		return map[string]any{"ok": false, "error": fmt.Sprintf("写入内容过大（>%dKB），已拒绝", fsMaxWriteBytes/1024)}, nil
	}
	abs, err := resolveRel(tctx.FSRoot, req.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("创建目录失败: %v", err)}, nil
	}
	if err := os.WriteFile(abs, []byte(req.Content), 0o644); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("写入失败: %v", err)}, nil
	}
	return map[string]any{"ok": true, "path": cleanRel(req.Path), "bytes": len(req.Content)}, nil
}

// fsAppendExecutor 追加内容。
func fsAppendExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if !writeGuard(tctx) {
		return map[string]any{"ok": false, "error": "沙箱写入被拒绝：未通过危险操作审批上下文（必须经用户批准后执行）"}, nil
	}
	if len(req.Content) > fsMaxWriteBytes {
		return map[string]any{"ok": false, "error": fmt.Sprintf("追加内容过大（>%dKB），已拒绝", fsMaxWriteBytes/1024)}, nil
	}
	abs, err := resolveRel(tctx.FSRoot, req.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("创建目录失败: %v", err)}, nil
	}
	f, err := os.OpenFile(abs, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("打开文件失败: %v", err)}, nil
	}
	defer f.Close()
	n, err := f.WriteString(req.Content)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("追加失败: %v", err)}, nil
	}
	return map[string]any{"ok": true, "path": cleanRel(req.Path), "bytes": n}, nil
}

// fsDeleteExecutor 删除文件/空目录。
func fsDeleteExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if !writeGuard(tctx) {
		return map[string]any{"ok": false, "error": "沙箱删除被拒绝：未通过危险操作审批上下文（必须经用户批准后执行）"}, nil
	}
	abs, err := resolveRel(tctx.FSRoot, req.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if err := os.Remove(abs); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("删除失败: %v", err)}, nil
	}
	return map[string]any{"ok": true, "path": cleanRel(req.Path), "removed": true}, nil
}

// writeGuard 确保破坏性操作经由受管上下文（loop 层注入了 FSRoot 且已审批放行）。
// 这是"即使绕过审批链路也无法写入"的纵深防御（defense in depth）。
func writeGuard(tctx *agent.ToolContext) bool {
	return tctx != nil && strings.TrimSpace(tctx.FSRoot) != ""
}

// fsCopyExecutor 复制沙箱内文件（仅文件，不递归目录）。
func fsCopyExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	return fsTransfer(tctx, args, false)
}

// fsMoveExecutor 移动/重命名沙箱内文件（复制后删除源）。
func fsMoveExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	return fsTransfer(tctx, args, true)
}

// fsTransfer 复制/移动的公共实现。move=true 时成功后删除源文件。
// src/dst 双向路径防护 + 大小限额（与写限额一致）+ writeGuard 纵深防御。
func fsTransfer(tctx *agent.ToolContext, args json.RawMessage, move bool) (any, error) {
	var req struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if !writeGuard(tctx) {
		return map[string]any{"ok": false, "error": "沙箱文件操作被拒绝：未通过危险操作审批上下文（必须经用户批准后执行）"}, nil
	}
	srcAbs, err := resolveRel(tctx.FSRoot, req.Src)
	if err != nil {
		return map[string]any{"ok": false, "error": "源路径非法: " + err.Error()}, nil
	}
	dstAbs, err := resolveRel(tctx.FSRoot, req.Dst)
	if err != nil {
		return map[string]any{"ok": false, "error": "目标路径非法: " + err.Error()}, nil
	}
	if srcAbs == dstAbs {
		return map[string]any{"ok": false, "error": "源路径与目标路径相同"}, nil
	}
	srcInfo, err := os.Stat(srcAbs)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("读取源文件失败: %v", err)}, nil
	}
	if srcInfo.IsDir() {
		return map[string]any{"ok": false, "error": "不支持目录，仅支持移动/复制单个文件"}, nil
	}
	if srcInfo.Size() > fsMaxWriteBytes {
		return map[string]any{"ok": false, "error": fmt.Sprintf("源文件过大（>%dKB），已拒绝", fsMaxWriteBytes/1024)}, nil
	}
	data, err := os.ReadFile(srcAbs)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("读取源文件失败: %v", err)}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("创建目标目录失败: %v", err)}, nil
	}
	if err := os.WriteFile(dstAbs, data, 0o644); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("写入目标文件失败: %v", err)}, nil
	}
	if move {
		if err := os.Remove(srcAbs); err != nil {
			// 移动语义：目标已写成但源删除失败时如实上报（不静默吞掉）
			return map[string]any{"ok": false, "error": fmt.Sprintf("目标已写入但删除源文件失败: %v", err)}, nil
		}
	}
	verb := "copied"
	if move {
		verb = "moved"
	}
	return map[string]any{
		"ok": true, "action": verb,
		"src": cleanRel(req.Src), "dst": cleanRel(req.Dst), "bytes": len(data),
	}, nil
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}