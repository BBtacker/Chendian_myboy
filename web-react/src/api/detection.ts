import { get, uploadFile } from './index'
import type { DetectionReport } from '@/types'

export function detectBatch(
  files: File[],
  onProgress?: (p: number) => void,
): Promise<{ recordIds: number[]; count: number }> {
  const fd = new FormData()
  files.forEach((f) => fd.append('images', f))
  return uploadFile('/detection/batch', fd, onProgress)
}

export function getDetectionReport(recordId: number): Promise<DetectionReport> {
  return get(`/detection/result/${recordId}`)
}