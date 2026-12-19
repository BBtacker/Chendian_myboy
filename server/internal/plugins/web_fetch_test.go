package plugins

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// TestWebFetch_ReadOnlyNoApproval 校验 web_fetch 为只读、无需批准，且归属 web-fetch 插件。
func TestWebFetch_ReadOnlyNoApproval(t *testing.T) {
	reg := agent.NewToolRegistry()
	reg.Register("web-fetch", agent.Tool{Name: "web_fetch"}, webFetchExecutor)

	if reg.RequiresApproval("web_fetch") {
		t.Error("web_fetch 是只读操作，不应要求人工批准")
	}
	if reg.OwnerOf("web_fetch") != "web-fetch" {
		t.Errorf("web_fetch 应归属 web-fetch 插件，got:%q", reg.OwnerOf("web_fetch"))
	}
	if len(reg.ToolsFor([]string{"web-fetch"})) != 1 {
		t.Error("web-fetch 启用时 web_fetch 应出现在可用工具中")
	}
}

// TestWebFetch_RejectsPrivateTarget 校验 SSRF 防护：内网/本机/云元数据被拒绝，公网 IP 放行。
func TestWebFetch_RejectsPrivateTarget(t *testing.T) {
	for _, target := range []string{
		"http://127.0.0.1/admin",
		"http://localhost:8080/api",
		"http://192.168.1.5/",
		"http://10.0.0.1/x",
		"http://172.16.0.1/x",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/x", // CGNAT
	} {
		if err := rejectPrivateWebTarget(target); err == nil {
			t.Errorf("应拒绝内网目标 %q", target)
		}
	}
	// 公网 IP（纯字面量，不做 DNS）应放行
	for _, target := range []string{
		"http://8.8.8.8/",
		"https://1.1.1.1/",
	} {
		if err := rejectPrivateWebTarget(target); err != nil {
			t.Errorf("公网目标 %q 不应被拒绝: %v", target, err)
		}
	}
}

// TestWebFetch_BlockedIPRanges 校验新增的保留网段与 IPv4-mapped IPv6 变形写法同样被拦截。
func TestWebFetch_BlockedIPRanges(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "0.1.2.3", // 0.0.0.0/8
		"198.18.0.1", "198.19.255.254", // 基准测试保留段
		"192.0.2.1", "198.51.100.1", "203.0.113.1", // TEST-NET
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", // IPv4-mapped IPv6
		"fc00::1", "fe80::1", "::1",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("测试用例 IP 非法: %s", s)
		}
		if !isBlockedIP(ip) {
			t.Errorf("%s 应被判为敏感地址并拦截", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2001:4860:4860::8888"} {
		if isBlockedIP(net.ParseIP(s)) {
			t.Errorf("公网地址 %s 不应被拦截", s)
		}
	}
}

// TestWebFetch_ResolvePublicIPs 校验连接期解析函数：字面量内网/映射地址直接拒绝。
func TestWebFetch_ResolvePublicIPs(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1", "::ffff:10.0.0.1", "0.0.0.0", "10.1.2.3"} {
		if _, err := resolvePublicIPs(context.Background(), host); err == nil {
			t.Errorf("resolvePublicIPs(%q) 应拒绝内网/保留地址", host)
		}
	}
	ips, err := resolvePublicIPs(context.Background(), "8.8.8.8")
	if err != nil || len(ips) != 1 {
		t.Errorf("resolvePublicIPs(8.8.8.8) 应放行: ips=%v err=%v", ips, err)
	}
}

// TestWebFetch_OnlyHttpHttps 校验非 http/https 协议在 fetch 入口同样被拦截。
func TestWebFetch_OnlyHttpHttps(t *testing.T) {
	for _, raw := range []string{"ftp://x.com/a", "file:///etc/passwd", "javascript:alert(1)", "data:text/plain,hi"} {
		if _, err := validateWebURL(raw); err == nil {
			t.Errorf("应拒绝非 http(s) 协议 %q", raw)
		}
	}
}

// TestWebFetch_NilContextRejected 校验绕过受管上下文调用被拒绝。
func TestWebFetch_NilContextRejected(t *testing.T) {
	if _, err := webFetchExecutor(nil, []byte(`{"url":"https://example.com"}`)); err == nil {
		t.Error("nil 上下文应被拒绝")
	}
}

// TestWebFetch_FetchRoundTrip 用本地测试服务验证：抓取成功、抽取标题与正文。
func TestWebFetch_FetchRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><html><head><title>质检样本</title></head>
			<body><h1>标题</h1><script>var x=1;</script><style>.a{}</style>
			<p>第一段正文，用于校验抓取抽取。</p></body></html>`))
	}))
	defer srv.Close()

	// 直连本地服务，绕开 SSRF 校验，单独验证 GET→抽取逻辑
	out, err := fetchPageText(&http.Client{}, srv.URL)
	if err != nil {
		t.Fatalf("fetchPageText 返回错误: %v", err)
	}
	m := out.(map[string]any)
	if m["ok"] != true {
		t.Fatalf("应抓取成功，got: %v", m["error"])
	}
	if m["title"] != "质检样本" {
		t.Errorf("标题抽取错误: got %q", m["title"])
	}
	text := m["text"].(string)
	if !strings.Contains(text, "第一段正文") || strings.Contains(text, "<p>") {
		t.Errorf("正文抽取不正确: got %q", text)
	}
}

// TestWebFetch_Truncation 校验超长正文被截断并标记。
func TestWebFetch_Truncation(t *testing.T) {
	big := strings.Repeat("甲乙丙丁", 3000) // > 8000 字符
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<p>" + big + "</p>"))
	}))
	defer srv.Close()

	out, err := fetchPageText(&http.Client{}, srv.URL)
	if err != nil {
		t.Fatalf("fetchPageText 返回错误: %v", err)
	}
	m := out.(map[string]any)
	if m["ok"] != true {
		t.Fatalf("应抓取成功，got: %v", m["error"])
	}
	if m["truncated"] != true {
		t.Error("超长正文应标记截断")
	}
	if got := len(m["text"].(string)); got > webFetchMaxText {
		t.Errorf("截断后正文超过上限: %d > %d", got, webFetchMaxText)
	}
}
