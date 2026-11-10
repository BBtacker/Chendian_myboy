import { get, post, del, uploadFile } from './index'
import type { DetectionResult } from '@/types'

/** 获取历史记录列表（新→旧） */
export function getRecords(page = 1, size = 100): Promise<DetectionResult[]> {
  return get(`/history?page=${page}&size=${size}`)
}

/** 获取单条记录详情 */
export function getRecordDetail(id: number): Promise<DetectionResult> {
  return get(`/history/${id}`)
}

/** 删除单条记录 */
export function deleteRecord(id: number): Promise<void> {
  return del(`/history/${id}`)
}

/**
 * 新增记录：上传图片 → 后端跑真实权重 → 入库 → 返回记录
 */
export function createRecord(
  file: File,
  mode: string,
  bladeType?: string,
  bladeId?: string,
  onProgress?: (p: number) => void,
): Promise<DetectionResult> {
  const fd = new FormData()
  fd.append('image', file)
  fd.append('mode', mode)
  if (bladeType) fd.append('blade_type', bladeType)
  if (bladeId) fd.append('blade_id', bladeId)
  return uploadFile('/detection/upload', fd, onProgress)
}

/** 相似缺陷案例（Milvus 向量检索结果：相似度 + 历史记录） */
export interface SimilarCase {
  score: number
  record: DetectionResult
}

/** 相似缺陷案例检索（Milvus 未就绪时后端返回 503，由调用方降级展示） */
export function getSimilarCases(id: number, k = 4): Promise<SimilarCase[]> {
  return get(`/history/${id}/similar?k=${k}`, undefined, { silent: true })
}

// 兼容旧引用
export const getDefectStats = (): Promise<unknown> => get('/dashboard/stats')