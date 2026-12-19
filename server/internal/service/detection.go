package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/milvus"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/google/uuid"
)

// DetectionService 检测服务
type DetectionService struct {
	cfg          *config.Config
	inferenceURL string
	httpClient   *http.Client
	// OnNGRecord 新 NG 记录入库后的异步回调（事件触发型 Agent 任务：成因分析）。
	// 为 nil 时不触发；回调自身负责异步与降级安全。
	OnNGRecord func(userID, recordID uint, defectType string, confidence, area float64)
}

func NewDetectionService(cfg *config.Config) *DetectionService {
	os.MkdirAll(cfg.UploadDir, 0755)
	s := &DetectionService{
		cfg:          cfg,
		inferenceURL: fmt.Sprintf("http://%s:%s", cfg.InferenceHost, cfg.InferencePort),
		httpClient:   &http.Client{Timeout: 60 * time.Second},
	}
	// 启动时自动探测可达的推理服务地址
	s.probeInferenceHost()
	return s
}

// probeInferenceHost 启动时探测推理服务是否可达，
// 若配置的 host 不通则自动尝试备选地址（WSL 网关、localhost 等）。
func (s *DetectionService) probeInferenceHost() {
	candidates := []string{s.cfg.InferenceHost}

	// WSL 环境下，Windows Python 服务只能通过网关 IP 访问
	if s.cfg.InferenceHost == "127.0.0.1" || s.cfg.InferenceHost == "localhost" {
		if gw := getWSLGatewayIP(); gw != "" && gw != s.cfg.InferenceHost {
			candidates = append(candidates, gw)
		}
		// 尝试从 /etc/resolv.conf 获取 nameserver
		if ns := getResolvNameserver(); ns != "" {
			candidates = append(candidates, ns)
		}
	}

	for _, host := range candidates {
		url := fmt.Sprintf("http://%s:%s/health", host, s.cfg.InferencePort)
		resp, err := s.httpClient.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				s.inferenceURL = fmt.Sprintf("http://%s:%s", host, s.cfg.InferencePort)
				log.Printf("[MoEClip] 推理服务连通: %s (host=%s)", s.inferenceURL, host)
				return
			}
		}
		log.Printf("[MoEClip] 探测 %s:%s 失败: %v", host, s.cfg.InferencePort, err)
	}
	log.Printf("[MoEClip] 警告: 推理服务暂不可达，将使用 %s（检测时可能失败）", s.inferenceURL)
}

// getWSLGatewayIP 从 WSL 默认路由获取 Windows 宿主机 IP
func getWSLGatewayIP() string {
	// 读取默认路由
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "00000000" {
			// 默认路由的 gateway 字段是十六进制小端序
			hex := fields[2]
			if len(hex) == 8 {
				ip := net.IPv4(
					parseHexByte(hex[6:8]),
					parseHexByte(hex[4:6]),
					parseHexByte(hex[2:4]),
					parseHexByte(hex[0:2]),
				).String()
				return ip
			}
		}
	}
	return ""
}

func parseHexByte(s string) byte {
	var b byte
	fmt.Sscanf(s, "%02x", &b)
	return b
}

// getResolvNameserver 从 /etc/resolv.conf 获取 nameserver IP
func getResolvNameserver() string {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			return fields[1]
		}
	}
	return ""
}

// moeclipResult Python 推理服务返回结果
type moeclipResult struct {
	Result      string    `json:"result"`
	DefectType  string    `json:"defect_type"`
	Confidence  float64   `json:"confidence"`
	DefectArea  float64   `json:"defect_area"`
	Description string    `json:"description"`
	ResultImage string    `json:"result_image"` // MoEClip 标注图（红色缺陷区域）绝对路径
	MaskBox     []float64 `json:"mask_box"`     // 异常区归一化 bbox [x0,y0,x1,y1]（ok 图为 null），供相似案例检索裁剪
}

// ProcessImage 处理单张图片检测（真实调用 MoEClip 权重服务）
func (s *DetectionService) ProcessImage(imagePath, mode string, req *model.DetectionUploadRequest, userID uint, source string) (*model.DetectionResultResponse, error) {
	// 检查数据库是否可用
	if database.DB == nil {
		return nil, fmt.Errorf("数据库未连接，请在「系统设置」中配置 MySQL")
	}

	// 调用 Python MoEClip 推理服务（真实权重，失败即报错，不做假模拟）
	result, err := s.callMoEClip(imagePath, mode, req.Object)
	if err != nil {
		return nil, err
	}

	record := &model.DetectionRecord{
		UserID:          userID,
		ImagePath:       imagePath,
		ResultImagePath: result.ResultImage,
		BladeType:       req.BladeType,
		BladeID:         req.BladeID,
		Object:          req.Object,
		Result:          result.Result,
		DefectType:      model.DefectType(result.DefectType),
		Confidence:      result.Confidence,
		DefectArea:      result.DefectArea,
		Description:     result.Description,
		Source:          source,
	}

	// 异常区归一化 bbox 存入 DefectRegions（相似案例检索 /embed 裁剪复用，零重推理）
	if result.Result == "ng" && len(result.MaskBox) == 4 {
		if boxJSON, err := json.Marshal(result.MaskBox); err == nil {
			record.DefectRegions = string(boxJSON)
		}
	}

	now := time.Now()
	record.CreatedAt = now
	record.UpdatedAt = now

	res, err := database.DB.Exec(
		"INSERT INTO detection_records (user_id, image_path, result_image_path, thumbnail_path, blade_type, blade_id, object, result, defect_type, confidence, defect_area, defect_regions, description, source, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		record.UserID, record.ImagePath, record.ResultImagePath, record.ThumbnailPath,
		record.BladeType, record.BladeID, record.Object, record.Result, string(record.DefectType),
		record.Confidence, record.DefectArea, record.DefectRegions, record.Description,
		record.Source, record.CreatedAt, record.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("保存检测记录失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("保存检测记录失败: %w", err)
	}
	record.ID = uint(id)

	// 异步写入 Milvus 相似案例索引（失败仅记日志，不阻塞检测主流程）
	go s.indexToMilvus(record, mode, result.MaskBox)

	// 事件触发：新 NG 记录 → Agent 异步成因分析并写通知中心（回调内部异步，不阻塞）
	if record.Result == "ng" && s.OnNGRecord != nil {
		s.OnNGRecord(record.UserID, record.ID, string(record.DefectType), record.Confidence, record.DefectArea)
	}

	return s.ToResponse(record), nil
}

// indexToMilvus 将检测记录向量化并写入 Milvus（降级安全：Milvus/Flask 不可达时仅记日志）
func (s *DetectionService) indexToMilvus(record *model.DetectionRecord, mode string, maskBox []float64) {
	if !milvus.Enabled() {
		return
	}
	var bbox []float64
	if record.Result == "ng" && len(maskBox) == 4 {
		bbox = maskBox
	}
	vec, region, err := s.EmbedImage(record.ImagePath, bbox)
	if err != nil {
		log.Printf("[Milvus] 案例向量化失败(id=%d)，跳过索引: %v", record.ID, err)
		return
	}
	if err := milvus.UpsertCase(record.ID, vec, region, record.Result, string(record.DefectType), mode); err != nil {
		log.Printf("[Milvus] 案例索引写入失败(id=%d): %v", record.ID, err)
		return
	}
	log.Printf("[Milvus] 案例已索引(id=%d, region=%s, result=%s)", record.ID, region, record.Result)
}

// EmbedImage 调用 Flask /embed 将图片编码为 768 维 L2 归一化向量。
// bbox 非空时按异常区裁剪编码（region="crop"），否则全图（region="global"）。
func (s *DetectionService) EmbedImage(imagePath string, bbox []float64) ([]float32, string, error) {
	payload := map[string]any{"image_path": imagePath}
	if len(bbox) == 4 {
		payload["bbox"] = bbox
	}
	reqBody, _ := json.Marshal(payload)
	resp, err := s.httpClient.Post(
		s.inferenceURL+"/embed",
		"application/json",
		bytes.NewReader(reqBody),
	)
	if err != nil {
		return nil, "", fmt.Errorf("向量化服务不可用 (%s): %w", s.inferenceURL, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("向量化服务错误(%d): %s", resp.StatusCode, string(body))
	}

	var er struct {
		Embedding []float64 `json:"embedding"`
		Region    string    `json:"region"`
		Dim       int       `json:"dim"`
	}
	if err := json.Unmarshal(body, &er); err != nil {
		return nil, "", fmt.Errorf("解析向量化结果失败: %w", err)
	}
	if len(er.Embedding) == 0 {
		return nil, "", fmt.Errorf("向量化结果为空")
	}
	vec := make([]float32, len(er.Embedding))
	for i, v := range er.Embedding {
		vec[i] = float32(v)
	}
	return vec, er.Region, nil
}

// callMoEClip 调用 Python MoEClip 推理服务（真实权重，失败返回 error）
// object 仅 general 模式使用（待检物体英文名）；若首次请求失败（网络不通），
// 自动重新探测推理服务地址后重试一次
func (s *DetectionService) callMoEClip(imagePath, mode, object string) (*moeclipResult, error) {
	result, err := s.doInference(imagePath, mode, object)
	if err == nil {
		return result, nil
	}

	// 首次失败，重新探测推理服务地址后重试
	log.Printf("[MoEClip] 首次推理失败，重新探测推理服务: %v", err)
	s.probeInferenceHost()

	result, err = s.doInference(imagePath, mode, object)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// doInference 实际发送推理请求
func (s *DetectionService) doInference(imagePath, mode, object string) (*moeclipResult, error) {
	payload := map[string]string{"image_path": imagePath, "mode": mode}
	if object != "" {
		payload["object"] = object
	}
	reqBody, _ := json.Marshal(payload)
	resp, err := s.httpClient.Post(
		s.inferenceURL+"/predict",
		"application/json",
		bytes.NewReader(reqBody),
	)
	if err != nil {
		return nil, fmt.Errorf("MoEClip 推理服务不可用 (%s): %w", s.inferenceURL, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("MoEClip 推理服务错误(%d): %s", resp.StatusCode, string(body))
	}

	var result moeclipResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析 MoEClip 推理结果失败: %w", err)
	}
	if result.Result == "" {
		return nil, fmt.Errorf("MoEClip 推理结果为空: %s", string(body))
	}

	log.Printf("[MoEClip] 推理成功: %s (%s) -> %s (%.2f%%)", filepath.Base(imagePath), mode, result.Result, result.Confidence*100)
	return &result, nil
}

// BatchProcess 批量处理
func (s *DetectionService) BatchProcess(imagePaths []string, mode string, req *model.DetectionUploadRequest, userID uint, source string) *model.BatchUploadResponse {
	var results []model.DetectionResultResponse
	success := 0

	for _, path := range imagePaths {
		result, err := s.ProcessImage(path, mode, req, userID, source)
		if err == nil {
			success++
			results = append(results, *result)
		} else {
			log.Printf("[MoEClip] 批次第 %d 张检测失败: %v", success+len(results)+1, err)
		}
	}

	return &model.BatchUploadResponse{
		Total:   len(imagePaths),
		Success: success,
		Failed:  len(imagePaths) - success,
		Results: results,
	}
}

// GetResult 获取检测结果
func (s *DetectionService) GetResult(id uint) (*model.DetectionResultResponse, error) {
	row := database.DB.QueryRow(
		"SELECT "+model.DetectionRecordColumns+" FROM detection_records WHERE id = ? AND deleted_at IS NULL",
		id,
	)
	record, err := model.ScanDetectionRecord(row)
	if err != nil {
		return nil, fmt.Errorf("检测记录不存在: %d", id)
	}
	return s.ToResponse(record), nil
}

func (s *DetectionService) toResponse(r *model.DetectionRecord) *model.DetectionResultResponse {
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

// GetRecords 获取所有检测记录（从 MySQL 查询）
func (s *DetectionService) GetRecords() []*model.DetectionRecord {
	records := []*model.DetectionRecord{}
	if database.DB == nil {
		return records
	}
	rows, err := database.DB.Query(
		"SELECT " + model.DetectionRecordColumns + " FROM detection_records WHERE deleted_at IS NULL ORDER BY created_at DESC",
	)
	if err != nil {
		return records
	}
	defer rows.Close()
	for rows.Next() {
		r, err := model.ScanDetectionRecord(rows)
		if err != nil {
			continue
		}
		records = append(records, r)
	}
	return records
}

// ToResponse 将 DetectionRecord 转为响应格式
func (s *DetectionService) ToResponse(r *model.DetectionRecord) *model.DetectionResultResponse {
	return s.toResponse(r)
}

// DeleteRecord 删除指定记录
func (s *DetectionService) DeleteRecord(id uint) error {
	now := time.Now()
	if _, err := database.DB.Exec(
		"UPDATE detection_records SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL",
		now, now, id,
	); err != nil {
		return fmt.Errorf("删除记录失败: %w", err)
	}
	// 异步同步删除 Milvus 向量（失败仅记日志，不影响删除主流程）
	go func() {
		if err := milvus.DeleteByHistoryID(id); err != nil {
			log.Printf("[Milvus] 删除案例向量失败(id=%d): %v", id, err)
		}
	}()
	return nil
}

// SaveUploadedFile 保存上传的文件
func (s *DetectionService) SaveUploadedFile(data []byte, originalName string) (string, error) {
	ext := filepath.Ext(originalName)
	if ext == "" {
		ext = ".png"
	}
	filename := uuid.New().String() + ext
	savePath := filepath.Join(s.cfg.UploadDir, filename)

	if err := os.WriteFile(savePath, data, 0644); err != nil {
		return "", err
	}
	return savePath, nil
}
