package model

import (
	"encoding/json"
	"time"
)

// AgentPlugin 插件注册表（表 agent_plugins）。
// 记录内置插件的元信息与启用状态，供"智能体管理"页面维护。
type AgentPlugin struct {
	ID          uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string    `gorm:"size:64;uniqueIndex" json:"name"`
	Version     string    `gorm:"size:32" json:"version"`
	Description string    `gorm:"size:500" json:"description"`
	Enabled     bool      `gorm:"default:true" json:"enabled"`
	IsBuiltin   bool      `gorm:"default:true" json:"is_builtin"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName 表名
func (AgentPlugin) TableName() string { return "agent_plugins" }

// AgentMode 运行模式表（表 agent_modes）。
// 等价 DeepSeek Harness 的 Profile：一个命名组合装载若干插件。is_active=1 的唯一一条为当前模式。
type AgentMode struct {
	ID          uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string    `gorm:"size:64;uniqueIndex" json:"name"`
	Description string    `gorm:"size:500" json:"description"`
	PluginNames string    `gorm:"type:text" json:"plugin_names"` // JSON 数组字符串，如 ["core-chat","defect-context"]
	IsActive    bool      `gorm:"default:false;index" json:"is_active"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName 表名
func (AgentMode) TableName() string { return "agent_modes" }

// PluginNamesList 解析插件名列表（JSON 字符串 → []string）。
func (m *AgentMode) PluginNamesList() []string {
	return ParsePluginNames(m.PluginNames)
}

// SetPluginNamesList 序列化插件名列表为 JSON 字符串。
func (m *AgentMode) SetPluginNamesList(names []string) {
	buf, err := json.Marshal(names)
	if err != nil {
		m.PluginNames = "[]"
		return
	}
	m.PluginNames = string(buf)
}

// ParsePluginNames 解析 JSON 数组字符串形式的插件名列表。
func ParsePluginNames(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return []string{}
	}
	return names
}
