package plugins

import (
	"github.com/BBtacker/BCDD/server/internal/agent"
)

// CoreChat 核心对话插件（所有运行模式常驻）。
// 负责提供通用角色 system prompt。LLM 流式适配与工具环路由内核承担。
type CoreChat struct{}

func (p CoreChat) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "core-chat",
		Version:     "0.1.0",
		Description: "核心对话：提供通用角色系统提示词，作为所有运行模式的必选基础能力。",
		Requires:    []string{},
	}
}

func (p CoreChat) Init(ctx *agent.PluginContext) error { return nil }
func (p CoreChat) Start(ctx *agent.PluginContext) error {
	return nil
}
func (p CoreChat) Stop(ctx *agent.PluginContext) error { return nil }

// SystemPrompt 通用角色系统提示词（不注入具体检测上下文）。
func (p CoreChat) SystemPrompt(recordID uint) string {
	return `你是 BCDD 缺陷检测系统的智能助手（精密工业质检），支持黑色/黄色数控刀片涂层检测与通用物体检测（MVTec AD 八类）三种模式。
回答要求：
- 使用简体中文，专业、简洁、条理清晰，避免空话。
- 可使用 Markdown（短标题、列表）提升可读性。
- 若用户询问某个具体检测图片/记录的缺陷，提示其在「缺陷检测」页选择一张结果图后即可针对该图追问。`
}
