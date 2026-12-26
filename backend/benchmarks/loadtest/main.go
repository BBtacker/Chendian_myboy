// loadtest 是一个轻量级 HTTP 压测工具，用于 faceTest 项目的并发能力验证。
//
// 特点：
//   - 支持 GET / POST（JSON 或 multipart 图片上传）；multipart 请求体只构建一次
//   - 固定并发 worker + 固定时长，统计成功率、RPS、P50/P90/P95/P99 延迟
//   - 无第三方依赖，可直接 go run 或 go build
//
// 示例：
//
//	go run ./benchmarks/loadtest -label inference -url http://127.0.0.1:8085/extract \
//	    -image /path/to/face.png -expect-status 200 -expect-body '"face_detected":true' \
//	    -concurrency 8 -duration 10s
//
//	go run ./benchmarks/loadtest -label gateway-health -url http://127.0.0.1:8080/health \
//	    -method GET -concurrency 200 -duration 10s
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type headerFlags []string

func (h *headerFlags) String() string { return strings.Join(*h, ", ") }
func (h *headerFlags) Set(v string) error {
	*h = append(*h, v)
	return nil
}

type result struct {
	Label        string         `json:"label"`
	URL          string         `json:"url"`
	Method       string         `json:"method"`
	Concurrency  int            `json:"concurrency"`
	DurationSec  float64        `json:"duration_sec"`
	Total        int            `json:"total"`
	Success      int            `json:"success"`
	Errors       int            `json:"errors"`
	RPS          float64        `json:"rps"`
	SuccessRPS   float64        `json:"success_rps"`
	ErrorRate    float64        `json:"error_rate"`
	LatencyMS    latencySummary `json:"latency_ms"`
	StatusCodes  map[int]int    `json:"status_codes"`
	SampleErrors []string       `json:"sample_errors,omitempty"`
	StartedAt    string         `json:"started_at"`
}

type latencySummary struct {
	Min  float64 `json:"min"`
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
}

type attempt struct {
	duration time.Duration
	ok       bool
	status   int
	errMsg   string
}

func main() {
	var (
		targetURL    = flag.String("url", "http://127.0.0.1:8085/extract", "目标 URL")
		method       = flag.String("method", "", "HTTP 方法，默认：有 -image 时为 POST，否则 GET")
		imagePath    = flag.String("image", "", "multipart 图片路径（字段名由 -field 指定）")
		field        = flag.String("field", "image", "multipart 图片字段名")
		bodyText     = flag.String("body", "", "非 multipart 请求体（例如 JSON 字符串）")
		contentType  = flag.String("content-type", "application/json", "非 multipart 请求的 Content-Type")
		concurrency  = flag.Int("concurrency", 8, "并发 worker 数")
		duration     = flag.Duration("duration", 10*time.Second, "有效压测时长（不含 warmup）")
		warmupReqs   = flag.Int("warmup-reqs", 1, "正式计时前的预热请求数（按顺序执行）")
		timeout      = flag.Duration("timeout", 120*time.Second, "单请求超时")
		expectStatus = flag.Int("expect-status", 0, "期望的 HTTP 状态码；0 表示任意 2xx")
		expectBody   = flag.String("expect-body", "", "期望响应体包含的子串（可选）")
		label        = flag.String("label", "", "结果标签，默认使用 URL 路径")
		jsonOut      = flag.String("json-out", "", "可选：把 JSON 结果写入指定文件")
		headers      headerFlags
	)
	flag.Var(&headers, "header", "额外请求头，可重复：-header 'Authorization: Bearer xxx'")
	flag.Parse()

	if *concurrency <= 0 {
		fatalf("-concurrency 必须 > 0")
	}
	if *duration <= 0 {
		fatalf("-duration 必须 > 0")
	}
	if *imagePath == "" && *bodyText != "" && *method == "" {
		*method = http.MethodPost
	}
	if *method == "" {
		if *imagePath != "" {
			*method = http.MethodPost
		} else {
			*method = http.MethodGet
		}
	}

	body, reqContentType, err := buildBody(*imagePath, *field, *bodyText, *contentType)
	if err != nil {
		fatalf("构建请求体失败: %v", err)
	}

	reqHeaders := http.Header{}
	for _, raw := range headers {
		parts := strings.SplitN(raw, ":", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
			fatalf("非法 -header %q，应为 'Key: Value'", raw)
		}
		reqHeaders.Add(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
	}

	client := &http.Client{
		Timeout: *timeout,
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency * 2,
			MaxConnsPerHost:     *concurrency * 2,
			IdleConnTimeout:     90 * time.Second,
			DisableCompression:  true,
		},
	}

	doOne := func() (int, time.Duration, []byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		defer cancel()
		var rdr io.Reader
		if len(body) > 0 {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, *method, *targetURL, rdr)
		if err != nil {
			return 0, 0, nil, err
		}
		for k, vals := range reqHeaders {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		if reqContentType != "" {
			req.Header.Set("Content-Type", reqContentType)
		}
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			return 0, time.Since(start), nil, err
		}
		defer resp.Body.Close()
		respBody, readErr := io.ReadAll(resp.Body)
		elapsed := time.Since(start)
		return resp.StatusCode, elapsed, respBody, readErr
	}

	if *label == "" {
		if idx := strings.LastIndex(*targetURL, "/"); idx >= 0 && idx+1 < len(*targetURL) {
			*label = strings.Trim((*targetURL)[idx+1:], "/")
		} else {
			*label = "target"
		}
	}

	// 预热
	for i := 0; i < *warmupReqs; i++ {
		status, _, respBody, err := doOne()
		if err != nil {
			fatalf("预热请求失败: %v", err)
		}
		fmt.Fprintf(os.Stderr, "[warmup] %d/%d status=%d body=%s\n", i+1, *warmupReqs, status, truncate(string(respBody), 120))
	}

	startedAt := time.Now().Format(time.RFC3339)
	deadline := time.Now().Add(*duration)
	var (
		mu      sync.Mutex
		all     = make([]attempt, 0, 1024)
		wg      sync.WaitGroup
		startCh = make(chan struct{})
	)

	worker := func() {
		defer wg.Done()
		<-startCh
		local := make([]attempt, 0, 64)
		for time.Now().Before(deadline) {
			status, elapsed, respBody, reqErr := doOne()
			a := attempt{duration: elapsed, status: status}
			bodyStr := truncate(string(respBody), 160)
			switch {
			case reqErr != nil && status == 0:
				a.errMsg = reqErr.Error()
			case reqErr != nil:
				a.errMsg = fmt.Sprintf("read body failed (status %d): %v", status, reqErr)
			case *expectStatus != 0 && status != *expectStatus:
				a.errMsg = fmt.Sprintf("unexpected status %d: %s", status, bodyStr)
			case *expectStatus == 0 && (status < 200 || status >= 300):
				a.errMsg = fmt.Sprintf("status %d: %s", status, bodyStr)
			case *expectBody != "" && !strings.Contains(string(respBody), *expectBody):
				a.errMsg = fmt.Sprintf("response missing %q: %s", *expectBody, bodyStr)
			default:
				a.ok = true
			}
			local = append(local, a)
		}
		mu.Lock()
		all = append(all, local...)
		mu.Unlock()
	}

	measureStart := time.Now()
	for i := 0; i < *concurrency; i++ {
		wg.Add(1)
		go worker()
	}
	close(startCh)
	wg.Wait()
	elapsed := time.Since(measureStart).Seconds()
	if elapsed <= 0 {
		elapsed = 1e-9
	}

	res := summarize(*label, *targetURL, *method, *concurrency, elapsed, all)
	res.StartedAt = startedAt
	fmt.Println(formatReport(res))

	if *jsonOut != "" {
		data, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(*jsonOut, append(data, '\n'), 0o644); err != nil {
			fatalf("写 JSON 结果失败: %v", err)
		}
		fmt.Fprintf(os.Stderr, "结果已写入 %s\n", *jsonOut)
	}
}

func buildBody(imagePath, field, bodyText, contentType string) ([]byte, string, error) {
	if imagePath != "" {
		data, err := os.ReadFile(imagePath)
		if err != nil {
			return nil, "", err
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreateFormFile(field, filepath.Base(imagePath))
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(data); err != nil {
			return nil, "", err
		}
		if err := mw.Close(); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), mw.FormDataContentType(), nil
	}
	if bodyText != "" {
		return []byte(bodyText), contentType, nil
	}
	return nil, "", nil
}

func summarize(label, targetURL, method string, concurrency int, elapsed float64, attempts []attempt) result {
	res := result{
		Label:       label,
		URL:         targetURL,
		Method:      method,
		Concurrency: concurrency,
		DurationSec: round(elapsed, 3),
		Total:       len(attempts),
		StatusCodes: map[int]int{},
	}
	durations := make([]float64, 0, len(attempts))
	for _, a := range attempts {
		durations = append(durations, float64(a.duration.Microseconds())/1000.0)
		if a.status != 0 {
			res.StatusCodes[a.status]++
		}
		if a.ok {
			res.Success++
		} else {
			res.Errors++
			if len(res.SampleErrors) < 5 && a.errMsg != "" {
				res.SampleErrors = append(res.SampleErrors, a.errMsg)
			}
		}
	}
	res.RPS = round(float64(res.Total)/elapsed, 2)
	res.SuccessRPS = round(float64(res.Success)/elapsed, 2)
	if res.Total > 0 {
		res.ErrorRate = round(float64(res.Errors)/float64(res.Total), 4)
	}
	if len(durations) > 0 {
		res.LatencyMS = latencyStats(durations)
	}
	return res
}

func latencyStats(d []float64) latencySummary {
	sort.Float64s(d)
	sum := 0.0
	for _, v := range d {
		sum += v
	}
	return latencySummary{
		Min:  round(d[0], 2),
		Mean: round(sum/float64(len(d)), 2),
		P50:  round(percentile(d, 0.50), 2),
		P90:  round(percentile(d, 0.90), 2),
		P95:  round(percentile(d, 0.95), 2),
		P99:  round(percentile(d, 0.99), 2),
		Max:  round(d[len(d)-1], 2),
	}
}

func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func formatReport(r result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== %s ===\n", r.Label)
	fmt.Fprintf(&b, "target: %s %s | concurrency=%d | duration=%.2fs\n", r.Method, r.URL, r.Concurrency, r.DurationSec)
	fmt.Fprintf(&b, "total=%d success=%d errors=%d error_rate=%.2f%%\n", r.Total, r.Success, r.Errors, r.ErrorRate*100)
	fmt.Fprintf(&b, "rps=%.2f success_rps=%.2f status=%v\n", r.RPS, r.SuccessRPS, r.StatusCodes)
	fmt.Fprintf(&b, "latency(ms): min=%.2f mean=%.2f p50=%.2f p90=%.2f p95=%.2f p99=%.2f max=%.2f\n",
		r.LatencyMS.Min, r.LatencyMS.Mean, r.LatencyMS.P50, r.LatencyMS.P90, r.LatencyMS.P95, r.LatencyMS.P99, r.LatencyMS.Max)
	if len(r.SampleErrors) > 0 {
		fmt.Fprintf(&b, "sample_errors=%q\n", r.SampleErrors)
	}
	return strings.TrimRight(b.String(), "\n")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "loadtest: "+format+"\n", args...)
	os.Exit(1)
}
