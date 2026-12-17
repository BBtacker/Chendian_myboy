package agent

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// ApprovalTTL 审批单有效期：
//   - pending 状态超过 TTL 未处理 → 自动置为 expired，防止陈旧审批单被延迟触发；
//   - approved 状态在批准后超过 TTL 仍未执行 → 同样失效，防止批准被长期闲置后重放。
const ApprovalTTL = 30 * time.Minute

// expireOverdueApprovals 将已过期的待审批/已批准单批量置为 expired。
// 出错时仅忽略（调用方后续仍有 expires_at 条件校验兜底）。
func (k *AgentKernel) expireOverdueApprovals(now time.Time) {
	if k.db == nil {
		return
	}
	_, _ = k.db.Exec(
		"UPDATE agent_approvals SET status = ?, updated_at = ? WHERE status IN (?, ?) AND expires_at IS NOT NULL AND expires_at <= ?",
		model.ApprovalExpired, now, model.ApprovalPending, model.ApprovalApproved, now,
	)
}

// PendingApprovals 返回该用户的待审批清单（新→旧，且自动剔除已过期）。
// 供前端刷新"待处理危险操作"。
func (k *AgentKernel) PendingApprovals(userID uint) []model.AgentApproval {
	if k.db == nil {
		return nil
	}
	k.expireOverdueApprovals(time.Now())
	rows, err := k.db.Query(
		"SELECT "+model.AgentApprovalColumns+" FROM agent_approvals WHERE user_id = ? AND status = ? ORDER BY id DESC LIMIT 20",
		userID, model.ApprovalPending,
	)
	if err != nil {
		return []model.AgentApproval{}
	}
	defer rows.Close()
	out := []model.AgentApproval{}
	for rows.Next() {
		a, err := model.ScanAgentApproval(rows)
		if err != nil {
			continue
		}
		out = append(out, *a)
	}
	return out
}

// Approve 批准一条待审批单：pending → approved（条件更新，防并发重复批准），
// 并返回"续聊指令"（resume）。批准后重新计一个 TTL 作为执行窗口。
// 前端拿到 resume 后自动续发一轮对话，loop 层据授权键命中已批准记录放行执行。
func (k *AgentKernel) Approve(userID, approvalID uint) (string, error) {
	if k.db == nil {
		return "", fmt.Errorf("审批数据库不可用")
	}
	now := time.Now()
	k.expireOverdueApprovals(now)

	row := k.db.QueryRow(
		"SELECT "+model.AgentApprovalColumns+" FROM agent_approvals WHERE id = ? AND user_id = ?",
		approvalID, userID,
	)
	appr, err := model.ScanAgentApproval(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", fmt.Errorf("审批单不存在或无权限")
		}
		return "", fmt.Errorf("查询审批单失败: %w", err)
	}
	if appr.Status != model.ApprovalPending {
		return "", fmt.Errorf("该审批单已处理（当前状态: %s）", appr.Status)
	}

	res, err := k.db.Exec(
		"UPDATE agent_approvals SET status = ?, expires_at = ?, updated_at = ? WHERE id = ? AND user_id = ? AND status = ?",
		model.ApprovalApproved, now.Add(ApprovalTTL), now, appr.ID, userID, model.ApprovalPending,
	)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", fmt.Errorf("该审批单状态已变化，请刷新后重试")
	}

	human := appr.ArgsHuman
	if human == "" {
		human = fmt.Sprintf("%s(%s)", appr.ToolName, appr.Args)
	}
	return fmt.Sprintf(resumeFormat, appr.ToolName, human), nil
}

// Reject 拒绝一条待审批单（仅 pending 可拒绝）。
func (k *AgentKernel) Reject(userID, approvalID uint) error {
	if k.db == nil {
		return fmt.Errorf("审批数据库不可用")
	}
	now := time.Now()
	k.expireOverdueApprovals(now)
	res, err := k.db.Exec(
		"UPDATE agent_approvals SET status = ?, updated_at = ? WHERE id = ? AND user_id = ? AND status = ?",
		model.ApprovalRejected, now, approvalID, userID, model.ApprovalPending,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("审批单不存在、无权限或已处理")
	}
	return nil
}

// consumeApproval 一次性消费一条"已批准且未过期"的审批单：approved → consumed。
// 返回被消费的审批单（调用方必须执行其中的 Args 参数快照，而不是模型重新生成的参数，
// 防止"审批 A 执行 B"的 confused deputy）。
// 用条件更新（WHERE status='approved'）保证并发/重试场景下同一批准只会被放行一次。
func (k *AgentKernel) consumeApproval(userID uint, toolName, key string) (*model.AgentApproval, bool) {
	if k.db == nil || key == "" {
		return nil, false
	}
	now := time.Now()
	k.expireOverdueApprovals(now)

	row := k.db.QueryRow(
		"SELECT "+model.AgentApprovalColumns+" FROM agent_approvals WHERE user_id = ? AND tool_name = ? AND args_key = ? AND status = ? ORDER BY id DESC LIMIT 1",
		userID, toolName, key, model.ApprovalApproved,
	)
	appr, err := model.ScanAgentApproval(row)
	if err != nil {
		return nil, false
	}
	if appr.ExpiresAt != nil && !appr.ExpiresAt.After(now) {
		return nil, false
	}

	res, err := k.db.Exec(
		"UPDATE agent_approvals SET status = ?, updated_at = ? WHERE id = ? AND status = ?",
		model.ApprovalConsumed, now, appr.ID, model.ApprovalApproved,
	)
	if err != nil {
		return nil, false
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, false
	}
	appr.Status = model.ApprovalConsumed
	return appr, true
}

// resumeFormat 批准后引导模型立即执行（用户已授权，勿再次请求批准）。
const resumeFormat = "系统信息：用户已批准此前待确认的操作「%s：%s」。请立即调用对应工具按相同参数执行该操作，不要再向用户请求批准；执行完成后用简洁中文说明结果。"