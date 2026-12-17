package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

// Config 诊断服务配置
type Config struct {
	zrpc.RpcServerConf

	MySQL struct {
		DataSource string
	}

	// 注意: 不能用 Redis 命名，RpcServerConf 内嵌字段已占用
	RedisStore struct {
		Host     string
		Password string
		DB       int
	}

	Milvus struct {
		Address    string
		Collection string `json:",default=diagnosis_features_v2"`
		Dimension  int    `json:",default=512"` // ArcFace 特征维度，须与特征服务输出一致
	}

	DeepSeek struct {
		APIKey string // 生产环境建议通过环境变量 DEEPSEEK_API_KEY 注入
		Model  string `json:",default=deepseek-chat"`
	}

	// 本地特征提取服务（MediaPipe Face Landmarker + ArcFace/ONNX）
	FeatureExtractor struct {
		URL     string `json:",default=http://127.0.0.1:8085"`
		Timeout int    `json:",default=60"`    // 秒
		Enabled bool   `json:",default=false"` // true 时使用本地特征提取服务
	}

	// 上传图片存储根目录（相对诊断服务工作目录）
	UploadBasePath string `json:",default=./uploads"`

	Cache struct {
		TTL int `json:",default=3600"` // 缓存过期时间（秒）
	}

	Diagnosis struct {
		Workers int `json:",default=2"` // 进程内工作池并发数
	}
}