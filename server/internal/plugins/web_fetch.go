package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/agent"
)

// web_fetch 限额与超时
const (
	webFetchMaxBody      = 2 << 20          // 原始响应体上限 2MB，超出直接拒绝
	webFetchMaxText      = 8000             // 交给模型的正文截断长度（字符）
	webFetchTimeout      = 10 * time.Second // 单次抓取总超时
	webFetchMaxRedirects = 5                // 最多跟随重定向次数
	webFetchMaxImages    = 8                // 返回给模型的图片数量上限
	webFetchMaxVideos    = 4                // 返回给模型的视频数量上限
)

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reTag         = regexp.MustCompile(`(?s)<[^>]+>`)
	reSpace       = regexp.MustCompile(`[ \t\r\n]+`)
	reTitle       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

	// 媒体资源抽取
	reImgTag    = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	reMediaSrc  = regexp.MustCompile(`(?is)(?:\bsrc|data-src|data-original)\s*=\s*["']([^"']+)["']`)
	reMediaAlt  = regexp.MustCompile(`(?is)\balt\s*=\s*["']([^"']*)["']`)
	reOgImage   = regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)=["']og:image["'][^>]*content=["']([^"']+)["']`)
	reSourceTag = regexp.MustCompile(`(?is)<source\b[^>]*>`)
	reVideoTag  = regexp.MustCompile(`(?is)<video\b[^>]*>`)
	reVideoLink = regexp.MustCompile(`(?i)https?://[^\s"'<>\\]+\.(?:mp4|webm|mov)(?:\?[^\s"'<>\\]*)?`)
	reBiliVideo = regexp.MustCompile(`https?://(?:www\.bilibili\.com/video/(BV[0-9A-Za-z]+)|b23\.tv/[0-9A-Za-z]+)`)
	reYouTube   = regexp.MustCompile(`https?://(?:www\.youtube\.com/watch\?(?:[^"'\s<>]*&)?v=([\w-]+)|youtu\.be/([\w-]+))`)
)

// WebFetch 网页抓取插件（web-fetch）。
// 提供 web_fetch 工具：以只读方式抓取指定网页正文文本并返回给模型参考。
// 关键安全边界（在插件内部强制）：
//   - 仅 http/https（复用 validateWebURL 白名单）；
//   - SSRF 防护：禁止回环/私有/链路本地/组播/保留地址与云元数据(169.254.169.254)，
//     重定向的每一跳都重新校验；
//   - 只读、无副作用，无需人工批准。
//
// 不控制浏览器、不执行 JS，仅做一次 HTTP GET 并抽取正文。
type WebFetch struct{}

func (p WebFetch) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "web-fetch",
		Version:     "0.1.0",
		Description: "网页抓取：提供 web_fetch 工具，抓取指定网页正文文本返回给模型（只读，仅 http/https，自动拒绝内网/云元数据地址）。",
		Requires:    []string{"core-chat"},
	}
}

func (p WebFetch) Init(ctx *agent.PluginContext) error {
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name: "web_fetch",
		Description: "抓取指定网页，返回正文文本以及页面中的图片、视频资源链接。url 必须是 http:// 或 https://。" +
			"返回结构：text=正文摘要、images=[{url,alt}]、videos=[{url,embed}]（embed 为 B站/YouTube 的可直接内嵌播放器地址）。" +
			"回答涉及科普/介绍/资料类内容时，请把相关图片用 Markdown 语法 ![alt](url) 内嵌到对应段落，" +
			"B站/YouTube 视频用 <iframe src=\"embed地址\" ...></iframe> 内嵌播放器（无 embed 则给 [标题](url) 链接），" +
			"只选用与回答内容相关的媒体，放在对应文字说明之后，不要堆砌。" +
			"本工具只读不产生副作用，自动拒绝内网与本机地址，正文会截断为摘要。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"url":{"type":"string","description":"要抓取的 http/https 网页地址，如 https://en.wikipedia.org/wiki/Blade；也可传搜索引擎结果页（如 https://www.bing.com/search?q=关键词）做资料/配图检索"}},
			"required":["url"]
		}`),
	}, webFetchExecutor)
	return nil
}

func (p WebFetch) Start(ctx *agent.PluginContext) error { return nil }

func (p WebFetch) Stop(ctx *agent.PluginContext) error { return nil }

// webFetchExecutor 校验 URL → SSRF 防护 → GET → 抽取正文。
func webFetchExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	if tctx == nil {
		return nil, errors.New("工具执行上下文缺失")
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	target, err := validateWebURL(req.URL)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	if err := rejectPrivateWebTarget(target); err != nil {
		return map[string]any{"ok": false, "error": "已拒绝抓取: " + err.Error()}, nil
	}
	return fetchPageText(webFetchClient(), target)
}

// resolvePublicIPs 解析主机名为 IP 列表，并要求全部为公网地址（任一命中内网/保留段即整体拒绝）。
// 字面量 IP 不做 DNS；localhost/.localhost/.local 直接拒绝。
func resolvePublicIPs(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, errors.New("缺少主机名")
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = append(ips, ip)
	} else {
		lhost := strings.ToLower(host)
		if lhost == "localhost" || strings.HasSuffix(lhost, ".localhost") || strings.HasSuffix(lhost, ".local") {
			return nil, errors.New("禁止访问本机/本地地址")
		}
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, lhost)
		if err != nil {
			return nil, fmt.Errorf("域名解析失败: %w", err)
		}
		for _, a := range addrs {
			if a.IP != nil {
				ips = append(ips, a.IP)
			}
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("无法解析主机地址")
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return nil, fmt.Errorf("禁止访问内网/本机/保留地址 %s", ip)
		}
	}
	return ips, nil
}

// rejectPrivateWebTarget SSRF 防护：目标主机解析后必须是公网地址。
func rejectPrivateWebTarget(target string) error {
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	_, err = resolvePublicIPs(context.Background(), u.Hostname())
	return err
}

// safeDialContext 在真正建立连接时重新解析并校验 IP，然后直接拨打已校验的 IP 字面量。
// 由于连接阶段不会再做第二次 DNS 解析，消除了"校验时是公网 IP、连接时变成内网 IP"的
// DNS rebinding 时间差窗口（TLS SNI 仍由 http.Transport 按 URL 主机名自动设置）。
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := resolvePublicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	var lastErr error
	for _, ip := range ips {
		conn, derr := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的公网地址")
	}
	return nil, lastErr
}

// isBlockedIP 判断 IP 是否可能指向内网/本机/云元数据等敏感网段。
func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	// 链路本地单播/组播（含 169.254.169.254 云元数据）、接口本地组播、组播
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	ip4 := ip.To4()
	if ip4 == nil {
		// IPv6：仅放行全局单播（ULA/保留仍拦截）
		return ip.IsLinkLocalUnicast() || !ip.IsGlobalUnicast() || ip.IsPrivate()
	}
	// IPv4 私有网段
	if ip4[0] == 10 ||
		(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
		(ip4[0] == 192 && ip4[1] == 168) {
		return true
	}
	// 0.0.0.0/8 "本网络"、169.254/16 链路本地、100.64/10 CGNAT(RFC6598)、
	// 198.18/15 基准测试保留段、192.0.0.0/24 保留、TEST-NET-1/2/3 文档保留段、224/4+ 组播/保留
	return ip4[0] == 0 ||
		(ip4[0] == 169 && ip4[1] == 254) ||
		(ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127) ||
		(ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19)) ||
		(ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0) ||
		(ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 2) ||
		(ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100) ||
		(ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113) ||
		ip4[0] >= 224
}

// webFetchClient 构造带超时、禁用 keep-alive、且每一跳重定向都做 SSRF 校验的客户端。
// 连接层使用 safeDialContext：每次建连都重新解析并直接拨打已校验的公网 IP，防 DNS rebinding。
func webFetchClient() *http.Client {
	return &http.Client{
		Timeout: webFetchTimeout,
		Transport: &http.Transport{
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 5 * time.Second,
			DialContext:         safeDialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= webFetchMaxRedirects {
				return errors.New("重定向次数过多")
			}
			return rejectPrivateWebTarget(req.URL.String())
		},
	}
}

// fetchPageText GET 目标并抽取正文。不含 SSRF 校验（由调用方在前置执行），便于测试直连本地服务。
func fetchPageText(client *http.Client, target string) (any, error) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return map[string]any{"ok": false, "error": "构造请求失败: " + err.Error()}, nil
	}
	req.Header.Set("User-Agent", "BCDD-Agent/0.1")
	req.Header.Set("Accept", "text/html,text/plain;q=0.9,*/*;q=0.5")

	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "error": "抓取失败: " + err.Error()}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return map[string]any{"ok": false, "error": fmt.Sprintf("HTTP 状态码 %d", resp.StatusCode)}, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxBody+1))
	if err != nil {
		return map[string]any{"ok": false, "error": "读取响应失败: " + err.Error()}, nil
	}
	if len(body) > webFetchMaxBody {
		return map[string]any{"ok": false, "error": "页面内容过大，已拒绝（>2MB）"}, nil
	}

	text := htmlToText(body)
	title := pageTitle(body)
	truncated := len(text) > webFetchMaxText
	if truncated {
		text = text[:webFetchMaxText]
	}
	images, videos := extractMedia(target, body)
	return map[string]any{
		"ok":        true,
		"url":       target,
		"title":     title,
		"text":      text,
		"images":    images,
		"videos":    videos,
		"truncated": truncated,
		"bytes":     len(body),
	}, nil
}

// extractMedia 从 HTML 中抽取图片与视频资源链接（相对地址按页面 URL 绝对化）。
// 图片取 og:image + <img>（含 data-src 懒加载），视频取 <video>/<source> 直链、
// .mp4/.webm 直链与 B站/YouTube 视频链接（附可直接内嵌的播放器 embed 地址）。
// 仅保留 http/https 外链，去重并限量，防止把模型上下文塞爆。
func extractMedia(pageURL string, body []byte) (images []map[string]string, videos []map[string]string) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return []map[string]string{}, []map[string]string{}
	}
	seen := map[string]bool{}

	abs := func(raw string) string {
		raw = strings.TrimSpace(html.UnescapeString(raw))
		if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "blob:") {
			return ""
		}
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		absURL := base.ResolveReference(u)
		if absURL.Scheme != "http" && absURL.Scheme != "https" {
			return ""
		}
		return absURL.String()
	}

	images = []map[string]string{}
	if m := reOgImage.FindSubmatch(body); len(m) >= 2 {
		if u := abs(string(m[1])); u != "" && !seen[u] {
			seen[u] = true
			images = append(images, map[string]string{"url": u, "alt": "页面主图"})
		}
	}
	for _, tag := range reImgTag.FindAllString(string(body), -1) {
		if len(images) >= webFetchMaxImages {
			break
		}
		src := reMediaSrc.FindStringSubmatch(tag)
		if len(src) < 2 {
			continue
		}
		u := abs(src[1])
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		alt := ""
		if a := reMediaAlt.FindStringSubmatch(tag); len(a) >= 2 {
			alt = strings.TrimSpace(a[1])
			if len(alt) > 60 {
				alt = string([]rune(alt)[:60]) // 按 rune 截断，避免切坏多字节字符
			}
		}
		images = append(images, map[string]string{"url": u, "alt": alt})
	}

	videos = []map[string]string{}
	addVideo := func(link, embed string) {
		if len(videos) >= webFetchMaxVideos || link == "" || seen[link] {
			return
		}
		seen[link] = true
		v := map[string]string{"url": link}
		if embed != "" {
			v["embed"] = embed
		}
		videos = append(videos, v)
	}
	// <video>/<source> 标签直链
	for _, tag := range append(reVideoTag.FindAllString(string(body), -1), reSourceTag.FindAllString(string(body), -1)...) {
		if len(videos) >= webFetchMaxVideos {
			break
		}
		if m := reMediaSrc.FindStringSubmatch(tag); len(m) >= 2 {
			if u := abs(m[1]); u != "" {
				addVideo(u, "")
			}
		}
	}
	// .mp4/.webm/.mov 直链
	for _, m := range reVideoLink.FindAllString(string(body), webFetchMaxVideos*2) {
		if len(videos) >= webFetchMaxVideos {
			break
		}
		if u := abs(m); u != "" {
			addVideo(u, "")
		}
	}
	// B站视频 → 官方播放器 embed；b23.tv 短链无 BV 号只给原链接
	for _, m := range reBiliVideo.FindAllStringSubmatch(string(body), webFetchMaxVideos*2) {
		if len(videos) >= webFetchMaxVideos {
			break
		}
		if m[1] != "" {
			addVideo(fmt.Sprintf("https://www.bilibili.com/video/%s", m[1]),
				fmt.Sprintf("https://player.bilibili.com/player.html?bvid=%s&autoplay=0&high_quality=1", m[1]))
		} else {
			addVideo(m[0], "")
		}
	}
	// YouTube 视频 → embed 播放器
	for _, m := range reYouTube.FindAllStringSubmatch(string(body), webFetchMaxVideos*2) {
		if len(videos) >= webFetchMaxVideos {
			break
		}
		id := m[1]
		if id == "" {
			id = m[2]
		}
		addVideo(fmt.Sprintf("https://www.youtube.com/watch?v=%s", id),
			fmt.Sprintf("https://www.youtube.com/embed/%s", id))
	}
	return images, videos
}

// htmlToText 抽取可见正文：先剔除脚本/样式，再剥标签、解码实体、压缩空白。
func htmlToText(b []byte) string {
	s := reScriptStyle.ReplaceAllString(string(b), " ")
	s = reTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// pageTitle 提取 <title> 内容。
func pageTitle(b []byte) string {
	m := reTitle.FindSubmatch(b)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(reSpace.ReplaceAllString(html.UnescapeString(string(m[1])), " "))
}
