package svc

import (
	"os"

	"faceTest/backend/common/model"
	"faceTest/backend/common/pkg"
	"faceTest/backend/diagnosis/internal/config"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TaskEnqueuer 任务入队接口（由 internal/worker.Worker 实现，避免 svc <-> worker 循环依赖）
type TaskEnqueuer interface {
	Enqueue(taskID uint64)
}

// ServiceContext 诊断服务上下文
type ServiceContext struct {
	Config           config.Config
	DB               *gorm.DB
	RedisClient      *redis.Client
	RedisCache       *pkg.RedisCache
	RateLimiter      *pkg.RateLimiter
	MilvusClient     *pkg.MilvusClient
	DeepSeekClient   *pkg.DeepSeekClient
	FeatureExtractor *pkg.FeatureExtractor // 本地特征提取服务客户端（Enabled 时才初始化）
	Enqueuer         TaskEnqueuer          // 由 main 注入的进程内工作池
}

// NewServiceContext 创建诊断服务上下文
func NewServiceContext(c config.Config) *ServiceContext {
	// 允许通过环境变量覆盖敏感配置（环境变量优先）
	if v := os.Getenv("MYSQL_DSN"); v != "" {
		c.MySQL.DataSource = v
	}
	if v := os.Getenv("DEEPSEEK_API_KEY"); v != "" {
		c.DeepSeek.APIKey = v
	}

	// MySQL
	db, err := gorm.Open(mysql.Open(c.MySQL.DataSource), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		logx.Must(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)

	// 自动迁移诊断相关表（新增索引/列时会自动补齐，已有列不变）
	if err := db.AutoMigrate(&model.DiagnosisTask{}, &model.DiagnosisResult{}); err != nil {
		logx.Errorf("诊断表 AutoMigrate 失败: %v", err)
	}

	// Redis
	redisClient := redis.NewClient(&redis.Options{
		Addr:     c.RedisStore.Host,
		Password: c.RedisStore.Password,
		DB:       c.RedisStore.DB,
	})
	redisCache := pkg.NewRedisCache(c.RedisStore.Host, c.RedisStore.Password, c.RedisStore.DB)

	// Milvus（按配置的集合与维度初始化）
	var milvusClient *pkg.MilvusClient
	if c.Milvus.Address != "" {
		milvusClient, err = pkg.NewMilvusClient(c.Milvus.Address, c.Milvus.Collection, c.Milvus.Dimension)
		if err != nil {
			logx.Errorf("Milvus连接失败（RAG 功能降级）: %v", err)
		}
	}

	// DeepSeek（仅用于把规则结论润色成可读描述；未配置时使用确定性模板）
	var deepseekClient *pkg.DeepSeekClient
	if c.DeepSeek.APIKey != "" {
		deepseekClient = pkg.NewDeepSeekClient(c.DeepSeek.APIKey, c.DeepSeek.Model)
		logx.Infof("LLM 报告润色已启用: model=%s", c.DeepSeek.Model)
	} else {
		logx.Info("未配置 DEEPSEEK_API_KEY，将使用确定性模板生成医学描述（诊断功能不受影响）")
	}

	// 本地特征提取服务
	var featureExtractor *pkg.FeatureExtractor
	if c.FeatureExtractor.Enabled {
		featureExtractor = pkg.NewFeatureExtractor(pkg.FeatureExtractorConfig{
			URL:     c.FeatureExtractor.URL,
			Timeout: c.FeatureExtractor.Timeout,
		})
		logx.Infof("本地特征提取已启用: %s", c.FeatureExtractor.URL)
	} else {
		logx.Error("特征提取未启用（FeatureExtractor.Enabled=false），诊断任务将无法完成")
	}

	return &ServiceContext{
		Config:           c,
		DB:               db,
		RedisClient:      redisClient,
		RedisCache:       redisCache,
		RateLimiter:      pkg.NewRateLimiter(redisClient),
		MilvusClient:     milvusClient,
		DeepSeekClient:   deepseekClient,
		FeatureExtractor: featureExtractor,
	}
}