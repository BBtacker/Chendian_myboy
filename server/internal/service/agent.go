package service

import (
	"context"
	"fmt"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// AgentService 智能体服务（薄封装）。
// 业务逻辑已下沉到 agent.AgentKernel 的插件式 turn 循环，本层仅保持对外接口稳定。
type AgentService struct {
	cfg    *config.Config
	kernel *agent.AgentKernel
}

func NewAgentService(cfg *config.Config, kernel *agent.AgentKernel) *AgentService {
	return &AgentService{cfg: cfg, kernel: kernel}
}

// Chat 处理一次智能问答，SSE 事件经 emit 回调逐条透出。
// sessionID 为对话 ID（0 时由调用方先建对话）；对话绑定的检测记录作为问答上下文。
// images 为随文本一起发送给多模态 LLM 的图片 data URL。
func (s *AgentService) Chat(ctx context.Context, userID, sessionID uint, question string, images []string, emit func(*agent.StreamEvent)) (string, error) {
	return s.kernel.TurnLoop(ctx, userID, sessionID, question, images, emit)
}

// ---------- 对话（session）管理 ----------

// CreateSession 新建对话；超出上限时自动删除最老的对话，返回被删标题列表供前端提示。
func (s *AgentService) CreateSession(userID uint, title string, recordID uint) (*model.AgentChatSession, []string, error) {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return nil, nil, agent.ErrUnavailable
	}
	sess, err := s.kernel.Sessions().CreateSession(userID, title, recordID)
	if err != nil {
		return nil, nil, err
	}
	trimmed := s.kernel.Sessions().TrimSessions(userID, agent.MaxSessionsPerUser)
	return sess, trimmed, nil
}

// ListSessions 返回该用户的对话列表（最近活跃在前，最多 15 个）。
func (s *AgentService) ListSessions(userID uint) []model.AgentChatSession {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return nil
	}
	return s.kernel.Sessions().ListSessions(userID, agent.MaxSessionsPerUser)
}

// GetSession 读取单个对话。
func (s *AgentService) GetSession(userID, sessionID uint) (*model.AgentChatSession, error) {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return nil, agent.ErrUnavailable
	}
	return s.kernel.Sessions().GetSession(userID, sessionID)
}

// RenameSession 修改对话标题。
func (s *AgentService) RenameSession(userID, sessionID uint, title string) error {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return agent.ErrUnavailable
	}
	return s.kernel.Sessions().RenameSession(userID, sessionID, title)
}

// DeleteSession 删除对话及其全部消息。
func (s *AgentService) DeleteSession(userID, sessionID uint) (bool, error) {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return false, agent.ErrUnavailable
	}
	return s.kernel.Sessions().DeleteSession(userID, sessionID)
}

// History 返回该对话的历史消息（时间正序），供前端回显。
func (s *AgentService) History(userID, sessionID uint, limit int) []model.AgentConversation {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return nil
	}
	return s.kernel.Sessions().List(userID, sessionID, limit)
}

// ClearHistory 清空该对话的全部消息，返回删除条数。
func (s *AgentService) ClearHistory(userID, sessionID uint) (int64, error) {
	if s.kernel == nil || s.kernel.Sessions() == nil {
		return 0, nil
	}
	return s.kernel.Sessions().Clear(userID, sessionID)
}

// PendingApprovals 返回该用户的待审批危险操作清单。
func (s *AgentService) PendingApprovals(userID uint) []model.AgentApproval {
	if s.kernel == nil {
		return nil
	}
	return s.kernel.PendingApprovals(userID)
}

// ApproveApproval 批准一条待审批操作，返回续聊指令（resume）。
func (s *AgentService) ApproveApproval(userID, approvalID uint) (string, error) {
	if s.kernel == nil {
		return "", agent.ErrUnavailable
	}
	return s.kernel.Approve(userID, approvalID)
}

// RejectApproval 拒绝一条待审批操作。
func (s *AgentService) RejectApproval(userID, approvalID uint) error {
	if s.kernel == nil {
		return agent.ErrUnavailable
	}
	return s.kernel.Reject(userID, approvalID)
}

// ---------- 通知中心 ----------

// ListNotifications 返回用户通知列表（新→旧）。
func (s *AgentService) ListNotifications(userID uint, limit int) []model.AgentNotification {
	if s.kernel == nil {
		return nil
	}
	return s.kernel.ListNotifications(userID, limit)
}

// UnreadNotifications 返回未读通知数。
func (s *AgentService) UnreadNotifications(userID uint) int64 {
	if s.kernel == nil {
		return 0
	}
	return s.kernel.UnreadNotificationCount(userID)
}

// MarkNotificationsRead 标记通知已读（ids 精确标记；否则 all=true 全部标记）。
func (s *AgentService) MarkNotificationsRead(userID uint, ids []uint, all bool) int64 {
	if s.kernel == nil {
		return 0
	}
	return s.kernel.MarkNotificationsRead(userID, ids, all)
}

// ---------- 长期记忆 ----------

// ListMemories 返回用户长期记忆列表。
func (s *AgentService) ListMemories(userID uint, limit int) []model.AgentMemory {
	if s.kernel == nil {
		return nil
	}
	return s.kernel.ListMemories(userID, limit)
}

// DeleteMemory 删除一条长期记忆。
func (s *AgentService) DeleteMemory(userID, memoryID uint) error {
	if s.kernel == nil {
		return fmt.Errorf("智能体内核不可用")
	}
	return s.kernel.DeleteMemory(userID, memoryID)
}

// ---------- Token 用量 ----------

// UsageDaily 最近 days 天按日聚合的 token 消耗。
func (s *AgentService) UsageDaily(userID uint, days int) []agent.DailyUsageRow {
	if s.kernel == nil {
		return nil
	}
	return s.kernel.DailyTokenUsage(userID, days)
}
