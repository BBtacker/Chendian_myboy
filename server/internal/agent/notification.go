package agent

import (
	"database/sql"
	"log"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// 通知中心（Notification Center）内核侧实现。
// 落库即通知：危险操作待审批、定时任务运行结果写入 agent_notifications，
// 前端 Header 铃铛轮询未读数触达用户，点击按 type 跳转处理。
// 通知写失败仅记日志（通知是锦上添花，绝不阻塞主流程）。

// PushNotification 写入一条用户通知（供 loop/scheduler 调用；db 为 nil 时静默跳过）。
func PushNotification(db *sql.DB, userID uint, typ, title, body string, refID uint) {
	if db == nil || title == "" {
		return
	}
	if _, err := db.Exec(
		"INSERT INTO agent_notifications (user_id, type, title, body, ref_id, is_read, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		userID, typ, title, body, refID, false, time.Now(),
	); err != nil {
		log.Printf("[Notify] 写入通知失败: %v", err)
	}
}

// ListNotifications 返回用户通知列表（新→旧，默认 20 条）。
func (k *AgentKernel) ListNotifications(userID uint, limit int) []model.AgentNotification {
	if k.db == nil {
		return nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := k.db.Query(
		"SELECT "+model.AgentNotificationCols+" FROM agent_notifications WHERE user_id = ? ORDER BY id DESC LIMIT ?",
		userID, limit,
	)
	if err != nil {
		log.Printf("[Notify] 查询通知列表失败: %v", err)
		return []model.AgentNotification{}
	}
	defer rows.Close()
	out := []model.AgentNotification{}
	for rows.Next() {
		n, err := model.ScanAgentNotification(rows)
		if err != nil {
			continue
		}
		out = append(out, *n)
	}
	return out
}

// UnreadNotificationCount 返回未读通知数。
func (k *AgentKernel) UnreadNotificationCount(userID uint) int64 {
	if k.db == nil {
		return 0
	}
	var n int64
	if err := k.db.QueryRow("SELECT COUNT(*) FROM agent_notifications WHERE user_id = ? AND is_read = 0", userID).Scan(&n); err != nil {
		log.Printf("[Notify] 查询未读数失败: %v", err)
		return 0
	}
	return n
}

// MarkNotificationsRead 标记已读：ids 非空按 ID 精确标记，否则 all=true 标记全部。
// 返回标记条数。
func (k *AgentKernel) MarkNotificationsRead(userID uint, ids []uint, all bool) int64 {
	if k.db == nil {
		return 0
	}
	if len(ids) == 0 && !all {
		return 0
	}
	query := "UPDATE agent_notifications SET is_read = 1 WHERE user_id = ? AND is_read = 0"
	args := []any{userID}
	if len(ids) > 0 {
		query += " AND id IN (" + placeholders(len(ids)) + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	res, err := k.db.Exec(query, args...)
	if err != nil {
		log.Printf("[Notify] 标记已读失败: %v", err)
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}