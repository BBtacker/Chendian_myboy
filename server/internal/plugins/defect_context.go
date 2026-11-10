package plugins

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// DefectContext 缺陷上下文插件（质检助手模式启用）。
// 注册工具 get_defect_context：按检测记录 ID 拉取结构化上下文，供模型追问缺陷成因/影响/处置。
type DefectContext struct{}

func (p DefectContext) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "defect-context",
		Version:     "0.1.0",
		Description: "缺陷上下文：提供 get_defect_context 工具，按检测记录拉取结构化背景，供质检助手开展缺陷成因/处置问答。",
		Requires:    []string{"core-chat"},
	}
}

func (p DefectContext) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().RegisterWithInfo(p.Info().Name, agent.Tool{
		Name: "get_defect_context",
		Description: "按检测记录 ID 获取该检测记录的结构化上下文（检测结果、缺陷类型、置信度、缺陷面积、检测模式、检测描述）。" +
			"当用户询问某个检测记录的具体缺陷成因、影响或处置建议时调用；不要编造尚未获取的检测数据。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"record_id":{"type":"integer","description":"检测记录 ID"}},
			"required":["record_id"]
		}`),
	}, defectContextExecutor)
	return nil
}

func (p DefectContext) Start(ctx *agent.PluginContext) error { return nil }
func (p DefectContext) Stop(ctx *agent.PluginContext) error  { return nil }

// SystemPrompt 当绑定记录时，提示模型先用工具拉取完整上下文，避免直接编造。
func (p DefectContext) SystemPrompt(recordID uint) string {
	if recordID != 0 {
		return fmt.Sprintf("当前已绑定检测记录 ID=%d。若用户询问该记录的缺陷成因/影响/处置，请先调用 get_defect_context 工具获取完整上下文再作答，不得编造检测数据。", recordID)
	}
	return ""
}

// defectContextExecutor 工具执行：查库 → 结构化文本。
func defectContextExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var p struct {
		RecordID uint `json:"record_id"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if tctx.DB == nil {
		return map[string]any{"found": false, "message": "数据库未连接"}, nil
	}
	var rec model.DetectionRecord
	if err := tctx.DB.First(&rec, p.RecordID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return map[string]any{"found": false, "message": fmt.Sprintf("未找到检测记录 %d", p.RecordID)}, nil
		}
		return nil, err
	}
	return map[string]any{
		"found":     true,
		"record_id": rec.ID,
		"context":   buildDefectContextText(&rec),
	}, nil
}

// buildDefectContextText 将检测记录转为结构化文本上下文。
func buildDefectContextText(record *model.DetectionRecord) string {
	resultLabel := "正常(ok)"
	if record.Result == "ng" {
		resultLabel = "异常(ng)"
	}
	var b strings.Builder
	b.WriteString("- 检测结果：")
	b.WriteString(resultLabel)
	b.WriteString("\n")
	fmt.Fprintf(&b, "- 缺陷类型：%s\n", defectTypeCN(record.DefectType))
	fmt.Fprintf(&b, "- 置信度：%.2f%%\n", record.Confidence*100)
	fmt.Fprintf(&b, "- 缺陷面积占比：%.2f%%\n", record.DefectArea)
	if record.BladeType != "" {
		fmt.Fprintf(&b, "- 检测模式：%s\n", record.BladeType)
	}
	if record.BladeID != "" {
		fmt.Fprintf(&b, "- 刀片编号：%s\n", record.BladeID)
	}
	if desc := strings.TrimSpace(record.Description); desc != "" {
		if len(desc) > 400 {
			desc = desc[:400] + "…"
		}
		fmt.Fprintf(&b, "- 检测描述：%s\n", desc)
	}
	return b.String()
}

// defectTypeCN 缺陷类型中文化。
func defectTypeCN(t model.DefectType) string {
	switch t {
	case model.DefectNormal:
		return "正常"
	case model.DefectScratch:
		return "划痕"
	case model.DefectPeeling:
		return "材料剥落"
	case model.DefectBubble:
		return "气泡"
	case model.DefectCrack:
		return "裂纹"
	case model.DefectStain:
		return "污渍/斑点"
	case model.DefectUneven:
		return "表面不均"
	case model.DefectYellow:
		return "变色"
	default:
		if t == "" {
			return "未知"
		}
		return string(t)
	}
}
