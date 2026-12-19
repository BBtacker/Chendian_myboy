package model

import (
	"time"
)

// DefectType 缺陷类型
type DefectType string

const (
	DefectNormal  DefectType = "normal"  // 正常
	DefectScratch DefectType = "scratch" // 划痕
	DefectPeeling DefectType = "peeling" // 涂层剥落
	DefectBubble  DefectType = "bubble"  // 气泡
	DefectCrack   DefectType = "crack"   // 裂纹
	DefectStain   DefectType = "stain"   // 污渍/斑点
	DefectUneven  DefectType = "uneven"  // 涂层不均
	DefectYellow  DefectType = "yellow"  // 发黄
	DefectOther   DefectType = "other"   // 其他
)

// DetectionRecord 检测记录
type DetectionRecord struct {
	ID              uint       `json:"id"`
	UserID          uint       `json:"user_id"`
	ImagePath       string     `json:"image_path"`
	ResultImagePath string     `json:"result_image_path"` // MoEClip 标注图（红色缺陷区域）
	ThumbnailPath   string     `json:"thumbnail_path"`
	BladeType       string     `json:"blade_type"`   // 刀片类型
	BladeID         string     `json:"blade_id"`     // 刀片编号
	Object          string     `json:"object"`       // general 模式待检物体英文名（如 pcb、capsule）
	Result          string     `json:"result"`       // ok / ng
	DefectType      DefectType `json:"defect_type"`  // 缺陷类型
	Confidence      float64    `json:"confidence"`   // 置信度
	DefectArea      float64    `json:"defect_area"`  // 缺陷面积百分比
	DefectRegions   string     `json:"defect_regions"`
	Description     string     `json:"description"`
	Source          string     `json:"source"` // web / mobile
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	DeletedAt       *time.Time `json:"-"`
}

// DetectionUploadRequest 检测上传请求
type DetectionUploadRequest struct {
	BladeType string `form:"blade_type" json:"blade_type"`
	BladeID   string `form:"blade_id" json:"blade_id"`
	Object    string `form:"object" json:"object"` // general 模式待检物体英文名（如 pcb、capsule）
}

// DetectionResultResponse 检测结果响应
type DetectionResultResponse struct {
	ID             uint       `json:"id"`
	ImageURL       string     `json:"image_url"`
	ResultImageURL string     `json:"result_image_url"` // MoEClip 标注图（红色缺陷区域）
	Result         string     `json:"result"`
	DefectType     DefectType `json:"defect_type"`
	Confidence     float64    `json:"confidence"`
	DefectArea     float64    `json:"defect_area"`
	DefectRegions  string     `json:"defect_regions"`
	Description    string     `json:"description"`
	BladeType      string     `json:"blade_type"`
	BladeID        string     `json:"blade_id"`
	CreatedAt      string     `json:"created_at"`
}

// SimilarCaseResponse 相似缺陷案例（Milvus 向量检索结果 + MySQL 元数据）
type SimilarCaseResponse struct {
	Score  float64                  `json:"score"`  // 余弦相似度 0~1，越大越相似
	Record *DetectionResultResponse `json:"record"` // 相似的历史记录
}

// BatchUploadResponse 批量上传响应
type BatchUploadResponse struct {
	Total   int                       `json:"total"`
	Success int                       `json:"success"`
	Failed  int                       `json:"failed"`
	Results []DetectionResultResponse `json:"results"`
}
