// eval 是 BCDD 智能助手的自动回归评测器：
// 读取 eval_cases.json 中的「问题 → 期望工具调用 / 期望答案要点」用例，
// 逐条向运行中的 BCDD 后端 /agent/chat 发起 SSE 问答，收集本轮实际发生的工具调用
// 与最终回答文本，判定：
//   - expect_tools ⊆ 实际 tool_start 名单（期望的工具都被调用到）；
//   - expect_keywords ⊆ 最终回答文本（回答包含关键要点）。
//
// 用法（在 server/eval 目录下）：
//
//	go run . -base http://127.0.0.1:8080
//
// 改动 prompt / 插件后跑一遍即可自动回归，输出 PASS/FAIL 汇总表；存在 FAIL 时退出码为 1。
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

// evalCase 单条评测用例。
type evalCase struct {
	ID             string   `json:"id"`
	Question       string   `json:"question"`
	ExpectTools    []string `json:"expect_tools"`    // 期望本轮被调用的工具（子集判定）
	ExpectKeywords []string `json:"expect_keywords"` // 期望最终回答包含的关键要点
}

type streamEvent struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
	Name  string `json:"name"`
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
	type result struct {
		c        evalCase
		ok       bool
		reason   string
		tools    []string
		duration time.Duration
	}
	results := make([]result, 0, len(cases))

	fmt.Printf("BCDD Agent 评测：共 %d 条用例，后端 %s\n", len(cases), *base)
	for _, c := range cases {
		start := time.Now()
		tools, text, err := runCase(*base, c.Question)
		duration := time.Since(start)

		r := result{c: c, tools: tools, duration: duration}
		if err != nil {
			r.reason = "请求失败: " + err.Error()
		} else if missing := missingItems(c.ExpectTools, tools); len(missing) > 0 {
			r.reason = "缺少工具调用: " + strings.Join(missing, ", ")
		} else if missing := missingKeywords(c.ExpectKeywords, text); len(missing) > 0 {
			r.reason = "回答缺少要点: " + strings.Join(missing, ", ")
		} else {
			r.ok = true
		}
		if r.ok {
			pass++
		} else {
			fail++
		}
		results = append(results, r)
		status := "PASS"
		if !r.ok {
			status = "FAIL"
		}
		fmt.Printf("[%s] %-10s %6.1fs  %s\n", status, c.ID, duration.Seconds(), r.reason)
	}

	fmt.Println("\n========== 汇总 ==========")
	fmt.Printf("通过 %d / %d（失败 %d）\n", pass, len(cases), fail)
	if fail > 0 {
		fmt.Println("失败用例：")
		for _, r := range results {
			if !r.ok {
				fmt.Printf("  - %-10s %s\n", r.c.ID, r.reason)
			}
		}
		os.Exit(1)
	}
}

// runCase 发起一轮 /agent/chat SSE 问答，返回实际发生的工具名列表与最终回答全文。
func runCase(base, question string) ([]string, string, error) {
	reqBody, _ := json.Marshal(map[string]any{"session_id": 0, "question": question})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/api/v1/agent/chat", strings.NewReader(string(reqBody)))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 180 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tools := []string{}
	var text strings.Builder
	seen := map[string]bool{}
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
		case "delta":
			text.WriteString(ev.Delta)
		case "done":
			return tools, text.String(), nil
		case "error":
			return tools, text.String(), fmt.Errorf("%s", ev.Delta)
		}
	}
	return tools, text.String(), scanner.Err()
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
