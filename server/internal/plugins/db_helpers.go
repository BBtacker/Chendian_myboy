package plugins

import (
	"database/sql"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// loadDetectionRecord 按 ID 读取未删除的检测记录；不存在返回 sql.ErrNoRows。
func loadDetectionRecord(db *sql.DB, id uint) (*model.DetectionRecord, error) {
	row := db.QueryRow(
		"SELECT "+model.DetectionRecordColumns+" FROM detection_records WHERE id = ? AND deleted_at IS NULL",
		id,
	)
	return model.ScanDetectionRecord(row)
}