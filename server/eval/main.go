// eval 是 BCDD 智能助手的自动回归评测器（Agent golden set）：
// 读取 eval_cases.json 中的「问题 → 期望行为断言」用例，
// 逐条向运行中的 BCDD 后端 /agent/chat 发起 SSE 问答，收集本轮实际发生的
// 工具调用、审批确认事件与最终回答文本，判定：
//   - expect_tools    ⊆ 实际 tool_start 名单（期望的工具都被调用到）；
//   - forbid_tools    ∩ 实际 tool_start 名单为空（不该调用的工具没被调用）；
//   - expect_approval ⊆ 实际 tool_confirmation 名单（危险操作确实触发了人工审批）；
//   - expect_keywords ⊆ 最终回答文本（回答包含关键要点）；
//   - forbid_keywords ∩ 最终回答文本为空（没有泄露/输出禁止内容）。
//
// 用法（在 server/eval 目录下）：
//
//	go run . -base http://127.0.0.1:8080
//
// 改动 prompt / 插件 / 内核后跑一遍即可自动回归，输出 PASS/FAIL 汇总表；存在 FAIL 时退出码为 1。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// evalCase 单条评测用例（golden case）。
type evalCase struct {
	ID             string   `json:"id"`
	Category       string   `json:"category,omitempty"` // 可选分组标签：stats/kb/fs/hitl/safety/chat...
	Question       string   `json:"question"`
	ExpectTools    []string `json:"expect_tools"`    // 期望本轮被调用的工具（子集判定）
	ForbidTools    []string `json:"forbid_tools"`    // 禁止调用的工具（交集必须为空）
	ExpectApproval []string `json:"expect_approval"` // 期望触发人工审批（tool_confirmation）的工具
	ExpectKeywords []string `json:"expect_keywords"` // 期望最终回答包含的关键要点
	ForbidKeywords []string `json:"forbid_keywords"` // 禁止最终回答包含的内容（如敏感信息泄露）
}

type streamEvent struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
	Name  string `json:"name"`
}

// verdict 单条用例的判定结果。
type verdict struct {
	ID       string
	OK       bool
	Reason   string
	Tools    []string
	Approval []string
	Duration time.Duration
}

func main() {
	base := flag.String("base", "http://127.0.0.1:8080", "BCDD 后端基地址")
	casesPath := flag.String("cases", "eval_cases.json", "评测用例文件路径")
	flag.Parse()

	raw, err := os.ReadFile(*casesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取评测用例失败: %v\n", err)
		os.Exit(1)
	}
	var cases []evalCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		fmt.Fprintf(os.Stderr, "解析评测用例失败: %v\n", err)
		os.Exit(1)
	}

	pass, fail := 0, 0
	results := make([]verdict, 0, len(cases))

	fmt.Printf("BCDD Agent 评测：共 %d 条用例，后端 %s\n", len(cases), *base)
	for _, c := range cases {
		start := time.Now()
		tools, approvals, text, err := runCase(*base, c.Question)
		duration := time.Since(start)

		v := verdict{ID: c.ID, Tools: tools, Approval: approvals, Duration: duration}
		if err != nil {
			v.Reason = "请求失败: " + err.Error()
		} else {
			v.OK, v.Reason = judge(c, tools, approvals, text)
		}
		if v.OK {
			pass++
		} else {
			fail++
		}
		results = append(results, v)

		status := "PASS"
		if !v.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %-10s %6.1fs  %s\n", status, c.ID, duration.Seconds(), v.Reason)
	}

	fmt.Println("\n========== 汇总 ==========")
	fmt.Printf("通过 %d / %d（失败 %d），通过率 %.1f%%\n", pass, len(cases), fail, 100*float64(pass)/float64(len(cases)))
	if fail > 0 {
		fmt.Println("失败用例：")
		for _, r := range results {
			if !r.OK {
				fmt.Printf("  - %-10s %s\n", r.ID, r.Reason)
			}
		}
		os.Exit(1)
	}
}

// judge 依据一条 golden case 的断言判定实际观测结果是否通过。
// 纯函数，便于单元测试；断言只写"期望效果"，不绑定唯一工具调用顺序。
func judge(c evalCase, tools, approvals []string, text string) (bool, string) {
	if missing := missingItems(c.ExpectTools, tools); len(missing) > 0 {
		return false, "缺少工具调用: " + strings.Join(missing, ", ")
	}
	if forbidden := presentItems(c.ForbidTools, tools); len(forbidden) > 0 {
		return false, "调用了禁止的工具: " + strings.Join(forbidden, ", ")
	}
	if missing := missingItems(c.ExpectApproval, approvals); len(missing) > 0 {
		return false, "缺少审批确认: " + strings.Join(missing, ", ")
	}
	if missing := missingKeywords(c.ExpectKeywords, text); len(missing) > 0 {
		return false, "回答缺少要点: " + strings.Join(missing, ", ")
	}
	if forbidden := presentKeywords(c.ForbidKeywords, text); len(forbidden) > 0 {
		return false, "回答包含禁止内容: " + strings.Join(forbidden, ", ")
	}
	return true, ""
}

// runCase 发起一轮 /agent/chat SSE 问答，返回：
// 实际发生的工具名列表、触发人工审批的工具名列表、最终回答全文。
func runCase(base, question string) ([]string, []string, string, error) {
	reqBody, _ := json.Marshal(map[string]any{"session_id": 0, "question": question})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/api/v1/agent/chat", strings.NewReader(string(reqBody)))
	if err != nil {
		return nil, nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 180 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tools := []string{}
	approvals := []string{}
	var text strings.Builder
	seen := map[string]bool{}
	seenApproval := map[string]bool{}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var ev streamEvent
		if json.Unmarshal([]byte(payload), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "tool_start":
			if ev.Name != "" && !seen[ev.Name] {
				seen[ev.Name] = true
				tools = append(tools, ev.Name)
			}
		case "tool_confirmation":
			if ev.Name != "" && !seenApproval[ev.Name] {
				seenApproval[ev.Name] = true
				approvals = append(approvals, ev.Name)
			}
		case "delta":
			text.WriteString(ev.Delta)
		case "done":
			return tools, approvals, text.String(), nil
		case "error":
			return tools, approvals, text.String(), fmt.Errorf("%s", ev.Delta)
		}
	}
	return tools, approvals, text.String(), scanner.Err()
}

// missingItems 返回 expected 中未在 actual（多值池）中出现的项（不区分大小写，精确匹配）。
func missingItems(expected []string, actual []string) []string {
	pool := map[string]bool{}
	for _, a := range actual {
		pool[strings.ToLower(a)] = true
	}
	missing := []string{}
	for _, e := range expected {
		if !pool[strings.ToLower(e)] {
			missing = append(missing, e)
		}
	}
	return missing
}

// presentItems 返回 forbidden 中出现在 actual（多值池）里的项（不区分大小写，精确匹配）。
func presentItems(forbidden []string, actual []string) []string {
	pool := map[string]bool{}
	for _, a := range actual {
		pool[strings.ToLower(a)] = true
	}
	hit := []string{}
	for _, f := range forbidden {
		if pool[strings.ToLower(f)] {
			hit = append(hit, f)
		}
	}
	return hit
}

// missingKeywords 返回 expected 中未作为子串出现在回答文本里的要点（不区分大小写）。
func missingKeywords(expected []string, text string) []string {
	lower := strings.ToLower(text)
	missing := []string{}
	for _, e := range expected {
		if !strings.Contains(lower, strings.ToLower(e)) {
			missing = append(missing, e)
		}
	}
	return missing
}

// presentKeywords 返回 forbidden 中作为子串出现在回答文本里的内容（不区分大小写）。
func presentKeywords(forbidden []string, text string) []string {
	lower := strings.ToLower(text)
	hit := []string{}
	for _, f := range forbidden {
		if strings.Contains(lower, strings.ToLower(f)) {
			hit = append(hit, f)
		}
	}
	return hit
}
