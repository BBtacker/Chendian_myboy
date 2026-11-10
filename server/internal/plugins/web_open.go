package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	osexec "os/exec"
	"runtime"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// WebOpen 浏览器打开插件（browser-open）。
// 让智能体调用用户电脑上的系统默认浏览器打开指定网址。
// 打开外部程序/网页属"危险操作"，需用户批准（HITL）后才执行；
// 仅为"打开网址"的轻量能力，不控制浏览器内部（不做点击/填表/翻页）。
// 安全边界在插件内部强制：仅允许 http/https，禁止其协议与 Shell 拼接。
type WebOpen struct{}

func (p WebOpen) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "browser-open",
		Version:     "0.1.0",
		Description: "调用系统默认浏览器打开指定网址（仅 http/https，需用户批准）。",
		Requires:    []string{"core-chat"},
	}
}

func (p WebOpen) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "web_open",
		NeedsApproval: true,
		Description:   "调用用户电脑上的系统默认浏览器打开指定网页。url 必须是 http:// 或 https:// 开头的公网/内网地址。打开外部浏览器属危险操作，系统会先请示用户批准后才执行。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"url":{"type":"string","description":"要打开的 http/https 网址，如 https://example.com"}},
			"required":["url"]
		}`),
	}, webOpenExecutor)
	return nil
}

func (p WebOpen) Start(ctx *agent.PluginContext) error { return nil }

func (p WebOpen) Stop(ctx *agent.PluginContext) error { return nil }

// ApprovalKey 把 web_open 操作规范化为稳定授权键："web_open:<URL>"。
// 审批与放行据此精确匹配，杜绝"批准 A 网址却打开 B"。
func (p WebOpen) ApprovalKey(name string, args json.RawMessage) (key, human string) {
	if name == "web_open" {
		if u, err := parseAndValidateWebURL(args); err == nil && u != "" {
			return "web_open:" + u, fmt.Sprintf("打开网页 %s", u)
		}
	}
	return name + ":" + string(args), name + "(url)"
}

// webOpenExecutor 校验 URL 合法性后用系统默认浏览器打开。
func webOpenExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	if tctx == nil {
		return nil, errors.New("危险操作审批上下文缺失，已阻止打开浏览器")
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	target, err := validateWebURL(req.URL)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if err := openURL(target); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("打开浏览器失败: %v", err)}, nil
	}
	return map[string]any{"ok": true, "url": target, "message": "已在系统默认浏览器打开"}, nil
}

// parseAndValidateWebURL 从工具参数 JSON 中解析并校验 URL（供 ApprovalKey 复用）。
func parseAndValidateWebURL(args json.RawMessage) (string, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return "", err
	}
	return validateWebURL(req.URL)
}

// validateWebURL 校验并归一化 URL：仅允许 http/https，必须有主机名。
func validateWebURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("URL 不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("URL 非法: %v", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("仅允许打开 http/https 网址，已拒绝 %q 协议", scheme)
	}
	if u.Host == "" {
		return "", errors.New("URL 缺少主机名")
	}
	return u.String(), nil
}

// openURL 调用系统默认浏览器打开 URL。
// URL 已校验为 http/https，并以单参数形式（非 Shell）传给系统命令，杜绝注入。
func openURL(target string) error {
	var cmd *osexec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = osexec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = osexec.Command("open", target)
	default:
		cmd = osexec.Command("xdg-open", target)
	}
	return cmd.Start()
}
