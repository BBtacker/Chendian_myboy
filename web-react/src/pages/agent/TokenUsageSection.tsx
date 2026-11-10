// ============================================================
// Token 用量区块（智能体管理页）：最近 14 天按日聚合的 token 消耗柱状图
// 设计要点：
// - 纯 div 柱状图（不引入图表库），按日展示 prompt/completion 堆叠用量
// - 鼠标悬停 Tooltip 显示当日明细；无数据日期显示空柱占位
// - 用于盯梢定时任务/对话的消耗曲线，防止失控烧钱
// ============================================================
import { useEffect, useState } from 'react'
import { Empty, Skeleton, Tooltip, Typography } from 'antd'
import { LineChartOutlined } from '@ant-design/icons'
import { getUsageDaily } from '@/api/agent'
import type { UsageDailyRow } from '@/api/agent'
import styles from './AgentConsolePage.module.scss'

const { Text } = Typography

/** 最近 days 天的日期序列（含无数据日，保证横轴连续） */
function lastNDates(days: number): string[] {
  const out: string[] = []
  const now = new Date()
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(now)
    d.setDate(now.getDate() - i)
    out.push(d.toISOString().slice(0, 10))
  }
  return out
}

/** token 数缩写（1.2k / 3.4万） */
function fmtTokens(n: number): string {
  if (n >= 10000) return `${(n / 10000).toFixed(1)}万`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

export default function TokenUsageSection() {
  const [loading, setLoading] = useState(true)
  const [rows, setRows] = useState<UsageDailyRow[]>([])

  useEffect(() => {
    let alive = true
    getUsageDaily(14)
      .then((data) => { if (alive) setRows(data) })
      .finally(() => { if (alive) setLoading(false) })
    return () => { alive = false }
  }, [])

  // 按日期索引（后端 date 为 DATE() 字符串）
  const byDate = new Map(rows.map((r) => [r.date.slice(0, 10), r]))
  const dates = lastNDates(14)
  const maxTotal = Math.max(1, ...rows.map((r) => r.prompt_tokens + r.completion_tokens))
  const totalPrompt = rows.reduce((s, r) => s + r.prompt_tokens, 0)
  const totalCompletion = rows.reduce((s, r) => s + r.completion_tokens, 0)
  const totalTurns = rows.reduce((s, r) => s + r.turns, 0)

  return (
    <div className={styles.section}>
      <div className={styles.sectionTitle}>
        <LineChartOutlined /> Token 用量
        <Text type="secondary" className={styles.sectionHint}>
          最近 14 天 · 输入 {fmtTokens(totalPrompt)} / 输出 {fmtTokens(totalCompletion)} / 共 {totalTurns} 轮
        </Text>
      </div>
      <div className={styles.tableCard} style={{ padding: '20px 24px 8px' }}>
        {loading ? (
          <Skeleton active paragraph={{ rows: 3 }} />
        ) : rows.length === 0 ? (
          <Empty description="暂无量峰数据，与助手对话或运行定时任务后这里会出现消耗曲线" style={{ padding: '16px 0' }} />
        ) : (
          <>
            {/* 堆叠柱状图：蓝=输入(prompt)，青=输出(completion) */}
            <div style={{ display: 'flex', alignItems: 'flex-end', gap: 6, height: 140 }}>
              {dates.map((d) => {
                const r = byDate.get(d)
                const p = r?.prompt_tokens ?? 0
                const c = r?.completion_tokens ?? 0
                const total = p + c
                const h = total === 0 ? 2 : Math.max(4, Math.round((total / maxTotal) * 130))
                return (
                  <Tooltip
                    key={d}
                    title={
                      <div>
                        <div>{d}</div>
                        <div>输入：{p} tokens</div>
                        <div>输出：{c} tokens</div>
                        <div>轮次：{r?.turns ?? 0}</div>
                      </div>
                    }
                  >
                    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4, cursor: 'default' }}>
                      <div
                        style={{
                          width: '70%',
                          maxWidth: 36,
                          height: h,
                          borderRadius: 4,
                          background: total === 0
                            ? 'rgba(22,119,255,0.08)'
                            : 'linear-gradient(180deg, #36cfc9 0%, #36cfc9 33%, #1677ff 33%, #1677ff 100%)',
                        }}
                      />
                      <Text style={{ fontSize: 11, color: 'rgba(0,0,0,0.45)' }}>{d.slice(5)}</Text>
                    </div>
                  </Tooltip>
                )
              })}
            </div>
            {/* 图例 */}
            <div style={{ display: 'flex', gap: 16, padding: '10px 0 12px' }}>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                <i style={{ width: 10, height: 10, borderRadius: 2, background: '#1677ff', display: 'inline-block' }} />
                <Text type="secondary" style={{ fontSize: 12 }}>输入 tokens</Text>
              </span>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                <i style={{ width: 10, height: 10, borderRadius: 2, background: '#36cfc9', display: 'inline-block' }} />
                <Text type="secondary" style={{ fontSize: 12 }}>输出 tokens</Text>
              </span>
            </div>
          </>
        )}
      </div>
    </div>
  )
}
