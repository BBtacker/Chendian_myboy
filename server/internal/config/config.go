package config

import (
	"os"
	"path/filepath"
)

// Config 应用配置
type Config struct {
	ServerPort string
	JWTSecret  string
	UploadDir  string
	ModelPath  string
	// MySQL
	DBDsn string
	// Redis
	RedisAddr     string
	RedisPassword string
	RedisDB       int
	// Milvus
	MilvusHost string
	MilvusPort string
	// MoEClip 推理服务
	InferenceHost string
	InferencePort string
	// MySQL（由系统设置页填写，保存后可自动建库）
	MySQLHost     string
	MySQLPort     string
	MySQLUser     string
	MySQLPassword string
	MySQLDBName   string
	// 本地数据目录（保存运行期配置）
	DataDir string
	// 质检报告导出目录（docx/md 文件存放处，经 /reports 静态服务提供下载）
	ReportDir string
	// 文件沙箱根目录：fs-sandbox 插件的所有读写操作强制限制在此目录内，
	// 禁止任何越界访问，危险操作（写/删）需用户批准（HITL）后才执行。
	FSRoot string
	// 知识库文档目录（.md 文件，kb-search 插件分块向量化入 Milvus 供 RAG 检索）
	KnowledgeDir string
	// Eino / LLM
	LLMAPIKey  string
	LLMBaseURL string
	LLMModel   string
}

// Load 加载配置（从环境变量或默认值）
func Load() *Config {
	// 项目根目录：优先环境变量 BCDD_ROOT（由 dev.sh 注入），
	// 否则按运行目录自动探测（server/ → .. ；server/cmd/ → ../..）
	rootDir := os.Getenv("BCDD_ROOT")
	if rootDir == "" {
		// 尝试 ../uploads（从 server/ 运行）
		if _, err := os.Stat(filepath.Join("..", "uploads")); err == nil {
			rootDir = ".."
		} else if _, err := os.Stat(filepath.Join("..", "..", "uploads")); err == nil {
			rootDir = filepath.Join("..", "..")
		} else {
			rootDir = filepath.Join("..", "..") // 兜底
		}
	}

	return &Config{
		ServerPort: getEnv("SERVER_PORT", "8080"),
		JWTSecret:  getEnv("JWT_SECRET", "bcdd-secret-key-change-in-production"),
		UploadDir:  getEnv("UPLOAD_DIR", filepath.Join(rootDir, "uploads")),
		ModelPath:  getEnv("MODEL_PATH", filepath.Join(rootDir, "moe_epoch_58.pth")),
		// 默认密码仅为占位，请通过环境变量 DB_DSN 或系统设置页配置真实连接信息
		DBDsn:         getEnv("DB_DSN", "root:change-me@tcp(127.0.0.1:3306)/bcdd?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s"),
		RedisAddr:     getEnv("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword: getEnv("REDIS_PASSWORD", ""),
		MilvusHost:    getEnv("MILVUS_HOST", "127.0.0.1"),
		MilvusPort:    getEnv("MILVUS_PORT", "19530"),
		InferenceHost: getEnv("INFERENCE_HOST", "127.0.0.1"),
		InferencePort: getEnv("INFERENCE_PORT", "5000"),
		MySQLHost:     getEnv("MYSQL_HOST", "127.0.0.1"),
		MySQLPort:     getEnv("MYSQL_PORT", "3306"),
		MySQLUser:     getEnv("MYSQL_USER", "root"),
		MySQLPassword: getEnv("MYSQL_PASSWORD", ""),
		MySQLDBName:   getEnv("MYSQL_DB", "bcdd"),
		DataDir:       getEnv("DATA_DIR", filepath.Join(rootDir, "data")),
		ReportDir:     getEnv("REPORT_DIR", filepath.Join(rootDir, "reports")),
		FSRoot:        getEnv("FS_ROOT", filepath.Join(rootDir, "sandbox")),
		KnowledgeDir:  getEnv("KNOWLEDGE_DIR", filepath.Join(rootDir, "knowledge")),
		LLMAPIKey:     getEnv("LLM_API_KEY", ""),
		LLMBaseURL:    getEnv("LLM_BASE_URL", "https://api.openai.com/v1"),
		LLMModel:      getEnv("LLM_MODEL", "gpt-4o"),
	}
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}
