package model

// MySQLConfig MySQL 数据库连接配置
// 由前端「系统设置」页填写，后端持久化到本地配置文件，
// 并在保存时测试连接：若数据库不存在则自动创建并迁移建表。
type MySQLConfig struct {
	Host     string `json:"host"`
	Port     string `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	DBName   string `json:"dbname"`
}

// LLMConfig 智能体对话所用的大模型接口配置
// 由前端「智能体管理 → LLM API 配置」填写，后端持久化到本地配置文件，
// 保存后即时生效（无需重启）：内核循环与 LLMConfigured 均直接读取运行期 Config。
type LLMConfig struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}
