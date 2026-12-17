package svc

import (
	"os"

	"faceTest/backend/common/middleware"
	"faceTest/backend/common/pkg"
	"faceTest/backend/gateway/internal/config"
	authpb "faceTest/backend/proto/auth"
	diagnosispb "faceTest/backend/proto/diagnosis"
	reportpb "faceTest/backend/proto/report"
	uploadpb "faceTest/backend/proto/upload"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/zrpc"
)

// ServiceContext 网关服务上下文
type ServiceContext struct {
	Config          config.Config
	AuthMiddleware  *middleware.AuthMiddleware
	AuthClient      authpb.AuthClient
	UploadClient    uploadpb.UploadClient
	DiagnosisClient diagnosispb.DiagnosisClient
	ReportClient    reportpb.ReportClient
	RedisClient     *redis.Client
	RedisCache      *pkg.RedisCache
	RateLimiter     *pkg.RateLimiter
	FileStorage     *pkg.FileStorage
}

// NewServiceContext 创建网关服务上下文
func NewServiceContext(c config.Config) *ServiceContext {
	// 允许通过环境变量覆盖 JWT 密钥（环境变量优先）
	if v := os.Getenv("JWT_SECRET"); v != "" {
		c.JWT.Secret = v
	}
	// JWT 校验密钥从配置注入（须与 auth 服务 Secret 一致；未配置时保留默认占位）
	if c.JWT.Secret != "" {
		pkg.SetJWTSecret(c.JWT.Secret)
	}

	// 创建RPC客户端（通过etcd服务发现）
	authClient := authpb.NewAuthClient(zrpc.MustNewClient(c.AuthRpc).Conn())
	uploadClient := uploadpb.NewUploadClient(zrpc.MustNewClient(c.UploadRpc).Conn())
	diagnosisClient := diagnosispb.NewDiagnosisClient(zrpc.MustNewClient(c.DiagnosisRpc).Conn())
	reportClient := reportpb.NewReportClient(zrpc.MustNewClient(c.ReportRpc).Conn())

	// Redis（限流/缓存）
	redisClient := redis.NewClient(&redis.Options{
		Addr:     c.Redis.Host,
		Password: c.Redis.Password,
		DB:       c.Redis.DB,
	})

	logx.Info("网关服务上下文初始化完成（无 MySQL / 无对话依赖）")

	return &ServiceContext{
		Config:          c,
		AuthMiddleware:  middleware.NewAuthMiddleware(),
		AuthClient:      authClient,
		UploadClient:    uploadClient,
		DiagnosisClient: diagnosisClient,
		ReportClient:    reportClient,
		RedisClient:     redisClient,
		RedisCache:      pkg.NewRedisCache(c.Redis.Host, c.Redis.Password, c.Redis.DB),
		RateLimiter:     pkg.NewRateLimiter(redisClient),
		FileStorage:     pkg.NewFileStorage(c.Upload.BasePath, c.Upload.BaseURL),
	}
}