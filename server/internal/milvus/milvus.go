// Package milvus 相似缺陷案例向量索引（Milvus standalone）
//
// 设计要点：
//   - Milvus 是派生索引，MySQL 为 source of truth；记录插入/删除时异步同步到这里
//   - 主键直接用 history_id（一条检测记录 = 一个向量），upsert 天然幂等
//   - Search 只取 IDs+Scores，元数据由 MySQL JOIN 补全（向量与标签解耦）
//   - 索引用 FLAT + COSINE（小数据量免调参，后期量大再换 HNSW/IVF）
//   - 任何失败仅返回 error，由调用方记日志降级，绝不阻塞检测主流程
package milvus

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus-sdk-go/v2/entity"
)

const (
	collectionName = "defect_cases"
	dim            = 768 // CLIP ViT-L/14 pooled 特征维度
)

var (
	mu      sync.RWMutex
	cli     client.Client
	enabled bool
)

// Init 连接 Milvus 并确保集合/索引就绪（幂等，可重复调用）。
// 失败不 panic，仅返回 error，服务以 enabled=false 降级运行。
func Init(host, port string) error {
	mu.Lock()
	defer mu.Unlock()
	enabled = false
	cli = nil

	addr := fmt.Sprintf("%s:%s", host, port)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := client.NewGrpcClient(ctx, addr)
	if err != nil {
		return fmt.Errorf("连接 Milvus(%s) 失败: %w", addr, err)
	}
	cli = c
	if err := ensureCollection(ctx); err != nil {
		cli = nil
		c.Close()
		return fmt.Errorf("初始化 Milvus 集合失败: %w", err)
	}
	enabled = true
	log.Printf("[Milvus] 连接成功: %s（集合 %s，%d 维 FLAT/COSINE）", addr, collectionName, dim)
	return nil
}

// Enabled 是否可用（Init 成功后为 true）
func Enabled() bool {
	mu.RLock()
	defer mu.RUnlock()
	return enabled
}

// Close 关闭连接
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if cli != nil {
		cli.Close()
		cli = nil
	}
	enabled = false
}

// ensureCollection 幂等建集合 + 建索引 + load。
// Schema：history_id(Int64 主键) / embedding(FloatVector 768) /
// region(crop|global) / result(ok|ng) / defect_type / mode(blade_type)。
func ensureCollection(ctx context.Context) error {
	exists, err := cli.HasCollection(ctx, collectionName)
	if err != nil {
		return fmt.Errorf("查询集合是否存在失败: %w", err)
	}
	if !exists {
		schema := entity.NewSchema().WithName(collectionName).
			WithDescription("BCDD 相似缺陷案例向量索引（MySQL detection_records 的派生索引）")
		schema.WithField(entity.NewField().WithName("history_id").
			WithDataType(entity.FieldTypeInt64).WithIsPrimaryKey(true))
		schema.WithField(entity.NewField().WithName("embedding").
			WithDataType(entity.FieldTypeFloatVector).WithDim(dim))
		schema.WithField(entity.NewField().WithName("region").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(16))
		schema.WithField(entity.NewField().WithName("result").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(8))
		schema.WithField(entity.NewField().WithName("defect_type").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(32))
		schema.WithField(entity.NewField().WithName("mode").
			WithDataType(entity.FieldTypeVarChar).WithMaxLength(32))

		if err := cli.CreateCollection(ctx, schema, 1); err != nil {
			return fmt.Errorf("创建集合失败: %w", err)
		}
		log.Printf("[Milvus] 集合 %s 创建成功", collectionName)
	}

	// FLAT + COSINE：小数据量精确检索，免参数调优
	idx, err := entity.NewIndexFlat(entity.COSINE)
	if err != nil {
		return fmt.Errorf("构建索引参数失败: %w", err)
	}
	if err := cli.CreateIndex(ctx, collectionName, "embedding", idx, false); err != nil {
		// 索引已存在等情况不视为致命错误
		log.Printf("[Milvus] CreateIndex 提示（可能已存在）: %v", err)
	}
	if err := cli.LoadCollection(ctx, collectionName, false); err != nil {
		return fmt.Errorf("加载集合失败: %w", err)
	}
	return nil
}

// UpsertCase 写入/覆盖一条案例向量（幂等；供检测 hook 与历史回填复用）
func UpsertCase(historyID uint, vec []float32, region, result, defectType, mode string) error {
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

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cols := []entity.Column{
		entity.NewColumnInt64("history_id", []int64{int64(historyID)}),
		entity.NewColumnFloatVector("embedding", dim, [][]float32{vec}),
		entity.NewColumnVarChar("region", []string{region}),
		entity.NewColumnVarChar("result", []string{result}),
		entity.NewColumnVarChar("defect_type", []string{defectType}),
		entity.NewColumnVarChar("mode", []string{mode}),
	}
	if _, err := c.Upsert(ctx, collectionName, "", cols...); err != nil {
		return fmt.Errorf("upsert 案例向量失败(id=%d): %w", historyID, err)
	}
	return nil
}

// SimilarHit 检索命中项（元数据由调用方按 ID 从 MySQL 补全）
type SimilarHit struct {
	HistoryID uint
	Score     float32
}

// SearchSimilar 按向量检索最相似的 k 条案例。
// region 过滤保证语义一致：异常区 crop 只在 crop 案例中找，全图 global 只在 global 中找。
func SearchSimilar(vec []float32, region string, k int) ([]SimilarHit, error) {
	mu.RLock()
	c := cli
	ok := enabled
	mu.RUnlock()
	if !ok || c == nil {
		return nil, fmt.Errorf("Milvus 未就绪")
	}
	if len(vec) != dim {
		return nil, fmt.Errorf("查询向量维度不符: got %d want %d", len(vec), dim)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sp, err := entity.NewIndexFlatSearchParam()
	if err != nil {
		return nil, fmt.Errorf("构建检索参数失败: %w", err)
	}
	expr := fmt.Sprintf(`region == "%s"`, region)
	results, err := c.Search(ctx, collectionName, nil, expr,
		[]string{"history_id"},
		[]entity.Vector{entity.FloatVector(vec)},
		"embedding", entity.COSINE, k, sp,
	)
	if err != nil {
		return nil, fmt.Errorf("向量检索失败: %w", err)
	}
	if len(results) == 0 {
		return nil, nil
	}

	hits := make([]SimilarHit, 0, k)
	col, ok := results[0].IDs.(*entity.ColumnInt64)
	if !ok {
		return nil, fmt.Errorf("检索结果主键类型异常: %T", results[0].IDs)
	}
	ids := col.Data()
	for i, id := range ids {
		if i >= len(results[0].Scores) {
			break
		}
		hits = append(hits, SimilarHit{HistoryID: uint(id), Score: results[0].Scores[i]})
	}
	return hits, nil
}

// DeleteByHistoryID 删除记录对应向量（跟随 MySQL 删除，幂等：不存在不报错）
func DeleteByHistoryID(historyID uint) error {
	mu.RLock()
	c := cli
	ok := enabled
	mu.RUnlock()
	if !ok || c == nil {
		return fmt.Errorf("Milvus 未就绪")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	expr := fmt.Sprintf("history_id == %d", historyID)
	if err := c.Delete(ctx, collectionName, "", expr); err != nil {
		return fmt.Errorf("删除案例向量失败(id=%d): %w", historyID, err)
	}
	return nil
}
