package agent

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// 循环参数
const (
	maxSteps        = 4 // 单次 turn 最多工具循环步数
	fallbackTextMsg = "抱歉，我无法回答你的问题，请检查 LLM API 配置是否正确（LLM_API_KEY / LLM_BASE_URL / LLM_MODEL）。"

	// 上下文压缩策略参数
	keepFullTurns = 8  // 最近保留"完整原文"的对话轮数（轮=一问一答）
	overflowCap   = 40 // 参与摘要压缩的早期历史消息条数上限（更早的直接裁掉，避免随对话无限膨胀）
)

// compactPrompt 引导模型把一段对话压缩成"前情提要"。
const compactPrompt = "下面是 BCDD 质检智能助手与用户的一段早期对话。请用简体中文把它精炼压缩为一段不超过 200 字的分点式「前情提要」，保留：用户的核心诉求、已得出的关键结论/数据、尚未解决的开放问题。不要复述原文，不要加开场白，只输出提要正文。"

// titlePrompt 引导模型为一轮问答生成简短对话标题。
const titlePrompt = "请根据下面这轮问答内容，给这段对话起一个简体中文标题：不超过 12 个字，概括用户的核心意图，结尾不加标点，不要引号，只输出标题本身。"

// StreamEvent SSE 输出事件。
type StreamEvent struct {
	Type    string `json:"type"`              // start / delta / reasoning / tool_start / tool_done / tool_confirmation / session_title / done / error
	Delta   string `json:"delta,omitempty"`   // 文本增量（reasoning 事件时为深度思考文本增量）
	Name    string `json:"name,omitempty"`    // 工具名
	Args    any    `json:"args,omitempty"`    // 工具入参（回显）
	Preview string `json:"preview,omitempty"` // 工具结果截断预览
	Step    int    `json:"step,omitempty"`    // 当前循环步
	Message string `json:"message,omitempty"` // error 消息

	// —— session_title 对话标题事件 ——
	SessionID uint   `json:"session_id,omitempty"` // 对话 ID
	Title     string `json:"title,omitempty"`      // AI 生成的对话标题

	// —— tool_confirmation 危险操作审批事件 ——
	ApprovalID     uint   `json:"approval_id,omitempty"`
	ApprovalName   string `json:"approval_name,omitempty"`   // 需批准的工具名
	ApprovalArgs   any    `json:"approval_args,omitempty"`   // 待批准操作参数（回显）
	ApprovalHuman  string `json:"approval_human,omitempty"`  // 人类可读操作摘要
	ApprovalPrompt string `json:"approval_prompt,omitempty"` // 引导用户是否允许的提示语
}

// ---------- OpenAI 兼容消息模型 ----------

type chatToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolCallFunc `json:"function"`
}

type chatMessage struct {
	Role       string         `json:"role"`              // system / user / assistant / tool
	Content    any            `json:"content,omitempty"` // 纯文本 string；带图时可为 OpenAI 多模态数组 []any
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatRequest struct {
	Model         string          `json:"model"`
	Messages      []chatMessage   `json:"messages"`
	Tools         json.RawMessage `json:"tools,omitempty"` // OpenAI 规范工具数组（经 marshalOAI 生成）
	Stream        bool            `json:"stream"`
	StreamOptions json.RawMessage `json:"stream_options,omitempty"` // 流式时携带 include_usage 以回收 token 用量
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
			// 推理模型（deepseek-reasoner 等）输出的深度思考文本
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	// include_usage 模式下最后一个 chunk（Choices 为空）携带的 token 用量
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// assistantToolCall 累积后的工具调用。
type assistantToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// ---------- turn 流式循环 ----------

// TurnLoop 执行一次完整问答（含工具调用环路），emit 推送 SSE 事件。
// sessionID 为对话 ID（消息与上下文均按对话隔离）；对话绑定的检测记录作为工具上下文。
// 返回最终助手文本；调用方负责 SSE 头的 start 事件，这里 emit 输出 reasoning/delta/tool_*/session_title/done/error。
func (k *AgentKernel) TurnLoop(ctx context.Context, userID, sessionID uint, question string, images []string, emit func(*StreamEvent)) (string, error) {
	// LLM 未配置 → 直接走降级文案
	if !k.LLMConfigured() {
		if emit != nil {
			emit(&StreamEvent{Type: "delta", Delta: fallbackTextMsg})
			emit(&StreamEvent{Type: "done"})
		}
		if k.sessions != nil && k.sessions.db != nil {
			k.sessions.SaveAssistant(userID, sessionID, fallbackTextMsg)
		}
		return fallbackTextMsg, nil
	}

	defer func() {
		if emit != nil {
			emit(&StreamEvent{Type: "done"})
		}
	}()

	// 读取对话，取其绑定的检测记录作为工具上下文（recordID=0 表示不绑定）
	recordID := uint(0)
	var session *model.AgentChatSession
	if k.sessions != nil && k.sessions.db != nil && sessionID != 0 {
		if s, err := k.sessions.GetSession(userID, sessionID); err == nil {
			session = s
			recordID = s.RecordID
		}
	}

	// 当前激活模式的启用插件 + 其可用工具
	activeNames := k.resolveActivePlugins()
	tools := k.tools.ToolsFor(activeNames)

	// system prompt 由 PromptContributor 插件贡献，末尾追加跨会话长期记忆
	system := k.buildSystemPrompt(activeNames, recordID)
	if mem := k.FormatForPrompt(userID); mem != "" {
		system += "\n\n" + mem
	}
	// 工具返回内容属于不可信数据：把安全规则写进 system prompt（防间接提示注入）
	system += "\n\n" + untrustedDataPolicy

	// 用户提问落库
	var userMsgID uint
	if k.sessions != nil && k.sessions.db != nil {
		id, err := k.sessions.SaveUser(userID, sessionID, question)
		if err != nil {
			return "", fmt.Errorf("保存用户提问失败: %w", err)
		}
		userMsgID = id
	}

	// 消息链：system + 可选历史摘要 + 滑动窗口历史 + 本次提问（含图片）
	messages := []chatMessage{{Role: "system", Content: system}}
	if k.sessions != nil && k.sessions.db != nil {
		summary, history := k.loadContext(userID, sessionID, userMsgID)
		if summary != "" {
			messages = append(messages, chatMessage{Role: "system", Content: summary})
		}
		messages = append(messages, history...)
	}
	messages = append(messages, buildUserMessage(question, images))

	// 对话附带图片落盘（data URL → uploads 文件），供 run_detection 等工具直接推理
	sessionImages := k.persistSessionImages(images)

	fullText, promptTokens, completionTokens, err := k.toolLoop(ctx, userID, sessionID, recordID, sessionImages, messages, tools, emit)
	if err != nil {
		if ctx.Err() == nil && emit != nil {
			emit(&StreamEvent{Type: "error", Message: err.Error()})
		}
		k.recordTokenUsage(userID, sessionID, model.TokenKindChat, promptTokens, completionTokens)
		return fullText, err
	}

	// 本轮 token 用量落库（管理页消耗曲线）
	k.recordTokenUsage(userID, sessionID, model.TokenKindChat, promptTokens, completionTokens)

	if k.sessions != nil && k.sessions.db != nil {
		if fullText != "" {
			k.sessions.SaveAssistant(userID, sessionID, fullText)
		}
		// 异步沉淀长期记忆：从本轮问答提炼值得跨会话记住的偏好/结论
		if fullText != "" && k.db != nil {
			go k.distillMemory(userID, sessionID, question, fullText)
		}
		// 对话标题尚未命名（仍为默认）时：用首轮问答让 AI 生成标题并热更新到前端
		if session != nil && session.Title == model.DefaultSessionTitle && fullText != "" {
			if title := k.generateTitle(question, fullText); title != "" {
				k.sessions.SaveTitle(sessionID, title)
				if emit != nil {
					emit(&StreamEvent{Type: "session_title", SessionID: sessionID, Title: title})
				}
			}
		}
		k.sessions.Touch(sessionID)
	}
	return fullText, nil
}

// toolLoop 工具调用环路：模型请求 → 若有 tool_calls 则执行并回喂 → 再请求，直到无工具调用或达上限。
// sessionID 用于落库消息；recordID 作为工具上下文（绑定的检测记录）；sessionImages 为本轮落盘图片路径。
// 返回最终助手文本与整轮累计的 token 用量（供 TurnLoop 落 agent_token_usages）。
func (k *AgentKernel) toolLoop(ctx context.Context, userID, sessionID, recordID uint, sessionImages []string, messages []chatMessage, tools []Tool, emit func(*StreamEvent)) (string, int, int, error) {
	full := &strings.Builder{}
	promptTokens, completionTokens := 0, 0
	// 循环检测：按"工具名 + 规范化参数"统计本轮调用次数
	callCounts := map[string]int{}
	for step := 0; step < maxSteps; step++ {
		// 真·流式：文本/深度思考增量在 streamChat 内随 LLM chunk 到达即推送（emit 可为 nil）
		resp, err := k.streamChat(ctx, messages, tools, emit, step)
		if err != nil {
			return full.String(), promptTokens, completionTokens, err
		}
		promptTokens += resp.promptTokens
		completionTokens += resp.completionTokens
		full.WriteString(resp.text.String())

		// 无工具调用 → 结束
		if len(resp.toolCalls) == 0 {
			return full.String(), promptTokens, completionTokens, nil
		}

		// 追加 assistant（含 tool_calls）消息
		assistantMsg := chatMessage{Role: "assistant", Content: resp.text.String()}
		for _, tc := range resp.toolCalls {
			assistantMsg.ToolCalls = append(assistantMsg.ToolCalls, chatToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: chatToolCallFunc{
					Name:      tc.Name,
					Arguments: tc.Arguments,
				},
			})
		}
		messages = append(messages, assistantMsg)

		// 逐条执行工具
		aborted := false
		for _, tc := range resp.toolCalls {
			if emit != nil && !aborted {
				var args any
				if json.Unmarshal([]byte(tc.Arguments), &args) != nil {
					args = tc.Arguments
				}
				emit(&StreamEvent{Type: "tool_start", Name: tc.Name, Args: args, Step: step})
			}

			// 本轮已因重复调用熔断：剩余调用不再执行，仅补齐 tool 消息保证 tool_calls 成对
			if aborted {
				messages = append(messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: abortedToolCallResult(tc.Name)})
				continue
			}

			// 循环检测：同工具 + 同规范化参数在本轮重复出现 → 拦截不执行；
			// 连续第三次出现则熔断本轮（跳出循环，强制模型基于已有结果作答）。
			sig, repeat := observeToolCall(callCounts, tc.Name, tc.Arguments)
			if repeat {
				if emit != nil {
					emit(&StreamEvent{Type: "tool_done", Name: tc.Name, Preview: "检测到重复调用，已拦截（未再次执行）", Step: step})
				}
				messages = append(messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: duplicateToolCallResult(tc.Name)})
				if callCounts[sig] > 2 {
					aborted = true
				}
				continue
			}

			// 危险操作需人工批准（HITL）：未获批准则落审批单、推送确认事件并挂起本轮
			if k.tools.RequiresApproval(tc.Name) {
				key, human := k.resolveApprovalKey(tc.Name, json.RawMessage(tc.Arguments))
				if appr, ok := k.consumeApproval(userID, tc.Name, key); ok {
					// 已获用户批准（approve 后 resume）：严格执行审批单里保存的参数快照，
					// 而不是模型本轮重新生成的参数 —— 杜绝"批准 A、执行 B"的 confused deputy。
					tc.Arguments = appr.Args
				} else {
					apprID, err := k.requestApproval(userID, recordID, tc.Name, tc.Arguments, key, human)
					if err != nil {
						// 审批服务不可用：拒绝危险操作（fail-safe），不让其静默执行；回填错误保持协议完整
						if emit != nil {
							emit(&StreamEvent{Type: "tool_done", Name: tc.Name,
								Preview: "危险操作审批服务不可用，已阻止执行: " + err.Error(), Step: -1})
						}
						errOut, _ := json.Marshal(map[string]any{
							"ok": false, "code": "approval_unavailable",
							"error": "危险操作审批服务不可用，操作已被阻止执行。",
						})
						messages = append(messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: wrapToolOutput(tc.Name, errOut)})
						continue
					}
					if emit != nil {
						emit(&StreamEvent{
							Type:           "tool_confirmation",
							Name:           tc.Name,
							Args:           human,
							Step:           step,
							ApprovalID:     apprID,
							ApprovalName:   tc.Name,
							ApprovalArgs:   human,
							ApprovalHuman:  human,
							ApprovalPrompt: "该操作可能修改或删除沙箱文件，请确认是否允许执行。",
						})
					}
					// 审计留痕，随后挂起本轮等待用户批准
					if k.sessions != nil && k.sessions.db != nil {
						k.sessions.SaveTool(userID, sessionID,
							fmt.Sprintf("%s(需批准) 等待用户确认 => %s", tc.Name, human))
					}
					return full.String(), promptTokens, completionTokens, nil
				}
			}

			resultJSON, runErr := k.runToolAndAudit(userID, sessionID, recordID, sessionImages, tc, emit)

			// 工具结果以 role:"tool" 回喂模型；用不可信数据边界包裹，隔离其中可能存在的提示注入
			messages = append(messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: wrapToolOutput(tc.Name, resultJSON)})
			_ = runErr
		}
		if aborted {
			break
		}
	}
	// 达到最大步数仍未收敛：不带工具再请求一次，强制模型基于已回收的工具结果作答，
	// 否则整轮会以"只调了工具、没有任何正文"告终
	final, err := k.streamChat(ctx, messages, nil, emit, maxSteps)
	if err != nil {
		return full.String(), promptTokens, completionTokens, err
	}
	promptTokens += final.promptTokens
	completionTokens += final.completionTokens
	full.WriteString(final.text.String())
	return full.String(), promptTokens, completionTokens, nil
}

// runToolAndAudit 执行工具、推送 tool_done 事件并落审计日志，返回结果 JSON。
// recordID 作为工具上下文（绑定的检测记录）；sessionID 用于审计消息落库。
func (k *AgentKernel) runToolAndAudit(userID, sessionID, recordID uint, sessionImages []string, tc assistantToolCall, emit func(*StreamEvent)) ([]byte, error) {
	result, err := k.tools.Execute(&ToolContext{UserID: userID, RecordID: recordID, DB: k.db, ReportDir: k.reportDir(), FSRoot: k.fsRoot(), Images: sessionImages}, tc.Name, json.RawMessage(tc.Arguments))
	var out []byte
	if err != nil {
		out, _ = json.Marshal(map[string]any{"ok": false, "code": "tool_error", "error": err.Error()})
		if emit != nil {
			emit(&StreamEvent{Type: "tool_done", Name: tc.Name, Preview: "工具执行失败: " + err.Error(), Step: -1})
		}
	} else {
		out, _ = json.Marshal(result)
		if emit != nil {
			emit(&StreamEvent{Type: "tool_done", Name: tc.Name, Preview: truncate(string(out), 300), Step: -1})
		}
	}

	// 审计落库（role:"tool"）
	if k.sessions != nil && k.sessions.db != nil && tc.Name != "" {
		k.sessions.SaveTool(userID, sessionID,
			fmt.Sprintf("%s(%s) => %s", tc.Name, tc.Arguments, truncate(string(out), 2000)))
	}
	return out, err
}

// persistSessionImages 把本轮对话附带的图片（data URL）落盘到 uploads 目录，
// 返回落盘成功的绝对路径列表（供 run_detection 等工具直接推理）。
// 非法/落盘失败的图片静默跳过——不影响纯问答流程。
func (k *AgentKernel) persistSessionImages(images []string) []string {
	if k.cfg == nil || k.cfg.UploadDir == "" || len(images) == 0 {
		return nil
	}
	out := make([]string, 0, len(images))
	now := time.Now().UnixMilli()
	for i, img := range images {
		img = strings.TrimSpace(img)
		idx := strings.Index(img, ";base64,")
		if !strings.HasPrefix(img, "data:image/") || idx < 0 {
			continue
		}
		ext := ".png"
		switch mime := img[len("data:image/"):idx]; {
		case strings.Contains(mime, "jpeg"), strings.Contains(mime, "jpg"):
			ext = ".jpg"
		case strings.Contains(mime, "webp"):
			ext = ".webp"
		}
		data, err := base64.StdEncoding.DecodeString(img[idx+len(";base64,"):])
		if err != nil {
			continue
		}
		p := filepath.Join(k.cfg.UploadDir, fmt.Sprintf("agent_%d_%d%s", now, i, ext))
		if err := os.WriteFile(p, data, 0o644); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// buildSystemPrompt 汇总启用插件的系统提示词片段（取首个非空贡献者）。
func (k *AgentKernel) buildSystemPrompt(activeNames []string, recordID uint) string {
	for _, name := range activeNames {
		p, ok := k.plugins.Get(name)
		if !ok {
			continue
		}
		if pc, isPrompt := p.(PromptContributor); isPrompt {
			if frag := pc.SystemPrompt(recordID); strings.TrimSpace(frag) != "" {
				return frag
			}
		}
	}
	return defaultSystemPrompt
}

// resolveActivePlugins 返回当前激活模式中"已启用(enabled)"的插件名。
// 惰性读取 DB，保证管理页改动即时生效；DB 不可用回退到全部注册插件。
func (k *AgentKernel) resolveActivePlugins() []string {
	if k.db != nil {
		if names := k.activeModePluginNames(); len(names) > 0 {
			enabled := map[string]bool{}
			rows, err := k.db.Query("SELECT name FROM agent_plugins WHERE enabled = 1")
			if err == nil {
				for rows.Next() {
					var name string
					if rows.Scan(&name) == nil {
						enabled[name] = true
					}
				}
				rows.Close()
				out := make([]string, 0, len(names))
				for _, n := range names {
					if enabled[n] {
						out = append(out, n)
					}
				}
				return out
			}
		}
	}
	return k.plugins.Names()
}

func (k *AgentKernel) activeModePluginNames() []string {
	if k.db == nil {
		return nil
	}
	var names sql.NullString
	if err := k.db.QueryRow("SELECT plugin_names FROM agent_modes WHERE is_active = 1 ORDER BY id ASC LIMIT 1").Scan(&names); err != nil {
		return nil
	}
	return model.ParsePluginNames(names.String)
}

// ---------- 上下文组织与压缩 ----------

// loadContext 组装多轮上下文：保留最近 keepFullTurns 轮完整原文；
// 若存在更早的历史，则经 LLM 摘要压缩为一条"前情提要"注入，避免上下文无限膨胀。
// 返回 (摘要字符串, 最近完整原文消息)。
func (k *AgentKernel) loadContext(userID, sessionID uint, excludeMsgID uint) (string, []chatMessage) {
	recent, overflow := k.sessions.LoadContextRows(userID, sessionID, excludeMsgID, keepFullTurns, overflowCap)
	summary := ""
	if len(overflow) > 0 {
		summary = k.compactSummary(rowsToMessages(overflow))
	}
	return summary, rowsToMessages(recent)
}

// rowsToMessages 把落库消息行转为 chatMessage（截断超长单条，避免单条超限）。
func rowsToMessages(rows []model.AgentConversation) []chatMessage {
	out := make([]chatMessage, 0, len(rows))
	for _, r := range rows {
		content := strings.TrimSpace(r.Content)
		if content == "" {
			continue
		}
		if len(content) > historyMaxLen {
			content = content[:historyMaxLen] + "…"
		}
		out = append(out, chatMessage{Role: r.Role, Content: content})
	}
	return out
}

// compactSummary 把一段早期对话用 LLM 压缩为"前情提要"。压缩失败返回空串，调用方自动降级为忽略摘要
// （即上下文退回仅保留最近几轮原文，功能不受影响）。
func (k *AgentKernel) compactSummary(msgs []chatMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case "user":
			b.WriteString("用户：" + fmt.Sprint(m.Content) + "\n")
		case "assistant":
			b.WriteString("助手：" + fmt.Sprint(m.Content) + "\n")
		}
	}
	out, err := k.callChatPlain([]chatMessage{
		{Role: "system", Content: compactPrompt},
		{Role: "user", Content: b.String()},
	})
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	return "【早前对话摘要】" + strings.TrimSpace(out)
}

// callChatPlain 非流式调用 /chat/completions，返回首个结果文本。用于压缩摘要等后台任务。
func (k *AgentKernel) callChatPlain(messages []chatMessage) (string, error) {
	reqBody, err := json.Marshal(chatRequest{Model: k.cfg.LLMModel, Messages: messages, Stream: false})
	if err != nil {
		return "", fmt.Errorf("构造 LLM 摘要请求失败: %w", err)
	}
	url := strings.TrimRight(k.cfg.LLMBaseURL, "/") + "/chat/completions"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+k.cfg.LLMAPIKey)
	resp, err := k.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("LLM 服务错误(%d)", resp.StatusCode)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return parsed.Choices[0].Message.Content, nil
}

// buildUserMessage 构造用户消息：无图时为纯文本；有图时构造 OpenAI 多模态 content 数组
// （[{"type":"text",...},{type:"image_url",image_url:{url:dataURL}}...]），随文字一起发给多模态 LLM。
func buildUserMessage(question string, images []string) chatMessage {
	if len(images) == 0 {
		return chatMessage{Role: "user", Content: question}
	}
	parts := []any{map[string]any{"type": "text", "text": question}}
	for _, img := range images {
		if strings.TrimSpace(img) == "" {
			continue
		}
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": img},
		})
	}
	if len(parts) == 1 {
		return chatMessage{Role: "user", Content: question}
	}
	return chatMessage{Role: "user", Content: parts}
}

// ---------- LLM 流式调用（支持 tools / tool_calls） ----------

type chatDurationResp struct {
	text      strings.Builder
	reasoning strings.Builder // 推理模型（如 deepseek-reasoner）的深度思考文本
	toolCalls []assistantToolCall

	promptTokens     int // 本步 LLM 调用消耗的输入 token（include_usage 回收）
	completionTokens int // 本步 LLM 调用消耗的输出 token
}

// generateTitle 根据一轮问答让 LLM 生成简短对话标题；失败返回空串（保留默认标题）。
func (k *AgentKernel) generateTitle(question, answer string) string {
	out, err := k.callChatPlain([]chatMessage{
		{Role: "system", Content: titlePrompt},
		{Role: "user", Content: "用户提问：" + truncate(question, 300) + "\n\n助手回答：" + truncate(answer, 300)},
	})
	out = strings.TrimSpace(out)
	out = strings.Trim(out, "\"“”「」'『』")
	if err != nil || out == "" {
		return ""
	}
	if runes := []rune(out); len(runes) > 20 {
		out = string(runes[:20])
	}
	return out
}

// streamChat 流式调用 /chat/completions，累积文本与工具调用。
// emit 非 nil 时：每个 LLM chunk 到达即推送 reasoning / delta 增量事件（真·流式，不再整步攒发）。
func (k *AgentKernel) streamChat(ctx context.Context, messages []chatMessage, tools []Tool, emit func(*StreamEvent), step int) (*chatDurationResp, error) {
	reqBody, err := json.Marshal(chatRequest{
		Model:         k.cfg.LLMModel,
		Messages:      messages,
		Tools:         marshalOAI(tools),
		Stream:        true,
		StreamOptions: json.RawMessage(`{"include_usage":true}`),
	})
	if err != nil {
		return nil, fmt.Errorf("构造 LLM 请求失败: %w", err)
	}

	url := strings.TrimRight(k.cfg.LLMBaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+k.cfg.LLMAPIKey)

	client := k.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LLM 服务不可用: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body := make([]byte, 1024)
		n, _ := resp.Body.Read(body)
		return nil, fmt.Errorf("LLM 服务错误(%d): %s", resp.StatusCode, strings.TrimSpace(string(body[:n])))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	out := &chatDurationResp{}
	acc := map[int]*assistantToolCall{}

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			if payload == "[DONE]" {
				break
			}
			continue
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		// include_usage 的最后一个 chunk Choices 为空但携带用量，先于 Choices 判空解析
		if chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0 {
			out.promptTokens += chunk.Usage.PromptTokens
			out.completionTokens += chunk.Usage.CompletionTokens
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta
		if delta.Content != "" {
			out.text.WriteString(delta.Content)
			// 正文增量：到达即推（不再等整步攒完）
			if emit != nil {
				emit(&StreamEvent{Type: "delta", Delta: delta.Content, Step: step})
			}
		}
		if delta.ReasoningContent != "" {
			out.reasoning.WriteString(delta.ReasoningContent)
			// 深度思考增量：先于正文逐段透出
			if emit != nil {
				emit(&StreamEvent{Type: "reasoning", Delta: delta.ReasoningContent, Step: step})
			}
		}
		for _, tc := range delta.ToolCalls {
			t := acc[tc.Index]
			if t == nil {
				t = &assistantToolCall{}
				acc[tc.Index] = t
			}
			if tc.ID != "" {
				t.ID = tc.ID
			}
			if tc.Function.Name != "" {
				t.Name = tc.Function.Name
			}
			t.Arguments += tc.Function.Arguments
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取 LLM 流失败: %w", err)
	}
	for _, t := range acc {
		out.toolCalls = append(out.toolCalls, *t)
	}
	return out, nil
}

// httpClient 复用带超时的 HTTP 客户端。
func (k *AgentKernel) httpClient() *http.Client {
	return &http.Client{Timeout: 90 * time.Second}
}

// marshalOAI 将内部工具列表规整为 OpenAI Chat Completions 规范的工具数组：
// 每个工具须为 {"type":"function","function":{"name","description","parameters"}}。
// 此前直接平铺 {name,description,parameters} 会被严格校验的 LLM 端点以 missing field `type` 拒绝。
func marshalOAI(tools []Tool) json.RawMessage {
	if len(tools) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		fn := map[string]any{
			"name":        t.Name,
			"description": t.Description,
		}
		if len(t.Parameters) > 0 {
			fn["parameters"] = json.RawMessage(t.Parameters)
		}
		out = append(out, map[string]any{"type": "function", "function": fn})
	}
	raw, _ := json.Marshal(out)
	return raw
}

func truncate(s string, n int) string {
	// 按 rune 截断，避免把多字节字符切成非法 UTF-8（落库会触发 MySQL 1366）
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// ---------- 危险操作审批（HITL）辅助 ----------

// resolveApprovalKey 由工具名+入参生成稳定授权键与人类可读摘要。
// 优先让所属插件（实现 ApprovalResolver）规范化，避免路径大小写/分隔符差异导致误判。
func (k *AgentKernel) resolveApprovalKey(name string, args json.RawMessage) (key, human string) {
	if owner := k.tools.OwnerOf(name); owner != "" {
		if p, ok := k.plugins.Get(owner); ok {
			if ar, isAR := p.(ApprovalResolver); isAR {
				return ar.ApprovalKey(name, args)
			}
		}
	}
	return name + "|" + string(args), ""
}

// requestApproval 落一条待审批单，返回审批单 ID。
// 审批单自带 TTL（ApprovalTTL），过期后自动失效，避免陈旧审批被延迟触发。
// DB 不可用（降级）时返回错误，调用方按 fail-safe 阻止危险操作。
func (k *AgentKernel) requestApproval(userID, recordID uint, toolName, args, key, human string) (uint, error) {
	if k.db == nil {
		return 0, fmt.Errorf("审批数据库不可用")
	}
	if human == "" {
		human = strings.TrimSpace(args)
	}
	now := time.Now()
	expiresAt := now.Add(ApprovalTTL)
	res, err := k.db.Exec(
		"INSERT INTO agent_approvals (user_id, record_id, tool_name, args, args_key, args_human, status, expires_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		userID, recordID, toolName, args, key, human, model.ApprovalPending, expiresAt, now, now,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	apprID := uint(id)
	// 同步写入通知中心（前端铃铛触达，点击回到审批处理）
	PushNotification(k.db, userID, model.NotifyTypeApproval,
		"待审批："+toolName, human, apprID)
	return apprID, nil
}

const defaultSystemPrompt = "你是 BCDD 刀片涂层缺陷检测系统的智能助手（精密工业质检）。用简体中文专业、简洁、条理清晰地回答用户问题。可使用 Markdown（短标题、列表）提升可读性。" +
	"回答科普/介绍/资料类问题时，若 web_fetch 等工具返回了 images/videos 资源，请把与内容相关的图片用 ![alt](url) 内嵌到对应段落之后，" +
	"B站/YouTube 视频用 <iframe src=\"embed地址\"></iframe> 内嵌播放器（无 embed 时给 [标题](url) 链接）；只选相关的，不要堆砌，没有合适媒体就不放。"
