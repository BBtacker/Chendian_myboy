package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// AgentRuntimeService 管理运行模式与插件启停（供"智能体管理"页面调用）。
type AgentRuntimeService struct {
	cfg    *config.Config
	kernel *agent.AgentKernel
}

func NewAgentRuntimeService(cfg *config.Config, kernel *agent.AgentKernel) *AgentRuntimeService {
	return &AgentRuntimeService{cfg: cfg, kernel: kernel}
}

// 内置插件与模式的默认种子定义
var (
	seedPlugins = []struct {
		name, version, desc string
	}{
		{"core-chat", "0.1.0", "核心对话：提供通用角色系统提示词，作为所有运行模式的必选基础能力。"},
		{"defect-context", "0.1.0", "缺陷上下文：提供 get_defect_context 工具，按检测记录拉取结构化背景，供质检助手开展缺陷成因/处置问答。"},
		{"detection-stats", "0.1.0", "检测统计：提供 query_detection_stats 工具，按时间范围返回检测总量、OK/NG、合格率与缺陷类型分布，支持质检数据问答。"},
		{"quality-report", "0.2.0", "质检报告：提供 generate_report（结构化质检报告）与 export_report（导出 .docx/.md 下载文件），按检测记录生成检测信息、判定结论、缺陷明细与质量建议。"},
		{"sop-guard", "0.1.0", "合规守门：提供 check_compliance 工具，对照质量管理 SOP 校验检测记录的关键项，输出逐条合规状态与放行裁定。"},
		{"image-vision", "0.1.0", "图像理解：提供 analyze_result_image 工具，读取检测标注图解析尺寸/格式，并结合缺陷上下文(类型/置信度/面积/区域)给出综合图像理解。"},
		{"browser-open", "0.1.0", "浏览器打开：提供 web_open 工具，调用系统默认浏览器打开指定网址（仅 http/https，需用户批准）。"},
		{"web-fetch", "0.1.0", "网页抓取：提供 web_fetch 工具，抓取指定网页正文文本返回给模型（只读，仅 http/https，自动拒绝内网/云元数据地址）。"},
		{"detection-run", "0.1.0", "检测执行：提供 run_detection 工具，对指定图片发起真实 MoEClip 缺陷检测并落库为新记录（需用户批准），让智能体可实际执行检测。"},
		{"kb-search", "0.1.0", "知识库（RAG）：将 knowledge/ 目录 SOP/处置方案文档向量化入 Milvus，提供 kb_search 语义检索工具。"},
	}

	seedModes = []struct {
		name, desc string
		plugins    []string
		active     bool
	}{
		{"minimal", "极简模式：仅核心对话，无工具调用，用于纯净问答与对照测试。", []string{"core-chat"}, false},
		{"qc", "质检助手：核心对话 + 缺陷上下文、检测统计、质检报告、合规守门、图像理解等工具，支持函数调用环路，面向刀片涂层质检全流程问答。", []string{"core-chat", "defect-context", "detection-stats", "quality-report", "sop-guard", "image-vision", "browser-open", "web-fetch", "detection-run", "kb-search"}, true},
	}
)

// Seed 幂等写入默认插件与模式（仅在对应表为空时）。
// 期望至少存在一条记录即视为已初始化，避免覆盖用户已做的启停/选择。
func (s *AgentRuntimeService) Seed() error {
	db := database.DB
	if db == nil {
		return nil
	}

	// 插件
	var pCount int64
	db.Model(&model.AgentPlugin{}).Count(&pCount)
	if pCount == 0 {
		for _, p := range seedPlugins {
			db.Create(&model.AgentPlugin{
				Name:        p.name,
				Version:     p.version,
				Description: p.desc,
				Enabled:     true,
				IsBuiltin:   true,
			})
		}
	}

	// 模式
	var mCount int64
	db.Model(&model.AgentMode{}).Count(&mCount)
	if mCount == 0 {
		for _, m := range seedModes {
			mode := &model.AgentMode{Name: m.name, Description: m.desc, IsActive: m.active}
			mode.SetPluginNamesList(m.plugins)
			db.Create(mode)
		}
	}

	// 保证恰好一个激活模式（若因误删产生 0 激活则回退到 qc 或首条）
	ensureSingleActiveMode()
	// 幂等补齐新插件：兼容"此前已初始化过数据库"的部署，使新增工具重启后即可用
	ensurePluginInActiveMode("browser-open", "0.1.0", "浏览器打开：提供 web_open 工具，调用系统默认浏览器打开指定网址（仅 http/https，需用户批准）。")
	ensurePluginInActiveMode("web-fetch", "0.1.0", "网页抓取：提供 web_fetch 工具，抓取指定网页正文文本返回给模型（只读，仅 http/https，自动拒绝内网/云元数据地址）。")
	ensurePluginInActiveMode("detection-run", "0.1.0", "检测执行：提供 run_detection 工具，对指定图片发起真实 MoEClip 缺陷检测并落库为新记录（需用户批准），让智能体可实际执行检测。")
	ensurePluginInActiveMode("kb-search", "0.1.0", "知识库（RAG）：将 knowledge/ 目录 SOP/处置方案文档向量化入 Milvus，提供 kb_search 语义检索工具。")
	return nil
}

// ensurePluginInActiveMode 幂等补齐某个内置插件：
// 1) 若 agent_plugins 尚无该插件则插入并置为启用；2) 若当前激活模式未包含则追加。
// 每次启动调用，仅在缺失时生效，不覆盖用户已有启停/模式选择。
func ensurePluginInActiveMode(name, version, desc string) {
	db := database.DB
	if db == nil {
		return
	}
	var cnt int64
	db.Model(&model.AgentPlugin{}).Where("name = ?", name).Count(&cnt)
	if cnt == 0 {
		db.Create(&model.AgentPlugin{Name: name, Version: version, Description: desc, Enabled: true, IsBuiltin: true})
	}
	mode := &model.AgentMode{}
	if err := db.Where("is_active = ?", true).First(mode).Error; err != nil {
		return
	}
	for _, n := range mode.PluginNamesList() {
		if n == name {
			return
		}
	}
	names := append(mode.PluginNamesList(), name)
	mode.SetPluginNamesList(names)
	db.Model(&model.AgentMode{}).Where("id = ?", mode.ID).Update("plugin_names", mode.PluginNames)
}

func ensureSingleActiveMode() {
	db := database.DB
	if db == nil {
		return
	}
	var active int64
	db.Model(&model.AgentMode{}).Where("is_active = ?", true).Count(&active)
	if active > 0 {
		return
	}
	qc := &model.AgentMode{}
	if err := db.Where("name = ?", "qc").First(qc).Error; err == nil {
		db.Model(&model.AgentMode{}).Where("id = ?", qc.ID).Update("is_active", true)
		return
	}
	first := &model.AgentMode{}
	if err := db.Order("id ASC").First(first).Error; err == nil {
		db.Model(&model.AgentMode{}).Where("id = ?", first.ID).Update("is_active", true)
	}
}

// ListPlugins 列出全部插件。
func (s *AgentRuntimeService) ListPlugins() ([]model.AgentPlugin, error) {
	db := database.DB
	if db == nil {
		return []model.AgentPlugin{}, nil
	}
	var rows []model.AgentPlugin
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// TogglePlugin 设置插件启用状态。
func (s *AgentRuntimeService) TogglePlugin(name string, enabled bool) error {
	db := database.DB
	if db == nil {
		return fmt.Errorf("数据库未连接")
	}
	res := db.Model(&model.AgentPlugin{}).Where("name = ?", name).Update("enabled", enabled)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("插件不存在: %s", name)
	}
	return nil
}

// ListModes 列出全部运行模式。
func (s *AgentRuntimeService) ListModes() ([]model.AgentMode, error) {
	db := database.DB
	if db == nil {
		return []model.AgentMode{}, nil
	}
	var rows []model.AgentMode
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetActiveMode 取当前激活模式。
func (s *AgentRuntimeService) GetActiveMode() (*model.AgentMode, error) {
	db := database.DB
	if db == nil {
		return nil, fmt.Errorf("数据库未连接")
	}
	mode := &model.AgentMode{}
	if err := db.Where("is_active = ?", true).First(mode).Error; err != nil {
		return nil, err
	}
	return mode, nil
}

// SetActiveMode 切换当前运行模式（保证仅一条 active）。
func (s *AgentRuntimeService) SetActiveMode(name string) error {
	db := database.DB
	if db == nil {
		return fmt.Errorf("数据库未连接")
	}
	target := &model.AgentMode{}
	if err := db.Where("name = ?", name).First(target).Error; err != nil {
		return fmt.Errorf("模式不存在: %s", name)
	}
	// 校验该模式需要的插件是否都已注册（不在注册表内则视为未实现，禁止启用）
	for _, pn := range target.PluginNamesList() {
		if _, ok := s.kernel.Plugins().Get(pn); !ok {
			return fmt.Errorf("模式 %s 依赖的插件 %s 未注册", name, pn)
		}
	}
	if err := db.Model(&model.AgentMode{}).Where("is_active = ?", true).Updates(map[string]any{"is_active": false}).Error; err != nil {
		return err
	}
	return db.Model(&model.AgentMode{}).Where("id = ?", target.ID).Update("is_active", true).Error
}

// RuntimeStatus 运行状态快照。
type RuntimeStatus struct {
	ActiveMode      *model.AgentMode    `json:"active_mode"`
	Plugins         []model.AgentPlugin `json:"plugins"`
	RegisteredTools []string            `json:"registered_tools"`
	LLMConfigured   bool                `json:"llm_configured"`
}

// GetRuntimeStatus 汇总当前运行状态。
func (s *AgentRuntimeService) GetRuntimeStatus() (*RuntimeStatus, error) {
	plugins, err := s.ListPlugins()
	if err != nil {
		return nil, err
	}
	status := &RuntimeStatus{
		Plugins:         plugins,
		RegisteredTools: s.kernel.Tools().Names(),
		LLMConfigured:   s.kernel.LLMConfigured(),
	}
	if mode, err := s.GetActiveMode(); err == nil {
		status.ActiveMode = mode
		// 仅列出当前模式下已启用的插件可用的工具
		enabled := map[string]bool{}
		for _, p := range plugins {
			if p.Enabled {
				enabled[p.Name] = true
			}
		}
		active := []string{}
		for _, n := range mode.PluginNamesList() {
			if enabled[n] {
				active = append(active, n)
			}
		}
		status.RegisteredTools = toolNames(s.kernel.Tools().ToolsFor(active))
	}
	return status, nil
}

func toolNames(tools []agent.Tool) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}

// ---------- LLM API 配置（持久化 data/llm_config.json，保存即时生效） ----------

// llmConfigFile 本地持久化 LLM 配置的文件路径。
func (s *AgentRuntimeService) llmConfigFile() string {
	return filepath.Join(s.cfg.DataDir, "llm_config.json")
}

// GetLLMConfig 读取已保存的 LLM 配置；未保存返回 nil（前端据此留空展示）。
func (s *AgentRuntimeService) GetLLMConfig() (*model.LLMConfig, error) {
	data, err := os.ReadFile(s.llmConfigFile())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var cfg model.LLMConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// SaveLLMConfig 保存并即时应用 LLM 配置到运行期 Config（内核直接读取，无需重启）。
// 约定：请求中 api_key 为空时保留已存密钥，便于只改 base_url / model。
func (s *AgentRuntimeService) SaveLLMConfig(c model.LLMConfig) (*model.LLMConfig, error) {
	existing, err := s.GetLLMConfig()
	if err != nil {
		return nil, err
	}
	if existing == nil {
		existing = &model.LLMConfig{}
	}
	if c.BaseURL != "" {
		existing.BaseURL = c.BaseURL
	}
	if c.Model != "" {
		existing.Model = c.Model
	}
	if c.APIKey != "" {
		existing.APIKey = c.APIKey
	}
	// 缺省兜底，与 config.Load 默认一致
	if existing.BaseURL == "" {
		existing.BaseURL = "https://api.openai.com/v1"
	}
	if existing.Model == "" {
		existing.Model = "gpt-4o"
	}

	// 持久化
	if err := os.MkdirAll(s.cfg.DataDir, 0755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	if err := os.WriteFile(s.llmConfigFile(), data, 0600); err != nil {
		return nil, fmt.Errorf("保存配置失败: %w", err)
	}

	// 同步到运行期 Config（内核持同一指针，即时生效）
	s.cfg.LLMBaseURL = existing.BaseURL
	s.cfg.LLMAPIKey = existing.APIKey
	s.cfg.LLMModel = existing.Model
	return existing, nil
}

// LoadPersistedLLMConfig 启动时调用：若存在已保存的 LLM 配置则自动应用，免重复填写。
func (s *AgentRuntimeService) LoadPersistedLLMConfig() error {
	cfg, err := s.GetLLMConfig()
	if err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	s.cfg.LLMBaseURL = cfg.BaseURL
	s.cfg.LLMAPIKey = cfg.APIKey
	s.cfg.LLMModel = cfg.Model
	return nil
}
