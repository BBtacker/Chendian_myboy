package main

import (
	"flag"
	"fmt"

	"faceTest/backend/diagnosis/internal/config"
	"faceTest/backend/diagnosis/internal/server"
	"faceTest/backend/diagnosis/internal/svc"
	"faceTest/backend/diagnosis/internal/worker"
	diagnosispb "faceTest/backend/proto/diagnosis"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "diagnosis/etc/diagnosis.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)

	ctx := svc.NewServiceContext(c)

	// 进程内诊断工作池（替代原 RabbitMQ + Outbox + 死信队列）
	// 启动时自动恢复 pending / 超时 processing 的任务
	diagWorker := worker.NewWorker(ctx)
	ctx.Enqueuer = diagWorker
	diagWorker.Start()
	defer diagWorker.Stop()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		diagnosispb.RegisterDiagnosisServer(grpcServer, server.NewDiagnosisServer(ctx))

		if c.Mode == service.DevMode {
			reflection.Register(grpcServer)
		}
	})
	defer s.Stop()

	s.AddOptions(grpc.MaxRecvMsgSize(10 * 1024 * 1024))

	fmt.Printf("诊断服务启动中...\n")
	fmt.Printf("监听地址: %s\n", c.ListenOn)
	fmt.Printf("任务工作池: %d 并发（进程内队列 + 任务表恢复）\n", c.Diagnosis.Workers)
	fmt.Printf("特征服务: %s (enabled=%v)\n", c.FeatureExtractor.URL, c.FeatureExtractor.Enabled)
	fmt.Printf("LLM模型: %s (apiKey已配置=%v)\n", c.DeepSeek.Model, c.DeepSeek.APIKey != "")

	s.Start()
}