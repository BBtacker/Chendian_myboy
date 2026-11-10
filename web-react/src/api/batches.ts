// ============================================================
// 批次相关 API（统一入口：Mock / 真实后端双实现）
// ============================================================
import { USE_MOCK } from '@/config'
import * as mock from '@/mock/batchStore'
import { get, uploadFile } from './index'
import { defectLabel } from '@/utils/defectMeta'
import type { BatchImage, BatchRecord, CoatingMode, DetectionResult } from '@/types'

/** 列出所有批次（新→旧） */
export async function fetchBatches(): Promise<BatchRecord[]> {
  if (USE_MOCK) {
    return Promise.resolve(mock.listBatches())
  }
  // 真实后端：历史记录即批次来源（按检测记录聚合展示）
  const list = await get<DetectionResult[]>('/history?page=1&size=100')
  return groupToBatches(list)
}

/** 获取单个批次详情 */
export async function fetchBatch(id: number): Promise<BatchRecord | undefined> {
  if (USE_MOCK) {
    return Promise.resolve(mock.getBatch(id))
  }
  const record = await get<DetectionResult>(`/history/${id}`)
  return groupToBatches([record])[0]
}

/** 保存一个新批次（真实后端由检测接口自动入库，此方法仅 Mock 使用） */
export async function createBatch(batch: BatchRecord): Promise<BatchRecord> {
  if (USE_MOCK) {
    mock.saveBatch(batch)
    return Promise.resolve(batch)
  }
  return Promise.resolve(batch)
}

/**
 * 对一个批次的图片逐张「跑权重」。
 * items 中 File 表示用户上传的图片，null 表示使用示例图片。
 * Mock：本地模拟推理；真实后端：上传文件由后端推理（示例图 null 仅在 Mock 下可用）。
 * onItem 回调用于前端做逐张进度动画。
 */
export async function runBatchDetection(
  mode: CoatingMode,
  items: Array<File | null>,
  onItem?: (index: number, result: BatchImage) => void,
  object?: string,
): Promise<BatchRecord> {
  if (USE_MOCK) {
    const images: BatchImage[] = []
    for (let i = 0; i < items.length; i++) {
      // eslint-disable-next-line no-await-in-loop
      await new Promise((r) => setTimeout(r, 420 + Math.random() * 560))
      const item = items[i]
      const res = mock.mockDetectImage(mode, item instanceof File ? item : undefined)
      images.push(res)
      onItem?.(i, res)
    }
    const batch = mock.buildBatch(mode, images)
    mock.saveBatch(batch)
    return batch
  }

  // 真实后端：逐张调用单张检测接口（/detection/upload），每张完成立即触发
  // onItem，前端扫描动画与结果随进度逐格推进；单张失败不阻塞整批
  const images: BatchImage[] = []
  for (let i = 0; i < items.length; i++) {
    const it = items[i]
    if (!(it instanceof File)) continue // 示例图（null）仅 Mock 模式支持
    try {
      const fd = new FormData()
      fd.append('image', it)
      fd.append('mode', mode)
      fd.append('blade_type', mode)
      // general 模式：附带待检物体英文名（如 bottle、capsule），后端透传给推理服务
      if (mode === 'general' && object && object.trim()) {
        fd.append('object', object.trim())
      }
      // eslint-disable-next-line no-await-in-loop
      const r = await uploadFile<DetectionResult>('/detection/upload', fd)
      const img = toBatchImage(r)
      images.push(img)
      onItem?.(i, img)
    } catch {
      // 单张失败（上传/推理/超时）跳过，继续跑后面的图片
    }
  }
  if (images.length === 0) throw new Error('检测失败')
  return buildBatchFromResults(mode, images)
}

/** 将后端单条检测结果映射为前端 BatchImage */
function toBatchImage(r: DetectionResult): BatchImage {
  const isDefect = r.result === 'ng'
  return {
    id: r.id,
    imageUrl: r.image_url,
    resultUrl: r.result_image_url || r.image_url,
    isDefect,
    defectType: isDefect ? defectLabel(r.defect_type, '缺陷') : '正常',
    score: Number(r.confidence || 0),
    regions: [],
    area: Number(r.defect_area || 0),
  }
}

/** 由检测结果列表构建前端 BatchRecord */
function buildBatchFromResults(mode: CoatingMode, images: BatchImage[]): BatchRecord {
  const defectCount = images.filter((i) => i.isDefect).length
  const okCount = images.length - defectCount
  const avgScore = images.length
    ? images.reduce((s, i) => s + i.score, 0) / images.length
    : 0
  const d = new Date()
  const ymd = `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, '0')}${String(d.getDate()).padStart(2, '0')}`
  return {
    id: Date.now(),
    name: `BATCH-${ymd}-${String(images.length).padStart(2, '0')}`,
    mode,
    createdAt: new Date().toISOString(),
    images,
    total: images.length,
    defectCount,
    okCount,
    avgScore: Number(avgScore.toFixed(3)),
  }
}

/** 将后端历史记录列表按批次聚合（每条记录视为一个批次，便于记录页展示） */
function groupToBatches(list: DetectionResult[]): BatchRecord[] {
  return list.map((r) => {
    const img = toBatchImage(r)
    return {
      id: r.id,
      name: `检测记录 #${r.id}`,
      mode: (r.blade_type?.toLowerCase().includes('general') || r.blade_type?.includes('通用'))
        ? 'general'
        : (r.blade_type?.toLowerCase().includes('yellow') || r.blade_type?.includes('黄')) ? 'yellow' : 'black',
      createdAt: r.created_at || new Date().toISOString(),
      images: [img],
      total: 1,
      defectCount: img.isDefect ? 1 : 0,
      okCount: img.isDefect ? 0 : 1,
      avgScore: img.score,
    }
  })
}