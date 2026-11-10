package plugins

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// QualityReport 质检报告生成插件（质检助手模式启用）。
// 注册工具 generate_report：按检测记录生成结构化质检报告（含报告编号、检测信息、
// 判定结论、缺陷明细、质量建议），供模型向用户呈现可打印/可存档的质检报告。
type QualityReport struct{}

func (p QualityReport) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "quality-report",
		Version:     "0.2.0",
		Description: "质检报告：提供 generate_report（结构化质检报告）与 export_report（导出 .docx/.xlsx/.md 下载文件）两个工具，按检测记录生成检测信息、判定结论、缺陷明细与质量建议。",
		Requires:    []string{"core-chat"},
	}
}

func (p QualityReport) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "generate_report",
		Description: "按检测记录 ID 生成该检测记录的结构化质检报告：报告编号、检测信息（检测模式/刀片编号/时间）、" +
			"判定结论（合格/不合格）、缺陷类型、置信度、缺陷面积占比、检测描述与质量改进建议，并给出质量评分。" +
			"当用户要求「出具/生成质检报告」或需要一份完整检测结论文书时调用；不得在没有工具结果时编造报告内容。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"record_id":{"type":"integer","description":"检测记录 ID"},
				"include_suggestion":{"type":"boolean","description":"是否附带质量改进建议（默认 true）"}
			},
			"required":["record_id"]
		}`),
	}, qualityReportExecutor)

	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "export_report",
		Description: "按检测记录 ID 生成可下载的质检报告文件并返回下载链接。format 支持 docx（Word，默认）、xlsx（Excel）与 md（Markdown）。" +
			"当用户要求「把质检报告导出/下载为 Word、Excel 或 PDF 文件」时调用；需要 PDF 时可先导出 docx 再在前端用浏览器打印为 PDF。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"record_id":{"type":"integer","description":"检测记录 ID"},
					"format":{"type":"string","enum":["docx","xlsx","md"],"description":"导出格式：docx(Word，默认) / xlsx(Excel) / md"},
				"include_suggestion":{"type":"boolean","description":"是否附带质量改进建议（默认 true）"}
			},
			"required":["record_id"]
		}`),
	}, exportReportExecutor)
	return nil
}

func (p QualityReport) Start(ctx *agent.PluginContext) error { return nil }
func (p QualityReport) Stop(ctx *agent.PluginContext) error  { return nil }

// SystemPrompt 引导模型：生成报告须调用工具取真实数据。
func (p QualityReport) SystemPrompt(recordID uint) string {
	return "当用户要求出具/生成质检报告时，请调用 generate_report 工具获取该记录的完整检测结论后再呈现，切勿凭空编造报告内容。"
}

// reportSuggestion 依据缺陷类型给出一条质量改进建议。
func reportSuggestion(rec *model.DetectionRecord) string {
	switch rec.DefectType {
	case model.DefectScratch:
		return "建议排查来料与转运环节的机械划伤来源，加强防划伤隔垫与转运规范。"
	case model.DefectPeeling:
		return "建议核查基材前处理（脱脂/除锈/喷砂）与喷涂工艺参数，必要时调整涂层厚度与固化曲线。"
	case model.DefectBubble:
		return "建议控制喷漆/烘烤过程中的温湿度与排气，检查基材表面含水/油污，降低气泡倾向。"
	case model.DefectCrack:
		return "建议核查涂层厚度均匀性、固化速率与基材热膨胀匹配，必要时增加应力释放工艺。"
	case model.DefectStain, model.DefectUneven:
		return "建议优化喷涂均匀性与环境洁净度，加强完工检查，防止局部流挂、色差与污染。"
	default:
		return "建议按涂层工艺规范复核全线参数，并扩大抽检频次以闭环质量问题。"
	}
}

// reportQualityScore 依据结果与置信度给出 0-100 质量评分。
func reportQualityScore(rec *model.DetectionRecord) int {
	if rec.Result == "ok" {
		return 98
	}
	score := int(rec.Confidence * 50) // 置信度部分，最高 50
	if rec.DefectArea <= 5 {
		score += 40
	} else if rec.DefectArea <= 15 {
		score += 30
	} else if rec.DefectArea <= 30 {
		score += 20
	} else {
		score += 10
	}
	if score > 60 {
		score = 60
	}
	return score
}

// qualityReportExecutor 工具执行：查记录 → 生成结构化报告。
func qualityReportExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		RecordID          uint `json:"record_id"`
		IncludeSuggestion bool `json:"include_suggestion"`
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

	report := buildReport(&rec, req.IncludeSuggestion)
	return map[string]any{
		"ok":              true,
		"record_id":       rec.ID,
		"report_no":       report.ReportNo,
		"verdict":         report.Verdict,
		"verdict_cn":      report.VerdictCN,
		"quality_score":   report.QualityScore,
		"blade_type":      report.BladeType,
		"blade_id":        report.BladeID,
		"detected_at":     report.DetectedAt,
		"report_markdown": report.Markdown,
	}, nil
}

// qcReport 结构化质检报告数据。
type qcReport struct {
	ReportNo     string
	Verdict      string
	VerdictCN    string
	QualityScore int
	BladeType    string
	BladeID      string
	DetectedAt   string
	Markdown     string
}

// buildReport 依据检测记录生成结构化报告数据与 Markdown 文本。
func buildReport(rec *model.DetectionRecord, includeSuggestion bool) *qcReport {
	reportNo := fmt.Sprintf("BCDD-QR-%04d", rec.ID)
	verdictCN := "合格(OK)"
	verdict := "ok"
	if rec.Result == "ng" {
		verdictCN = "不合格(NG)"
		verdict = "ng"
	}
	score := reportQualityScore(rec)

	var b strings.Builder
	fmt.Fprintf(&b, "# 质检报告\n")
	fmt.Fprintf(&b, "- 报告编号：%s\n", reportNo)
	fmt.Fprintf(&b, "- 检测时间：%s\n", rec.CreatedAt.Format("2006-01-02 15:04:05"))
	if rec.BladeType != "" {
		fmt.Fprintf(&b, "- 刀片类型：%s\n", rec.BladeType)
	}
	if rec.BladeID != "" {
		fmt.Fprintf(&b, "- 刀片编号：%s\n", rec.BladeID)
	}
	fmt.Fprintf(&b, "- 判定结论：**%s**\n", verdictCN)
	fmt.Fprintf(&b, "- 质量评分：%d / 100\n", score)
	fmt.Fprintf(&b, "\n## 缺陷明细\n")
	if rec.Result == "ng" {
		fmt.Fprintf(&b, "- 缺陷类型：%s\n", defectTypeCN(rec.DefectType))
		fmt.Fprintf(&b, "- 置信度：%.2f%%\n", rec.Confidence*100)
		fmt.Fprintf(&b, "- 缺陷面积占比：%.2f%%\n", rec.DefectArea)
	} else {
		fmt.Fprintf(&b, "- 未检出明显缺陷。\n")
	}
	if desc := strings.TrimSpace(rec.Description); desc != "" {
		fmt.Fprintf(&b, "- 检测描述：%s\n", desc)
	}
	if includeSuggestion {
		fmt.Fprintf(&b, "\n## 质量建议\n")
		if rec.Result == "ng" {
			fmt.Fprintf(&b, "%s\n", reportSuggestion(rec))
		} else {
			fmt.Fprintf(&b, "当前产品判定合格，建议保持现有工艺并适时开展巡检确认。\n")
		}
	}

	return &qcReport{
		ReportNo:     reportNo,
		Verdict:      verdict,
		VerdictCN:    verdictCN,
		QualityScore: score,
		BladeType:    rec.BladeType,
		BladeID:      rec.BladeID,
		DetectedAt:   rec.CreatedAt.Format(time.RFC3339),
		Markdown:     b.String(),
	}
}
