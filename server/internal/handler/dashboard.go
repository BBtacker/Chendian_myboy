package handler

import (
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

	// 总检测数
	database.DB.Model(&model.DetectionRecord{}).Count(&total)
	// 合格数
	database.DB.Model(&model.DetectionRecord{}).Where("result = ?", "ok").Count(&okCount)
	// 不合格数
	database.DB.Model(&model.DetectionRecord{}).Where("result = ?", "ng").Count(&ngCount)

	// 缺陷分布
	type DefectCount struct {
		DefectType string
		Count      int64
	}
	var defectCounts []DefectCount
	database.DB.Model(&model.DetectionRecord{}).
		Select("defect_type, count(*) as count").
		Where("result = ?", "ng").
		Group("defect_type").
		Scan(&defectCounts)
	for _, dc := range defectCounts {
		distribution[dc.DefectType] = dc.Count
	}

	ngRate := float64(0)
	if total > 0 {
		ngRate = float64(ngCount) / float64(total) * 100
	}

	// 今日统计（真实按当天过滤）
	todayStart := time.Now().Format("2006-01-02") + " 00:00:00"
	var todayTotal, todayNg int64
	database.DB.Model(&model.DetectionRecord{}).Where("created_at >= ?", todayStart).Count(&todayTotal)
	database.DB.Model(&model.DetectionRecord{}).Where("created_at >= ? AND result = ?", todayStart, "ng").Count(&todayNg)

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
	var rows []TrendRow
	database.DB.Model(&model.DetectionRecord{}).
		Select("DATE(created_at) as date, count(*) as total, SUM(CASE WHEN result = 'ng' THEN 1 ELSE 0 END) as ng_count").
		Group("DATE(created_at)").
		Order("date DESC").
		Limit(7).
		Scan(&rows)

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
	type DefectCount struct {
		DefectType string
		Count      int64
	}
	var rows []DefectCount
	database.DB.Model(&model.DetectionRecord{}).
		Select("defect_type, count(*) as count").
		Where("result = ?", "ng").
		Group("defect_type").
		Scan(&rows)

	distribution := make(map[string]int64)
	for _, r := range rows {
		distribution[r.DefectType] = r.Count
	}

	c.JSON(http.StatusOK, model.Success(distribution))
}
