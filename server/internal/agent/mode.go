package agent

// Mode 运行模式（对应 agent_modes 表），等价于 DeepSeek Harness 的 Profile / Bundle 组合。
type Mode struct {
	Name        string   // 唯一名，如 minimal / qc
	Description string   // 描述
	PluginNames []string // 该模式装载的插件（有序）
}

// ActivePluginNames 返回在指定模式下实际启用的插件名集合：
// 仅保留"已注册、属于该模式"的插件名（是否 enabled 由上层按插件表过滤）。
func ActivePluginNames(registry *PluginRegistry, mode *Mode) []string {
	if mode == nil {
		return nil
	}
	out := make([]string, 0, len(mode.PluginNames))
	for _, name := range mode.PluginNames {
		if _, ok := registry.Get(name); ok {
			out = append(out, name)
		}
	}
	return out
}
