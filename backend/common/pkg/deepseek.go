package pkg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// DeepSeekClient 文本 LLM 客户端（仅用于根据结构化结果撰写文字报告，不接触图片）
type DeepSeekClient struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

// DeepSeekMessage 消息
type DeepSeekMessage struct {
	Role    string `json:"role"` // system, user
	Content string `json:"content"`
}

// DeepSeekRequest 请求体
type DeepSeekRequest struct {
	Model       string            `json:"model"`
	Messages    []DeepSeekMessage `json:"messages"`
	MaxTokens   int               `json:"max_tokens,omitempty"`
	Temperature float64           `json:"temperature,omitempty"`
	Stream      bool              `json:"stream,omitempty"`
}

// DeepSeekResponse 响应体
type DeepSeekResponse struct {
	ID      string `json:"id"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// NewDeepSeekClient 创建 DeepSeek 客户端
func NewDeepSeekClient(apiKey, model string) *DeepSeekClient {
	return &DeepSeekClient{
		apiKey:  apiKey,
		baseURL: "https://api.deepseek.com/v1/chat/completions",
		model:   model,
		client: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

// ChatCompletion 聊天补全
func (dc *DeepSeekClient) ChatCompletion(ctx context.Context, messages []DeepSeekMessage) (*DeepSeekResponse, error) {
	reqBody := DeepSeekRequest{
		Model:       dc.model,
		Messages:    messages,
		MaxTokens:   2048,
		Temperature: 0.2, // 低温度保证表述稳定
		Stream:      false,
	}

	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("请求序列化失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", dc.baseURL, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+dc.apiKey)

	resp, err := dc.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		logx.Errorf("DeepSeek API错误: status=%d, body=%s", resp.StatusCode, string(body))
		return nil, fmt.Errorf("API返回错误: status=%d", resp.StatusCode)
	}

	var result DeepSeekResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("响应解析失败: %w", err)
	}

	logx.Infof("DeepSeek API调用成功: model=%s, tokens=%d", dc.model, result.Usage.TotalTokens)
	return &result, nil
}

// ReportInput 撰写报告所需的全部信息（只包含数值与匿名文本，不含图片、URL、路径、文件名、用户ID）
type ReportInput struct {
	Level          string
	IsGlandFace    bool
	Score          int
	Reasons        []string
	Measurements   map[string]float64
	ReferenceCases string
	ExtraContext   string
}

// GenerateReport 让 LLM 仅把“已确定的评分结论 + 客观测量值”写成可读的医学描述。
// 结论（是否腺样体面容 / 等级）由确定性规则给出，LLM 不允许修改，只负责文字表述。
func (dc *DeepSeekClient) GenerateReport(ctx context.Context, in ReportInput) (string, error) {
	systemPrompt := `你是一名耳鼻喉科医学报告撰写助手。诊断结论已经由确定性规则根据面部几何测量值给出，你不得修改结论，只能把结论与测量数据组织成专业、客观、易读的中文医学描述。
要求：
1. 只依据给出的测量值、评分依据和相似病例统计撰写，不得编造未提供的数据；
2. 不得提及任何文件名、图片路径、URL、用户ID 等身份信息，需要提到照片时使用“图片1、图片2”这类匿名序号；
3. 不得给出明确处方或治疗方案，结尾可建议到耳鼻喉科进一步检查确认；
4. 严格返回 JSON：{"visualizationDescription": "……"}，不要输出其他文字。`

	labels := []struct{ key, label, unit string }{
		{"mouth_aperture_ratio", "张口度/口宽比", ""},
		{"lower_face_ratio", "面下1/3比例", ""},
		{"face_width_height_ratio", "面宽/面高比", ""},
		{"nasolabial_angle_deg", "鼻唇角", "°"},
		{"facial_convexity_angle_deg", "面凸角", "°"},
		{"chin_depth_ratio", "颏部相对深度比", ""},
		{"face_area_ratio", "人脸面积占比", ""},
		{"yaw_deg", "头部左右偏转角", "°"},
		{"pitch_deg", "头部俯仰角", "°"},
	}
	var mb strings.Builder
	for _, l := range labels {
		if v, ok := in.Measurements[l.key]; ok {
			mb.WriteString(fmt.Sprintf("- %s: %.4f%s\n", l.label, v, l.unit))
		}
	}
	// 其余未列出 key 也按字典序输出，保证不丢数据
	var extras []string
	for k := range in.Measurements {
		known := false
		for _, l := range labels {
			if l.key == k {
				known = true
				break
			}
		}
		if !known {
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)
	for _, k := range extras {
		mb.WriteString(fmt.Sprintf("- %s: %.4f\n", k, in.Measurements[k]))
	}
	if mb.Len() == 0 {
		mb.WriteString("（无可用测量值）\n")
	}

	var reasonText string
	if len(in.Reasons) > 0 {
		reasonText = strings.Join(in.Reasons, "；")
	} else {
		reasonText = "各项测量值均在正常参考范围内"
	}

	userPrompt := fmt.Sprintf(`已确定的诊断结论：
- 是否腺样体面容：%t
- 严重程度：%s（规则评分 %d 分，满分 10 分）
- 评分依据：%s

【客观面部几何测量值（MediaPipe Face Landmarker 提取）】
%s
【相似历史病例统计（匿名）】
%s
%s
请严格按 JSON 输出：{"visualizationDescription": "..."}`, in.IsGlandFace, in.Level, in.Score, reasonText, mb.String(), in.ReferenceCases, extraContextBlock(in.ExtraContext))

	messages := []DeepSeekMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}

	resp, err := dc.ChatCompletion(ctx, messages)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("API返回为空")
	}
	content := resp.Choices[0].Message.Content

	var parsed struct {
		VisualizationDescription string `json:"visualizationDescription"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		jsonStr := extractJSON(content)
		if jsonStr == "" {
			return "", fmt.Errorf("无法解析报告JSON: %s", content)
		}
		if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
			return "", fmt.Errorf("JSON解析失败: %w", err)
		}
	}
	if strings.TrimSpace(parsed.VisualizationDescription) == "" {
		return "", fmt.Errorf("报告描述为空")
	}
	return strings.TrimSpace(parsed.VisualizationDescription), nil
}

// extraContextBlock 将多图综合说明包裹为提示词段落；为空时返回空串。
func extraContextBlock(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return "\n【多图综合说明】\n" + s + "\n"
}

// extractJSON 从可能包含markdown代码块的文本中提取JSON
func extractJSON(s string) string {
	start := -1
	end := -1

	// 尝试找 ```json ... ``` 格式
	for i := 0; i < len(s)-7; i++ {
		if s[i:i+7] == "```json" {
			start = i + 7
			break
		}
	}
	if start == -1 {
		// 尝试找 { 开始
		for i := 0; i < len(s); i++ {
			if s[i] == '{' {
				start = i
				break
			}
		}
	}
	if start == -1 {
		return ""
	}

	// 找到最后一个 }
	for i := len(s) - 1; i >= start; i-- {
		if s[i] == '}' {
			end = i + 1
			break
		}
	}
	if end == -1 {
		return ""
	}

	return s[start:end]
}