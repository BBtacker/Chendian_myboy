package agent

import (
	"fmt"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// PendingApprovals 返回该用户的待审批清单（新→旧）。
// 供前端刷新"待处理危险操作"。
func (k *AgentKernel) PendingApprovals(userID uint) []model.AgentApproval {
	if k.db == nil {
		return nil
	}
	var rows []model.AgentApproval
	k.db.Where("user_id = ? AND status = ?", userID, model.ApprovalPending).
		Order("id DESC").Limit(20).Find(&rows)
	return rows
}

// Approve 批准一条待审批单：置为 approved，并返回"续聊指令"（resume）。
// 前端拿到 resume 后自动续发一轮对话，loop 层据授权键命中已批准记录放行执行。
func (k *AgentKernel) Approve(userID, approvalID uint) (string, error) {
	if k.db == nil {
		return "", fmt.Errorf("审批数据库不可用")
	}
	var appr model.AgentApproval
	if err := k.db.Where("id = ? AND user_id = ?", approvalID, userID).First(&appr).Error; err != nil {
		return "", fmt.Errorf("审批单不存在或无权限: %w", err)
	}
	if appr.Status != model.ApprovalPending {
		return "", fmt.Errorf("该审批单已处理（当前状态: %s）", appr.Status)
	}
	if err := k.db.Model(&model.AgentApproval{}).Where("id = ?", appr.ID).
		Update("status", model.ApprovalApproved).Error; err != nil {
		return "", err
	}
	human := appr.ArgsHuman
	if human == "" {
		human = fmt.Sprintf("%s(%s)", appr.ToolName, appr.Args)
	}
	return fmt.Sprintf(resumeFormat, appr.ToolName, human), nil
}

// Reject 拒绝一条待审批单。
func (k *AgentKernel) Reject(userID, approvalID uint) error {
	if k.db == nil {
		return fmt.Errorf("审批数据库不可用")
	}
	res := k.db.Model(&model.AgentApproval{}).
		Where("id = ? AND user_id = ? AND status = ?", approvalID, userID, model.ApprovalPending).
		Update("status", model.ApprovalRejected)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("审批单不存在、无权限或已处理")
	}
	return nil
}

// resumeFormat 批准后引导模型立即执行（用户已授权，勿再次请求批准）。
const resumeFormat = "系统信息：用户已批准此前待确认的操作「%s：%s」。请立即调用对应工具按相同参数执行该操作，不要再向用户请求批准；执行完成后用简洁中文说明结果。"
