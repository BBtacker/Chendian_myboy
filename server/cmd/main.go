package main

import (
	"fmt"
	"log"
	"os"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/handler"
	"github.com/BBtacker/BCDD/server/internal/middleware"
	"github.com/BBtacker/BCDD/server/internal/milvus"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/plugins"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

func main() {
	// 加载配置
	cfg := config.Load()

	// 初始化 MySQL：优先环境变量 DB_DSN（dev.sh 在 WSL 下会注入 Windows 宿主
	// MySQL 的 DSN，避免误连 WSL 内部实例），其次系统设置页保存的配置，最后默认 DSN
	settingsSvc := service.NewSettingsService(cfg)
	if envDSN := os.Getenv("DB_DSN"); envDSN != "" {
		if err := database.InitMySQL(envDSN); err != nil {
			log.Printf("[警告] 环境变量 MySQL 连接失败: %v", err)
		} else {
			defer database.Close()
		}
	}
	if database.DB == nil {
		if saved, err := settingsSvc.GetMySQLConfig(); err == nil && saved != nil {
			if err := database.InitMySQLWithHost(saved.Host, saved.Port, saved.User, saved.Password, saved.DBName); err != nil {
				log.Printf("[警告] 应用已保存的 MySQL 配置失败: %v", err)
			} else {
				defer database.Close()
			}
		}
	}
	if database.DB == nil {
		if err := database.InitMySQL(cfg.DBDsn); err != nil {
			log.Printf("[警告] MySQL 初始化失败: %v（将使用内存存储）", err)
		} else {
			defer database.Close()
		}
	}

	// 初始化 Redis（辅助缓存）
	if err := database.InitRedis(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB); err != nil {
		log.Printf("[警告] Redis 初始化失败: %v（将不使用缓存）", err)
	}

	// 初始化 Milvus（相似缺陷案例向量索引，降级安全：不可用仅告警）
	if err := milvus.Init(cfg.MilvusHost, cfg.MilvusPort); err != nil {
		log.Printf("[警告] Milvus 初始化失败: %v（相似案例检索不可用，检测主流程不受影响）", err)
	}
	defer milvus.Close()

	// 初始化服务
	authSvc := service.NewAuthService(cfg)
	detectionSvc := service.NewDetectionService(cfg)
	historySvc := service.NewHistoryService(cfg, detectionSvc)

	// 初始化插件化 Agent 内核并注册内置插件
	agentKernel := agent.New(cfg, database.DB)
	if err := agentKernel.RegisterPlugin(plugins.CoreChat{}); err != nil {
		log.Fatalf("注册 core-chat 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.DefectContext{}); err != nil {
		log.Fatalf("注册 defect-context 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.DetectionStats{}); err != nil {
		log.Fatalf("注册 detection-stats 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.QualityReport{}); err != nil {
		log.Fatalf("注册 quality-report 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.SopGuard{}); err != nil {
		log.Fatalf("注册 sop-guard 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.ImageVision{}); err != nil {
		log.Fatalf("注册 image-vision 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.FsSandbox{}); err != nil {
		log.Fatalf("注册 fs-sandbox 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.WebOpen{}); err != nil {
		log.Fatalf("注册 browser-open 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.WebFetch{}); err != nil {
		log.Fatalf("注册 web-fetch 插件失败: %v", err)
	}
	if err := agentKernel.RegisterPlugin(plugins.NewDetectionRun(detectionSvc)); err != nil {
		log.Fatalf("注册 detection-run 插件失败: %v", err)
	}
	kbPlugin := plugins.NewKnowledgeBase(cfg.KnowledgeDir)
	if err := agentKernel.RegisterPlugin(kbPlugin); err != nil {
		log.Fatalf("注册 kb-search 插件失败: %v", err)
	}
	if err := agentKernel.Boot(); err != nil {
		log.Fatalf("Agent 内核启动失败: %v", err)
	}

	// 运行模式 / 插件管理
	agentRuntimeSvc := service.NewAgentRuntimeService(cfg, agentKernel)
	// 启动时应用已保存的 LLM 配置（若存在），免重复填写
	if err := agentRuntimeSvc.LoadPersistedLLMConfig(); err != nil {
		log.Printf("[警告] 加载已保存的 LLM 配置失败: %v", err)
	}
	if err := agentRuntimeSvc.Seed(); err != nil {
		log.Printf("[警告] Agent 运行模式初始化失败: %v", err)
	}

	// Agent 定时任务调度器（cron 触发 → 无人值守运行内核 → 运行历史落库）
	schedulerSvc := service.NewSchedulerService(cfg, agentKernel)
	if err := schedulerSvc.Start(); err != nil {
		log.Printf("[警告] Agent 定时任务调度器启动失败: %v", err)
	}
	defer schedulerSvc.Stop()

	// 事件触发型 Agent 任务：新 NG 记录入库 → 自动成因分析并写通知中心
	triggerSvc := service.NewTriggerService(agentKernel)
	detectionSvc.OnNGRecord = triggerSvc.HandleNGRecord

	// 初始化处理器
	authHandler := handler.NewAuthHandler(authSvc)
	detectionHandler := handler.NewDetectionHandler(detectionSvc)
	historyHandler := handler.NewHistoryHandler(historySvc)
	dashboardHandler := handler.NewDashboardHandler(historySvc, detectionSvc)
	settingsHandler := handler.NewSettingsHandler(settingsSvc)
	agentHandler := handler.NewAgentHandler(service.NewAgentService(cfg, agentKernel))
	agentRuntimeHandler := handler.NewAgentRuntimeHandler(agentRuntimeSvc)
	agentTaskHandler := handler.NewAgentTaskHandler(schedulerSvc)

	// 创建 Gin 引擎
	r := gin.Default()

	// 全局中间件
	r.Use(middleware.CORS())
	r.Use(middleware.Logger())

	// 静态文件服务（上传的检测图片）
	r.Static("/uploads", cfg.UploadDir)
	// 质检报告导出目录（docx/md 文件，供下载）
	r.Static("/reports", cfg.ReportDir)

	// API 路由（本系统不启用登录鉴权，全部接口公开访问；
	// login/register 供移动端 App 使用）
	api := r.Group("/api/v1")
	{
		// 用户
		api.POST("/login", authHandler.Login)
		api.POST("/register", authHandler.Register)
		api.GET("/user/info", authHandler.GetUserInfo)
		api.PUT("/user/info", authHandler.UpdateUserInfo)

		// 检测
		api.POST("/detection/upload", detectionHandler.Upload)
		api.GET("/detection/result/:id", detectionHandler.GetResult)
		api.POST("/detection/batch", detectionHandler.BatchUpload)

		// 历史记录
		api.GET("/history", historyHandler.List)
		api.GET("/history/:id", historyHandler.GetDetail)
		api.DELETE("/history/:id", historyHandler.Delete)

		// 相似缺陷案例检索（Milvus 向量索引）与历史回填
		api.GET("/history/:id/similar", historyHandler.SimilarCases)
		api.POST("/history/backfill", historyHandler.Backfill)

		// 仪表盘
		api.GET("/dashboard/stats", dashboardHandler.GetStats)
		api.GET("/dashboard/trend", dashboardHandler.GetTrend)
		api.GET("/dashboard/defect-distribution", dashboardHandler.GetDefectDistribution)

		// 系统设置
		api.GET("/settings/mysql", settingsHandler.GetMySQL)
		api.POST("/settings/mysql", settingsHandler.SaveMySQL)

		// 智能体（单图问答，SSE 流式；session_id=0 自动新建对话）
		api.POST("/agent/chat", agentHandler.Chat)
		// 智能体对话列表（会话维度，最多 15 个滚动删除）
		api.GET("/agent/chat/sessions", agentHandler.ListSessions)
		api.POST("/agent/chat/sessions", agentHandler.CreateSession)
		api.PUT("/agent/chat/sessions/:id", agentHandler.UpdateSession)
		api.DELETE("/agent/chat/sessions/:id", agentHandler.DeleteSession)
		// 智能体对话历史（按对话回显 / 清空）
		api.GET("/agent/chat/history", agentHandler.History)
		api.DELETE("/agent/chat/history", agentHandler.ClearHistory)

		// 智能体危险操作审批（HITL）
		api.GET("/agent/approval/pending", agentHandler.PendingApprovals)
		api.POST("/agent/approval/respond", agentHandler.RespondApproval)

		// 通知中心（审批待办 / 定时任务结果触达）
		api.GET("/agent/notifications", agentHandler.ListNotifications)
		api.GET("/agent/notifications/unread-count", agentHandler.UnreadCount)
		api.POST("/agent/notifications/mark-read", agentHandler.MarkRead)

		// 长期记忆（跨会话注入 system prompt 的用户偏好/结论）
		api.GET("/agent/memories", agentHandler.ListMemories)
		api.DELETE("/agent/memories/:id", agentHandler.DeleteMemory)

		// Token 用量统计（管理页消耗曲线）
		api.GET("/agent/usage/daily", agentHandler.UsageDaily)

		// 知识库索引重建（knowledge/*.md → Milvus kb_chunks）
		api.POST("/agent/kb/reindex", func(c *gin.Context) {
			n, err := kbPlugin.Reindex()
			if err != nil {
				c.JSON(500, model.Fail("重建失败: "+err.Error()))
				return
			}
			c.JSON(200, model.Success(map[string]any{"chunks": n}))
		})

		// 智能体运行模式 / 插件管理
		api.GET("/agent/runtime/status", agentRuntimeHandler.Status)
		api.GET("/agent/plugins", agentRuntimeHandler.ListPlugins)
		api.PUT("/agent/plugins/:name", agentRuntimeHandler.TogglePlugin)
		api.GET("/agent/modes", agentRuntimeHandler.ListModes)
		api.PUT("/agent/modes/select", agentRuntimeHandler.SetActiveMode)

		// 智能体 LLM 接口配置
		api.GET("/agent/llm", agentRuntimeHandler.GetLLM)
		api.PUT("/agent/llm", agentRuntimeHandler.SaveLLM)

		// 智能体定时任务（cron 调度 + 无人值守运行 + 报告导出）
		api.GET("/agent/scheduled-tasks", agentTaskHandler.List)
		api.POST("/agent/scheduled-tasks", agentTaskHandler.Create)
		api.PUT("/agent/scheduled-tasks/:id", agentTaskHandler.Update)
		api.PUT("/agent/scheduled-tasks/:id/toggle", agentTaskHandler.Toggle)
		api.DELETE("/agent/scheduled-tasks/:id", agentTaskHandler.Delete)
		api.POST("/agent/scheduled-tasks/:id/run", agentTaskHandler.RunNow)
		api.GET("/agent/scheduled-tasks/:id/runs", agentTaskHandler.Runs)
		api.GET("/agent/task-runs/:id", agentTaskHandler.GetRun)
	}

	addr := fmt.Sprintf(":%s", cfg.ServerPort)
	log.Printf("BCDD 刀片涂层缺陷检测系统启动中... 端口: %s", cfg.ServerPort)
	if err := r.Run(addr); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}
