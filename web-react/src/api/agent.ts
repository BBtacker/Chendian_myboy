// ============================================================
// 智能体（单图问答）API —— SSE 流式
// 直接使用 fetch 读取 text/event-stream，避免 axios 的 JSON 拦截
// ============================================================

export interface AgentStreamEvent {
  type: 'start' | 'delta' | 'reasoning' | 'done' | 'error' | 'tool_start' | 'tool_done' | 'tool_confirmation' | 'session_title'
  delta?: string
  message?: string
  /** 工具名（tool_start / tool_done） */
  name?: string
  /** 工具入参（tool_start 回显） */
  args?: unknown
  /** 工具结果截断预览（tool_done） */
  preview?: string
  /** 循环步数 */
  step?: number

  // —— start 事件：对话信息 ——
  /** 服务端分配的对话 ID（session_id=0 发送时自动新建） */
  session_id?: number
  /** 超上限被自动删除的老对话标题（提示用） */
  trimmed?: string[]

  // —— session_title 事件：AI 生成的对话标题 ——
  title?: string

  // —— tool_confirmation 危险操作审批事件 ——
  /** 待批准审批单 ID */
  approval_id?: number
  /** 需批准的工具名 */
  approval_name?: string
  /** 待批准操作参数（回显） */
  approval_args?: unknown
  /** 人类可读操作摘要 */
  approval_human?: string
  /** 引导用户是否允许的提示语 */
  approval_prompt?: string
}

/** agentChat 额外参数：session_id=0 时用于新建对话（可带标题 / 绑定检测记录） */
export interface AgentChatExtra {
  title?: string
  recordId?: number
}

/**
 * 发起智能问答（POST /api/v1/agent/chat，SSE 流式）。
 *
 * @param sessionId 对话 ID；0 表示由后端自动新建对话（可经 extra 指定标题/绑定记录）
 * @param question  用户问题
 * @param imageUrls 随文本一起发送给多模态 LLM 的图片（data URL，可空）
 * @param onEvent  流式回调：每收到一个事件即触发
 * @param signal   可选的 AbortSignal，用于中断请求
 * @returns 完整回答文本；流被中断时 reject
 */
export function agentChat(
  sessionId: number,
  question: string,
  imageUrls: string[],
  onEvent: (ev: AgentStreamEvent) => void,
  signal?: AbortSignal,
  extra?: AgentChatExtra,
): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    fetch('/api/v1/agent/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        session_id: sessionId,
        question,
        images: imageUrls || [],
        title: extra?.title || '',
        record_id: extra?.recordId || 0,
      }),
      signal,
    })
      .then(async (resp) => {
        if (!resp.ok || !resp.body) {
          const msg = await resp.text().catch(() => '')
          throw new Error(msg || `请求失败 (${resp.status})`)
        }

        const reader = resp.body.getReader()
        const decoder = new TextDecoder('utf-8')
        let buffer = ''
        let full = ''
        let settled = false

        const finish = (err?: Error) => {
          if (settled) return
          settled = true
          reader.cancel().catch(() => {})
          if (err) reject(err)
          else resolve(full)
        }

        const handleEvent = (ev: AgentStreamEvent) => {
          onEvent(ev)
          if (ev.type === 'delta' && ev.delta) full += ev.delta
          else if (ev.type === 'error') finish(new Error(ev.message || '智能体返回错误'))
          else if (ev.type === 'done') finish()
        }

        const pump = async (): Promise<void> => {
          try {
            for (;;) {
              const { done, value } = await reader.read()
              if (done) break
              buffer += decoder.decode(value, { stream: true })

              // 按 SSE 空行拆分事件（data: {...}\n\n）
              let idx: number
              while ((idx = buffer.indexOf('\n\n')) >= 0) {
                const raw = buffer.slice(0, idx)
                buffer = buffer.slice(idx + 2)
                const line = raw.split('\n').find((l) => l.startsWith('data:'))
                if (!line) continue
                const payload = line.slice(5).trim()
                if (!payload) continue
                let ev: AgentStreamEvent
                try {
                  ev = JSON.parse(payload) as AgentStreamEvent
                } catch {
                  continue
                }
                handleEvent(ev)
                if (settled) return
              }
            }
            // 流读完未收到 done，视为正常结束
            finish()
          } catch (e) {
            if (signal?.aborted) {
              finish(new Error('已取消'))
            } else {
              finish(e instanceof Error ? e : new Error('读取流失败'))
            }
          }
        }

        pump()
      })
      .catch((err) => reject(err))
  })
}

/** 一个对话（session）摘要 */
export interface AgentChatSession {
  id: number
  title: string
  record_id: number
  created_at: string
  updated_at: string
}

/**
 * 拉取当前用户的对话列表（最近活跃在前，最多 15 个）。
 * GET /api/v1/agent/chat/sessions
 */
export async function listAgentSessions(): Promise<AgentChatSession[]> {
  const resp = await fetch('/api/v1/agent/chat/sessions')
  const data = await resp.json().catch(() => null)
  if (Array.isArray(data?.data)) return data.data as AgentChatSession[]
  return []
}

/**
 * 新建对话（可自定义标题 / 绑定检测记录）。
 * 超出 15 个上限时后端自动删除最老的对话，返回被删标题列表。
 * POST /api/v1/agent/chat/sessions
 */
export async function createAgentSession(
  title?: string,
  recordId?: number,
): Promise<{ session: AgentChatSession; trimmed: string[] }> {
  const resp = await fetch('/api/v1/agent/chat/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: title || '', record_id: recordId || 0 }),
  })
  const data = await resp.json().catch(() => null)
  if (!resp.ok || data?.code !== 0) {
    throw new Error(data?.message || `新建对话失败 (${resp.status})`)
  }
  return {
    session: data.data.session as AgentChatSession,
    trimmed: (data.data.trimmed as string[]) || [],
  }
}

/** 重命名对话。PUT /api/v1/agent/chat/sessions/:id */
export async function renameAgentSession(sessionId: number, title: string): Promise<void> {
  const resp = await fetch(`/api/v1/agent/chat/sessions/${sessionId}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title }),
  })
  const data = await resp.json().catch(() => null)
  if (!resp.ok || data?.code !== 0) {
    throw new Error(data?.message || `重命名失败 (${resp.status})`)
  }
}

/** 删除对话及其全部消息。DELETE /api/v1/agent/chat/sessions/:id */
export async function deleteAgentSession(sessionId: number): Promise<boolean> {
  const resp = await fetch(`/api/v1/agent/chat/sessions/${sessionId}`, { method: 'DELETE' })
  const data = await resp.json().catch(() => null)
  if (!resp.ok || data?.code !== 0) {
    throw new Error(data?.message || `删除对话失败 (${resp.status})`)
  }
  return data?.data?.deleted === true
}

/** 一条历史对话消息（用于回显对话历史） */
export interface AgentHistoryMsg {
  id: number
  role: 'user' | 'assistant'
  content: string
  created_at: string
}

/**
 * 拉取某对话的历史消息（时间正序），用于打开对话时回显。
 * GET /api/v1/agent/chat/history?session_id=&limit=
 */
export async function getAgentHistory(sessionId: number, limit = 60): Promise<AgentHistoryMsg[]> {
  const resp = await fetch(`/api/v1/agent/chat/history?session_id=${sessionId}&limit=${limit}`)
  const data = await resp.json().catch(() => null)
  if (Array.isArray(data?.data)) return data.data as AgentHistoryMsg[]
  return []
}

/**
 * 清空某对话的全部消息。
 * DELETE /api/v1/agent/chat/history?session_id=
 * @returns 删除条数
 */
export async function clearAgentHistory(sessionId: number): Promise<number> {
  const resp = await fetch(`/api/v1/agent/chat/history?session_id=${sessionId}`, { method: 'DELETE' })
  const data = await resp.json().catch(() => null)
  return Number(data?.data?.deleted ?? 0)
}

// ============================================================
// 危险操作审批（HITL）：fs-sandbox 等破坏性工具需用户批准后才执行
// ============================================================

/** 一条待审批的危险操作单 */
export interface PendingApproval {
  id: number
  tool_name: string
  args_human: string
  args: string
  status: string
  created_at: string
}

/**
 * 拉取当前用户的待审批危险操作清单。
 * GET /api/v1/agent/approval/pending
 */
export async function getPendingApprovals(): Promise<PendingApproval[]> {
  const resp = await fetch('/api/v1/agent/approval/pending')
  const data = await resp.json().catch(() => null)
  if (Array.isArray(data?.data)) return data.data as PendingApproval[]
  return []
}

/**
 * 处理一条待审批操作（批准/拒绝）。
 * POST /api/v1/agent/approval/respond {"approval_id":id,"action":"approve"|"reject"}
 * @returns approved 是否批准；approve 时附带 resume 续聊指令（前端将其续发一轮以放行执行）
 */
export async function respondApproval(
  approvalId: number,
  action: 'approve' | 'reject',
): Promise<{ approved: boolean; resume?: string }> {
  const resp = await fetch('/api/v1/agent/approval/respond', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ approval_id: approvalId, action }),
  })
  const data = await resp.json().catch(() => null)
  if (!resp.ok || data?.code !== 0) {
    throw new Error(data?.message || `处理审批失败 (${resp.status})`)
  }
  return {
    approved: data?.data?.approved === true,
    resume: data?.data?.resume ?? undefined,
  }
}

// ============================================================
// Token 用量统计：智能体管理页消耗曲线（防止定时任务失控烧钱）
// ============================================================

/** 单日 token 用量聚合 */
export interface UsageDailyRow {
  date: string
  prompt_tokens: number
  completion_tokens: number
  turns: number
}

/**
 * 拉取最近 N 天按日聚合的 token 消耗。
 * GET /api/v1/agent/usage/daily?days=14
 */
export async function getUsageDaily(days = 14): Promise<UsageDailyRow[]> {
  const resp = await fetch(`/api/v1/agent/usage/daily?days=${days}`)
  const data = await resp.json().catch(() => null)
  if (Array.isArray(data?.data)) return data.data as UsageDailyRow[]
  return []
}