package agent

import (
	"log"
	"time"
)

// Token 用量统计：每轮 TurnLoop / 无人值守运行的 prompt/completion tokens 落库
// agent_token_usages，供智能体管理页展示消耗曲线，防止定时任务失控烧钱。

// recordTokenUsage 落一行 token 用量（总消耗为 0 时跳过；失败仅记日志）。
func (k *AgentKernel) recordTokenUsage(userID, sessionID uint, kind string, prompt, completion int) {
	if k.db == nil || (prompt <= 0 && completion <= 0) {
		return
	}
	modelName := ""
	if k.cfg != nil {
		modelName = k.cfg.LLMModel
	}
	if _, err := k.db.Exec(
		"INSERT INTO agent_token_usages (user_id, session_id, kind, model, prompt_tokens, completion_tokens, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		userID, sessionID, kind, modelName, prompt, completion, time.Now(),
	); err != nil {
		log.Printf("[Usage] token 用量落库失败: %v", err)
	}
}

// DailyUsageRow 单日用量聚合。
type DailyUsageRow struct {
	Date             string `json:"date"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Turns            int64  `json:"turns"`
}

// DailyTokenUsage 最近 days 天按日聚合的 token 消耗（含 chat 与 task）。
func (k *AgentKernel) DailyTokenUsage(userID uint, days int) []DailyUsageRow {
	if k.db == nil {
		return nil
	}
	if days <= 0 || days > 90 {
		days = 14
	}
	since := time.Now().AddDate(0, 0, -days+1).Format("2006-01-02") + " 00:00:00"
	rows, err := k.db.Query(`
		SELECT DATE_FORMAT(created_at, '%Y-%m-%d') AS date,
		       COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
		       COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
		       COUNT(*) AS turns
		FROM agent_token_usages
		WHERE user_id = ? AND created_at >= ?
		GROUP BY DATE_FORMAT(created_at, '%Y-%m-%d')
		ORDER BY date ASC`,
		userID, since)
	if err != nil {
		log.Printf("[Usage] 日聚合查询失败: %v", err)
		return nil
	}
	defer rows.Close()
	out := []DailyUsageRow{}
	for rows.Next() {
		var r DailyUsageRow
		if err := rows.Scan(&r.Date, &r.PromptTokens, &r.CompletionTokens, &r.Turns); err != nil {
			log.Printf("[Usage] 日聚合扫描失败: %v", err)
			continue
		}
		out = append(out, r)
	}
	return out
}