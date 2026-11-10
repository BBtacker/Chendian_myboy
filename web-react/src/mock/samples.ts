// ============================================================
// 本地数据集样图（来自 Blade / Blade_yellow 数据集，已拷贝到 public/samples）
// 作为「跑完权重后的缺陷定位输出图」的 Mock 展示素材
// ============================================================

const pad2 = (n: number) => String(n).padStart(2, '0')
const pad3 = (n: number) => String(n).padStart(3, '0')

// 黑色涂层 · 缺陷图（Blade/test/detect: 01.png ~ 31.png）
export const BLACK_DEFECT: string[] = Array.from(
  { length: 31 },
  (_, i) => `/samples/black-defect/${pad2(i + 1)}.png`,
)

// 黑色涂层 · 正常图（Blade/test/good: 003.png 等，间隔分布）
const BLACK_OK_IDX = [
  3, 4, 8, 9, 15, 18, 21, 23, 28, 30, 31, 35, 46, 47, 48, 58, 59, 62, 66, 70, 71, 74,
  77, 83, 90, 94, 98, 99, 102, 105, 111, 113, 116, 121, 122, 127, 129, 137, 145, 146,
  147, 148, 151, 153, 155, 157, 159, 163, 169, 172, 174, 177, 178, 180, 191, 192, 195,
  197, 200, 202, 204, 205,
]
export const BLACK_OK: string[] = BLACK_OK_IDX.map(
  (n) => `/samples/black-ok/${pad3(n)}.png`,
)

// 黄色涂层 · 缺陷图（Blade_yellow/test/detect: 1.png ~ 25.png）
export const YELLOW_DEFECT: string[] = Array.from(
  { length: 25 },
  (_, i) => `/samples/yellow-defect/${i + 1}.png`,
)
