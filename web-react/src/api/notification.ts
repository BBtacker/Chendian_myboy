// ============================================================
// 通知中心 API —— 审批待办 / 定时任务结果触达
// ============================================================

/** 一条通知消息 */
export interface AgentNotification {
  id: number
  user_id: number
  /** approval：危险操作待审批；task：定时任务运行结果 */
  type: 'approval' | 'task'
  title: string
  body: string
  /** 关联业务 ID（审批单 ID / 任务运行 ID） */
  ref_id: number
  is_read: boolean
  created_at: string
}

/** 拉取通知列表（新→旧） */
export async function listNotifications(limit = 20): Promise<AgentNotification[]> {
  const resp = await fetch(`/api/v1/agent/notifications?limit=${limit}`)
  const data = await resp.json().catch(() => null)
  if (Array.isArray(data?.data)) return data.data as AgentNotification[]
  return []
}

/** 未读通知数 */
export async function getUnreadCount(): Promise<number> {
  const resp = await fetch('/api/v1/agent/notifications/unread-count')
  const data = await resp.json().catch(() => null)
  return typeof data?.data?.count === 'number' ? (data.data.count as number) : 0
}

/** 标记已读：ids 精确标记；all=true 全部标记。返回标记条数 */
export async function markNotificationsRead(ids?: number[], all = false): Promise<number> {
  const resp = await fetch('/api/v1/agent/notifications/mark-read', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(all ? { all: true } : { ids: ids || [] }),
  })
  const data = await resp.json().catch(() => null)
  return typeof data?.data?.marked === 'number' ? (data.data.marked as number) : 0
}

/** 手动重建知识库索引（knowledge/*.md → Milvus kb_chunks） */
export async function reindexKnowledge(): Promise<number> {
  const resp = await fetch('/api/v1/agent/kb/reindex', { method: 'POST' })
  const data = await resp.json().catch(() => null)
  if (!resp.ok) throw new Error(data?.message || `重建失败 (${resp.status})`)
  return typeof data?.data?.chunks === 'number' ? (data.data.chunks as number) : 0
}
