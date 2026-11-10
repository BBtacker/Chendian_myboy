// ============================================================
// BCDD 数据大屏 API
// ============================================================
import { get } from './index'
import type { DashboardStats, TrendData, DetectionResult } from '@/types'

/** 获取累计统计（总数/合格/异常/今日/缺陷分布） */
export const getDashboardStats = (): Promise<DashboardStats> => get('/dashboard/stats')

/** 获取近 7 天趋势（date / total / ng_count） */
export const getDashboardTrend = (): Promise<TrendData[]> => get('/dashboard/trend')

/** 获取缺陷类型分布（map: 类型 -> 数量） */
export const getDefectDistribution = (): Promise<Record<string, number>> => get('/dashboard/defect-distribution')

/** 获取最近的历史记录（用于实时检测滚动条） */
export const getRecentRecords = (): Promise<DetectionResult[]> => get('/history?page=1&size=100')