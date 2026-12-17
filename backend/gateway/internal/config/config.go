package config

import (
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

// Config API网关配置
type Config struct {
	rest.RestConf

	AuthRpc      zrpc.RpcClientConf
	UploadRpc    zrpc.RpcClientConf
	DiagnosisRpc zrpc.RpcClientConf
	ReportRpc    zrpc.RpcClientConf

	Upload struct {
		BasePath string
		BaseURL  string
	}

	JWT struct {
		Secret string // 与 auth 服务保持一致，用于校验请求 Token（可用环境变量 JWT_SECRET 覆盖）
	}

	Redis struct {
		Host     string
		Password string
		DB       int
	}
}