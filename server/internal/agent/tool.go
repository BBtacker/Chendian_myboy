package agent

import (
	"encoding/json"
	"errors"

	"gorm.io/gorm"
)

// ErrToolNotFound 工具不存在
var ErrToolNotFound = errors.New("tool not found")

// ErrUnavailable 智能体内核未就绪（用于 service 层降级提示）
var ErrUnavailable = errors.New("智能体内核不可用")

// Tool 供模型调用的工具描述（OpenAI / DeepSeek 兼容 function schema）。
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema
	// NeedsApproval 危险操作需人工批准（HITL）后才执行。
	// loop 层在调用 executor 前先检查是否已获用户批准，否则落审批单并挂起本轮。
	NeedsApproval bool `json:"-"`
}

// ToolExecutor 工具执行函数。
// args 为模型生成的参数 JSON；返回结果会以 role:"tool" 回喂给模型。
type ToolExecutor func(tctx *ToolContext, args json.RawMessage) (any, error)

// ToolContext 工具执行上下文。
type ToolContext struct {
	UserID    uint
	RecordID  uint   // 绑定检测记录时非 0
	DB        *gorm.DB
	ReportDir string   // 报告导出目录（docx/pdf/md 落盘）
	FSRoot    string   // 文件沙箱根目录（fs-sandbox 插件读写必须严格限于此目录内）
	Images    []string // 本轮对话附带图片的落盘绝对路径（uploads 内，供 run_detection 等工具使用）
}

// ToolRegistry 工具注册表：登记"工具 → 所属插件 → 执行函数"。
// 支持按插件名筛选出当前运行模式下可用的工具。
type ToolRegistry struct {
	exec  map[string]ToolExecutor
	meta  map[string]Tool
	owner map[string]string // tool name -> plugin name
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		exec:  map[string]ToolExecutor{},
		meta:  map[string]Tool{},
		owner: map[string]string{},
	}
}

// Register 由某插件注册一个工具。
func (r *ToolRegistry) Register(pluginName string, t Tool, fn ToolExecutor) {
	r.meta[t.Name] = t
	r.exec[t.Name] = fn
	r.owner[t.Name] = pluginName
}

// RegisterWithInfo 注册并回填插件提供的工具清单（供插件 Info().ProvidesTools 复用）。
func (r *ToolRegistry) RegisterWithInfo(pluginName string, t Tool, fn ToolExecutor) {
	r.Register(pluginName, t, fn)
}

// ToolsFor 返回属于给定插件集合中任一插件的工具（用于当前运行模式组装 tools schema）。
func (r *ToolRegistry) ToolsFor(pluginNames []string) []Tool {
	set := map[string]bool{}
	for _, n := range pluginNames {
		set[n] = true
	}
	out := make([]Tool, 0)
	for _, t := range r.meta {
		if owner, ok := r.owner[t.Name]; ok && set[owner] {
			out = append(out, t)
		}
	}
	return out
}

// Names 返回全部已注册工具名（用于运行状态展示）。
func (r *ToolRegistry) Names() []string {
	out := make([]string, 0, len(r.meta))
	for name := range r.meta {
		out = append(out, name)
	}
	return out
}

// Meta 返回某工具的元信息；不存在时 ok=false。
func (r *ToolRegistry) Meta(name string) (Tool, bool) {
	t, ok := r.meta[name]
	return t, ok
}

// OwnerOf 返回某工具所属的插件名。
func (r *ToolRegistry) OwnerOf(name string) string {
	return r.owner[name]
}

// RequiresApproval 判断某工具是否属"危险操作，需人工批准"。
func (r *ToolRegistry) RequiresApproval(name string) bool {
	t, ok := r.meta[name]
	return ok && t.NeedsApproval
}

// Execute 执行指定工具。
func (r *ToolRegistry) Execute(tctx *ToolContext, name string, args json.RawMessage) (any, error) {
	fn, ok := r.exec[name]
	if !ok {
		return nil, ErrToolNotFound
	}
	return fn(tctx, args)
}
