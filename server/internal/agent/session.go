package agent

import (
	"database/sql"
	"log"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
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
	db *sql.DB
}

func NewSessionStore(db *sql.DB) *SessionStore {
	return &SessionStore{db: db}
}

// ---------- 对话（session）管理 ----------

// CreateSession 新建一个对话。title 为空时使用默认标题；recordID 可绑定检测记录。
func (s *SessionStore) CreateSession(userID uint, title string, recordID uint) (*model.AgentChatSession, error) {
	if title == "" {
		title = model.DefaultSessionTitle
	}
	now := time.Now()
	res, err := s.db.Exec(
		"INSERT INTO agent_chat_sessions (user_id, title, record_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
		userID, title, recordID, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &model.AgentChatSession{
		ID:        uint(id),
		UserID:    userID,
		Title:     title,
		RecordID:  recordID,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// GetSession 读取某用户的对话；不存在返回错误。
func (s *SessionStore) GetSession(userID, sessionID uint) (*model.AgentChatSession, error) {
	row := s.db.QueryRow(
		"SELECT "+model.AgentChatSessionCols+" FROM agent_chat_sessions WHERE id = ? AND user_id = ?",
		sessionID, userID,
	)
	return model.ScanAgentChatSession(row)
}

// ListSessions 返回该用户的对话列表（按更新时间倒序，最近活跃在前）。
func (s *SessionStore) ListSessions(userID uint, limit int) []model.AgentChatSession {
	if limit <= 0 {
		limit = MaxSessionsPerUser
	}
	rows, err := s.db.Query(
		"SELECT "+model.AgentChatSessionCols+" FROM agent_chat_sessions WHERE user_id = ? ORDER BY updated_at DESC, id DESC LIMIT ?",
		userID, limit,
	)
	if err != nil {
		log.Printf("[Agent][Session] 查询对话列表失败: %v", err)
		return []model.AgentChatSession{}
	}
	defer rows.Close()
	out := []model.AgentChatSession{}
	for rows.Next() {
		sess, err := model.ScanAgentChatSession(rows)
		if err != nil {
			log.Printf("[Agent][Session] 扫描对话失败: %v", err)
			continue
		}
		out = append(out, *sess)
	}
	return out
}

// RenameSession 修改对话标题。
func (s *SessionStore) RenameSession(userID, sessionID uint, title string) error {
	if title == "" {
		title = model.DefaultSessionTitle
	}
	_, err := s.db.Exec(
		"UPDATE agent_chat_sessions SET title = ?, updated_at = ? WHERE id = ? AND user_id = ?",
		title, time.Now(), sessionID, userID,
	)
	return err
}

// DeleteSession 删除某对话及其全部消息，返回是否确实删除了该对话。
func (s *SessionStore) DeleteSession(userID, sessionID uint) (bool, error) {
	res, err := s.db.Exec("DELETE FROM agent_chat_sessions WHERE id = ? AND user_id = ?", sessionID, userID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := s.db.Exec("DELETE FROM agent_conversations WHERE session_id = ?", sessionID); err != nil {
		log.Printf("[Agent][Session] 删除对话消息失败: %v", err)
	}
	return true, nil
}

// TrimSessions 滚动删除超限的老对话：按 updated_at 保留最近 max 个，其余连同消息删除。
// 返回被删除对话的标题列表（供前端提示"已自动删除最早对话"）。
func (s *SessionStore) TrimSessions(userID uint, max int) []string {
	removed := []string{}
	rows, err := s.db.Query(
		"SELECT "+model.AgentChatSessionCols+" FROM agent_chat_sessions WHERE user_id = ? ORDER BY updated_at DESC, id DESC",
		userID,
	)
	if err != nil {
		log.Printf("[Agent][Session] 滚动删除查询失败: %v", err)
		return removed
	}
	var all []model.AgentChatSession
	for rows.Next() {
		sess, err := model.ScanAgentChatSession(rows)
		if err != nil {
			continue
		}
		all = append(all, *sess)
	}
	rows.Close()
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
	if _, err := s.db.Exec("UPDATE agent_chat_sessions SET updated_at = ? WHERE id = ?", time.Now(), sessionID); err != nil {
		log.Printf("[Agent][Session] 更新对话活跃时间失败: %v", err)
	}
}

// SaveTitle 保存 AI 生成的对话标题。
func (s *SessionStore) SaveTitle(sessionID uint, title string) error {
	if title == "" {
		return nil
	}
	_, err := s.db.Exec("UPDATE agent_chat_sessions SET title = ?, updated_at = ? WHERE id = ?", title, time.Now(), sessionID)
	return err
}

// ---------- 消息读写（按对话维度） ----------

// insertMessage 写入一条对话消息，返回消息 ID。
func (s *SessionStore) insertMessage(userID, sessionID uint, role, content string) (uint, error) {
	res, err := s.db.Exec(
		"INSERT INTO agent_conversations (user_id, session_id, role, content, created_at) VALUES (?, ?, ?, ?, ?)",
		userID, sessionID, role, content, time.Now(),
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return uint(id), nil
}

// SaveUser 保存用户提问，返回消息 ID（用于窗口读取时排除本条）。
func (s *SessionStore) SaveUser(userID, sessionID uint, content string) (uint, error) {
	return s.insertMessage(userID, sessionID, "user", content)
}

// SaveAssistant 保存助手回答（失败仅记日志，不阻断用户）。
func (s *SessionStore) SaveAssistant(userID, sessionID uint, content string) {
	if content == "" {
		return
	}
	if _, err := s.insertMessage(userID, sessionID, "assistant", content); err != nil {
		log.Printf("[Agent][Session] 保存助手回答失败: %v", err)
	}
}

// SaveTool 记录一次工具调用（审计留存；不进入窗口主链，避免污染多轮上下文）。
func (s *SessionStore) SaveTool(userID, sessionID uint, content string) {
	if content == "" {
		return
	}
	if _, err := s.insertMessage(userID, sessionID, "tool", content); err != nil {
		log.Printf("[Agent][Session] 保存工具调用失败: %v", err)
	}
}

// placeholders 生成 n 个逗号分隔的 ? 占位符。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// ascRows 读取消息（查询倒序取窗口，再翻回正序）。
func (s *SessionStore) ascRows(userID, sessionID, excludeMsgID uint, limit int) []model.AgentConversation {
	if limit <= 0 {
		limit = 50
	}
	query := "SELECT " + model.AgentConversationCols + " FROM agent_conversations WHERE user_id = ? AND session_id = ? AND role IN ('user','assistant')"
	args := []any{userID, sessionID}
	if excludeMsgID != 0 {
		query += " AND id < ?"
		args = append(args, excludeMsgID)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		log.Printf("[Agent][Session] 查询对话历史失败: %v", err)
		return nil
	}
	defer rows.Close()
	out := []model.AgentConversation{}
	for rows.Next() {
		m, err := model.ScanAgentConversation(rows)
		if err != nil {
			continue
		}
		out = append(out, *m)
	}
	// 反转成正序
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// LoadContextRows 读取一段会话历史（时间正序），用于多轮上下文组装与压缩。
// 返回最近 keepFull 条完整原文，以及更早的 overflow 条（超出的裁掉，防无限膨胀）。
func (s *SessionStore) LoadContextRows(userID, sessionID, excludeMsgID uint, keepFull, overflowCap int) (recent []model.AgentConversation, overflow []model.AgentConversation) {
	rows := s.ascRows(userID, sessionID, excludeMsgID, keepFull+overflowCap)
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
	return s.ascRows(userID, sessionID, 0, limit)
}

// Clear 删除该对话的全部消息（用户/助手/工具消息一并清理）。返回删除条数。
func (s *SessionStore) Clear(userID, sessionID uint) (int64, error) {
	res, err := s.db.Exec("DELETE FROM agent_conversations WHERE user_id = ? AND session_id = ?", userID, sessionID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}