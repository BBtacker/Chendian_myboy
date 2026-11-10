package agent

import (
	"encoding/json"
	"fmt"

	"github.com/BBtacker/BCDD/server/internal/config"
	"gorm.io/gorm"
)

// AgentKernel 智能体运行内核。
// 借鉴 DeepSeek Harness：内核只负责"编排"（生命周期、注册、模式加载、驱动 turn 循环），
// 具体能力（LLM、工具、上下文）全部由插件通过注册表提供。
type AgentKernel struct {
	cfg      *config.Config
	db       *gorm.DB
	bus      *EventBus
	plugins  *PluginRegistry
	tools    *ToolRegistry
	sessions *SessionStore
	booted   bool
}

// New 创建内核。db 允许为 nil（MySQL 未就绪时降级只读内存会话）。
func New(cfg *config.Config, db *gorm.DB) *AgentKernel {
	return &AgentKernel{
		cfg:      cfg,
		db:       db,
		bus:      NewEventBus(),
		plugins:  NewPluginRegistry(),
		tools:    NewToolRegistry(),
		sessions: NewSessionStore(db),
	}
}

// RegisterPlugin 注册一个插件（需在 Boot 前完成）。
func (k *AgentKernel) RegisterPlugin(p Plugin) error {
	return k.plugins.Register(p)
}

// Boot 校验依赖并执行全部插件的 Init/Start。
func (k *AgentKernel) Boot() error {
	if err := k.plugins.Resolve(); err != nil {
		return err
	}
	k.bus.Emit("kernel/boot", nil)
	for _, p := range k.plugins.All() {
		pc := &PluginContext{Kernel: k, Config: map[string]json.RawMessage{}}
		if err := p.Init(pc); err != nil {
			return err
		}
	}
	for _, p := range k.plugins.All() {
		if err := p.Start(&PluginContext{Kernel: k, Config: map[string]json.RawMessage{}}); err != nil {
			return err
		}
	}
	k.booted = true
	return nil
}

// Channel 内部访问器（仅供同包插件/循环使用）。
func (k *AgentKernel) DB() *gorm.DB             { return k.db }
func (k *AgentKernel) Plugins() *PluginRegistry { return k.plugins }
func (k *AgentKernel) Tools() *ToolRegistry     { return k.tools }
func (k *AgentKernel) Bus() *EventBus           { return k.bus }
func (k *AgentKernel) Sessions() *SessionStore  { return k.sessions }

// LLMConfigured LLM 是否已配置（未配置时管理页告警 + 对话走降级文案）。
func (k *AgentKernel) LLMConfigured() bool {
	return k.cfg != nil && k.cfg.LLMAPIKey != ""
}

// ReportDir 返回报告导出目录（工具写入 docx/md 用）。
func (k *AgentKernel) ReportDir() string {
	if k.cfg == nil {
		return ""
	}
	return k.cfg.ReportDir
}

func (k *AgentKernel) reportDir() string { return k.ReportDir() }

// FSRoot 返回文件沙箱根目录（fs-sandbox 插件读写必须严格限于此目录内）。
func (k *AgentKernel) FSRoot() string {
	if k.cfg == nil {
		return ""
	}
	return k.cfg.FSRoot
}

// UploadDir 返回检测图片上传目录（agent 附带图片落盘 / run_detection 按文件名解析用）。
func (k *AgentKernel) UploadDir() string {
	if k.cfg == nil {
		return ""
	}
	return k.cfg.UploadDir
}

// InferenceURL 返回 MoEClip 推理服务基地址（kb-search 插件文本向量化用）。
func (k *AgentKernel) InferenceURL() string {
	if k.cfg == nil {
		return ""
	}
	return fmt.Sprintf("http://%s:%s", k.cfg.InferenceHost, k.cfg.InferencePort)
}

func (k *AgentKernel) fsRoot() string { return k.FSRoot() }
