package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/BBtacker/BCDD/server/internal/config"
)

type mockLLMReq struct {
	Messages []chatMessage   `json:"messages"`
	Tools    json.RawMessage `json:"tools"`
}

func writeSSEChunk(w http.ResponseWriter, v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(w, "data: %s\n\n", b)
}

// newMockLLMServer 构造模拟的 OpenAI 兼容流式端点：
//   - recover 模式：第一次请求返回工具调用；第二次请求（参数键顺序不同）再次请求同一工具；
//     第三次请求（收到重复调用拦截结果后）返回最终回答 "完成"。
//   - abort 模式：无论收到多少 tool 消息都持续请求同一工具，直到内核熔断并发出不带 tools 的
//     最终作答请求，此时返回 "完成"。
func newMockLLMServer(t *testing.T, mode string) (*httptest.Server, *[]mockLLMReq) {
	t.Helper()
	var mu sync.Mutex
	reqs := []mockLLMReq{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mockLLMReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析模拟 LLM 请求失败: %v", err)
			return
		}
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		toolMsgs := 0
		for _, m := range req.Messages {
			if m.Role == "tool" {
				toolMsgs++
			}
		}

		// 最终作答请求（内核去掉 tools）或 recover 模式已收到拦截结果 → 直接回答
		if len(req.Tools) == 0 || (mode == "recover" && toolMsgs >= 2) {
			writeSSEChunk(w, map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": "完成"}}},
			})
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}

		// 第二次请求故意把参数键顺序换掉，验证规范化后仍能识别为重复调用
		args, id := `{"a":1,"b":2}`, "call_1"
		if toolMsgs%2 == 1 {
			args, id = `{"b":2,"a":1}`, fmt.Sprintf("call_%d", toolMsgs+1)
		}
		writeSSEChunk(w, map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": 0, "id": id, "type": "function",
					"function": map[string]any{"name": "echo", "arguments": args},
				}},
			}}},
		})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	return srv, &reqs
}

func newTestKernel(t *testing.T, baseURL string) (*AgentKernel, *int) {
	t.Helper()
	k := New(&config.Config{LLMAPIKey: "test-key", LLMBaseURL: baseURL, LLMModel: "mock"}, nil)
	execCount := 0
	k.Tools().Register("test-plugin", Tool{
		Name:        "echo",
		Description: "echo test tool",
		Parameters:  json.RawMessage(`{"type":"object"}`),
	}, func(tctx *ToolContext, args json.RawMessage) (any, error) {
		execCount++
		return map[string]any{"ok": true, "got": string(args)}, nil
	})
	return k, &execCount
}

// TestToolLoop_RecoverAfterDuplicateBlock 校验：
// 1) 同工具同参数（键顺序不同）第二次调用被拦截、不执行；
// 2) 回喂给模型的工具结果被 trust="untrusted" 边界包裹；
// 3) 模型收到拦截提示后可正常收敛给出最终回答。
func TestToolLoop_RecoverAfterDuplicateBlock(t *testing.T) {
	srv, reqs := newMockLLMServer(t, "recover")
	defer srv.Close()
	k, execCount := newTestKernel(t, srv.URL)
	tools := k.Tools().ToolsFor([]string{"test-plugin"})

	var events []*StreamEvent
	emit := func(ev *StreamEvent) { events = append(events, ev) }

	full, _, _, err := k.toolLoop(context.Background(), 1, 0, 0, nil,
		[]chatMessage{{Role: "user", Content: "hi"}}, tools, emit)
	if err != nil {
		t.Fatalf("toolLoop 返回错误: %v", err)
	}
	if full != "完成" {
		t.Errorf("最终文本应为 完成, got %q", full)
	}
	if *execCount != 1 {
		t.Errorf("重复调用应被拦截，工具只执行 1 次，实际执行 %d 次", *execCount)
	}
	if len(*reqs) != 3 {
		t.Fatalf("应有 3 次 LLM 请求（首次 + 重复拦截 + 最终作答），实际 %d 次", len(*reqs))
	}

	// 第 2 次请求里的工具消息应被不可信边界包裹
	toolReplies := toolMessageContents((*reqs)[1])
	if len(toolReplies) != 1 || !strings.Contains(toolReplies[0], `<tool_output tool="echo" trust="untrusted">`) {
		t.Errorf("工具结果应以不可信数据边界包裹后回喂模型: %q", toolReplies)
	}

	// 第 3 次请求里的工具消息应包含重复调用拦截错误码
	toolReplies = toolMessageContents((*reqs)[2])
	if len(toolReplies) != 2 || !strings.Contains(toolReplies[1], "duplicate_tool_call") {
		t.Errorf("第二次相同调用应返回 duplicate_tool_call: %q", toolReplies)
	}

	// 前端应收到"检测到重复调用，已拦截"事件
	blockedEvent := false
	for _, ev := range events {
		if ev.Type == "tool_done" && strings.Contains(ev.Preview, "重复调用") {
			blockedEvent = true
		}
	}
	if !blockedEvent {
		t.Error("应推送重复调用拦截的 tool_done 事件")
	}
}

// TestToolLoop_AbortOnThirdDuplication 校验连续第三次重复调用触发熔断：
// 跳出工具循环，发起不带 tools 的最终作答请求，且工具仍只执行 1 次。
func TestToolLoop_AbortOnThirdDuplication(t *testing.T) {
	srv, reqs := newMockLLMServer(t, "abort")
	defer srv.Close()
	k, execCount := newTestKernel(t, srv.URL)
	tools := k.Tools().ToolsFor([]string{"test-plugin"})

	full, _, _, err := k.toolLoop(context.Background(), 1, 0, 0, nil,
		[]chatMessage{{Role: "user", Content: "hi"}}, tools, nil)
	if err != nil {
		t.Fatalf("toolLoop 返回错误: %v", err)
	}
	if full != "完成" {
		t.Errorf("最终文本应为 完成, got %q", full)
	}
	if *execCount != 1 {
		t.Errorf("重复调用应被拦截，工具只执行 1 次，实际执行 %d 次", *execCount)
	}
	if len(*reqs) != 4 {
		t.Fatalf("应有 4 次 LLM 请求（首次 + 两次拦截 + 强制最终作答），实际 %d 次", len(*reqs))
	}
	last := (*reqs)[len(*reqs)-1]
	if len(last.Tools) != 0 {
		t.Errorf("熔断后的最终作答请求不应再携带 tools，实际: %s", string(last.Tools))
	}
	// 每次 assistant 的 tool_calls 都必须有配对的 role=tool 消息（协议合法性）
	replies := toolMessageContents(last)
	if len(replies) != 3 {
		t.Errorf("最终请求应带 3 条 tool 消息（1 次执行 + 2 次拦截），实际 %d 条", len(replies))
	}
	if len(replies) > 2 && !strings.Contains(replies[2], "duplicate_tool_call") {
		t.Errorf("第 3 条 tool 消息应为重复调用拦截结果: %q", replies[2])
	}
}

func toolMessageContents(req mockLLMReq) []string {
	out := []string{}
	for _, m := range req.Messages {
		if m.Role == "tool" {
			out = append(out, fmt.Sprint(m.Content))
		}
	}
	return out
}
