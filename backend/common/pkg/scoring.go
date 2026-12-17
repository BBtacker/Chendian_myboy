package pkg

import (
	"fmt"
	"strings"
)

// ScoringResult 确定性规则评分结果
type ScoringResult struct {
	Score       int      // 0-10
	MaxScore    int      // 固定为 10
	IsGlandFace bool     // 是否提示腺样体面容
	Level       string   // 轻度 / 中度 / 重度 / 非腺样体面容
	Reasons     []string // 每个命中项的说明（含实际测量值）
}

// 评分阈值：每个几何指标按偏离正常范围的程度计 0/1/2 分。
// 参考区间来自常见正畸/耳鼻喉面部比例经验值，集中定义便于后续用标注数据校准。
var (
	thresholdMouthAperture       = [2]float64{0.12, 0.22} // 张口度/口宽比：越大越提示张口呼吸
	thresholdLowerFaceRatio      = [2]float64{0.40, 0.45} // 面下1/3比例：越大越提示长面型
	thresholdFaceWidthHeight     = [2]float64{0.68, 0.62} // 面宽/面高比：越小越提示长面型（倒序阈值）
	thresholdNasolabialAngle     = [2]float64{85, 75}     // 鼻唇角(°)：越小越提示上唇上翘/鼻唇沟变浅（倒序阈值）
	thresholdFacialConvexityAng  = [2]float64{155, 145}   // 面凸角(°)：越小越提示下颌后缩（倒序阈值）
)

func higherIsWorse(value float64, thresholds [2]float64, label, hint string, reasons *[]string) int {
	if value >= thresholds[1] {
		*reasons = append(*reasons, fmt.Sprintf("%s %.2f，明显偏离参考范围（%s）", label, value, hint))
		return 2
	}
	if value >= thresholds[0] {
		*reasons = append(*reasons, fmt.Sprintf("%s %.2f，轻度偏离参考范围（%s）", label, value, hint))
		return 1
	}
	return 0
}

func lowerIsWorse(value float64, thresholds [2]float64, label, hint string, reasons *[]string) int {
	if value <= thresholds[1] {
		*reasons = append(*reasons, fmt.Sprintf("%s %.2f，明显偏离参考范围（%s）", label, value, hint))
		return 2
	}
	if value <= thresholds[0] {
		*reasons = append(*reasons, fmt.Sprintf("%s %.2f，轻度偏离参考范围（%s）", label, value, hint))
		return 1
	}
	return 0
}

// ScoreDiagnosis 根据面部几何测量值进行确定性评分并给出等级结论。
// 同一组测量值永远得到同一结论，不依赖 LLM，可解释、可审计。
func ScoreDiagnosis(m map[string]float64) ScoringResult {
	res := ScoringResult{MaxScore: 10}
	if len(m) == 0 {
		res.Level = "非腺样体面容"
		res.Reasons = []string{"未获取到有效面部几何测量值"}
		return res
	}

	if v, ok := m["mouth_aperture_ratio"]; ok {
		res.Score += higherIsWorse(v, thresholdMouthAperture, "张口度/口宽比", "提示张口呼吸倾向", &res.Reasons)
	}
	if v, ok := m["lower_face_ratio"]; ok {
		res.Score += higherIsWorse(v, thresholdLowerFaceRatio, "面下1/3比例", "提示面下1/3增长/长面型", &res.Reasons)
	}
	if v, ok := m["face_width_height_ratio"]; ok {
		res.Score += lowerIsWorse(v, thresholdFaceWidthHeight, "面宽/面高比", "提示长面型", &res.Reasons)
	}
	if v, ok := m["nasolabial_angle_deg"]; ok {
		res.Score += lowerIsWorse(v, thresholdNasolabialAngle, "鼻唇角(°)", "提示上唇上翘、鼻唇沟变浅", &res.Reasons)
	}
	if v, ok := m["facial_convexity_angle_deg"]; ok {
		res.Score += lowerIsWorse(v, thresholdFacialConvexityAng, "面凸角(°)", "提示下颌后缩", &res.Reasons)
	}

	switch {
	case res.Score == 0:
		res.IsGlandFace = false
		res.Level = "非腺样体面容"
	case res.Score <= 2:
		res.IsGlandFace = true
		res.Level = "轻度"
	case res.Score <= 5:
		res.IsGlandFace = true
		res.Level = "中度"
	default:
		res.IsGlandFace = true
		res.Level = "重度"
	}

	if len(res.Reasons) == 0 {
		res.Reasons = []string{"各项面部几何测量值均在参考范围内"}
	}
	return res
}

// BuildReportDescription 无 LLM 时的模板化医学描述（同样只依赖结构化数据）
func BuildReportDescription(res ScoringResult, measurements map[string]float64) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("规则评分 %d/%d 分，评估结论：%s（%s）。", res.Score, res.MaxScore, res.Level, map[bool]string{true: "提示腺样体面容可能", false: "未见明显腺样体面容特征"}[res.IsGlandFace]))
	sb.WriteString("主要依据：")
	sb.WriteString(strings.Join(res.Reasons, "；"))
	sb.WriteString("。")
	if len(measurements) > 0 {
		sb.WriteString("客观面部几何测量值：")
		order := []struct{ k, label string }{
			{"mouth_aperture_ratio", "张口度/口宽比"},
			{"lower_face_ratio", "面下1/3比例"},
			{"face_width_height_ratio", "面宽/面高比"},
			{"nasolabial_angle_deg", "鼻唇角"},
			{"facial_convexity_angle_deg", "面凸角"},
			{"chin_depth_ratio", "颏部相对深度比"},
		}
		var parts []string
		for _, o := range order {
			if v, ok := measurements[o.k]; ok {
				parts = append(parts, fmt.Sprintf("%s=%.3f", o.label, v))
			}
		}
		sb.WriteString(strings.Join(parts, "，"))
		sb.WriteString("。")
	}
	sb.WriteString("本结论基于单次面部形态学测量自动生成，仅供参考，建议前往耳鼻喉科通过鼻咽镜或影像学检查进一步确认。")
	return sb.String()
}