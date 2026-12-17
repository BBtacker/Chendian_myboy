package handler

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// DashboardHandler 仪表盘处理器
type DashboardHandler struct {
	historySvc   *service.HistoryService
	detectionSvc *service.DetectionService
}

func NewDashboardHandler(historySvc *service.HistoryService, detectionSvc *service.DetectionService) *DashboardHandler {
	return &DashboardHandler{
		historySvc:   historySvc,
		detectionSvc: detectionSvc,
	}
}

// GetStats 获取统计数据（从 MySQL 查询）
func (h *DashboardHandler) GetStats(c *gin.Context) {
	var total, okCount, ngCount int64
	distribution := make(map[string]int64)

	if database.DB != nil {
		// 总检测数 / 合格数 / 不合格数（未软删除）
		_ = database.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL").Scan(&total)
		_ = database.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND result = ?", "ok").Scan(&okCount)
		_ = database.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND result = ?", "ng").Scan(&ngCount)

		// 缺陷分布
		if rows, err := database.DB.Query(
			"SELECT defect_type, COUNT(*) AS count FROM detection_records WHERE deleted_at IS NULL AND result = ? GROUP BY defect_type",
			"ng",
		); err == nil {
			for rows.Next() {
				var defectType sql.NullString
				var cnt int64
				if err := rows.Scan(&defectType, &cnt); err == nil {
					distribution[defectType.String] = cnt
				}
			}
			rows.Close()
		}
	}

	ngRate := float64(0)
	if total > 0 {
		ngRate = float64(ngCount) / float64(total) * 100
	}

	// 今日统计（真实按当天过滤）
	todayStart := time.Now().Format("2006-01-02") + " 00:00:00"
	var todayTotal, todayNg int64
	if database.DB != nil {
		_ = database.DB.QueryRow(
			"SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND created_at >= ?",
			todayStart,
		).Scan(&todayTotal)
		_ = database.DB.QueryRow(
			"SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND created_at >= ? AND result = ?",
			todayStart, "ng",
		).Scan(&todayNg)
	}

	stats := model.DashboardStats{
		TotalDetections:    total,
		OkCount:            okCount,
		NgCount:            ngCount,
		NgRate:             ngRate,
		TodayDetections:    todayTotal,
		TodayNgCount:       todayNg,
		DefectDistribution: distribution,
	}

	c.JSON(http.StatusOK, model.Success(stats))
}

// GetTrend 获取趋势数据（从 MySQL 按日期分组查询）
func (h *DashboardHandler) GetTrend(c *gin.Context) {
	type TrendRow struct {
		Date    string
		Total   int64
		NgCount int64
	}
	rows := []TrendRow{}
	if database.DB != nil {
		if q, err := database.DB.Query(`
			SELECT DATE_FORMAT(created_at, '%Y-%m-%d') AS date,
			       COUNT(*) AS total,
			       SUM(CASE WHEN result = 'ng' THEN 1 ELSE 0 END) AS ng_count
			FROM detection_records
			WHERE deleted_at IS NULL
			GROUP BY DATE_FORMAT(created_at, '%Y-%m-%d')
			ORDER BY date DESC
			LIMIT 7`); err == nil {
			for q.Next() {
				var r TrendRow
				var date sql.NullString
				var ng sql.NullInt64
				if err := q.Scan(&date, &r.Total, &ng); err == nil {
					r.Date = date.String
					r.NgCount = ng.Int64
					rows = append(rows, r)
				}
			}
			q.Close()
		}
	}

	// 反转顺序（日期从早到晚）
	var trendData []model.TrendData
	for i := len(rows) - 1; i >= 0; i-- {
		trendData = append(trendData, model.TrendData{
			Date:    rows[i].Date,
			Total:   rows[i].Total,
			NgCount: rows[i].NgCount,
		})
	}

	if len(trendData) == 0 {
		// 没有数据时返回空数组
		trendData = []model.TrendData{}
	}

	c.JSON(http.StatusOK, model.Success(trendData))
}

// GetDefectDistribution 获取缺陷分布（从 MySQL 查询）
func (h *DashboardHandler) GetDefectDistribution(c *gin.Context) {
	distribution := make(map[string]int64)
	if database.DB != nil {
		if rows, err := database.DB.Query(
			"SELECT defect_type, COUNT(*) AS count FROM detection_records WHERE deleted_at IS NULL AND result = ? GROUP BY defect_type",
			"ng",
		); err == nil {
			for rows.Next() {
				var defectType sql.NullString
				var cnt int64
				if err := rows.Scan(&defectType, &cnt); err == nil {
					distribution[defectType.String] = cnt
				}
			}
			rows.Close()
		}
	}

	c.JSON(http.StatusOK, model.Success(distribution))
}