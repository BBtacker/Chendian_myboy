package agent

import (
	"fmt"
)

// PluginRegistry 插件注册表：登记全部插件，并校验依赖合法性。
type PluginRegistry struct {
	ordered []Plugin
	byName  map[string]Plugin
}

func NewPluginRegistry() *PluginRegistry {
	return &PluginRegistry{byName: map[string]Plugin{}}
}

// Register 注册一个插件（重复名视为错误）。
func (r *PluginRegistry) Register(p Plugin) error {
	info := p.Info()
	if _, ok := r.byName[info.Name]; ok {
		return fmt.Errorf("插件已存在: %s", info.Name)
	}
	r.byName[info.Name] = p
	r.ordered = append(r.ordered, p)
	return nil
}

// Resolve 校验已注册插件的依赖（Requires）均存在。
func (r *PluginRegistry) Resolve() error {
	missing := map[string][]string{}
	for name, p := range r.byName {
		for _, dep := range p.Info().Requires {
			if _, ok := r.byName[dep]; !ok {
				missing[dep] = append(missing[dep], name)
			}
		}
	}
	for dep, users := range missing {
		return fmt.Errorf("插件依赖缺失: '%s'（被 %v 引用）", dep, users)
	}
	return nil
}

// Get 按名取插件。
func (r *PluginRegistry) Get(name string) (Plugin, bool) {
	p, ok := r.byName[name]
	return p, ok
}

// All 返回按注册顺序排列的全部插件。
func (r *PluginRegistry) All() []Plugin {
	out := append([]Plugin{}, r.ordered...)
	return out
}

// Names 返回全部插件名。
func (r *PluginRegistry) Names() []string {
	out := make([]string, 0, len(r.ordered))
	for _, p := range r.ordered {
		out = append(out, p.Info().Name)
	}
	return out
}
