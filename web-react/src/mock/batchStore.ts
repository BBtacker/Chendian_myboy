// ============================================================
// BCDD 批次 Mock 仓库（localStorage 持久化 + 预置样例批次）
// 后端未接入时，检测/记录查询全部走这里
// ============================================================
import type { BatchImage, BatchRecord, CoatingMode, DefectRegion } from '@/types'
import { BLACK_DEFECT, BLACK_OK, YELLOW_DEFECT } from './samples'

const LS_KEY = 'bcdd_batches_v1'

/** 各模式可检出的缺陷类型 */
const DEFECT_TYPES: Record<CoatingMode, string[]> = {
  black: ['划痕', '涂层剥落', '气泡', '裂纹'],
  yellow: ['发黄', '色差', '斑点', '污渍'],
  general: ['划痕', '污渍', '缺损', '裂纹'],
}

const rand = (min: number, max: number) => Math.random() * (max - min) + min
const randInt = (min: number, max: number) => Math.floor(rand(min, max + 1))
const pick = <T,>(arr: T[]): T => arr[Math.floor(Math.random() * arr.length)]

/** 缺陷图池（黑/黄都有缺陷图） */
const defectPool = (mode: CoatingMode) =>
  mode === 'black' ? BLACK_DEFECT : YELLOW_DEFECT
/** 正常图池（黄涂层无独立正常图，复用缺陷图但不画圈） */
const okPool = (mode: CoatingMode) =>
  mode === 'black' ? BLACK_OK : YELLOW_DEFECT

/** 生成 1-2 个随机缺陷圈（相对坐标） */
function randomRegions(): DefectRegion[] {
  const n = Math.random() > 0.55 ? 2 : 1
  return Array.from({ length: n }, () => ({
    cx: rand(0.18, 0.82),
    cy: rand(0.18, 0.82),
    r: rand(0.08, 0.16),
  }))
}

/**
 * 模拟「跑一遍权重」：返回单张检测输出
 * @param mode 检测模式
 * @param file 可选上传文件；提供时用其 objectURL 作为原图
 * @param forceDefect 可选强制是否异常（示例图用）
 */
export function mockDetectImage(
  mode: CoatingMode,
  file?: File,
  forceDefect?: boolean,
): BatchImage {
  const isDefect = forceDefect ?? Math.random() < 0.42
  const imageUrl = file
    ? URL.createObjectURL(file)
    : pick(isDefect ? defectPool(mode) : okPool(mode))

  const score = isDefect ? rand(0.62, 0.98) : rand(0.02, 0.3)
  const regions = isDefect ? randomRegions() : []
  const area = isDefect ? rand(1.5, 14) : 0

  return {
    id: Date.now() + Math.floor(Math.random() * 100000),
    imageUrl,
    resultUrl: imageUrl,
    isDefect,
    defectType: isDefect ? pick(DEFECT_TYPES[mode]) : '正常',
    score: Number(score.toFixed(3)),
    regions,
    area: Number(area.toFixed(2)),
  }
}

/** 生成批次名 BATCH-YYYYMMDD-HHmm-序号 */
function batchName(seq: number): string {
  const d = new Date()
  const ymd = `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, '0')}${String(d.getDate()).padStart(2, '0')}`
  return `BATCH-${ymd}-${String(seq).padStart(2, '0')}`
}

/** 把若干检测输出汇总为一个批次 */
export function buildBatch(mode: CoatingMode, images: BatchImage[]): BatchRecord {
  const defectCount = images.filter((i) => i.isDefect).length
  const okCount = images.length - defectCount
  const avgScore = images.length
    ? images.reduce((s, i) => s + i.score, 0) / images.length
    : 0
  return {
    id: Date.now(),
    name: batchName(0),
    mode,
    createdAt: new Date().toISOString(),
    images,
    total: images.length,
    defectCount,
    okCount,
    avgScore: Number(avgScore.toFixed(3)),
  }
}

// ------------------------------------------------------------
// 存取
// ------------------------------------------------------------
export function listBatches(): BatchRecord[] {
  try {
    const raw = localStorage.getItem(LS_KEY)
    if (!raw) return []
    return JSON.parse(raw) as BatchRecord[]
  } catch {
    return []
  }
}

export function saveBatch(batch: BatchRecord): void {
  const all = listBatches()
  // 重新编号，保证批次名唯一且按时间递增
  batch.name = batchName(all.length + 1)
  const next = [batch, ...all]
  try {
    localStorage.setItem(LS_KEY, JSON.stringify(next))
  } catch {
    // objectURL 体量大时可能超配额，忽略持久化失败
  }
}

export function getBatch(id: number): BatchRecord | undefined {
  return listBatches().find((b) => b.id === id)
}

export function clearBatches(): void {
  localStorage.removeItem(LS_KEY)
}
