package model

import "time"

// OperationLog 操作日志（审计记录）。当前仅随库迁移建表，业务按需写入。
type OperationLog struct {
	ID         uint      `json:"id"`
	UserID     uint      `json:"user_id"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   uint      `json:"target_id"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}