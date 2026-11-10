package agent

import (
	"encoding/json"

	"gorm.io/gorm"
)

// PluginContext 插件运行句柄：暴露给插件的"能力注入点"。
// 插件通过它注册工具、订阅事件、访问内核（数据库/配置）。
type PluginContext struct {
	Kernel *AgentKernel               // 反向引用，用于注册工具 / 获取数据库
	Config map[string]json.RawMessage // 插件自身配置（预留，本轮为空）
}

// DB 插件访问数据库的便捷方法。
func (c *PluginContext) DB() *gorm.DB {
	if c.Kernel == nil {
		return nil
	}
	return c.Kernel.db
}
