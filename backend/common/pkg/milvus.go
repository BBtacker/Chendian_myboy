package pkg

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus-sdk-go/v2/entity"
	"github.com/zeromicro/go-zero/core/logx"
)

const (
	defaultMilvusCollection = "diagnosis_features_v2"
	defaultMilvusDimension  = 512 // ArcFace (InsightFace w600k_r50) 特征维度
)

// MilvusClient Milvus向量数据库客户端
type MilvusClient struct {
	client     client.Client
	collection string
	dimension  int
}

// NewMilvusClient 创建Milvus连接。collection 为空时使用 diagnosis_features_v2；
// dimension 为空/<=0 时使用 512（ArcFace embedding）。若集合已存在则沿用集合实际维度。
func NewMilvusClient(addr, collection string, dimension int) (*MilvusClient, error) {
	if collection == "" {
		collection = defaultMilvusCollection
	}
	if dimension <= 0 {
		dimension = defaultMilvusDimension
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c, err := client.NewClient(ctx, client.Config{
		Address:  addr,
		Username: "",
		Password: "",
	})
	if err != nil {
		return nil, fmt.Errorf("Milvus连接失败: %w", err)
	}

	mc := &MilvusClient{client: c, collection: collection, dimension: dimension}

	if err := mc.initCollection(ctx); err != nil {
		logx.Errorf("初始化Milvus集合失败: %v", err)
	}

	logx.Infof("Milvus连接成功: collection=%s, dim=%d", mc.collection, mc.dimension)
	return mc, nil
}

// initCollection 初始化向量集合
func (mc *MilvusClient) initCollection(ctx context.Context) error {
	has, err := mc.client.HasCollection(ctx, mc.collection)
	if err != nil {
		return err
	}

	if !has {
		schema := &entity.Schema{
			CollectionName: mc.collection,
			Description:    "腺样体面容诊断特征向量（ArcFace 人脸特征）",
			Fields: []*entity.Field{
				{
					Name:       "id",
					DataType:   entity.FieldTypeInt64,
					PrimaryKey: true,
					AutoID:     true,
				},
				{
					Name:     "result_id",
					DataType: entity.FieldTypeInt64,
				},
				{
					Name:     "user_id",
					DataType: entity.FieldTypeInt64,
				},
				{
					Name:       "level",
					DataType:   entity.FieldTypeVarChar,
					TypeParams: map[string]string{"max_length": "20"},
				},
				{
					Name:       "feature_vector",
					DataType:   entity.FieldTypeFloatVector,
					TypeParams: map[string]string{"dim": strconv.Itoa(mc.dimension)},
				},
			},
		}

		if err := mc.client.CreateCollection(ctx, schema, 2); err != nil {
			return fmt.Errorf("创建集合失败: %w", err)
		}

		idx, err := entity.NewIndexIvfFlat(entity.IP, 128)
		if err != nil {
			return fmt.Errorf("创建索引失败: %w", err)
		}
		if err := mc.client.CreateIndex(ctx, mc.collection, "feature_vector", idx, false); err != nil {
			return fmt.Errorf("创建索引失败: %w", err)
		}
		if err := mc.client.LoadCollection(ctx, mc.collection, false); err != nil {
			return fmt.Errorf("加载集合失败: %w", err)
		}
		logx.Infof("Milvus集合创建成功: collection=%s, dim=%d", mc.collection, mc.dimension)
		return nil
	}

	// 集合已存在：检测实际维度，避免配置与实际不一致导致插入/检索报错
	if coll, err := mc.client.DescribeCollection(ctx, mc.collection); err == nil {
		for _, f := range coll.Schema.Fields {
			if f.Name == "feature_vector" {
				if dimStr, ok := f.TypeParams["dim"]; ok {
					if d, err := strconv.Atoi(dimStr); err == nil && d > 0 {
						if d != mc.dimension {
							logx.Errorf("Milvus集合 %s 实际维度为 %d，与配置维度 %d 不一致，请修改 diagnosis.yaml 中 Milvus.Dimension 或更换 Milvus.Collection", mc.collection, d, mc.dimension)
						}
						mc.dimension = d
					}
				}
			}
		}
	}
	if err := mc.client.LoadCollection(ctx, mc.collection, false); err != nil {
		logx.Infof("集合已加载或加载失败(可忽略): %v", err)
	}
	return nil
}

// FeatureRecord 特征记录
type FeatureRecord struct {
	ResultID int64
	UserID   int64
	Level    string
	Vector   []float32
}

// InsertFeature 插入特征向量（向量需已 L2 归一化）
func (mc *MilvusClient) InsertFeature(ctx context.Context, record FeatureRecord) error {
	if len(record.Vector) != mc.dimension {
		return fmt.Errorf("特征向量维度不匹配: got=%d, want=%d", len(record.Vector), mc.dimension)
	}

	resultIDColumn := entity.NewColumnInt64("result_id", []int64{record.ResultID})
	userIDColumn := entity.NewColumnInt64("user_id", []int64{record.UserID})
	levelColumn := entity.NewColumnVarChar("level", []string{record.Level})
	vectorColumn := entity.NewColumnFloatVector("feature_vector", mc.dimension, [][]float32{record.Vector})

	if _, err := mc.client.Insert(ctx, mc.collection, "",
		resultIDColumn, userIDColumn, levelColumn, vectorColumn); err != nil {
		return fmt.Errorf("插入特征向量失败: %w", err)
	}
	if err := mc.client.Flush(ctx, mc.collection, false); err != nil {
		logx.Errorf("Flush失败: %v", err)
	}
	logx.Infof("特征向量已插入: resultID=%d, level=%s", record.ResultID, record.Level)
	return nil
}

// SearchResult 搜索结果
type SearchResult struct {
	ResultID int64
	UserID   int64
	Level    string
	Score    float32 // IP 内积分数（向量已 L2 归一化时等于余弦相似度）
}

// SearchSimilar 搜索相似向量（RAG检索）
func (mc *MilvusClient) SearchSimilar(ctx context.Context, queryVector []float32, topK int) ([]SearchResult, error) {
	if len(queryVector) != mc.dimension {
		return nil, fmt.Errorf("查询向量维度不匹配: got=%d, want=%d", len(queryVector), mc.dimension)
	}
	if topK <= 0 {
		topK = 5
	}
	sp, err := entity.NewIndexIvfFlatSearchParam(128)
	if err != nil {
		return nil, fmt.Errorf("创建搜索参数失败: %w", err)
	}

	searchResult, err := mc.client.Search(ctx, mc.collection, nil,
		"",
		[]string{"result_id", "user_id", "level"},
		[]entity.Vector{entity.FloatVector(queryVector)},
		"feature_vector",
		entity.IP,
		topK,
		sp,
	)
	if err != nil {
		return nil, fmt.Errorf("向量搜索失败: %w", err)
	}

	var results []SearchResult
	for _, sr := range searchResult {
		for i := 0; i < sr.ResultCount; i++ {
			var result SearchResult
			result.Score = sr.Scores[i]

			if resultID, err := sr.IDs.GetAsInt64(i); err == nil {
				result.ResultID = resultID
			}
			for _, field := range sr.Fields {
				switch field.Name() {
				case "result_id":
					if val, err := field.GetAsInt64(i); err == nil {
						result.ResultID = val
					}
				case "user_id":
					if val, err := field.GetAsInt64(i); err == nil {
						result.UserID = val
					}
				case "level":
					if val, err := field.GetAsString(i); err == nil {
						result.Level = val
					}
				}
			}
			results = append(results, result)
		}
	}

	logx.Infof("RAG检索完成: topK=%d, 结果数=%d", topK, len(results))
	return results, nil
}

// FormatReferenceCases 格式化参考病例为匿名的 prompt 文本（不包含病例ID、用户ID等标识）
func FormatReferenceCases(results []SearchResult) string {
	if len(results) == 0 {
		return "暂无相似历史病例（系统初期运行，知识库尚未积累足够病例）"
	}

	text := ""
	for i, r := range results {
		similarity := float64(r.Score) * 100 // IP：相似度 ≈ 余弦相似度 × 100
		if similarity < 0 {
			similarity = 0
		}
		if similarity > 100 {
			similarity = 100
		}
		text += fmt.Sprintf("病例%d（相似度 %.1f%%）：诊断为%s腺样体面容\n", i+1, similarity, r.Level)
	}
	return text
}

// Close 关闭连接
func (mc *MilvusClient) Close() error {
	if mc.client != nil {
		return mc.client.Close()
	}
	return nil
}

// Dimension 返回当前集合维度
func (mc *MilvusClient) Dimension() int {
	return mc.dimension
}