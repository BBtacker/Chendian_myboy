package service

import (
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/milvus"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// HistoryService 历史记录服务
type HistoryService struct {
	cfg       *config.Config
	detection *DetectionService // 复用其 EmbedImage（/embed 向量化）
}

func NewHistoryService(cfg *config.Config, detectionSvc *DetectionService) *HistoryService {
	return &HistoryService{cfg: cfg, detection: detectionSvc}
}

// sqlPlaceholders 生成 n 个逗号分隔的 ? 占位符。
func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// List 获取历史记录列表（从 MySQL 分页查询）
func (s *HistoryService) List(query *model.ListQuery) ([]*model.DetectionResultResponse, int64, error) {
	if database.DB == nil {
		return make([]*model.DetectionResultResponse, 0), 0, nil
	}

	// 条件筛选
	where := "deleted_at IS NULL"
	args := []any{}
	if query.Result != "" {
		where += " AND result = ?"
		args = append(args, query.Result)
	}
	if query.DefectType != "" {
		where += " AND defect_type = ?"
		args = append(args, query.DefectType)
	}
	if query.BladeType != "" {
		where += " AND blade_type = ?"
		args = append(args, query.BladeType)
	}

	var total int64
	if err := database.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// 分页
	page := query.Page
	size := query.Size
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	offset := (page - 1) * size

	selectSQL := "SELECT " + model.DetectionRecordColumns + " FROM detection_records WHERE " + where + " ORDER BY created_at DESC LIMIT ? OFFSET ?"
	selectArgs := append(append([]any{}, args...), size, offset)
	rows, err := database.DB.Query(selectSQL, selectArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	records := []model.DetectionRecord{}
	for rows.Next() {
		r, err := model.ScanDetectionRecord(rows)
		if err != nil {
			return nil, 0, err
		}
		records = append(records, *r)
	}

	// 将记录转为响应对象（复用统一的 URL 构造逻辑）
	toResp := func(r *model.DetectionRecord) *model.DetectionResultResponse {
		imageURL := fmt.Sprintf("/uploads/%s", filepath.Base(r.ImagePath))
		resultImageURL := ""
		if r.ResultImagePath != "" {
			resultImageURL = fmt.Sprintf("/uploads/%s", filepath.Base(r.ResultImagePath))
		}
		return &model.DetectionResultResponse{
			ID:             r.ID,
			ImageURL:       imageURL,
			ResultImageURL: resultImageURL,
			Result:         r.Result,
			DefectType:     r.DefectType,
			Confidence:     r.Confidence,
			DefectArea:     r.DefectArea,
			DefectRegions:  r.DefectRegions,
			Description:    r.Description,
			BladeType:      r.BladeType,
			BladeID:        r.BladeID,
			CreatedAt:      r.CreatedAt.Format("2006-01-02 15:04:05"),
		}
	}

	var results = make([]*model.DetectionResultResponse, 0)
	for i := range records {
		results = append(results, toResp(&records[i]))
	}

	return results, total, nil
}

// GetDetail 获取详情
func (s *HistoryService) GetDetail(id uint) (*model.DetectionResultResponse, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("数据库未连接")
	}
	row := database.DB.QueryRow(
		"SELECT "+model.DetectionRecordColumns+" FROM detection_records WHERE id = ? AND deleted_at IS NULL",
		id,
	)
	record, err := model.ScanDetectionRecord(row)
	if err != nil {
		return nil, err
	}
	imageURL := fmt.Sprintf("/uploads/%s", filepath.Base(record.ImagePath))
	resultImageURL := ""
	if record.ResultImagePath != "" {
		resultImageURL = fmt.Sprintf("/uploads/%s", filepath.Base(record.ResultImagePath))
	}
	return &model.DetectionResultResponse{
		ID:             record.ID,
		ImageURL:       imageURL,
		ResultImageURL: resultImageURL,
		Result:         record.Result,
		DefectType:     record.DefectType,
		Confidence:     record.Confidence,
		DefectArea:     record.DefectArea,
		DefectRegions:  record.DefectRegions,
		Description:    record.Description,
		BladeType:      record.BladeType,
		BladeID:        record.BladeID,
		CreatedAt:      record.CreatedAt.Format("2006-01-02 15:04:05"),
	}, nil
}

// Delete 删除记录
func (s *HistoryService) Delete(id uint) error {
	if database.DB == nil {
		return fmt.Errorf("数据库未连接")
	}
	now := time.Now()
	if _, err := database.DB.Exec(
		"UPDATE detection_records SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL",
		now, now, id,
	); err != nil {
		return err
	}
	// 异步同步删除 Milvus 向量（失败仅记日志，不影响删除主流程）
	go func() {
		if err := milvus.DeleteByHistoryID(id); err != nil {
			log.Printf("[Milvus] 删除案例向量失败(id=%d): %v", id, err)
		}
	}()
	return nil
}

// SimilarCases 相似缺陷案例检索：
// 查询记录 → /embed 重算向量（NG 复用 DefectRegions 里的 mask_box 裁异常区）
// → Milvus FLAT/COSINE 检索 → MySQL 补全元数据，按相似度降序返回
func (s *HistoryService) SimilarCases(id uint, k int) ([]*model.SimilarCaseResponse, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("数据库未连接")
	}
	if !milvus.Enabled() {
		return nil, fmt.Errorf("向量检索服务不可用（Milvus 未就绪）")
	}

	row := database.DB.QueryRow(
		"SELECT "+model.DetectionRecordColumns+" FROM detection_records WHERE id = ? AND deleted_at IS NULL",
		id,
	)
	record, err := model.ScanDetectionRecord(row)
	if err != nil {
		return nil, fmt.Errorf("检测记录不存在: %d", id)
	}

	// 查询向量：NG 且有 bbox 走异常区裁剪，否则全图（region 与入库侧一致）
	var bbox []float64
	if record.Result == "ng" && record.DefectRegions != "" {
		_ = json.Unmarshal([]byte(record.DefectRegions), &bbox) // 无效 bbox 自动回退全图
	}
	vec, region, err := s.detection.EmbedImage(record.ImagePath, bbox)
	if err != nil {
		return nil, fmt.Errorf("查询向量计算失败: %w", err)
	}

	// 多取 1 条用于剔除自身
	hits, err := milvus.SearchSimilar(vec, region, k+1)
	if err != nil {
		return nil, fmt.Errorf("向量检索失败: %w", err)
	}

	ids := make([]uint, 0, len(hits))
	hitMap := make(map[uint]float32, len(hits))
	for _, h := range hits {
		if h.HistoryID == id {
			continue // 剔除自身
		}
		ids = append(ids, h.HistoryID)
		hitMap[h.HistoryID] = h.Score
	}
	if len(ids) == 0 {
		return make([]*model.SimilarCaseResponse, 0), nil
	}

	inArgs := make([]any, 0, len(ids))
	for _, v := range ids {
		inArgs = append(inArgs, v)
	}
	querySQL := "SELECT " + model.DetectionRecordColumns + " FROM detection_records WHERE deleted_at IS NULL AND id IN (" + sqlPlaceholders(len(ids)) + ")"
	rows, err := database.DB.Query(querySQL, inArgs...)
	if err != nil {
		return nil, fmt.Errorf("查询相似记录元数据失败: %w", err)
	}
	records := []model.DetectionRecord{}
	for rows.Next() {
		r, err := model.ScanDetectionRecord(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("查询相似记录元数据失败: %w", err)
		}
		records = append(records, *r)
	}
	rows.Close()

	results := make([]*model.SimilarCaseResponse, 0, len(records))
	for i := range records {
		r := &records[i]
		results = append(results, &model.SimilarCaseResponse{
			Score:  float64(hitMap[r.ID]),
			Record: s.detection.ToResponse(r),
		})
	}
	// 按相似度降序
	for i := 0; i < len(results); i++ {
		for j := i + 1; j < len(results); j++ {
			if results[j].Score > results[i].Score {
				results[i], results[j] = results[j], results[i]
			}
		}
	}
	return results, nil
}

// backfillRunning 防止并发触发多次回填
var backfillRunning atomic.Bool

// Backfill 异步遍历所有未删除记录，向量化写入 Milvus（upsert 幂等，可重复执行）
func (s *HistoryService) Backfill() error {
	if database.DB == nil {
		return fmt.Errorf("数据库未连接")
	}
	if !milvus.Enabled() {
		return fmt.Errorf("向量检索服务不可用（Milvus 未就绪）")
	}
	if !backfillRunning.CompareAndSwap(false, true) {
		return fmt.Errorf("回填任务进行中，请稍后再试")
	}

	go func() {
		defer backfillRunning.Store(false)
		rows, err := database.DB.Query(
			"SELECT " + model.DetectionRecordColumns + " FROM detection_records WHERE deleted_at IS NULL ORDER BY id ASC",
		)
		if err != nil {
			log.Printf("[Milvus] 回填查询记录失败: %v", err)
			return
		}
		records := []model.DetectionRecord{}
		for rows.Next() {
			r, err := model.ScanDetectionRecord(rows)
			if err != nil {
				continue
			}
			records = append(records, *r)
		}
		rows.Close()

		okCount, skipCount := 0, 0
		for i := range records {
			r := &records[i]
			var bbox []float64
			if r.Result == "ng" && r.DefectRegions != "" {
				_ = json.Unmarshal([]byte(r.DefectRegions), &bbox)
			}
			vec, region, err := s.detection.EmbedImage(r.ImagePath, bbox)
			if err != nil {
				log.Printf("[Milvus] 回填向量化失败(id=%d)，跳过: %v", r.ID, err)
				skipCount++
				continue
			}
			if err := milvus.UpsertCase(r.ID, vec, region, r.Result, string(r.DefectType), r.BladeType); err != nil {
				log.Printf("[Milvus] 回填写入失败(id=%d)，跳过: %v", r.ID, err)
				skipCount++
				continue
			}
			okCount++
		}
		log.Printf("[Milvus] 历史案例回填完成: 成功 %d，跳过 %d（共 %d）", okCount, skipCount, len(records))
	}()
	return nil
}