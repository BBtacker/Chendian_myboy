package model

import "time"

// OperationLog 操作日志（审计记录）。当前仅随库迁移建表，业务按需写入。
type OperationLog struct {
	ID         uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID     uint      `gorm:"index" json:"user_id"`
	Action     string    `gorm:"size:64" json:"action"`
	TargetType string    `gorm:"size:64" json:"target_type"`
	TargetID   uint      `json:"target_id"`
	Detail     string    `gorm:"type:text" json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}
