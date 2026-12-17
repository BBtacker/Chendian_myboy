package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"faceTest/backend/common/model"
	"faceTest/backend/diagnosis/internal/svc"
	diagnosispb "faceTest/backend/proto/diagnosis"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// SubmitDiagnosisLogic 提交诊断任务逻辑
type SubmitDiagnosisLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSubmitDiagnosisLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SubmitDiagnosisLogic {
	return &SubmitDiagnosisLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// SubmitDiagnosis 提交诊断任务：
// 1. 校验图片归属（必须属于当前用户，防止越权引用他人图片）
// 2. 限流
// 3. 写 diagnosis_task（pending），随后将 taskID 放入进程内工作池队列
// 4. 立即返回 taskId，网关按 taskId 轮询状态与结果
func (l *SubmitDiagnosisLogic) SubmitDiagnosis(req *diagnosispb.SubmitDiagnosisReq) (*diagnosispb.SubmitDiagnosisResp, error) {
	if err := validateImageOwnership(req.UserId, req.ImagePath); err != nil {
		return &diagnosispb.SubmitDiagnosisResp{Code: 0, Msg: err.Error()}, nil
	}

	// 生成唯一任务编号
	taskNo := fmt.Sprintf("DIAG-%s-%d", uuid.New().String()[:8], time.Now().Unix())

	// 限流检查：每用户每分钟最多10次诊断
	rateKey := fmt.Sprintf("rate_limit:diagnosis:user_%d", req.UserId)
	allowed, err := l.svcCtx.RateLimiter.Allow(l.ctx, rateKey, 60, 10)
	if err == nil && !allowed {
		return &diagnosispb.SubmitDiagnosisResp{
			Code: 0,
			Msg:  "诊断请求过于频繁，请稍后再试",
		}, nil
	}

	gender := int8(req.Gender)
	task := model.DiagnosisTask{
		TaskNo:    taskNo,
		UserID:    uint64(req.UserId),
		ImagePath: req.ImagePath,
		ImageURL:  req.ImageUrl,
		Status:    model.TaskStatusPending,
		Age:       &req.Age,
		Gender:    &gender,
		MaxRetry:  1,
	}
	if err := l.svcCtx.DB.Create(&task).Error; err != nil {
		l.Errorf("创建诊断任务失败: %v", err)
		return &diagnosispb.SubmitDiagnosisResp{Code: 0, Msg: "提交诊断任务失败: " + err.Error()}, nil
	}

	// 入进程内队列（非阻塞；即使队列满/进程崩溃，任务表里的 pending 记录会在启动或周期扫描时被恢复）
	if l.svcCtx.Enqueuer != nil {
		l.svcCtx.Enqueuer.Enqueue(task.ID)
	} else {
		l.Errorf("诊断工作池未初始化，taskID=%d 暂留 pending", task.ID)
	}

	l.Infof("诊断任务已创建并入队: taskID=%d, taskNo=%s", task.ID, taskNo)
	return &diagnosispb.SubmitDiagnosisResp{
		Code:   1,
		Msg:    "诊断任务已提交，正在处理中",
		TaskId: int64(task.ID),
		TaskNo: taskNo,
	}, nil
}

// validateImageOwnership 校验图片路径全部位于当前用户目录 u_<userID>/ 下
func validateImageOwnership(userID int64, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("缺少图片路径")
	}
	var paths []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &paths); err != nil {
			return fmt.Errorf("图片路径格式非法")
		}
	} else {
		paths = []string{raw}
	}
	if len(paths) == 0 {
		return fmt.Errorf("缺少图片路径")
	}
	prefix := fmt.Sprintf("u_%d/", userID)
	for _, p := range paths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		clean = strings.TrimPrefix(clean, "./")
		if !strings.HasPrefix(clean, prefix) {
			return fmt.Errorf("图片不属于当前用户，无法提交诊断")
		}
	}
	return nil
}