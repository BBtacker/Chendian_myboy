package plugins

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// ImageVision 图像理解插件（质检助手模式启用）。
// 注册工具 analyze_result_image：读取检测记录对应的 MoEClip 标注结果图，解析图像尺寸与格式，
// 并结合库中检测上下文（结果、缺陷类型、置信度、缺陷面积、区域坐标）输出对该图的综合理解，
// 供模型回答"这张图是什么/检出什么/怎么看这个缺陷"等与图像相关的问题。
type ImageVision struct{}

func (p ImageVision) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "image-vision",
		Version:     "0.1.0",
		Description: "图像理解：提供 analyze_result_image 工具，读取检测标注图解析尺寸/格式，并结合缺陷上下文(类型/置信度/面积/区域)给出综合图像理解。",
		Requires:    []string{"core-chat"},
	}
}

func (p ImageVision) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "analyze_result_image",
		Description: "按检测记录 ID 解析其 MoEClip 标注结果图：返回图像尺寸(宽×高)、宽高比、文件大小、格式，以及已检出的缺陷类型、" +
			"置信度、缺陷面积占比和缺陷区域数量，形成对该图像的量化理解。当用户询问某条检测结果图「图上是什么/检出什么问题/怎么看」时调用；" +
			"图像信息来自工具真实读取，不得凭空描述图像内容。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"record_id":{"type":"integer","description":"检测记录 ID（必填）"}},
			"required":["record_id"]
		}`),
	}, imageVisionExecutor)
	return nil
}

func (p ImageVision) Start(ctx *agent.PluginContext) error { return nil }
func (p ImageVision) Stop(ctx *agent.PluginContext) error  { return nil }

// SystemPrompt 引导模型：图像相关问题须调用工具。
func (p ImageVision) SystemPrompt(recordID uint) string {
	return "当用户询问某条检测示意图的内容、检出问题或如何判读时，请调用 analyze_result_image 工具获取真实图像信息后再作答。"
}

// imageMeta 图像基础信息。
type imageMeta struct {
	Width    int64  `json:"width"`
	Height   int64  `json:"height"`
	Format   string `json:"format"`
	FileSize int64  `json:"file_size"`
	Path     string `json:"local_path"`
}

// loadImageMeta 读取图像尺寸/格式/大小。
func loadImageMeta(local string) (imageMeta, error) {
	f, err := os.Open(local)
	if err != nil {
		return imageMeta{}, err
	}
	defer f.Close()
	var meta imageMeta
	cfg, format, err := image.DecodeConfig(f)
	if err == nil {
		meta.Width = int64(cfg.Width)
		meta.Height = int64(cfg.Height)
		meta.Format = format
	} else {
		// 解码失败也能给出文件大小，便于排查
		meta.Format = "unknown"
	}
	if fi, err := f.Stat(); err == nil {
		meta.FileSize = fi.Size()
	}
	meta.Path = local
	return meta, nil
}

// parseDefectRegions 解析缺陷区域 JSON（格式不固定时容错，返回条数）。
func parseDefectRegions(raw string) (regions []map[string]any, parsed bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	// 顶层可能是数组或对象
	if err := json.Unmarshal([]byte(raw), &regions); err == nil {
		return regions, true
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err == nil {
		if list, ok := obj["regions"].([]any); ok {
			for _, it := range list {
				if m, ok := it.(map[string]any); ok {
					regions = append(regions, m)
				}
			}
			return regions, true
		}
	}
	return nil, false
}

// imageVisionExecutor 工具执行：查记录 → 解析图像 → 结合缺陷上下文输出理解。
func imageVisionExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		RecordID uint `json:"record_id"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if req.RecordID == 0 {
		return map[string]any{"ok": false, "message": "缺少 record_id"}, nil
	}
	if tctx.DB == nil {
		return map[string]any{"ok": false, "message": "数据库未连接"}, nil
	}
	var rec model.DetectionRecord
	if err := tctx.DB.First(&rec, req.RecordID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return map[string]any{"ok": false, "message": fmt.Sprintf("未找到检测记录 %d", req.RecordID)}, nil
		}
		return nil, err
	}

	// 解析标注图
	imageInfo := map[string]any{"found": false}
	storedPath := rec.ResultImagePath
	if storedPath == "" {
		storedPath = rec.ImagePath
	}
	if storedPath != "" {
		local := storagePathToLocal(storedPath)
		meta, err := loadImageMeta(local)
		if err != nil {
			imageInfo = map[string]any{"found": false, "stored_path": storedPath, "error": err.Error()}
		} else {
			aspect := "N/A"
			if meta.Height > 0 {
				aspect = fmt.Sprintf("%.2f:1", float64(meta.Width)/float64(meta.Height))
			}
			imageInfo = map[string]any{
				"found": true, "width": meta.Width, "height": meta.Height,
				"aspect": aspect, "file_size": meta.FileSize, "local_path": meta.Path, "format": meta.Format,
			}
		}
	}

	// 缺陷区域
	regions, parsedRegions := parseDefectRegions(rec.DefectRegions)
	regionCount := len(regions)
	if !parsedRegions {
		regionCount = 0
	}

	return map[string]any{
		"ok":                    true,
		"record_id":             rec.ID,
		"result":                rec.Result,
		"defect_type":           defectTypeCN(rec.DefectType),
		"confidence_pct":        roundPct(rec.Confidence * 100),
		"defect_area_pct":       roundPct(rec.DefectArea),
		"defect_region_count":   regionCount,
		"defect_regions_parsed": parsedRegions,
		"image":                 imageInfo,
		"description":           rec.Description,
	}, nil
}
