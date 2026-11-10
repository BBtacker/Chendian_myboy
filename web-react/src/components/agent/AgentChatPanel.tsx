// ============================================================
// AgentChatPanel — DeepSeek 深色对话面板（need.md）
// 顶部标题栏 + 提交提示条 + 消息列表（复制/赞/反馈）+ 底部输入工具栏
// 保留 SSE 流式渲染 Markdown、工具调用提示、审批卡片。
// 会话维度：按 sessionId 读写历史；支持深度思考（reasoning）折叠渲染；
// AI 生成的对话标题经 session_title 事件热更新到侧边栏。
// ============================================================
import { useEffect, useRef, useState } from 'react'
import {
  SendOutlined,
  StopOutlined,
  CheckOutlined,
  LikeOutlined,
  LikeFilled,
  PictureOutlined,
  CloseOutlined,
  BulbOutlined,
  CaretRightOutlined,
  CaretDownOutlined,
} from '@ant-design/icons'
import { Tooltip } from 'antd'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { agentChat, getAgentHistory, respondApproval } from '@/api/agent'
import { getRecordDetail } from '@/api/records'
import styles from './AgentChatPanel.module.scss'

/** 待批准的危险操作卡片数据（来自 tool_confirmation 事件） */
interface PendingApprovalCard {
  id: number
  name: string
  human: string
  prompt: string
}

interface ChatMsg {
  id: number
  role: 'user' | 'assistant'
  content: string
  /** 用户消息携带的图片（data URL 缩略图） */
  images?: string[]
  streaming?: boolean
  /** 深度思考文本（推理模型 reasoning_content） */
  reasoning?: string
  /** 深度思考区块是否展开 */
  reasoningOpen?: boolean
}

// 上传图片上限与压缩目标
const MAX_IMAGES = 4
const MAX_IMAGE_BYTES = 5 * 1024 * 1024 // 单张 ≤ 5MB（data URL 后约 7MB，避免超出请求体）

/** 把文件压缩为 data URL；超过目标尺寸则等比例缩小，控制发送体积 */
function compressImage(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(new Error('读取图片失败'))
    reader.readAsDataURL(file)
  })
}

interface AgentChatPanelProps {
  /** 当前对话 ID（由 AgentDock 管理会话列表后传入） */
  sessionId: number
  /** 对话展示标题 */
  sessionTitle?: string
  placeholder?: string
  /** start 事件：服务端返回实际对话 ID（新建对话时） */
  onSessionResolved?: (sessionId: number) => void
  /** start 事件：超上限被自动删除的老对话标题（提示用） */
  onTrimmed?: (titles: string[]) => void
  /** session_title 事件：AI 生成的对话标题热更新 */
  onTitleGenerated?: (sessionId: number, title: string) => void
}

let msgSeq = 0

const MASCOT = '/agent-mascot-new.jpg'

/**
 * 快捷指令（/ 命令）：输入框以 / 开头时弹出菜单，↑↓ 选择、Enter 确认。
 * 纯前端把预置 prompt 填入输入框（可继续修改），随后按普通提问走完整工具环路。
 */
const SLASH_COMMANDS = [
  { cmd: '/报告', label: '生成质检报告', prompt: '请根据最近的检测记录生成一份质检报告，并导出为 docx 文件供我下载。' },
  { cmd: '/统计', label: '检测统计', prompt: '请查询近 30 天的检测统计数据（检测总量、OK/NG、合格率、缺陷类型分布），并给出简要分析。' },
  { cmd: '/巡检', label: 'NG 巡检', prompt: '请检查近 7 天的 NG 检测记录，汇总异常情况并给出处置建议。' },
  { cmd: '/知识', label: '知识库检索', prompt: '请在知识库中检索涂层缺陷的标准处置流程并总结要点。' },
  { cmd: '/帮助', label: '我的能力', prompt: '请介绍你当前具备的能力和可用工具，并给出使用示例。' },
]

/**
 * 解析输入中的 @检测#12 引用：抓取该记录详情注入提问上下文，
 * 展示文本中的引用改写为「检测记录#12」。
 */
async function resolveRecordRefs(text: string): Promise<string> {
  const ids = Array.from(
    new Set(Array.from(text.matchAll(/@检测#(\d+)/g), (m) => Number(m[1]))),
  )
  if (!ids.length) return text
  const parts = await Promise.all(
    ids.map(async (id) => {
      try {
        const r = await getRecordDetail(id)
        const conf = typeof r.confidence === 'number' ? `${(r.confidence * 100).toFixed(1)}%` : String(r.confidence)
        const area = typeof r.defect_area === 'number' ? `${(r.defect_area * 100).toFixed(2)}%` : String(r.defect_area)
        return `- 检测记录 #${r.id}：结果 ${String(r.result).toUpperCase()}，缺陷类型 ${r.defect_type || '-'}，置信度 ${conf}，缺陷面积 ${area}，刀片 ${r.blade_type || '-'}#${r.blade_id || '-'}，时间 ${r.created_at}`
      } catch {
        return `- 检测记录 #${id}：获取失败（可能不存在）`
      }
    }),
  )
  return (
    `（用户通过 @检测#ID 引用了以下检测记录，回答时请结合这些记录详情：\n${parts.join('\n')}）\n\n` +
    text.replace(/@检测#(\d+)/g, '检测记录#$1')
  )
}

// DOMPurify 钩子（模块级注册一次）：媒体标签只放行 http/https 外链，
// iframe 仅允许 B站/YouTube 官方播放器域名，其余一律移除，防 XSS
DOMPurify.addHook('afterSanitizeAttributes', (node) => {
  const tag = node.tagName
  if (tag === 'IMG' || tag === 'VIDEO' || tag === 'SOURCE') {
    const src = node.getAttribute('src') || ''
    if (!/^https?:\/\//i.test(src)) {
      node.remove()
      return
    }
    if (tag === 'IMG') {
      node.setAttribute('loading', 'lazy')
      node.setAttribute('referrerpolicy', 'no-referrer') // 绕过部分站点防盗链
    }
  }
  if (tag === 'IFRAME') {
    const src = node.getAttribute('src') || ''
    if (!/^https:\/\/player\.bilibili\.com\//i.test(src) && !/^https:\/\/www\.youtube\.com\/embed\//i.test(src)) {
      node.remove()
    }
  }
})

/** 渲染 LLM Markdown（先 marked 转 HTML，再 DOMPurify 过滤，防 XSS） */
function renderMarkdown(content: string): string {
  const html = marked.parse(content, { async: false }) as string
  return DOMPurify.sanitize(html, {
    ALLOWED_TAGS: [
      'p', 'br', 'strong', 'em', 'ul', 'ol', 'li', 'blockquote',
      'h1', 'h2', 'h3', 'h4', 'pre', 'code', 'a', 'table', 'thead', 'tbody',
      'tr', 'th', 'td', 'span', 'div', 'hr',
      // 内嵌媒体：图片、视频与 B站/YouTube 播放器（src 白名单见上方钩子）
      'img', 'video', 'source', 'iframe',
    ],
    ALLOWED_ATTR: [
      'href', 'title', 'target', 'rel',
      'src', 'alt', 'controls', 'poster', 'width', 'height',
      'loading', 'referrerpolicy', 'allowfullscreen',
    ],
  })
}

/** 新对话的流式打招呼语句 */
function greetingText(): string {
  return `你好，我是 BCDD 智能助手 👋 很高兴为你服务。你可以直接问我任何问题，也可以上传图片让我一起分析；针对某次检测的深入分析，可在检测页点击结果图发起新对话。`
}

export default function AgentChatPanel({
  sessionId,
  sessionTitle,
  placeholder = '有什么可以帮你？输入 / 使用快捷指令，@检测#编号 引用记录',
  onSessionResolved,
  onTrimmed,
  onTitleGenerated,
}: AgentChatPanelProps) {
  const [messages, setMessages] = useState<ChatMsg[]>([])
  const [input, setInput] = useState('')
  // 待发送图片（data URL，随文字一起发给多模态 LLM）
  const [images, setImages] = useState<string[]>([])
  const [streaming, setStreaming] = useState(false)
  // 工具调用活动状态
  const [toolActivity, setToolActivity] = useState<string | null>(null)
  // 待批准的危险操作卡片（tool_confirmation 事件触发，挂起本轮等待用户确认）
  const [pendingApproval, setPendingApproval] = useState<PendingApprovalCard | null>(null)
  // 正在处理审批（批准/拒绝进行中，禁用按钮）
  const [approving, setApproving] = useState(false)
  // 打招呼打字状态
  const [greeting, setGreeting] = useState('')
  const [greetDone, setGreetDone] = useState(false)
  const [greetingVisible, setGreetingVisible] = useState(true)
  const [copiedId, setCopiedId] = useState<number | null>(null)
  const [likedId, setLikedId] = useState<number | null>(null)
  const [feedbackId, setFeedbackId] = useState<number | null>(null)
  // "/" 快捷指令菜单：输入以 / 开头且未被 Esc 关闭时显示，↑↓ 选择、Enter 确认
  const [cmdIdx, setCmdIdx] = useState(0)
  const [cmdDismissed, setCmdDismissed] = useState(false)
  const filteredCmds =
    input.startsWith('/') && !cmdDismissed
      ? SLASH_COMMANDS.filter((c) => c.cmd.startsWith(input.trim()))
      : []
  const abortRef = useRef<AbortController | null>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  // 设置问候语（流式打字启动）
  const startGreet = () => {
    setGreeting('')
    setGreetDone(false)
    setGreetingVisible(true)
    const text = greetingText()
    let i = 0
    const timer = setInterval(() => {
      i++
      setGreeting(text.slice(0, i))
      if (i >= text.length) {
        clearInterval(timer)
        setGreetDone(true)
      }
    }, 24)
    return () => clearInterval(timer)
  }

  // 切换对话时：重置对话 + 回显该对话历史（无历史才打招呼）
  useEffect(() => {
    setMessages([])
    setInput('')
    setImages([])
    abortRef.current?.abort()
    abortRef.current = null
    setStreaming(false)
    setToolActivity(null)
    setPendingApproval(null)
    setApproving(false)
    setCopiedId(null)
    setLikedId(null)
    setFeedbackId(null)

    if (!sessionId) {
      startGreet()
      return
    }
    getAgentHistory(sessionId, 60)
      .then((rows) => {
        if (Array.isArray(rows) && rows.length > 0) {
          // 有历史：直接回显该对话，不再打招呼
          const hist: ChatMsg[] = rows.map((r) => ({
            id: ++msgSeq,
            role: r.role === 'assistant' ? 'assistant' : 'user',
            content: r.content || '',
          }))
          setMessages(hist)
          setGreetingVisible(false)
        } else {
          startGreet()
        }
      })
      .catch(() => startGreet())
    // 本 effect 仅在切换对话时触发，历史通过 fetch 异步回填
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId])

  // 选择并添加图片（校验数量与大小）
  const onPickImages = (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files || [])
    e.target.value = ''
    const pending = files.filter((f) => f.type.startsWith('image/'))
    if (pending.length + images.length > MAX_IMAGES) {
      window.alert(`最多上传 ${MAX_IMAGES} 张图片`)
      return
    }
    for (const f of pending) {
      if (f.size > MAX_IMAGE_BYTES) {
        window.alert(`图片 ${f.name} 过大（>5MB），请选择更小的图片`)
        continue
      }
      compressImage(f).then((dataUrl) => {
        setImages((prev) => (prev.length >= MAX_IMAGES ? prev : [...prev, dataUrl]))
      })
    }
  }

  const removeImage = (idx: number) => {
    setImages((prev) => (prev.filter((_, i) => i !== idx)))
  }

  // 自动滚动到底部
  useEffect(() => {
    listRef.current?.scrollTo({ top: listRef.current.scrollHeight, behavior: 'smooth' })
  }, [messages, greeting])

  // 输入框自动高度（最大 200px）
  const autoResize = () => {
    const ta = inputRef.current
    if (!ta) return
    ta.style.height = 'auto'
    ta.style.height = `${Math.min(ta.scrollHeight, 200)}px`
  }

  /**
   * 发起一轮流式问答：追加助手消息并持续渲染。
   * reasoning 事件 → 折叠"深度思考"区块；session_title 事件 → 热更新侧边栏标题。
   */
  const startStream = async (q: string, imgs: string[]) => {
    const assistantMsg: ChatMsg = { id: ++msgSeq, role: 'assistant', content: '', streaming: true }
    setMessages((prev) => [...prev, assistantMsg])
    setStreaming(true)
    setToolActivity(null)

    const ctrl = new AbortController()
    abortRef.current = ctrl

    try {
      await agentChat(
        sessionId,
        q,
        imgs,
        (ev) => {
          if (ev.type === 'start' && ev.session_id && onSessionResolved) {
            onSessionResolved(ev.session_id)
            if (ev.trimmed?.length && onTrimmed) onTrimmed(ev.trimmed)
          } else if (ev.type === 'reasoning' && ev.delta) {
            // 深度思考：流式追加并默认展开（有正文后自动收起）
            setMessages((prev) =>
              prev.map((m) => {
                if (m.id !== assistantMsg.id) return m
                const reasoning = (m.reasoning || '') + ev.delta!
                return { ...m, reasoning, reasoningOpen: !m.content }
              }),
            )
          } else if (ev.type === 'delta' && ev.delta) {
            setMessages((prev) =>
              prev.map((m) => (m.id === assistantMsg.id ? { ...m, content: m.content + ev.delta! } : m)),
            )
          } else if (ev.type === 'session_title' && ev.title && onTitleGenerated) {
            onTitleGenerated(ev.session_id ?? sessionId, ev.title)
          } else if (ev.type === 'tool_start' && ev.name) {
            setToolActivity(`正在调用工具 ${ev.name}…`)
          } else if (ev.type === 'tool_done' && ev.name) {
            setToolActivity(`工具 ${ev.name} 已完成`)
          } else if (ev.type === 'tool_confirmation' && ev.approval_id) {
            // 危险操作挂起：展示待批准卡片，等待用户批准/拒绝
            setToolActivity(null)
            setPendingApproval({
              id: ev.approval_id,
              name: ev.approval_name || ev.name || '',
              human: ev.approval_human || '',
              prompt: ev.approval_prompt || '该操作可能修改或删除沙箱文件，请确认是否允许执行。',
            })
          }
        },
        ctrl.signal,
      )
    } catch {
      setMessages((prev) => {
        let next = prev.map((m) => (m.id === assistantMsg.id ? { ...m, streaming: false } : m))
        if (assistantMsg.content === '') {
          next = [...next, { id: ++msgSeq, role: 'assistant' as const, content: '⚠️ 请求中断或失败，请重试。' }]
        }
        return next
      })
    } finally {
      setMessages((prev) =>
        prev.map((m) => (m.id === assistantMsg.id ? { ...m, streaming: false, reasoningOpen: false } : m)),
      )
      setStreaming(false)
      setToolActivity(null)
      abortRef.current = null
    }
  }

  const send = async () => {
    const question = input.trim() || (images.length ? '请分析这张图片' : '')
    if (!question || streaming || approving) return

    // 首次发送后收起打招呼，进入正式对话
    setGreetingVisible(false)
    const userMsg: ChatMsg = {
      id: ++msgSeq,
      role: 'user',
      content: question,
      images: images.length ? [...images] : undefined,
    }
    const sentImages = [...images]
    setMessages((prev) => [...prev, userMsg])
    setInput('')
    setImages([])
    setCmdIdx(0)
    if (inputRef.current) inputRef.current.style.height = 'auto'
    setPendingApproval(null)

    // @检测#ID 引用：抓取记录详情注入上下文后发起提问（气泡内保持原 @ 写法）
    const finalQuestion = await resolveRecordRefs(question)
    await startStream(finalQuestion, sentImages)
  }

  // 选中一条快捷指令：预置 prompt 填入输入框（可继续修改），菜单收起
  const applyCmd = (c: (typeof SLASH_COMMANDS)[number]) => {
    setInput(c.prompt)
    setCmdDismissed(true)
    setCmdIdx(0)
    inputRef.current?.focus()
  }

  // 批准危险操作：落库为 approved 后，用返回的续聊指令续发一轮以放行执行
  const handleApprove = async () => {
    const p = pendingApproval
    if (!p || streaming || approving) return
    setApproving(true)
    try {
      const res = await respondApproval(p.id, 'approve')
      setPendingApproval(null)
      await startStream(res.resume || `用户已批准「${p.name}」，请继续执行该操作。`, [])
    } catch (err) {
      window.alert(`批准失败：${err instanceof Error ? err.message : '未知错误'}`)
    } finally {
      setApproving(false)
    }
  }

  // 拒绝危险操作：落库为 rejected，并续发一轮引导模型改用安全方式
  const handleReject = async () => {
    const p = pendingApproval
    if (!p || streaming || approving) return
    setApproving(true)
    try {
      await respondApproval(p.id, 'reject')
      setPendingApproval(null)
      setMessages((prev) => [
        ...prev,
        { id: ++msgSeq, role: 'user', content: `已拒绝「${p.name}」(${p.human})，未执行该危险操作。` },
      ])
      await startStream(
        `系统信息：用户已拒绝此前待确认操作「${p.name}：${p.human}」。请不要执行该危险操作，改用安全方式继续，或说明原因并给出替代方案。`,
        [],
      )
    } catch (err) {
      window.alert(`拒绝失败：${err instanceof Error ? err.message : '未知错误'}`)
    } finally {
      setApproving(false)
    }
  }

  // 展开/收起某条消息的深度思考区块
  const toggleReasoning = (id: number) => {
    setMessages((prev) => prev.map((m) => (m.id === id ? { ...m, reasoningOpen: !m.reasoningOpen } : m)))
  }

  const stop = () => {
    abortRef.current?.abort()
  }

  // 复制消息文本
  const copyText = async (m: ChatMsg) => {
    try {
      await navigator.clipboard.writeText(m.content)
      setCopiedId(m.id)
      setTimeout(() => setCopiedId(null), 1600)
    } catch {
      /* 剪贴板不可用时静默失败 */
    }
  }

  return (
    <div className={styles.panel}>
      {/* 顶部标题栏 */}
      <div className={styles.head}>
        <h3 className={styles.headTitle}>{sessionTitle || 'BCDD 智能助手'}</h3>
      </div>

      {/* 提交提示条 */}
      <div className={styles.hintBar}>
        <span className={styles.hintCheckMuted}>
          <CheckOutlined />
        </span>
        <span className={styles.hintTextMuted}>
          {sessionTitle && sessionTitle !== '新对话' ? sessionTitle : '新对话 · 直接提问即可'}
        </span>
      </div>

      {/* 消息区 */}
      <div className={styles.list} ref={listRef}>
        {/* 流式打招呼 */}
        {greetingVisible && (
          <div className={styles.aiRow}>
            <img className={styles.avatar} src={MASCOT} alt="assistant" />
            <div className={styles.aiBody}>
              <div className={styles.greet}>{greeting}</div>
              {!greetDone && <span className={styles.cursor} />}
            </div>
          </div>
        )}

        {messages.map((m) =>
          m.role === 'assistant' ? (
            <div key={m.id} className={styles.aiRow}>
              <img className={styles.avatar} src={MASCOT} alt="assistant" />
              <div className={styles.aiBody}>
                {/* 深度思考折叠区块（推理模型 reasoning_content） */}
                {m.reasoning && (
                  <div className={styles.reasoningBlock}>
                    <button className={styles.reasoningToggle} onClick={() => toggleReasoning(m.id)}>
                      {m.reasoningOpen ? <CaretDownOutlined /> : <CaretRightOutlined />}
                      <BulbOutlined className={styles.reasoningIcon} />
                      {m.streaming && !m.content ? '深度思考中…' : '已深度思考'}
                    </button>
                    {m.reasoningOpen && (
                      <div className={styles.reasoningBody}>{m.reasoning}</div>
                    )}
                  </div>
                )}
                <div
                  className={styles.rich}
                  dangerouslySetInnerHTML={{ __html: renderMarkdown(m.content) }}
                />
                {m.streaming && !m.content && !m.reasoning && (
                  <span className={styles.typing}>
                    <i /><i /><i />
                  </span>
                )}
                {/* 消息底部操作栏 */}
                {!m.streaming && (
                  <div className={styles.actions}>
                    <button
                      className={styles.act}
                      onClick={() => copyText(m)}
                    >
                      {copiedId === m.id ? '已复制' : '复制'}
                    </button>
                    <button
                      className={`${styles.act} ${likedId === m.id ? styles.actOn : ''}`}
                      onClick={() => setLikedId(likedId === m.id ? null : m.id)}
                    >
                      {likedId === m.id ? <LikeFilled /> : <LikeOutlined />} 赞
                    </button>
                    <button
                      className={`${styles.act} ${feedbackId === m.id ? styles.actOn : ''}`}
                      onClick={() => setFeedbackId(feedbackId === m.id ? null : m.id)}
                    >
                      {feedbackId === m.id ? '已反馈' : '反馈'}
                    </button>
                  </div>
                )}
              </div>
            </div>
          ) : (
            <div key={m.id} className={styles.userRow}>
              <div className={styles.userBubble}>
                {m.images && m.images.length > 0 && (
                  <div className={styles.userImgs}>
                    {m.images.map((src, i) => (
                      <img key={i} className={styles.userImg} src={src} alt={`upload-${i}`} />
                    ))}
                  </div>
                )}
                {m.content && <div className={styles.userText}>{m.content}</div>}
              </div>
            </div>
          ),
        )}

        {/* 工具调用活动提示 */}
        {toolActivity && streaming && (
          <div className={styles.toolRow}>
            <span className={styles.toolChip}>
              <span className={styles.toolPulse} />
              <span className={styles.toolText}>{toolActivity}</span>
            </span>
          </div>
        )}

        {/* 危险操作待批准卡片（HITL：需用户确认后才执行） */}
        {pendingApproval && (
          <div className={styles.apprRow}>
            <div className={styles.apprCard}>
              <div className={styles.apprHead}>
                <span className={styles.apprBadge}>需要批准</span>
                <span className={styles.apprName}>{pendingApproval.name}</span>
              </div>
              <div className={styles.apprPrompt}>{pendingApproval.prompt}</div>
              {pendingApproval.human && (
                <div className={styles.apprOp}>
                  <span className={styles.apprOpLabel}>操作</span>
                  <code className={styles.apprOpCode}>{pendingApproval.human}</code>
                </div>
              )}
              <div className={styles.apprBtns}>
                <button
                  className={`${styles.apprBtn} ${styles.apprAllow}`}
                  onClick={handleApprove}
                  disabled={approving}
                  aria-label="批准执行"
                >
                  {approving ? '处理中…' : '允许执行'}
                </button>
                <button
                  className={`${styles.apprBtn} ${styles.apprDeny}`}
                  onClick={handleReject}
                  disabled={approving}
                  aria-label="拒绝执行"
                >
                  拒绝
                </button>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* 底部输入区 */}
      <div className={styles.inputZone}>
        <div className={styles.inputBox}>
          {/* "/" 快捷指令菜单（输入以 / 开头时弹出） */}
          {filteredCmds.length > 0 && (
            <div className={styles.cmdMenu} role="listbox">
              {filteredCmds.map((c, i) => (
                <button
                  key={c.cmd}
                  className={`${styles.cmdItem} ${i === cmdIdx % filteredCmds.length ? styles.cmdItemActive : ''}`}
                  onMouseEnter={() => setCmdIdx(i)}
                  onClick={() => applyCmd(c)}
                >
                  <code className={styles.cmdName}>{c.cmd}</code>
                  <span className={styles.cmdLabel}>{c.label}</span>
                </button>
              ))}
              <div className={styles.cmdTip}>↑↓ 选择 · Enter 确认 · Esc 关闭</div>
            </div>
          )}
          <textarea
            ref={inputRef}
            className={styles.input}
            value={input}
            onChange={(e) => {
              setInput(e.target.value)
              setCmdIdx(0)
              setCmdDismissed(false)
              autoResize()
            }}
            onKeyDown={(e) => {
              // "/" 快捷指令菜单的键盘导航（优先于发送）
              if (filteredCmds.length > 0) {
                if (e.key === 'ArrowDown') {
                  e.preventDefault()
                  setCmdIdx((cmdIdx + 1) % filteredCmds.length)
                  return
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault()
                  setCmdIdx((cmdIdx - 1 + filteredCmds.length) % filteredCmds.length)
                  return
                }
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault()
                  applyCmd(filteredCmds[cmdIdx % filteredCmds.length])
                  return
                }
                if (e.key === 'Escape') {
                  setCmdDismissed(true)
                  return
                }
              }
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                send()
              }
            }}
            placeholder={placeholder}
            rows={1}
          />
          <div className={styles.toolbar}>
            <div className={styles.toolLeft}>
              {/* 图片上传 */}
              <input
                ref={fileRef}
                type="file"
                accept="image/*"
                multiple
                hidden
                onChange={onPickImages}
              />
              <Tooltip title="上传图片">
                <button
                  className={`${styles.imgBtn} ${images.length >= MAX_IMAGES ? styles.disabled : ''}`}
                  onClick={() => fileRef.current?.click()}
                  disabled={images.length >= MAX_IMAGES}
                  aria-label="上传图片"
                >
                  <PictureOutlined />
                </button>
              </Tooltip>
              {images.length > 0 && (
                <span className={styles.counter}>{images.length}/{MAX_IMAGES}</span>
              )}
              <span className={styles.toolbarHint}>Enter 发送 · Shift+Enter 换行</span>
            </div>
            {/* 右侧发送区 */}
            <div className={styles.toolRight}>
              {streaming ? (
                <Tooltip title="停止生成">
                  <button className={styles.sendBtn} onClick={stop} aria-label="停止">
                    <StopOutlined />
                  </button>
                </Tooltip>
              ) : (
                <Tooltip title="发送（Enter）">
                  <button
                    className={`${styles.sendBtn} ${input.trim() || images.length ? '' : styles.sendDisabled}`}
                    disabled={!input.trim() && !images.length}
                    onClick={send}
                    aria-label="发送"
                  >
                    <SendOutlined />
                  </button>
                </Tooltip>
              )}
            </div>
          </div>
        </div>
        {/* 待发送图片缩略图 + 移除 */}
        {images.length > 0 && (
          <div className={styles.preview}>
            {images.map((src, i) => (
              <div key={i} className={styles.previewItem}>
                <img className={styles.previewImg} src={src} alt={`pick-${i}`} />
                <button className={styles.previewRemove} onClick={() => removeImage(i)} aria-label="移除图片">
                  <CloseOutlined />
                </button>
              </div>
            ))}
          </div>
        )}
        <div className={styles.inputHint}>BCDD 智能助手 · 内容由 AI 生成，仅供辅助参考</div>
      </div>
    </div>
  )
}
