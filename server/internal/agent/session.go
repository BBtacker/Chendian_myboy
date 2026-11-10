package agent

import (
	"log"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// 会话窗口参数（与旧 MVP1 保持一致）
const (
	historyMaxLen = 600 // 单条历史最大长度
)

// MaxSessionsPerUser 每个用户的对话（session）数量上限；
// 创建新对话超出上限时自动删除最老的对话及其全部消息。
const MaxSessionsPerUser = 15

// SessionStore 会话可追溯日志：append-only 落库 agent_conversations。
// 借鉴 DeepSeek Harness 的 Session Log 思想：用户/助手/工具/系统事件均留痕，可回放与审计。
// 对话维度（agent_chat_sessions）由本 store 一并管理：CRUD + 上限滚动删除。
type SessionStore struct {
	db *gorm.DB
}

func NewSessionStore(db *gorm.DB) *SessionStore {
	return &SessionStore{db: db}
}

// ---------- 对话（session）管理 ----------

// CreateSession 新建一个对话。title 为空时使用默认标题；recordID 可绑定检测记录。
func (s *SessionStore) CreateSession(userID uint, title string, recordID uint) (*model.AgentChatSession, error) {
	if title == "" {
		title = model.DefaultSessionTitle
	}
	sess := &model.AgentChatSession{
		UserID:   userID,
		Title:    title,
		RecordID: recordID,
	}
	if err := s.db.Create(sess).Error; err != nil {
		return nil, err
	}
	return sess, nil
}

// GetSession 读取某用户的对话；不存在返回错误。
func (s *SessionStore) GetSession(userID, sessionID uint) (*model.AgentChatSession, error) {
	var sess model.AgentChatSession
	if err := s.db.Where("id = ? AND user_id = ?", sessionID, userID).First(&sess).Error; err != nil {
		return nil, err
	}
	return &sess, nil
}

// ListSessions 返回该用户的对话列表（按更新时间倒序，最近活跃在前）。
func (s *SessionStore) ListSessions(userID uint, limit int) []model.AgentChatSession {
	if limit <= 0 {
		limit = MaxSessionsPerUser
	}
	var rows []model.AgentChatSession
	s.db.Where("user_id = ?", userID).Order("updated_at DESC, id DESC").Limit(limit).Find(&rows)
	return rows
}

// RenameSession 修改对话标题。
func (s *SessionStore) RenameSession(userID, sessionID uint, title string) error {
	if title == "" {
		title = model.DefaultSessionTitle
	}
	return s.db.Model(&model.AgentChatSession{}).
		Where("id = ? AND user_id = ?", sessionID, userID).
		Update("title", title).Error
}

// DeleteSession 删除某对话及其全部消息，返回是否确实删除了该对话。
func (s *SessionStore) DeleteSession(userID, sessionID uint) (bool, error) {
	res := s.db.Where("id = ? AND user_id = ?", sessionID, userID).Delete(&model.AgentChatSession{})
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		return false, nil
	}
	if err := s.db.Where("session_id = ?", sessionID).Delete(&model.AgentConversation{}).Error; err != nil {
		log.Printf("[Agent][Session] 删除对话消息失败: %v", err)
	}
	return true, nil
}

// TrimSessions 滚动删除超限的老对话：按 updated_at 保留最近 max 个，其余连同消息删除。
// 返回被删除对话的标题列表（供前端提示"已自动删除最早对话"）。
// 注意：全量取回后在 Go 内切片，避免 GORM Offset 无 Limit 在 MySQL 下的兼容问题。
func (s *SessionStore) TrimSessions(userID uint, max int) []string {
	removed := []string{}
	var all []model.AgentChatSession
	if err := s.db.Where("user_id = ?", userID).
		Order("updated_at DESC, id DESC").
		Find(&all).Error; err != nil {
		log.Printf("[Agent][Session] 滚动删除查询失败: %v", err)
		return removed
	}
	if len(all) <= max {
		return removed
	}
	for _, old := range all[max:] {
		title := old.Title
		if _, err := s.DeleteSession(userID, old.ID); err == nil {
			removed = append(removed, title)
		}
	}
	return removed
}

// Touch 更新对话的活跃时间（每次问答后调用，保证列表按最近活跃排序）。
func (s *SessionStore) Touch(sessionID uint) {
	s.db.Model(&model.AgentChatSession{}).Where("id = ?", sessionID).Update("updated_at", time.Now())
}

// SaveTitle 保存 AI 生成的对话标题。
func (s *SessionStore) SaveTitle(sessionID uint, title string) error {
	if title == "" {
		return nil
	}
	return s.db.Model(&model.AgentChatSession{}).Where("id = ?", sessionID).Update("title", title).Error
}

// ---------- 消息读写（按对话维度） ----------

// SaveUser 保存用户提问，返回消息 ID（用于窗口读取时排除本条）。
func (s *SessionStore) SaveUser(userID, sessionID uint, content string) (uint, error) {
	msg := &model.AgentConversation{
		UserID:    userID,
		SessionID: sessionID,
		Role:      "user",
		Content:   content,
	}
	if err := s.db.Create(msg).Error; err != nil {
		return 0, err
	}
	return msg.ID, nil
}

// SaveAssistant 保存助手回答（失败仅记日志，不阻断用户）。
func (s *SessionStore) SaveAssistant(userID, sessionID uint, content string) {
	if content == "" {
		return
	}
	msg := &model.AgentConversation{
		UserID:    userID,
		SessionID: sessionID,
		Role:      "assistant",
		Content:   content,
	}
	if err := s.db.Create(msg).Error; err != nil {
		log.Printf("[Agent][Session] 保存助手回答失败: %v", err)
	}
}

// SaveTool 记录一次工具调用（审计留存；不进入窗口主链，避免污染多轮上下文）。
func (s *SessionStore) SaveTool(userID, sessionID uint, content string) {
	if content == "" {
		return
	}
	msg := &model.AgentConversation{
		UserID:    userID,
		SessionID: sessionID,
		Role:      "tool",
		Content:   content,
	}
	if err := s.db.Create(msg).Error; err != nil {
		log.Printf("[Agent][Session] 保存工具调用失败: %v", err)
	}
}

// sessionMsgQuery 构造按用户+对话过滤的消息查询（仅 user/assistant 参与上下文）。
func (s *SessionStore) sessionMsgQuery(userID, sessionID, excludeMsgID uint) *gorm.DB {
	q := s.db.Where("user_id = ? AND session_id = ? AND role IN ?", userID, sessionID, []string{"user", "assistant"})
	if excludeMsgID != 0 {
		q = q.Where("id < ?", excludeMsgID)
	}
	return q
}

// ascRows 按 id 升序返回（查询本身倒序取窗口，这里翻回正序）。
func ascRows(q *gorm.DB, limit int) []model.AgentConversation {
	var rows []model.AgentConversation
	q.Order("id DESC").Limit(limit).Find(&rows)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

// LoadContextRows 读取一段会话历史（时间正序），用于多轮上下文组装与压缩。
// 返回最近 keepFull 条完整原文，以及更早的 overflow 条（超出的裁掉，防无限膨胀）。
func (s *SessionStore) LoadContextRows(userID, sessionID, excludeMsgID uint, keepFull, overflowCap int) (recent []model.AgentConversation, overflow []model.AgentConversation) {
	rows := ascRows(s.sessionMsgQuery(userID, sessionID, excludeMsgID), keepFull+overflowCap)
	if len(rows) <= keepFull {
		return rows, nil
	}
	split := len(rows) - keepFull
	return rows[split:], rows[:split]
}

// List 返回该对话最近若干条 user/assistant 消息（时间正序），用于前端回显对话历史。
func (s *SessionStore) List(userID, sessionID uint, limit int) []model.AgentConversation {
	if limit <= 0 {
		limit = 50
	}
	q := s.db.Where("user_id = ? AND session_id = ? AND role IN ?", userID, sessionID, []string{"user", "assistant"})
	return ascRows(q, limit)
}

// Clear 删除该对话的全部消息（用户/助手/工具消息一并清理）。返回删除条数。
func (s *SessionStore) Clear(userID, sessionID uint) (int64, error) {
	q := s.db.Where("user_id = ? AND session_id = ?", userID, sessionID)
	res := q.Delete(&model.AgentConversation{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
