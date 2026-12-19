package plugins

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// DetectionStats 检测统计插件（质检助手模式启用）。
// 注册工具 query_detection_stats：按时间范围统计检测总量、OK/NG 数量、合格率与缺陷分布，
// 供模型回答"整体/今日检测情况""合格率""有哪些缺陷类型"等问题。
// 演示自研插件的完整流程：写插件 → 注册 → 重编译 → 库中挂到激活模式 → 运行时即时启用。
type DetectionStats struct{}

func (p DetectionStats) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "detection-stats",
		Version:     "0.1.0",
		Description: "检测统计：提供 query_detection_stats 工具，按时间范围返回检测总量、OK/NG、合格率与缺陷类型分布，支持质检数据问答。",
		Requires:    []string{"core-chat"},
	}
}

func (p DetectionStats) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "query_detection_stats",
		Description: "按时间范围查询检测统计数据（检测总量、OK 数、NG 数、合格率、缺陷类型分布）。" +
			"当用户询问总体/今日/近几天的检测情况、合格率、NG 数或缺陷类型分布时调用；不要编造未查询到的统计数值。" +
			"入参 scope 取值为 today（今天）或 all（全部），可选 days 表示最近 N 天；未传则默认 today。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"scope":{"type":"string","enum":["today","all"],"description":"统计范围：today=今天，all=全部"},
				"days":{"type":"integer","description":"最近 N 天（可选，>0 时覆盖 scope）"}
			}
		}`),
	}, detectionStatsExecutor)
	return nil
}

func (p DetectionStats) Start(ctx *agent.PluginContext) error { return nil }
func (p DetectionStats) Stop(ctx *agent.PluginContext) error  { return nil }

// SystemPrompt 引导模型：涉及统计口径的问题优先调用工具，不得自行杜撰数字。
func (p DetectionStats) SystemPrompt(recordID uint) string {
	return "当用户询问检测统计（总量、OK/NG、合格率、缺陷类型分布等）时，请先调用 query_detection_stats 工具获取真实数据再作答，切勿编造统计值。"
}

// distributionRow 缺陷类型聚合行。
type distributionRow struct {
	Type string
	Cnt  int64
}

// detectionStatsExecutor 工具执行：按范围聚合检测记录统计。
func detectionStatsExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Scope string `json:"scope"`
		Days  int    `json:"days"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &req); err != nil {
			return nil, fmt.Errorf("参数解析失败: %w", err)
		}
	}
	if tctx.DB == nil {
		return map[string]any{"ok": false, "message": "数据库未连接"}, nil
	}

	// 时间范围
	from := time.Time{}
	switch {
	case req.Days > 0:
		from = time.Now().AddDate(0, 0, -req.Days)
	case req.Scope == "all":
		from = time.Time{}
	default:
		now := time.Now()
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()) // 今日 00:00
	}

	where := "deleted_at IS NULL"
	whereArgs := []any{}
	if !from.IsZero() {
		where += " AND created_at >= ?"
		whereArgs = append(whereArgs, from)
	}
	withArg := func(extra ...any) []any {
		out := make([]any, 0, len(whereArgs)+len(extra))
		out = append(out, whereArgs...)
		out = append(out, extra...)
		return out
	}

	// 口径描述
	scopeLabel := "全部"
	if from.IsZero() {
		scopeLabel = "全部"
	} else if req.Days > 0 {
		scopeLabel = fmt.Sprintf("最近 %d 天", req.Days)
	} else {
		scopeLabel = "今天"
	}

	var total, okCnt, ngCnt int64
	if err := tctx.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE "+where, whereArgs...).Scan(&total); err != nil {
		return nil, err
	}
	_ = tctx.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE "+where+" AND result = ?", withArg("ok")...).Scan(&okCnt)
	_ = tctx.DB.QueryRow("SELECT COUNT(*) FROM detection_records WHERE "+where+" AND result = ?", withArg("ng")...).Scan(&ngCnt)

	// 缺陷类型分布
	rows, err := tctx.DB.Query(
		"SELECT defect_type, COUNT(*) AS cnt FROM detection_records WHERE "+where+" AND result = ? AND defect_type IS NOT NULL AND defect_type != '' GROUP BY defect_type",
		withArg("ng")...,
	)
	if err != nil {
		return nil, err
	}
	distribution := map[string]int64{}
	for rows.Next() {
		var typ sql.NullString
		var cnt int64
		if err := rows.Scan(&typ, &cnt); err != nil {
			continue
		}
		distribution[defectTypeCN(model.DefectType(typ.String))] = cnt
	}
	rows.Close()

	ngRate := 0.0
	okRate := 0.0
	if total > 0 {
		ngRate = float64(ngCnt) / float64(total) * 100
		okRate = 100 - ngRate
	}
	if total == 0 {
		return map[string]any{
			"ok": true, "scope": scopeLabel, "total": int64(0),
			"message": "该时间范围内暂无检测记录",
		}, nil
	}

	return map[string]any{
		"ok":           true,
		"scope":        scopeLabel,
		"total":        total,
		"ok_count":     okCnt,
		"ng_count":     ngCnt,
		"ok_rate":      roundPct(okRate),
		"ng_rate":      roundPct(ngRate),
		"distribution": distribution,
	}, nil
}

// roundPct 保留 2 位小数的百分比值。
func roundPct(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
