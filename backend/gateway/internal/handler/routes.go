package handler

import (
	"net/http"

	"faceTest/backend/gateway/internal/svc"

	"github.com/zeromicro/go-zero/rest"
)

// RegisterRoutes 注册所有HTTP路由
func RegisterRoutes(server *rest.Server, ctx *svc.ServiceContext) {
	// ==================== 不需要认证的路由 ====================
	server.AddRoutes([]rest.Route{
		{
			Method:  http.MethodPost,
			Path:    "/login",
			Handler: LoginHandler(ctx),
		},
		{
			Method:  http.MethodPost,
			Path:    "/register",
			Handler: RegisterHandler(ctx),
		},
		{
			Method:  http.MethodPost,
			Path:    "/user/register",
			Handler: RegisterHandler(ctx),
		},
		{
			Method:  http.MethodPost,
			Path:    "/logout",
			Handler: LogoutHandler(ctx),
		},
		{
			Method:  http.MethodGet,
			Path:    "/health",
			Handler: HealthHandler(ctx),
		},
	})

	// ==================== 需要认证的路由 ====================
	// go-zero v1.7.6: WithMiddleware(m, rs...) 返回包装后的 []Route，作为 AddRoutes 第一个参数
	server.AddRoutes(
		rest.WithMiddleware(ctx.AuthMiddleware.Handle, []rest.Route{
			// 用户管理
			{
				Method:  http.MethodGet,
				Path:    "/user",
				Handler: GetUserHandler(ctx),
			},
			{
				Method:  http.MethodPut,
				Path:    "/user",
				Handler: UpdateUserHandler(ctx),
			},
			{
				Method:  http.MethodPost,
				Path:    "/user/avatar",
				Handler: UploadAvatarHandler(ctx),
			},
			// 面容分析
			{
				Method:  http.MethodPost,
				Path:    "/deepseek/analyzeFace",
				Handler: AnalyzeFaceHandler(ctx),
			},
			{
				Method:  http.MethodPost,
				Path:    "/deepseek/analyzeMulti",
				Handler: AnalyzeFaceMultiHandler(ctx),
			},
			// 检测记录
			{
				Method:  http.MethodGet,
				Path:    "/testResult/result",
				Handler: ListResultsHandler(ctx),
			},
			{
				Method:  http.MethodDelete,
				Path:    "/testResult/:id",
				Handler: DeleteResultHandler(ctx),
			},
			{
				Method:  http.MethodDelete,
				Path:    "/testResult/batch",
				Handler: BatchDeleteResultsHandler(ctx),
			},
			{
				Method:  http.MethodPut,
				Path:    "/testResult/update",
				Handler: UpdateResultHandler(ctx),
			},
			// 导出
			{
				Method:  http.MethodGet,
				Path:    "/testResult/download",
				Handler: ExportExcelHandler(ctx),
			},
			{
				Method:  http.MethodGet,
				Path:    "/testResult/download/pdf",
				Handler: ExportPDFHandler(ctx),
			},
			// 统计
			{
				Method:  http.MethodGet,
				Path:    "/statistics/overview",
				Handler: StatisticsOverviewHandler(ctx),
			},
			{
				Method:  http.MethodGet,
				Path:    "/statistics/detail",
				Handler: StatisticsDetailHandler(ctx),
			},
			}...),
	)

	// 图片文件访问（handler 内部校验 JWT：Authorization 头或 ?token= 查询参数；
	// 新文件位于 u_<userID>/ 下，仅本人可访问）
	server.AddRoutes([]rest.Route{
		{
			Method:  http.MethodGet,
			Path:    "/uploads/:a/:b/:c",
			Handler: StaticFileHandler(ctx),
		},
		{
			Method:  http.MethodGet,
			Path:    "/uploads/:a/:b/:c/:d",
			Handler: StaticFileHandler(ctx),
		},
	})
}
