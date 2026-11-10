package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
)

// DetectionRun 检测执行插件（detection-run）。
// 让智能体从"只读分析者"升级为"操作员"：可发起一次真实缺陷检测
// （调用 MoEClip 推理服务 → 结果落库为新检测记录 → 摘要回喂给模型解读）。
// 图片来源三选一：本轮对话附带图片（默认）、已有检测记录 ID（复用原图重检）、
// uploads 目录中的文件名。执行会消耗推理资源并产生新记录，标记为需人工批准（HITL）。
type DetectionRun struct {
	svc       *service.DetectionService
	uploadDir string // Init 时从内核配置注入
}

// NewDetectionRun 注入检测服务构造插件。
func NewDetectionRun(svc *service.DetectionService) *DetectionRun {
	return &DetectionRun{svc: svc}
}

func (p *DetectionRun) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "detection-run",
		Version:     "0.1.0",
		Description: "检测执行：智能体可调用 MoEClip 推理服务对指定图片发起一次真实缺陷检测，结果自动落库为新检测记录并回传摘要。支持黑色/黄色数控刀片检测与通用物体检测。",
		Requires:    []string{"core-chat"},
	}
}

func (p *DetectionRun) Init(ctx *agent.PluginContext) error {
	// 注入上传目录（按文件名解析图片来源用）
	if ctx.Kernel != nil {
		p.uploadDir = ctx.Kernel.UploadDir()
	}
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:          "run_detection",
		NeedsApproval: true, // 产生新检测记录并消耗推理资源，需用户批准
		Description: "对一张图片发起真实缺陷检测（MoEClip 推理），结果落库为新检测记录并返回摘要（结果/缺陷类型/置信度/结果图 URL）。" +
			"image 留空时使用用户本轮对话附带的图片；传数字表示复用该检测记录 ID 的原图重检；否则视为 uploads 目录中的文件名。" +
			"blade_type: black=黑色刀片 / yellow=黄色刀片 / general=通用物体（此时 object 必填，为待检物体英文名，如 bottle、capsule，支持 MVTec AD 八类）。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"image":{"type":"string","description":"检测图片：留空=对话附带图片；数字=已有检测记录ID；否则为 uploads 目录中的文件名"},
				"blade_type":{"type":"string","enum":["black","yellow","general"],"description":"检测模式，默认 black"},
				"object":{"type":"string","description":"general 模式必填：待检物体英文名（如 bottle、capsule，支持 MVTec AD 八类）"},
				"blade_id":{"type":"string","description":"可选：刀片编号（仅刀片模式）"}
			},
			"required":[]
		}`),
	}, p.runDetectionExecutor)
	return nil
}

func (p *DetectionRun) Start(ctx *agent.PluginContext) error { return nil }
func (p *DetectionRun) Stop(ctx *agent.PluginContext) error  { return nil }

// ApprovalKey 授权键按 "run_detection:<图片来源>:<模式>" 精确匹配，
// 防止批准检测 A 图却执行检测 B 图。
func (p *DetectionRun) ApprovalKey(name string, args json.RawMessage) (key, human string) {
	var req struct {
		Image     string `json:"image"`
		BladeType string `json:"blade_type"`
		Object    string `json:"object"`
	}
	_ = json.Unmarshal(args, &req)
	mode := normalizeDetectionMode(req.BladeType)
	src := strings.TrimSpace(req.Image)
	if src == "" {
		src = "<对话附带图片>"
	}
	human = fmt.Sprintf("检测 %s（模式: %s", src, mode)
	if mode == "general" && strings.TrimSpace(req.Object) != "" {
		human += "，物体: " + strings.TrimSpace(req.Object)
	}
	human += "）"
	return name + ":" + src + ":" + mode, human
}

// normalizeDetectionMode 与 Web 端 resolveMode 对齐的模式归一化。
func normalizeDetectionMode(bladeType string) string {
	switch strings.ToLower(strings.TrimSpace(bladeType)) {
	case "yellow", "black", "general":
		return strings.ToLower(strings.TrimSpace(bladeType))
	}
	bt := strings.ToLower(bladeType)
	if strings.Contains(bt, "general") || strings.Contains(bt, "visa") || strings.Contains(bt, "通用") {
		return "general"
	}
	if strings.Contains(bt, "yellow") || strings.Contains(bt, "黄") {
		return "yellow"
	}
	return "black"
}

// runDetectionExecutor 执行检测：解析图片来源 → 调 ProcessImage（推理+落库+Milvus 索引）→ 返回摘要。
func (p *DetectionRun) runDetectionExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	if p.svc == nil {
		return map[string]any{"ok": false, "error": "检测服务不可用"}, nil
	}
	var req struct {
		Image     string `json:"image"`
		BladeType string `json:"blade_type"`
		Object    string `json:"object"`
		BladeID   string `json:"blade_id"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}

	imagePath, srcDesc, err := p.resolveImage(tctx, req.Image)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}

	mode := normalizeDetectionMode(req.BladeType)
	object := strings.TrimSpace(req.Object)
	if mode == "general" && object == "" {
		return map[string]any{"ok": false, "error": "general 通用物体模式必须提供 object（待检物体英文名，如 bottle、capsule）"}, nil
	}
	if mode != "general" {
		object = "" // 刀片模式不传 object
	}

	resp, err := p.svc.ProcessImage(imagePath, mode, &model.DetectionUploadRequest{
		BladeType: req.BladeType,
		BladeID:   strings.TrimSpace(req.BladeID),
		Object:    object,
	}, tctx.UserID, "agent")
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("检测执行失败: %v", err)}, nil
	}
	return map[string]any{
		"ok":           true,
		"source":       srcDesc,
		"record_id":    resp.ID,
		"result":       resp.Result,
		"defect_type":  resp.DefectType,
		"confidence":   resp.Confidence,
		"defect_area":  resp.DefectArea,
		"description":  resp.Description,
		"image_url":    resp.ImageURL,
		"result_image": resp.ResultImageURL,
		"created_at":   resp.CreatedAt,
	}, nil
}

// resolveImage 按优先级解析检测图片来源，返回（绝对路径, 来源描述, error）：
//  1. 留空 → 本轮对话附带的图片（uploads 落盘路径）
//  2. 纯数字 → 已有检测记录 ID，复用其原图
//  3. 其他 → uploads 目录中的文件名（仅取 basename，防路径穿越）
func (p *DetectionRun) resolveImage(tctx *agent.ToolContext, image string) (string, string, error) {
	src := strings.TrimSpace(image)
	if src == "" {
		if len(tctx.Images) == 0 {
			return "", "", fmt.Errorf("未指定检测图片：请在对话中附带图片，或传 image 参数（检测记录ID / uploads 文件名）")
		}
		return tctx.Images[0], "对话附带图片", nil
	}
	if id, err := strconv.ParseUint(src, 10, 64); err == nil && id > 0 && tctx.DB != nil {
		var rec model.DetectionRecord
		if err := tctx.DB.First(&rec, id).Error; err != nil {
			return "", "", fmt.Errorf("检测记录 #%d 不存在", id)
		}
		if _, err := os.Stat(rec.ImagePath); err != nil {
			return "", "", fmt.Errorf("检测记录 #%d 的原图文件已不存在", id)
		}
		return rec.ImagePath, fmt.Sprintf("已有检测记录 #%d 原图", id), nil
	}
	// 文件名模式：仅允许 basename，杜绝路径穿越
	if p.uploadDir == "" {
		return "", "", fmt.Errorf("上传目录未配置，无法按文件名解析图片")
	}
	name := filepath.Base(src)
	abs := filepath.Join(p.uploadDir, name)
	if _, err := os.Stat(abs); err != nil {
		return "", "", fmt.Errorf("uploads 中不存在文件 %q；可传已有检测记录 ID 或在对话中附带图片", name)
	}
	return abs, "uploads 文件 " + name, nil
}
