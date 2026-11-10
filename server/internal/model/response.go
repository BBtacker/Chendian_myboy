package model

// Response 通用响应
type Response struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// PageResponse 分页响应
type PageResponse struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
	Total   int64       `json:"total"`
	Page    int         `json:"page"`
	Size    int         `json:"size"`
}

// ListQuery 列表查询参数
type ListQuery struct {
	Page       int    `form:"page" json:"page"`
	Size       int    `form:"size" json:"size"`
	Result     string `form:"result" json:"result"` // ok / ng
	DefectType string `form:"defect_type" json:"defect_type"`
	BladeType  string `form:"blade_type" json:"blade_type"`
	StartDate  string `form:"start_date" json:"start_date"`
	EndDate    string `form:"end_date" json:"end_date"`
}

// DashboardStats 仪表盘统计
type DashboardStats struct {
	TotalDetections    int64            `json:"total_detections"`
	OkCount            int64            `json:"ok_count"`
	NgCount            int64            `json:"ng_count"`
	NgRate             float64          `json:"ng_rate"`
	TodayDetections    int64            `json:"today_detections"`
	TodayNgCount       int64            `json:"today_ng_count"`
	DefectDistribution map[string]int64 `json:"defect_distribution"`
}

// TrendData 趋势数据
type TrendData struct {
	Date    string `json:"date"`
	Total   int64  `json:"total"`
	NgCount int64  `json:"ng_count"`
}

// Success 成功响应
func Success(data interface{}) Response {
	return Response{Code: 0, Message: "success", Data: data}
}

// Fail 失败响应
func Fail(msg string) Response {
	return Response{Code: -1, Message: msg}
}

// PageSuccess 分页成功响应
func PageSuccess(data interface{}, total int64, page, size int) PageResponse {
	return PageResponse{
		Code:    0,
		Message: "success",
		Data:    data,
		Total:   total,
		Page:    page,
		Size:    size,
	}
}
