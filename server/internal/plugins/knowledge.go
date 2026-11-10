package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/milvus"
)

// KnowledgeBase 知识库插件（kb-search）。
// 让智能体具备 RAG 检索能力：knowledge/ 目录下的 .md 文档（SOP/处置方案等）
// 分块后经 Flask /embed_text（CLIP 文本编码器）向量化入 Milvus kb_chunks 集合，
// kb_search 工具按语义检索最相关的知识块回喂给模型。
// knowledge/ 文档为 source of truth，Milvus 只是派生索引（启动时自动重建）。
type KnowledgeBase struct {
	dir      string // 知识库文档目录（.md）
	inferURL string // Flask 推理服务基地址
	client   *http.Client
}

// NewKnowledgeBase 指定知识库文档目录构造插件。
func NewKnowledgeBase(dir string) *KnowledgeBase {
	return &KnowledgeBase{
		dir:    dir,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *KnowledgeBase) Info() agent.PluginInfo {
	return agent.PluginInfo{
		Name:        "kb-search",
		Version:     "0.1.0",
		Description: "知识库（RAG）：将 knowledge/ 目录下的 SOP/处置方案文档分块向量化入 Milvus，提供 kb_search 语义检索工具，让智能体回答处置方案、操作规程类问题时先查库再作答。",
		Requires:    []string{"core-chat"},
	}
}

func (p *KnowledgeBase) Init(ctx *agent.PluginContext) error {
	if ctx.Kernel != nil {
		p.inferURL = ctx.Kernel.InferenceURL()
	}
	ctx.Kernel.Tools().Register(p.Info().Name, agent.Tool{
		Name:        "kb_search",
		Description: "语义检索知识库（SOP/处置方案/操作规程文档）。回答『遇到某种缺陷该怎么处理』『标准操作流程』等问题时，应先调用本工具检索再作答，引用知识块内容并注明出处文档。",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"query":{"type":"string","description":"检索问题（自然语言，如：涂层剥落缺陷的处置流程）"},
				"k":{"type":"integer","description":"返回条数，默认 4，最大 8"}
			},
			"required":["query"]
		}`),
	}, p.searchExecutor)
	return nil
}

// Start 启动时异步重建知识库索引（Milvus/推理服务不可用时仅告警，不阻塞启动）。
func (p *KnowledgeBase) Start(ctx *agent.PluginContext) error {
	go func() {
		n, err := p.Reindex()
		if err != nil {
			fmt.Printf("[kb-search] 知识库索引重建失败: %v\n", err)
			return
		}
		fmt.Printf("[kb-search] 知识库索引就绪，共 %d 个知识块（%s）\n", n, p.dir)
	}()
	return nil
}

func (p *KnowledgeBase) Stop(ctx *agent.PluginContext) error { return nil }

// kbChunk 一个知识块。
type kbChunk struct {
	Title string
	Text  string
}

// Reindex 全量重建知识库索引：每个 .md 文档分块 → 删旧 → 逐块向量化 → 入 Milvus。
// 返回入库的知识块总数。目录不存在返回 0。
func (p *KnowledgeBase) Reindex() (int, error) {
	if strings.TrimSpace(p.dir) == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("读取知识库目录失败: %w", err)
	}

	docs := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			docs = append(docs, e.Name())
		}
	}
	sort.Strings(docs)

	total := 0
	for _, doc := range docs {
		raw, err := os.ReadFile(filepath.Join(p.dir, doc))
		if err != nil {
			return total, fmt.Errorf("读取文档 %s 失败: %w", doc, err)
		}
		chunks := chunkMarkdown(string(raw))
		// 先删该文档旧块（幂等重建）
		if err := milvus.DeleteKBByDoc(doc); err != nil {
			return total, fmt.Errorf("清理旧索引失败(%s): %w", doc, err)
		}
		for i, ch := range chunks {
			vec, err := p.embedText(ch.Text)
			if err != nil {
				return total, fmt.Errorf("文本向量化失败(%s#%d): %w", doc, i, err)
			}
			chunkID := fmt.Sprintf("%s#%d", doc, i)
			if err := milvus.UpsertKBChunk(chunkID, doc, ch.Title, ch.Text, i, vec); err != nil {
				return total, err
			}
			total++
		}
	}
	return total, nil
}

// searchExecutor kb_search 工具实现：查询向量化 → Milvus 语义检索 → 命中块回喂。
func (p *KnowledgeBase) searchExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		Query string `json:"query"`
		K     int    `json:"k"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return map[string]any{"ok": false, "error": "query 不能为空"}, nil
	}
	k := req.K
	if k <= 0 {
		k = 4
	}
	if k > 8 {
		k = 8
	}

	vec, err := p.embedText(query)
	if err != nil {
		return map[string]any{"ok": false, "error": "查询向量化失败（推理服务不可用？）: " + err.Error()}, nil
	}
	hits, err := milvus.SearchKB(vec, k)
	if err != nil {
		return map[string]any{"ok": false, "error": "知识库检索失败（Milvus 不可用？）: " + err.Error()}, nil
	}
	if len(hits) == 0 {
		return map[string]any{"ok": true, "hits": []any{}, "note": "知识库暂无内容或未命中，请基于通用知识回答并说明未检索到相关文档"}, nil
	}
	type hitOut struct {
		Doc    string  `json:"doc"`
		Title  string  `json:"title"`
		Text   string  `json:"text"`
		Score  float32 `json:"score"`
		ChunkID string `json:"chunk_id"`
	}
	out := make([]hitOut, 0, len(hits))
	for _, h := range hits {
		out = append(out, hitOut{Doc: h.Doc, Title: h.Title, Text: h.Text, Score: h.Score, ChunkID: h.ChunkID})
	}
	return map[string]any{"ok": true, "hits": out}, nil
}

// embedText 调 Flask /embed_text 将文本编码为 768 维归一化向量。
func (p *KnowledgeBase) embedText(text string) ([]float32, error) {
	if strings.TrimSpace(p.inferURL) == "" {
		return nil, fmt.Errorf("推理服务地址未配置")
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	resp, err := p.client.Post(p.inferURL+"/embed_text", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("推理服务返回 %d", resp.StatusCode)
	}
	var out struct {
		Embedding []float32 `json:"embedding"`
		Dim       int       `json:"dim"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("解析向量化响应失败: %w", err)
	}
	if len(out.Embedding) == 0 {
		return nil, fmt.Errorf("推理服务返回空向量")
	}
	return out.Embedding, nil
}

// chunkMarkdown 文档分块：
//  1. 按 Markdown 标题行（# ~ ######）切分为小节，标题行作为块 title；
//   - 文档开头无标题的引言归入首个块，title 取文档文件名主体；
//  2. 单块正文超过 chunkMaxRunes（900 字符）时按空行段落继续切分，
//     每块不超过 chunkTargetRunes（600 字符），保证向量语义聚焦。
// 空白块丢弃；中文按 rune 计数避免截断乱码。
func chunkMarkdown(content string) []kbChunk {
	const (
		chunkTargetRunes = 600
		chunkMaxRunes    = 900
	)

	lines := strings.Split(content, "\n")
	type section struct {
		title string
		body  []string
	}
	sections := []section{{title: "", body: nil}}
	for _, ln := range lines {
		if isMarkdownHeading(ln) {
			sections = append(sections, section{title: strings.TrimSpace(strings.TrimLeft(ln, "# "))})
			continue
		}
		sections[len(sections)-1].body = append(sections[len(sections)-1].body, ln)
	}

	chunks := make([]kbChunk, 0, len(sections))
	for _, sec := range sections {
		text := strings.TrimSpace(strings.Join(sec.body, "\n"))
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) <= chunkMaxRunes {
			chunks = append(chunks, kbChunk{Title: sec.title, Text: text})
			continue
		}
		// 超长小节：按段落聚合切分
		paras := strings.Split(text, "\n\n")
		cur := &strings.Builder{}
		flush := func() {
			if t := strings.TrimSpace(cur.String()); t != "" {
				chunks = append(chunks, kbChunk{Title: sec.title, Text: t})
			}
			cur.Reset()
		}
		for _, para := range paras {
			if utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(para) > chunkTargetRunes && cur.Len() > 0 {
				flush()
			}
			cur.WriteString(para)
			cur.WriteString("\n\n")
		}
		flush()
	}
	return chunks
}

// isMarkdownHeading 判断一行是否为 Markdown 标题（# ~ ###### + 空格）。
func isMarkdownHeading(line string) bool {
	t := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(t, "#") {
		return false
	}
	hashes := 0
	for _, r := range t {
		if r == '#' {
			hashes++
			continue
		}
		break
	}
	return hashes <= 6 && len(t) > hashes && t[hashes] == ' '
}
