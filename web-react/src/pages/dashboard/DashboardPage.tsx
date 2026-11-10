// ============================================================
// BCDD 数据大屏
// 统计卡片 + 合格率趋势折线 + 缺陷分布饼图 + 日检出量柱状 + 实时检测滚动
// ============================================================
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Card, Tag, Empty, Skeleton, Tooltip } from 'antd'
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  DatabaseOutlined,
  SafetyCertificateOutlined,
  FrownOutlined,
  CarryOutOutlined,
  ReloadOutlined,
  ScanOutlined,
} from '@ant-design/icons'
import ReactECharts from 'echarts-for-react'
import type { EChartsOption } from 'echarts'
import { useNavigate } from 'react-router-dom'
import {
  getDashboardStats,
  getDashboardTrend,
  getRecentRecords,
} from '@/api/dashboard'
import { defectLabel } from '@/utils/defectMeta'
import type { DashboardStats, TrendData, DetectionResult } from '@/types'
import styles from './DashboardPage.module.scss'

/** 实时刷新间隔（ms） */
const LIVE_REFRESH = 10000

/** 工程风格图表配色 */
const PIE_COLORS = [
  '#1a56db',
  '#3b82f6',
  '#059669',
  '#d97706',
  '#dc2626',
  '#0891b2',
  '#7c3aed',
  '#64748b',
  '#16a34a',
  '#ea580c',
]

export default function DashboardPage() {
  const navigate = useNavigate()
  const [stats, setStats] = useState<DashboardStats | null>(null)
  const [trend, setTrend] = useState<TrendData[]>([])
  const [records, setRecords] = useState<DetectionResult[]>([])
  const [loading, setLoading] = useState(true)
  const [updatedAt, setUpdatedAt] = useState<string>('')

  const load = useCallback(async () => {
    try {
      const [s, t, r] = await Promise.all([
        getDashboardStats(),
        getDashboardTrend(),
        getRecentRecords(),
      ])
      setStats(s)
      setTrend(Array.isArray(t) ? t : [])
      setRecords(Array.isArray(r) ? r : [])
      setUpdatedAt(new Date().toLocaleTimeString('zh-CN', { hour12: false }))
    } catch {
      // 失败提示已由请求拦截器抛出
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
    const timer = setInterval(load, LIVE_REFRESH)
    return () => clearInterval(timer)
  }, [load])

  // ---- 合格率趋势折线 ----
  const okRateOption = useMemo<EChartsOption>(() => {
    const dates = trend.map((t) => t.date.slice(0, 10).slice(5))
    const data = trend.map((t) =>
      t.total > 0 ? Number((((t.total - t.ng_count) / t.total) * 100).toFixed(1)) : null,
    )
    return {
      tooltip: { trigger: 'axis', valueFormatter: (v) => `${v ?? '-'}%` },
      grid: { left: 46, right: 18, top: 32, bottom: 28 },
      xAxis: {
        type: 'category',
        data: dates,
        boundaryGap: false,
        axisLine: { lineStyle: { color: '#e2e8f0' } },
        axisLabel: { color: '#64748b' },
        axisTick: { show: false },
      },
      yAxis: {
        type: 'value',
        min: 0,
        max: 100,
        axisLabel: { formatter: '{value}%', color: '#64748b' },
        splitLine: { lineStyle: { color: '#f1f5f9' } },
      },
      series: [
        {
          name: '合格率',
          type: 'line',
          data,
          smooth: true,
          showSymbol: false,
          symbol: 'circle',
          symbolSize: 8,
          lineStyle: { width: 3, color: '#059669' },
          itemStyle: { color: '#059669', borderColor: '#ffffff', borderWidth: 2 },
          areaStyle: { color: 'rgba(5, 150, 105, 0.12)' },
        },
      ],
    }
  }, [trend])

  // ---- 缺陷类型分布饼图 ----
  const pieOption = useMemo<EChartsOption>(() => {
    const dist = stats?.defect_distribution ?? {}
    const pieData = Object.entries(dist).map(([name, value]) => ({ name: name || '未标注', value }))
    return {
      tooltip: { trigger: 'item', formatter: '{b}: {c} 个 ({d}%)' },
      legend: {
        orient: 'vertical',
        right: 8,
        top: 'center',
        textStyle: { color: '#334155', fontSize: 12 },
        itemWidth: 10,
        itemHeight: 10,
      },
      color: PIE_COLORS,
      series: [
        {
          name: '缺陷分布',
          type: 'pie',
          radius: ['46%', '72%'],
          center: ['38%', '50%'],
          avoidLabelOverlap: true,
          itemStyle: { borderColor: '#ffffff', borderWidth: 3, borderRadius: 4 },
          label: { show: false },
          emphasis: {
            label: { show: true, fontSize: 14, fontWeight: 600, color: '#0f172a' },
          },
          data: pieData,
        },
      ],
    }
  }, [stats])

  // ---- 日检出量柱状（合格 + 缺陷堆叠）----
  const dailyBarOption = useMemo<EChartsOption>(() => {
    const dates = trend.map((t) => t.date.slice(0, 10).slice(5))
    const okArr = trend.map((t) => t.total - t.ng_count)
    const ngArr = trend.map((t) => t.ng_count)
    return {
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
      legend: {
        data: ['合格', '缺陷'],
        right: 8,
        top: 0,
        textStyle: { color: '#64748b', fontSize: 12 },
        itemWidth: 12,
        itemHeight: 12,
      },
      grid: { left: 44, right: 18, top: 36, bottom: 28 },
      xAxis: {
        type: 'category',
        data: dates,
        axisLine: { lineStyle: { color: '#e2e8f0' } },
        axisLabel: { color: '#64748b' },
        axisTick: { show: false },
      },
      yAxis: {
        type: 'value',
        minInterval: 1,
        axisLabel: { color: '#64748b' },
        splitLine: { lineStyle: { color: '#f1f5f9' } },
      },
      series: [
        {
          name: '合格',
          type: 'bar',
          stack: 'daily',
          data: okArr,
          itemStyle: { color: '#059669', borderRadius: [4, 4, 0, 0] },
          barMaxWidth: 34,
        },
        {
          name: '缺陷',
          type: 'bar',
          stack: 'daily',
          data: ngArr,
          itemStyle: { color: '#dc2626' },
          barMaxWidth: 34,
        },
      ],
    }
  }, [trend])

  const chartEmpty = trend.length === 0
  const liveItems = records.slice(0, 12)
  const liveCount = liveItems.length
  /** 数量多时开启无缝滚动；数量少时静止 */
  const isScrolling = liveCount > 5
  const scrollDuration = isScrolling ? `${liveCount * 1.6}s` : undefined
  const liveDouble = isScrolling ? [...liveItems, ...liveItems] : liveItems

  return (
    <div className={styles.page}>
      {/* 页头 */}
      <div className={styles.head}>
        <div>
          <h2 className={styles.title}>数据大屏</h2>
          <p className={styles.subtitle}>缺陷检测全流程实时统计 · 每 {LIVE_REFRESH / 1000} 秒自动刷新</p>
        </div>
        <div className={styles.headRight}>
          {stats && (
            <span className={styles.live}>
              <span className={styles.liveDot} /> 实时
            </span>
          )}
          <span className={styles.updatedAt}>更新于 {updatedAt || '--:--:--'}</span>
          <Tooltip title="立即刷新">
            <button className={styles.refreshBtn} onClick={load} aria-label="刷新">
              <ReloadOutlined />
            </button>
          </Tooltip>
        </div>
      </div>

      {loading ? (
        <div className={styles.loading}>
          <Skeleton active paragraph={{ rows: 6 }} />
        </div>
      ) : (
        <>
          {/* 统计卡片 */}
          <div className={styles.statRow}>
            <StatCard
              label="累计检测"
              value={stats?.total_detections ?? 0}
              suffix="次"
              color="var(--c-primary)"
              icon={<DatabaseOutlined />}
            />
            <StatCard
              label="整体合格率"
              value={stats ? (100 - stats.ng_rate).toFixed(1) : '0.0'}
              suffix="%"
              color="var(--c-success)"
              icon={<SafetyCertificateOutlined />}
            />
            <StatCard
              label="检出缺陷"
              value={stats?.ng_count ?? 0}
              suffix="个"
              color="var(--c-danger)"
              icon={<FrownOutlined />}
            />
            <StatCard
              label="今日检测"
              value={stats?.today_detections ?? 0}
              suffix="次"
              color="var(--c-info)"
              icon={<CarryOutOutlined />}
            />
          </div>

          {/* 图表区 */}
          <div className={styles.mainGrid}>
            <Card className={styles.chartCard}>
              <div className={styles.cardTitle}>
                <span className={styles.cardTitleIcon}><ScanOutlined /></span>
                合格率趋势
                <span className={styles.cardSub}>近 7 天</span>
              </div>
              {chartEmpty ? (
                <Empty className={styles.chartEmpty} description="暂无可视化数据，请先完成检测" />
              ) : (
                <ReactECharts option={okRateOption} notMerge style={{ height: 280 }} />
              )}
            </Card>

            <Card className={styles.chartCard}>
              <div className={styles.cardTitle}>
                <span className={styles.cardTitleIcon}><ScanOutlined /></span>
                缺陷类型分布
              </div>
              {Object.keys(stats?.defect_distribution ?? {}).length === 0 ? (
                <Empty className={styles.chartEmpty} description="暂无缺陷数据" />
              ) : (
                <ReactECharts option={pieOption} notMerge style={{ height: 280 }} />
              )}
            </Card>

            <Card className={styles.chartCard}>
              <div className={styles.cardTitle}>
                <span className={styles.cardTitleIcon}><ScanOutlined /></span>
                日检出量
                <span className={styles.cardSub}>近 7 天</span>
              </div>
              {chartEmpty ? (
                <Empty className={styles.chartEmpty} description="暂无可视化数据" />
              ) : (
                <ReactECharts option={dailyBarOption} notMerge style={{ height: 280 }} />
              )}
            </Card>

            {/* 实时检测滚动 */}
            <Card className={styles.chartCard}>
              <div className={styles.cardTitle}>
                <span className={styles.cardTitleIcon}><ScanOutlined /></span>
                实时最新检测
                <span className={styles.liveBadge}>
                  <span className={styles.liveDot} /> LIVE
                </span>
              </div>
              <div className={styles.liveViewport}>
                {liveDouble.length === 0 ? (
                  <Empty className={styles.chartEmpty} description="等待检测结果..." />
                ) : (
                  <div
                    className={`${styles.liveTrack} ${isScrolling ? styles.scrolling : ''}`}
                    style={{ animationDuration: scrollDuration }}
                  >
                    {liveDouble.map((item, idx) => (
                      <button
                        key={`${item.id}-${idx}`}
                        className={styles.liveItem}
                        onClick={() => navigate('/records')}
                      >
                        <img
                          className={styles.liveImg}
                          src={item.result_image_url || item.image_url}
                          alt=""
                        />
                        <div className={styles.liveBody}>
                          <div className={styles.liveTop}>
                            <span className={styles.liveId}>#{item.id}</span>
                            <Tag
                              className={styles.liveTag}
                              color={item.result === 'ng' ? 'error' : 'success'}
                              icon={
                                item.result === 'ng' ? (
                                  <CloseCircleOutlined />
                                ) : (
                                  <CheckCircleOutlined />
                                )
                              }
                            >
                              {item.result === 'ng' ? 'ng 缺陷' : 'ok 正常'}
                            </Tag>
                          </div>
                          <div className={styles.liveMeta}>
                            <span>{defectLabel(item.defect_type)}</span>
                            <span className={styles.liveConf}>
                              {((item.confidence ?? 0) * 100).toFixed(1)}%
                            </span>
                          </div>
                          <div className={styles.liveTime}>
                            {item.created_at ? item.created_at.slice(5, 16).replace('T', ' ') : ''}
                          </div>
                        </div>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </Card>
          </div>
        </>
      )}
    </div>
  )
}

// ---- 统计卡片 ----
function StatCard({
  label,
  value,
  suffix,
  color,
  icon,
}: {
  label: string
  value: number | string
  suffix: string
  color: string
  icon: React.ReactNode
}) {
  return (
    <div className={styles.statCard}>
      <div className={styles.statIcon} style={{ color }}>
        {icon}
      </div>
      <div className={styles.statBody}>
        <div className={styles.statNum} style={{ color }}>
          {typeof value === 'number' ? value.toLocaleString() : value}
          <span className={styles.statUnit}>{suffix}</span>
        </div>
        <div className={styles.statLabel}>{label}</div>
      </div>
    </div>
  )
}