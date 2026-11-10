// ============================================================
// useAgentSessions — 智能助手对话（session）列表共享 Hook
// 供悬浮窗（AgentDock）与停靠面板（AgentDockedPanel）复用：
// 加载 / 选中 / 新建 / 删除 / 标题热更新；空列表时自动静默创建第一个对话。
// ============================================================
import { useCallback, useEffect, useState } from 'react'
import { App } from 'antd'
import {
  listAgentSessions,
  createAgentSession,
  type AgentChatSession,
} from '@/api/agent'

export function useAgentSessions(enabled: boolean) {
  const { message } = App.useApp()
  const [sessions, setSessions] = useState<AgentChatSession[]>([])
  const [currentId, setCurrentId] = useState<number | null>(null)

  /** 拉取最新对话列表（最近活跃在前，最多 15 个） */
  const refresh = useCallback(async (): Promise<AgentChatSession[]> => {
    try {
      const rows = await listAgentSessions()
      setSessions(rows)
      return rows
    } catch {
      return []
    }
  }, [])

  // 首次启用时加载；空列表则静默创建第一个对话（不留空会话列表）
  useEffect(() => {
    if (!enabled) return
    ;(async () => {
      const rows = await refresh()
      if (rows.length === 0) {
        try {
          const { session } = await createAgentSession()
          setSessions([session])
          setCurrentId(session.id)
        } catch {
          /* 创建失败不阻断界面 */
        }
      } else {
        setCurrentId((prev) => (prev != null ? prev : rows[0]?.id ?? null))
      }
    })()
  }, [enabled, refresh])

  /** start 事件：服务端返回实际对话 ID（新建对话时），修正选中并刷新列表 */
  const onSessionResolved = useCallback(
    (sid: number) => {
      setCurrentId(sid)
      refresh()
    },
    [refresh],
  )

  /** session_title 事件 / 重命名：标题变化后刷新列表热更新 */
  const onTitleGenerated = useCallback(() => {
    refresh()
  }, [refresh])

  /** 新建/更名对话完成后：刷新列表并选中该对话 */
  const onSessionUpsert = useCallback(
    (session: AgentChatSession, trimmed: string[]) => {
      setCurrentId(session.id)
      refresh()
      for (const t of trimmed) {
        message.warning(`对话数量已达上限（15 个），已自动删除最早的对话「${t}」`)
      }
    },
    [message, refresh],
  )

  /** 删除对话后：刷新列表；若删的是当前对话则切到最近的一个 */
  const onSessionDeleted = useCallback(
    async (_id: number) => {
      const rows = await refresh()
      setCurrentId((prev) => (prev != null && rows.some((r) => r.id === prev) ? prev : rows[0]?.id ?? null))
    },
    [refresh],
  )

  return {
    sessions,
    currentId,
    setCurrentId,
    refresh,
    onSessionResolved,
    onTitleGenerated,
    onSessionUpsert,
    onSessionDeleted,
  }
}
