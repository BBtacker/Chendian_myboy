package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"faceTest/backend/common/model"
	"faceTest/backend/common/pkg"

	"github.com/zeromicro/go-zero/core/logx"
)

// perImageFeature 单张图片的特征提取结果
type perImageFeature struct {
	path         string
	url          string
	vector       []float32
	measurements map[string]float64
}

// featureAggregate 多张图片特征聚合结果
type featureAggregate struct {
	used            []perImageFeature // 人脸检测通过且质量合格、参与综合判断的图片
	skippedPaths    []string          // 未检测到人脸或质量不合格、被剔除的图片路径
	skippedReasons  []string          // 与 skippedPaths 一一对应的剔除原因（只写日志/说明，不落库）
	avgVector       []float32         // 平均后的特征向量（L2 归一化）
	avgMeasurements map[string]float64
	perImageNotes   []string // 每张图片的处理说明（匿名序号，供报告撰写参考）
}

// 需要跨图平均的几何测量 key（含质量/姿态信息，供报告说明使用）
var measurementKeys = []string{
	"mouth_aperture_ratio",
	"lower_face_ratio",
	"face_width_height_ratio",
	"nasolabial_angle_deg",
	"facial_convexity_angle_deg",
	"chin_depth_ratio",
	"face_area_ratio",
	"yaw_deg",
	"pitch_deg",
}

// executeDiagnosisPipeline 执行诊断流水线（单图/多图统一处理）：
//   Step 1 逐张调用本地 feature_extractor：质量门控 + 几何测量 + 特征向量，跨图聚合
//   Step 2 Milvus RAG 检索相似匿名病例
//   Step 3 确定性规则评分给出结论（不依赖 LLM）
//   Step 4 LLM 只负责把“结论 + 测量值”写成可读描述（未配置/失败则使用模板）
//   Step 5 保存结果 + 向量回灌 Milvus + 标记任务完成
func (w *Worker) executeDiagnosisPipeline(task model.DiagnosisTask) error {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	imgPaths, imgUrls := parseImageList(task.ImagePath, task.ImageURL)
	if len(imgPaths) == 0 {
		return fmt.Errorf("任务没有关联图片")
	}

	// Step 1: 逐张特征提取 + 质量门控 + 跨图平均
	logx.Infof("[Step 1] 本地特征提取中(共%d张): taskNo=%s", len(imgPaths), task.TaskNo)
	agg, err := w.extractFeaturesMulti(ctx, imgPaths, imgUrls)
	if err != nil {
		return fmt.Errorf("特征提取失败: %w", err)
	}
	if len(agg.used) == 0 {
		return fmt.Errorf("没有质量合格的清晰正面人脸照片，无法生成诊断（%s）", strings.Join(agg.skippedReasons, "；"))
	}

	featureVector := agg.avgVector
	measurements := agg.avgMeasurements
	if len(measurements) == 0 {
		return fmt.Errorf("特征服务未返回有效的面部几何测量值，无法生成诊断结论")
	}

	// Step 2: Milvus RAG 检索相似病例（基于平均特征向量）
	logx.Infof("[Step 2] RAG检索中: taskNo=%s", task.TaskNo)
	var referenceCases string
	if w.svcCtx.MilvusClient != nil && len(featureVector) > 0 {
		results, err := w.svcCtx.MilvusClient.SearchSimilar(ctx, featureVector, 5)
		if err != nil {
			logx.Errorf("Milvus检索失败（不影响主流程）: %v", err)
			referenceCases = "暂无相似病例参考（检索服务暂不可用）"
		} else {
			referenceCases = pkg.FormatReferenceCases(results)
		}
	} else {
		referenceCases = "暂无相似病例参考（向量检索未启用）"
	}

	// Step 3: 确定性规则评分给出结论（相同测量值永远得到相同结论）
	scoring := pkg.ScoreDiagnosis(measurements)
	logx.Infof("[Step 3] 规则评分完成: taskNo=%s, score=%d/%d, level=%s, isGlandFace=%v",
		task.TaskNo, scoring.Score, scoring.MaxScore, scoring.Level, scoring.IsGlandFace)

	// Step 4: 文字描述（LLM 仅润色文字，不改变结论；未配置或失败则使用确定性模板）
	description := pkg.BuildReportDescription(scoring, measurements)
	if w.svcCtx.DeepSeekClient != nil {
		multiSummary := agg.consistencyNote(len(imgPaths))
		desc, err := w.svcCtx.DeepSeekClient.GenerateReport(ctx, pkg.ReportInput{
			Level:          scoring.Level,
			IsGlandFace:    scoring.IsGlandFace,
			Score:          scoring.Score,
			Reasons:        scoring.Reasons,
			Measurements:   measurements,
			ReferenceCases: referenceCases,
			ExtraContext:   multiSummary,
		})
		if err != nil {
			logx.Errorf("LLM 报告润色失败，使用模板描述（不影响诊断结论）: %v", err)
		} else if strings.TrimSpace(desc) != "" {
			description = desc
		}
	} else {
		logx.Info("未配置 LLM API Key，使用确定性模板生成医学描述")
	}

	// Step 5: 保存诊断结果到 MySQL（task_id 唯一索引防止重复结果）
	logx.Infof("[Step 4] 保存结果: taskNo=%s", task.TaskNo)
	now := time.Now()

	var existing model.DiagnosisResult
	if err := w.svcCtx.DB.Where("task_id = ?", task.ID).First(&existing).Error; err == nil {
		// 该任务已生成过结果（重复执行场景），直接标记任务完成
		w.svcCtx.DB.Model(&model.DiagnosisTask{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
			"status":        model.TaskStatusCompleted,
			"complete_time": now,
			"error_message": "",
		})
		logx.Infof("诊断结果已存在，跳过重复保存: taskID=%d, resultID=%d", task.ID, existing.ID)
		return nil
	}

	diagResult := model.DiagnosisResult{
		TaskID:                   task.ID,
		UserID:                   task.UserID,
		ImagePath:                toJSONArray(imgPaths),
		ImageURL:                 toJSONArray(imgUrls),
		IsGlandFace:              scoring.IsGlandFace,
		Level:                    scoring.Level,
		VisualizationDescription: description,
		ReferenceCases:           referenceCases,
		SkippedImages:            toJSONArray(agg.skippedPaths),
		TestTime:                 now,
	}
	if err := w.svcCtx.DB.Create(&diagResult).Error; err != nil {
		return fmt.Errorf("保存诊断结果失败: %w", err)
	}

	// Step 6: 特征向量回灌 Milvus（RAG 知识库积累，失败不影响主流程）
	if w.svcCtx.MilvusClient != nil && len(featureVector) > 0 {
		logx.Infof("[Step 5] 存入Milvus: taskNo=%s", task.TaskNo)
		if err := w.svcCtx.MilvusClient.InsertFeature(ctx, pkg.FeatureRecord{
			ResultID: int64(diagResult.ID),
			UserID:   int64(task.UserID),
			Level:    scoring.Level,
			Vector:   featureVector,
		}); err != nil {
			logx.Errorf("Milvus插入失败（不影响主流程）: %v", err)
		}
	}

	// Step 7: 更新任务状态为完成
	if err := w.svcCtx.DB.Model(&model.DiagnosisTask{}).
		Where("id = ?", task.ID).
		Updates(map[string]interface{}{
			"status":        model.TaskStatusCompleted,
			"complete_time": now,
			"error_message": "",
		}).Error; err != nil {
		return fmt.Errorf("更新任务完成状态失败: %w", err)
	}

	logx.Infof("诊断流水线完成: taskNo=%s, 图片=%d, 有效=%d, 剔除=%d, level=%s, score=%d",
		task.TaskNo, len(imgPaths), len(agg.used), len(agg.skippedPaths), scoring.Level, scoring.Score)
	return nil
}

// extractFeaturesMulti 逐张提取特征并跨图聚合。
// 人脸门控：未检测到人脸、姿态过大、模糊等质量不合格的图片会被剔除并记录原因；
// 不再对失败图片回退“假向量/假测量值”，无法提取的图片一律视为无效样本。
func (w *Worker) extractFeaturesMulti(ctx context.Context, imgPaths, imgUrls []string) (*featureAggregate, error) {
	agg := &featureAggregate{}
	if w.svcCtx.FeatureExtractor == nil {
		return nil, fmt.Errorf("特征提取服务未启用（请确认 FeatureExtractor.Enabled=true 且服务已启动）")
	}

	for i, p := range imgPaths {
		url := ""
		if i < len(imgUrls) {
			url = imgUrls[i]
		}
		// 对外的处理说明只用匿名序号，不携带文件名/路径
		label := fmt.Sprintf("图片%d", i+1)

		full := resolveImagePath(p, w.svcCtx.Config.UploadBasePath)
		res, err := w.svcCtx.FeatureExtractor.Extract(ctx, full)
		if err != nil {
			reason := fmt.Sprintf("特征提取失败: %v", err)
			agg.skippedPaths = append(agg.skippedPaths, p)
			agg.skippedReasons = append(agg.skippedReasons, reason)
			agg.perImageNotes = append(agg.perImageNotes, fmt.Sprintf("%s：%s，已剔除", label, reason))
			logx.Errorf("[Step 1] %s 特征提取失败: path=%s, err=%v", label, p, err)
			continue
		}
		if !res.FaceDetected {
			agg.skippedPaths = append(agg.skippedPaths, p)
			agg.skippedReasons = append(agg.skippedReasons, label+" 未检测到人脸")
			agg.perImageNotes = append(agg.perImageNotes, label+"：未检测到人脸，已剔除")
			continue
		}
		if !res.Quality.Usable {
			reason := strings.TrimSpace(res.Quality.Reason)
			if reason == "" {
				reason = "质量不合格"
			}
			agg.skippedPaths = append(agg.skippedPaths, p)
			agg.skippedReasons = append(agg.skippedReasons, fmt.Sprintf("%s %s", label, reason))
			agg.perImageNotes = append(agg.perImageNotes, fmt.Sprintf("%s：%s，已剔除", label, reason))
			continue
		}
		if len(res.FeatureVector) == 0 {
			agg.skippedPaths = append(agg.skippedPaths, p)
			agg.skippedReasons = append(agg.skippedReasons, label+" 特征向量为空")
			agg.perImageNotes = append(agg.perImageNotes, label+"：特征向量为空，已剔除")
			continue
		}

		agg.used = append(agg.used, perImageFeature{
			path:         p,
			url:          url,
			vector:       res.FeatureVector,
			measurements: res.Measurements,
		})
		agg.perImageNotes = append(agg.perImageNotes, fmt.Sprintf("%s：清晰正面人脸，已纳入综合评估", label))
	}

	if len(agg.used) == 0 {
		return agg, nil
	}

	// 平均特征向量（L2 归一化）；维度不一致的图片不参与
	dim := len(agg.used[0].vector)
	sum := make([]float32, dim)
	usedCount := 0
	for _, u := range agg.used {
		if len(u.vector) != dim {
			logx.Errorf("特征向量维度不一致，跳过该图: got=%d, want=%d", len(u.vector), dim)
			continue
		}
		for j := 0; j < dim; j++ {
			sum[j] += u.vector[j]
		}
		usedCount++
	}
	if usedCount == 0 {
		return agg, nil
	}
	var norm float64
	for j := 0; j < dim; j++ {
		norm += float64(sum[j]) * float64(sum[j])
	}
	if norm > 0 {
		s := float32(1.0 / math.Sqrt(norm))
		for j := 0; j < dim; j++ {
			sum[j] *= s
		}
	}
	agg.avgVector = sum

	// 平均几何测量（仅跨已纳入图片）
	summ := map[string]float64{}
	counts := map[string]int{}
	for _, u := range agg.used {
		for _, k := range measurementKeys {
			if v, ok := u.measurements[k]; ok {
				summ[k] += v
				counts[k]++
			}
		}
	}
	avg := map[string]float64{}
	for _, k := range measurementKeys {
		if c := counts[k]; c > 0 {
			avg[k] = summ[k] / float64(c)
		}
	}
	agg.avgMeasurements = avg

	return agg, nil
}

// consistencyNote 生成匿名化的多图一致性说明，供报告撰写参考（不含文件名、路径）。
func (a *featureAggregate) consistencyNote(total int) string {
	if total <= 1 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("本次共提交 %d 张照片，其中 %d 张检测到清晰正面人脸并参与综合评估", total, len(a.used)))
	if len(a.skippedPaths) > 0 {
		sb.WriteString(fmt.Sprintf("，%d 张未通过人脸/质量校验已自动排除", len(a.skippedPaths)))
	}
	sb.WriteString("。各图片处理情况：\n")
	for _, n := range a.perImageNotes {
		sb.WriteString("- " + n + "\n")
	}
	return sb.String()
}

// resolveImagePath 拼接图片完整路径（相对路径 + 上传根目录）
func resolveImagePath(imagePath, base string) string {
	if imagePath == "" || filepath.IsAbs(imagePath) {
		return imagePath
	}
	if base == "" {
		base = "./uploads"
	}
	return filepath.Join(base, imagePath)
}

// parseImageList 解析 image_path / image_url：JSON 数组或单值路径都支持。
func parseImageList(paths, urls string) ([]string, []string) {
	return parseJSONArrayOrSingle(paths), parseJSONArrayOrSingle(urls)
}

func parseJSONArrayOrSingle(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(s), &arr); err == nil {
			return arr
		}
	}
	return []string{s}
}

// toJSONArray 将字符串切片序列化为 JSON 数组字符串。
func toJSONArray(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}