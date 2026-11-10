package agent

import (
	"log"

	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// 通知中心（Notification Center）内核侧实现。
// 落库即通知：危险操作待审批、定时任务运行结果写入 agent_notifications，
// 前端 Header 铃铛轮询未读数触达用户，点击按 type 跳转处理。
// 通知写失败仅记日志（通知是锦上添花，绝不阻塞主流程）。

// PushNotification 写入一条用户通知（供 loop/scheduler 调用；db 为 nil 时静默跳过）。
func PushNotification(db *gorm.DB, userID uint, typ, title, body string, refID uint) {
	if db == nil || title == "" {
		return
	}
	n := &model.AgentNotification{
		UserID: userID,
		Type:   typ,
		Title:  title,
		Body:   body,
		RefID:  refID,
	}
	if err := db.Create(n).Error; err != nil {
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
	rows := []model.AgentNotification{}
	k.db.Where("user_id = ?", userID).Order("id DESC").Limit(limit).Find(&rows)
	return rows
}

// UnreadNotificationCount 返回未读通知数。
func (k *AgentKernel) UnreadNotificationCount(userID uint) int64 {
	if k.db == nil {
		return 0
	}
	var n int64
	k.db.Model(&model.AgentNotification{}).Where("user_id = ? AND is_read = ?", userID, false).Count(&n)
	return n
}

// MarkNotificationsRead 标记已读：ids 非空按 ID 精确标记，否则 all=true 标记全部。
// 返回标记条数。
func (k *AgentKernel) MarkNotificationsRead(userID uint, ids []uint, all bool) int64 {
	if k.db == nil {
		return 0
	}
	q := k.db.Model(&model.AgentNotification{}).Where("user_id = ? AND is_read = ?", userID, false)
	if len(ids) > 0 {
		q = q.Where("id IN ?", ids)
	} else if !all {
		return 0
	}
	res := q.Update("is_read", true)
	return res.RowsAffected
}
