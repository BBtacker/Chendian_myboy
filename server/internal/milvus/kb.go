// kb.go 知识库向量索引（Milvus kb_chunks 集合）。
//
// 设计要点（与 defect_cases 同源约定）：
//   - knowledge/ 目录下的 .md 文档为 source of truth，这里只是派生索引；
//   - 主键 chunk_id = "<doc>#<序号>"（VarChar），按文档删除后重建即幂等；
//   - 文本向量用 Flask /embed_text（CLIP 文本编码器，768 维，与图像同空间）；
//   - 检索 FLAT + COSINE，任何失败仅返回 error，由调用方降级。
package milvus

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/milvus-io/milvus-sdk-go/v2/entity"
)

const kbCollection = "kb_chunks"

// KBHit 知识库检索命中项。
type KBHit struct {
	ChunkID string
	Doc     string
	Title   string
	Text    string
	Score   float32
}

// ensureKBCollection 幂等建知识库集合 + 索引 + load（惰性，首次使用时调用）。
func ensureKBCollection(ctx context.Context) error {
	exists, err := cli.HasCollection(ctx, kbCollection)
	if err != nil {
		return fmt.Errorf("查询知识库集合失败: %w", err)
	}
	if !exists {
		schema := entity.NewSchema().WithName(kbCollection).
			WithDescription("BCDD Agent 知识库向量索引（knowledge/*.md 的派生索引）")
		schema.WithField(entity.NewField().WithName("chunk_id").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(256).WithIsPrimaryKey(true))
		schema.WithField(entity.NewField().WithName("embedding").
			WithDataType(entity.FieldTypeFloatVector).WithDim(dim))
		schema.WithField(entity.NewField().WithName("doc").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(256))
		schema.WithField(entity.NewField().WithName("title").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(256))
		schema.WithField(entity.NewField().WithName("text").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(4096))
		schema.WithField(entity.NewField().WithName("pos").
			WithDataType(entity.FieldTypeInt64))
		if err := cli.CreateCollection(ctx, schema, 1); err != nil {
			return fmt.Errorf("创建知识库集合失败: %w", err)
		}
		log.Printf("[Milvus] 知识库集合 %s 创建成功", kbCollection)
	}
	idx, err := entity.NewIndexFlat(entity.COSINE)
	if err != nil {
		return fmt.Errorf("构建知识库索引参数失败: %w", err)
	}
	if err := cli.CreateIndex(ctx, kbCollection, "embedding", idx, false); err != nil {
		log.Printf("[Milvus] 知识库 CreateIndex 提示（可能已存在）: %v", err)
	}
	if err := cli.LoadCollection(ctx, kbCollection, false); err != nil {
		return fmt.Errorf("加载知识库集合失败: %w", err)
	}
	return nil
}

// UpsertKBChunk 写入/覆盖一个知识块向量（幂等）。
func UpsertKBChunk(chunkID, doc, title, text string, pos int, vec []float32) error {
	mu.RLock()
	c := cli
	ok := enabled
	mu.RUnlock()
	if !ok || c == nil {
		return fmt.Errorf("Milvus 未就绪")
	}
	if len(vec) != dim {
		return fmt.Errorf("向量维度不符: got %d want %d", len(vec), dim)
	}
	// 截断超长文本，避免超出 VarChar 上限导致写入失败
	if len(text) > 4000 {
		text = text[:4000]
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ensureKBCollection(ctx); err != nil {
		return err
	}

	cols := []entity.Column{
		entity.NewColumnVarChar("chunk_id", []string{chunkID}),
		entity.NewColumnFloatVector("embedding", dim, [][]float32{vec}),
		entity.NewColumnVarChar("doc", []string{doc}),
		entity.NewColumnVarChar("title", []string{title}),
		entity.NewColumnVarChar("text", []string{text}),
		entity.NewColumnInt64("pos", []int64{int64(pos)}),
	}
	if _, err := c.Upsert(ctx, kbCollection, "", cols...); err != nil {
		return fmt.Errorf("upsert 知识块失败(%s): %w", chunkID, err)
	}
	return nil
}

// SearchKB 按向量检索最相似的 k 条知识块。
func SearchKB(vec []float32, k int) ([]KBHit, error) {
	mu.RLock()
	c := cli
	ok := enabled
	mu.RUnlock()
	if !ok || c == nil {
		return nil, fmt.Errorf("Milvus 未就绪")
	}
	if len(vec) != dim {
		return nil, fmt.Errorf("向量维度不符: got %d want %d", len(vec), dim)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ensureKBCollection(ctx); err != nil {
		return nil, err
	}

	sp, err := entity.NewIndexFlatSearchParam()
	if err != nil {
		return nil, fmt.Errorf("构建检索参数失败: %w", err)
	}
	results, err := c.Search(ctx, kbCollection, nil, "",
		[]string{"chunk_id", "doc", "title", "text"},
		[]entity.Vector{entity.FloatVector(vec)},
		"embedding", entity.COSINE, k, sp,
	)
	if err != nil {
		return nil, fmt.Errorf("知识库检索失败: %w", err)
	}
	if len(results) == 0 {
		return nil, nil
	}

	hits := make([]KBHit, 0, k)
	rs := results[0]
	for i := 0; i < rs.ResultCount; i++ {
		var chunkID, doc, title, text string
		if cv, okc := rs.IDs.(*entity.ColumnVarChar); okc {
			chunkID, _ = cv.ValueByIdx(i)
		}
		for _, f := range rs.Fields {
			cv, okc := f.(*entity.ColumnVarChar)
			if !okc {
				continue
			}
			switch f.Name() {
			case "doc":
				doc, _ = cv.ValueByIdx(i)
			case "title":
				title, _ = cv.ValueByIdx(i)
			case "text":
				text, _ = cv.ValueByIdx(i)
			}
		}
		score := float32(0)
		if i < len(rs.Scores) {
			score = rs.Scores[i]
		}
		hits = append(hits, KBHit{ChunkID: chunkID, Doc: doc, Title: title, Text: text, Score: score})
	}
	return hits, nil
}

// DeleteKBByDoc 删除某文档的全部知识块（重建前调用，幂等：不存在不报错）。
func DeleteKBByDoc(doc string) error {
	mu.RLock()
	c := cli
	ok := enabled
	mu.RUnlock()
	if !ok || c == nil {
		return fmt.Errorf("Milvus 未就绪")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ensureKBCollection(ctx); err != nil {
		return err
	}
	expr := fmt.Sprintf("doc == \"%s\"", doc)
	if err := c.Delete(ctx, kbCollection, "", expr); err != nil {
		return fmt.Errorf("删除知识块失败(doc=%s): %w", doc, err)
	}
	return nil
}
