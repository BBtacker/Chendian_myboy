package agent

import "encoding/json"

// PluginInfo 插件元信息。
// 借鉴 DeepSeek Harness / Cordis：每个插件声明自己提供的能力与被依赖方。
type PluginInfo struct {
	Name          string   // 唯一名，如 core-chat / defect-context
	Version       string   // 版本号
	Description   string   // 一句话说明
	Requires      []string // 依赖的插件名（按序先加载）
	ProvidesTools []string // 本插件注册的工具名（由工具注册时填充）
}

// Plugin 插件接口，定义统一生命周期：Init → Start → Stop。
// 插件通过 *PluginContext 注册服务/事件监听/工具，不直接依赖具体实现。
type Plugin interface {
	Info() PluginInfo
	Init(ctx *PluginContext) error  // 注册能力（工具/服务/事件）
	Start(ctx *PluginContext) error // 插件就绪（打开连接等）
	Stop(ctx *PluginContext) error  // 卸载（撤销副作用）
}

// PromptContributor 可选接口：向系统提示词贡献片段，用于"上下文注入"。
// 实现它的插件会在每次对话前被内核调用，拼接进 system prompt。
type PromptContributor interface {
	SystemPrompt(recordID uint) string
}

// ApprovalResolver 可选接口：需人工批准（危险操作）的插件实现它，
// 把工具入参与目标规范化成一个"稳定授权键"，并生成人类可读摘要。
// loop 层用授权键判断该操作是否已获用户批准（键一致即放行并消费，防重放）。
type ApprovalResolver interface {
	ApprovalKey(name string, args json.RawMessage) (key, human string)
}
