package plugins

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// SopGuard 合规守门插件（质检助手模式启用）。
// 注册工具 check_compliance：将检测记录与预置质量管理 SOP（标准作业程序）规则逐条比对，
// 输出每条合规项的状态(PASS/WARN/FAIL)与总体判定，防止"带病放行"或"表单不完整"。
type SopGuard struct{}

func (p SopGuard) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "sop-guard",
		Version:     "0.1.0",
		Description: "合规守门：提供 check_compliance 工具，对照质量管理 SOP 校验检测记录的关键项（结果、置信度、面积、表单完整性），输出逐条合规状态。",
		Requires:    []string{"core-chat"},
	}
}

func (p SopGuard) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "check_compliance",
		Description: "对照质量管理 SOP 校验检测记录是否合规放行：检查检测结果完整性、NG 记录置信度门槛、" +
			"缺陷面积超限、刀片信息(类型/编号)是否齐备、是否已有标注结果图等，逐条输出 PASS/WARN/FAIL 与总体结论。" +
			"action 可选值为 check(默认，执行合规校验) 或 gate(额外返回是否允许放行的守门裁定)。" +
			"当用户询问「该记录是否合规/能否放行/是否达标」时调用。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"record_id":{"type":"integer","description":"检测记录 ID（必填）"},
				"confidence_threshold":{"type":"number","description":"NG 置信度下限，默认 0.70"},
				"area_threshold":{"type":"number","description":"缺陷面积占比预警上限%，默认 20"},
				"action":{"type":"string","enum":["check","gate"],"description":"check=仅校验，gate=额外返回放行裁定（默认 check）"}
			},
			"required":["record_id"]
		}`),
	}, sopGuardExecutor)
	return nil
}

func (p SopGuard) Start(ctx *agent.PluginContext) error { return nil }
func (p SopGuard) Stop(ctx *agent.PluginContext) error  { return nil }

// SystemPrompt 引导模型：涉及合规/放行判定须调用工具。
func (p SopGuard) SystemPrompt(recordID uint) string {
	return "当用户询问某条检测记录是否合规、是否达标或能否放行时，请调用 check_compliance 工具按 SOP 逐条校验后再下结论，切勿凭主观判断放行。"
}

// complianceItem 单条合规校验项。
type complianceItem struct {
	Rule   string `json:"rule"`
	Status string `json:"status"` // PASS / WARN / FAIL
	Detail string `json:"detail"`
}

// sopGuardExecutor 工具执行：查记录 → 逐条校验 → 汇总。
func sopGuardExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		RecordID            uint    `json:"record_id"`
		ConfidenceThreshold float64 `json:"confidence_threshold"`
		AreaThreshold       float64 `json:"area_threshold"`
		Action              string  `json:"action"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if req.RecordID == 0 {
		return map[string]any{"ok": false, "message": "缺少 record_id"}, nil
	}
	if req.ConfidenceThreshold == 0 {
		req.ConfidenceThreshold = 0.70
	}
	if req.AreaThreshold == 0 {
		req.AreaThreshold = 20
	}
	if req.Action == "" {
		req.Action = "check"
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

	items := make([]complianceItem, 0, 5)

	// R1 检测结果完整性
	switch rec.Result {
	case "ok", "ng":
		items = append(items, complianceItem{"R1 检测结果完整性", "PASS", "结果值合法：" + rec.Result})
	default:
		items = append(items, complianceItem{"R1 检测结果完整性", "FAIL", "结果值缺失或非法：" + rec.Result})
	}

	// R2 NG 记录置信度门槛
	if rec.Result == "ng" {
		conf := rec.Confidence
		status, detail := "PASS", fmt.Sprintf("置信度 %.2f%% 达门槛(≥%.0f%%)", conf*100, req.ConfidenceThreshold*100)
		if conf < req.ConfidenceThreshold {
			status = "FAIL"
		}
		items = append(items, complianceItem{"R2 NG 置信度门槛", status, detail})
	}

	// R3 缺陷面积预警
	if rec.Result == "ng" {
		status, detail := "PASS", fmt.Sprintf("缺陷面积 %.2f%% 在限值内", rec.DefectArea)
		if rec.DefectArea > req.AreaThreshold {
			status = "WARN"
			detail = fmt.Sprintf("缺陷面积 %.2f%% 超过预警上限 %.0f%%，需升级评审", rec.DefectArea, req.AreaThreshold)
		}
		items = append(items, complianceItem{"R3 缺陷面积预警", status, detail})
	}

	// R4 表单信息完整性
	missing := []string{}
	if strings.TrimSpace(rec.BladeType) == "" {
		missing = append(missing, "刀片类型")
	}
	if strings.TrimSpace(rec.BladeID) == "" {
		missing = append(missing, "刀片编号")
	}
	status, detail := "PASS", "刀片类型/编号信息完整"
	if len(missing) > 0 {
		status = "WARN"
		detail = "缺少：" + strings.Join(missing, "、")
	}
	items = append(items, complianceItem{"R4 表单信息完整性", status, detail})

	// R5 标注结果图归档
	status, detail = "PASS", "已归档 MoEClip 标注结果图"
	if strings.TrimSpace(rec.ResultImagePath) == "" {
		status = "FAIL"
		detail = "未归档标注结果图"
	}
	items = append(items, complianceItem{"R5 标注结果图归档", status, detail})

	// 汇总
	counts := map[string]int{"PASS": 0, "WARN": 0, "FAIL": 0}
	for _, it := range items {
		counts[it.Status]++
	}
	overall := "合规"
	if counts["FAIL"] > 0 {
		overall = "不合规"
	} else if counts["WARN"] > 0 {
		overall = "合规(存在风险项)"
	}
	waitPass := counts["FAIL"] == 0

	res := map[string]any{
		"ok":         true,
		"record_id":  rec.ID,
		"overall":    overall,
		"overall_cn": overall,
		"checks":     items,
		"summary":    fmt.Sprintf("通过 %d 项，警告 %d 项，不通过 %d 项", counts["PASS"], counts["WARN"], counts["FAIL"]),
	}
	if req.Action == "gate" {
		res["release_allowed"] = waitPass
		res["release_verdict"] = "允许放行"
		if !waitPass {
			res["release_verdict"] = "禁止放行，需返工/复检"
		}
	}
	return res, nil
}
