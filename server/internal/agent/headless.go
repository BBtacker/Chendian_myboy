package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// 无人值守运行参数
const (
	headlessTimeout = 5 * time.Minute // 单次定时任务最长运行时间
)

// RunHeadless 无人值守执行一轮任务（供定时调度器调用，与 SSE 版 TurnLoop 的差异）：
//   - 不读写用户会话历史（不污染 agent_conversations 的对话上下文）；
//   - 工具模式（tools schema）先按白名单过滤，且一律剔除需人工批准（HITL）的危险工具；
//   - 运行中若模型仍尝试调用未授权/危险工具，直接回喂拒绝结果继续收敛，绝不挂起等审批。
//
// 返回最终助手文本与运行中产出的报告文件 URL 列表（工具结果含 file_url 时收集）。
// logf 为过程留痕回调（nil 时用标准日志）。
func (k *AgentKernel) RunHeadless(ctx context.Context, userID uint, question string, whitelist []string, logf func(format string, args ...any)) (string, []string, error) {
	if logf == nil {
		logf = log.Printf
	}
	reportFiles := []string{}
	collectFile := func(result any) {
		if m, ok := result.(map[string]any); ok {
			if u, ok := m["file_url"].(string); ok && u != "" {
				reportFiles = append(reportFiles, u)
			}
		}
	}

	if !k.LLMConfigured() {
		return "", reportFiles, fmt.Errorf("LLM 未配置，定时任务无法运行")
	}
	ctx, cancel := context.WithTimeout(ctx, headlessTimeout)
	defer cancel()

	// 工具集：当前激活模式的可用工具 ∩ 白名单 ∩ 非危险（需 HITL 的工具在无人值守下一律不可用）
	activeNames := k.resolveActivePlugins()
	allowedSet := map[string]bool{}
	if len(whitelist) > 0 {
		for _, n := range whitelist {
			allowedSet[n] = true
		}
	}
	tools := make([]Tool, 0, 8)
	for _, t := range k.tools.ToolsFor(activeNames) {
		if t.NeedsApproval {
			continue // 无人值守无法人工批准，schema 层直接剔除
		}
		if len(whitelist) > 0 && !allowedSet[t.Name] {
			continue
		}
		tools = append(tools, t)
	}
	// 运行期兜底：模型仍调用已剔除工具时，据此拒绝
	allowedExec := map[string]bool{}
	for _, t := range tools {
		allowedExec[t.Name] = true
	}

	messages := []chatMessage{
		{Role: "system", Content: defaultSystemPrompt + " 当前为无人值守定时任务运行，只能使用提供的只读工具，无法执行任何需人工批准的危险操作。\n\n" + untrustedDataPolicy},
		{Role: "user", Content: question},
	}

	full := ""
	promptTokens, completionTokens := 0, 0
	callCounts := map[string]int{}
	for step := 0; step < maxSteps; step++ {
		resp, err := k.streamChat(ctx, messages, tools, nil, step)
		if err != nil {
			k.recordTokenUsage(userID, 0, model.TokenKindTask, promptTokens, completionTokens)
			return full, reportFiles, err
		}
		promptTokens += resp.promptTokens
		completionTokens += resp.completionTokens
		full += resp.text.String()

		if len(resp.toolCalls) == 0 {
			k.recordTokenUsage(userID, 0, model.TokenKindTask, promptTokens, completionTokens)
			return full, reportFiles, nil
		}

		assistantMsg := chatMessage{Role: "assistant", Content: resp.text.String()}
		for _, tc := range resp.toolCalls {
			assistantMsg.ToolCalls = append(assistantMsg.ToolCalls, chatToolCall{
				ID: tc.ID, Type: "function",
				Function: chatToolCallFunc{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		messages = append(messages, assistantMsg)

		for _, tc := range resp.toolCalls {
			var result any
			if _, repeat := observeToolCall(callCounts, tc.Name, tc.Arguments); repeat {
				// 循环检测：同工具同参数重复调用直接拦截（无人值守下更不能空转）
				logf("[Scheduler][循环拦截] 重复调用 %s 已拦截", tc.Name)
				result = map[string]any{"ok": false, "code": "duplicate_tool_call",
					"error": "本轮已用完全相同参数调用过该工具，重复调用被拦截；请基于已有结果作答。"}
			} else if !allowedExec[tc.Name] {
				// 未授权工具（危险/不在白名单）：拒绝并回喂，让模型改走合规路径
				logf("[Scheduler][工具拒绝] 无人值守模式禁止调用 %s", tc.Name)
				result = map[string]any{"ok": false,
					"error": "该工具在无人值守定时任务中被禁止（危险操作或不在任务白名单内），请仅使用已提供的只读工具完成任务。"}
			} else {
				result, err = k.tools.Execute(&ToolContext{DB: k.db, ReportDir: k.reportDir(), FSRoot: k.fsRoot()},
					tc.Name, json.RawMessage(tc.Arguments))
				if err != nil {
					result = map[string]any{"ok": false, "error": err.Error()}
				}
				logf("[Scheduler][工具] %s(%s) ok=%v", tc.Name, truncate(tc.Arguments, 200), err == nil)
			}
			collectFile(result)
			out, _ := json.Marshal(result)
			messages = append(messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: wrapToolOutput(tc.Name, out)})
		}
	}
	k.recordTokenUsage(userID, 0, model.TokenKindTask, promptTokens, completionTokens)
	return full, reportFiles, nil
}
