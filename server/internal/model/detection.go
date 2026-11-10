package model

import (
	"time"

	"gorm.io/gorm"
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
	ID              uint           `gorm:"primarykey" json:"id"`
	UserID          uint           `gorm:"index;not null" json:"user_id"`
	ImagePath       string         `gorm:"size:500;not null" json:"image_path"`
	ResultImagePath string         `gorm:"size:500" json:"result_image_path"` // MoEClip 标注图（红色缺陷区域）
	ThumbnailPath   string         `gorm:"size:500" json:"thumbnail_path"`
	BladeType       string         `gorm:"size:50" json:"blade_type"`         // 刀片类型
	BladeID         string         `gorm:"size:100" json:"blade_id"`          // 刀片编号
	Object          string         `gorm:"size:100" json:"object"`            // general 模式待检物体英文名（如 pcb、capsule）
	Result          string         `gorm:"size:20;not null" json:"result"`    // ok / ng
	DefectType      DefectType     `gorm:"size:20" json:"defect_type"`        // 缺陷类型
	Confidence      float64        `json:"confidence"`                        // 置信度
	DefectArea      float64        `json:"defect_area"`                       // 缺陷面积百分比
	DefectRegions   string         `gorm:"type:text" json:"defect_regions"`   // 缺陷区域坐标 JSON
	Description     string         `gorm:"type:text" json:"description"`      // 检测描述
	Source          string         `gorm:"size:20;default:web" json:"source"` // web / mobile
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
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
