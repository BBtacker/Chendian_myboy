/**
 * 缺陷类型 → 中文展示名映射
 * 类型键与后端 model.DefectType 枚举、Python 推理服务输出的 defect_type 对齐；
 * 缺失映射时回退显示英文原文（与移动端 defectMeta 行为一致）。
 * 注意：同一类型键在三种检测模式下共用，故使用去涂层色彩的通用措辞
 * （与推理服务 general 模式文案一致：材料剥落/表面不均/变色）。
 */
const DEFECT_LABELS: Record<string, string> = {
  normal: '正常',
  scratch: '划痕',
  peeling: '材料剥落',
  bubble: '气泡',
  crack: '裂纹',
  stain: '污渍',
  uneven: '表面不均',
  yellow: '变色',
  coating_defect: '涂层缺陷',
  other: '其他',
}

/** 获取缺陷类型中文名；unknown/空值返回 fallback（默认原文） */
export function defectLabel(defectType?: string | null, fallback?: string): string {
  if (!defectType) return fallback ?? '未分类'
  return DEFECT_LABELS[defectType] ?? fallback ?? defectType
}
