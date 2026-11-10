// ============================================================
// AgentDock — 全局智能助手悬浮球 + 深色悬浮窗
// DeepSeek 桌面端设计语言（need.md）：左侧对话列表侧边栏 + 右侧对话
// 支持：悬浮球自由拖动（位置记忆）、hover 呼吸/弹跳动画、右键菜单
//（收起到侧边栏）、顶栏拖拽移动、右下角拖拽缩放、全屏切换、位置/尺寸记忆
// ============================================================
import { useCallback, useEffect, useRef, useState } from 'react'
import { Badge, Tooltip } from 'antd'
import {
  MinusOutlined,
  MenuOutlined,
  CloseOutlined,
  ExpandOutlined,
  CompressOutlined,
  PushpinOutlined,
} from '@ant-design/icons'
import AgentChatPanel from './AgentChatPanel'
import AgentSidebar from './AgentSidebar'
import { useAgentSessions } from './useAgentSessions'
import { createAgentSession } from '@/api/agent'
import { useAppStore } from '@/stores/app'
import styles from './AgentDock.module.scss'

const MASCOT = '/agent-mascot-new.jpg'

const WIN_WIDTH = 764
const WIN_HEIGHT = 624
const MIN_W = 560
const MIN_H = 420
const POS_KEY = 'bcdd_agent_pos'
const SIZE_KEY = 'bcdd_agent_size'
const FAB_POS_KEY = 'bcdd_agent_fab_pos'
const FAB_SIZE = 62

/** 从 localStorage 读取窗口位置；异常/无值返回 null */
function loadPos(): { x: number; y: number } | null {
  try {
    const p = JSON.parse(localStorage.getItem(POS_KEY) || 'null')
    if (p && typeof p.x === 'number' && typeof p.y === 'number') return p
  } catch {
    /* 忽略脏数据 */
  }
  return null
}

/** 从 localStorage 读取尺寸；异常/越界回退默认值 */
function loadSize(): { w: number; h: number } {
  try {
    const s = JSON.parse(localStorage.getItem(SIZE_KEY) || 'null')
    if (s && typeof s.w === 'number' && typeof s.h === 'number') {
      return { w: Math.max(MIN_W, s.w), h: Math.max(MIN_H, s.h) }
    }
  } catch {
    /* 忽略脏数据 */
  }
  return { w: WIN_WIDTH, h: WIN_HEIGHT }
}

/** 悬浮球默认位置（右下角） */
function defaultFabPos(): { x: number; y: number } {
  const w = typeof window !== 'undefined' ? window.innerWidth : 1280
  const h = typeof window !== 'undefined' ? window.innerHeight : 800
  return { x: w - FAB_SIZE - 26, y: h - FAB_SIZE - 26 }
}

/** 读取悬浮球记忆位置；越界回退默认 */
function loadFabPos(): { x: number; y: number } {
  try {
    const p = JSON.parse(localStorage.getItem(FAB_POS_KEY) || 'null')
    if (p && typeof p.x === 'number' && typeof p.y === 'number') {
      return {
        x: Math.min(Math.max(p.x, 8), (typeof window !== 'undefined' ? window.innerWidth : 1280) - FAB_SIZE - 8),
        y: Math.min(Math.max(p.y, 8), (typeof window !== 'undefined' ? window.innerHeight : 800) - FAB_SIZE - 8),
      }
    }
  } catch {
    /* 忽略脏数据 */
  }
  return defaultFabPos()
}

export default function AgentDock() {
  const { agentOpen, agentDocked, agentTarget, closeAgent, setAgentTarget } = useAppStore()
  const [mounted, setMounted] = useState(false)
  // 悬浮窗位置（懒初始化：有记忆则用记忆，否则默认右下、贴近悬浮球）
  const [pos, setPos] = useState<{ x: number; y: number } | null>(
    () =>
      loadPos() ?? {
        x: Math.max((typeof window !== 'undefined' ? window.innerWidth : 1280) - WIN_WIDTH - 20, 12),
        y: Math.max((typeof window !== 'undefined' ? window.innerHeight : 800) - WIN_HEIGHT - 28, 12),
      },
  )
  // 悬浮窗尺寸（可拖拽缩放）
  const [size, setSize] = useState<{ w: number; h: number }>(() => loadSize())
  // 全屏模式
  const [fullscreen, setFullscreen] = useState(false)
  // 移动端侧边栏抽屉开关
  const [sideOpen, setSideOpen] = useState(false)
  // 悬浮球位置（可拖动 + localStorage 记忆）
  const [fabPos, setFabPos] = useState<{ x: number; y: number }>(() => loadFabPos())
  // 悬浮球右键菜单位置
  const [fabMenu, setFabMenu] = useState<{ x: number; y: number } | null>(null)
  const winRef = useRef<HTMLDivElement>(null)
  const dragRef = useRef<{ dx: number; dy: number } | null>(null)
  const resizeRef = useRef<{ sx: number; sy: number; w: number; h: number } | null>(null)

  // 对话列表（悬浮窗与停靠面板共享同一 Hook 逻辑）
  const {
    sessions,
    currentId,
    setCurrentId,
    onSessionResolved,
    onTitleGenerated,
    onSessionUpsert,
    onSessionDeleted,
  } = useAgentSessions(agentOpen)

  // 移动端：无自定义几何，走 CSS 全屏；桌面端才支持拖拽/缩放
  const [isMobile, setIsMobile] = useState(
    () => typeof window !== 'undefined' && window.matchMedia('(max-width: 767px)').matches,
  )

  // 打开时启动进入动画
  useEffect(() => {
    setMounted(agentOpen)
  }, [agentOpen])

  // 监听视口宽度，进入/退出移动端全屏
  useEffect(() => {
    const mq = window.matchMedia('(max-width: 767px)')
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches)
    mq.addEventListener?.('change', onChange)
    return () => mq.removeEventListener?.('change', onChange)
  }, [])

  // 记住窗口位置
  useEffect(() => {
    if (pos) localStorage.setItem(POS_KEY, JSON.stringify(pos))
  }, [pos])
  // 记住窗口尺寸（全屏时不覆盖记忆的常规尺寸）
  useEffect(() => {
    if (!fullscreen) localStorage.setItem(SIZE_KEY, JSON.stringify(size))
  }, [size, fullscreen])
  // 记住悬浮球位置
  useEffect(() => {
    localStorage.setItem(FAB_POS_KEY, JSON.stringify(fabPos))
  }, [fabPos])

  // 检测页「绑定检测发起对话」：agentTarget 非空 → 新建绑定该记录的对话并选中
  useEffect(() => {
    if (!agentTarget) return
    const recordId = agentTarget.recordId
    setAgentTarget(null) // 先清空避免重复触发
    ;(async () => {
      try {
        const { session, trimmed } = await createAgentSession(undefined, recordId)
        onSessionUpsert(session, trimmed)
      } catch {
        /* 新建失败时仍保持当前对话 */
      }
    })()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [agentTarget])

  // 点击其他位置关闭悬浮球右键菜单
  useEffect(() => {
    if (!fabMenu) return
    const close = () => setFabMenu(null)
    window.addEventListener('click', close)
    window.addEventListener('contextmenu', close)
    return () => {
      window.removeEventListener('click', close)
      window.removeEventListener('contextmenu', close)
    }
  }, [fabMenu])

  /** 按视口把窗口拉回可视范围（窗口移动后可能超出） */
  const clampToViewport = useCallback((x: number, y: number, w: number, h: number) => {
    const mx = Math.max(window.innerWidth - 60, MIN_W)
    const my = Math.max(window.innerHeight - 40, MIN_H)
    return {
      x: Math.min(Math.max(x, -w + Math.min(120, w)), mx),
      y: Math.min(Math.max(y, 0), my),
    }
  }, [])

  // 顶栏拖拽移动（点击控件按钮不触发）
  const onHeaderDown = (e: React.MouseEvent) => {
    if ((e.target as HTMLElement).closest('button')) return
    if (fullscreen) return
    // 阻止原生拖拽/文字选中：否则抓取 logo 图片时浏览器会启动原生图片拖动，
    // 劫持 mousemove，导致窗口无法跟随鼠标
    e.preventDefault()
    const win = winRef.current
    if (!win) return
    const rect = win.getBoundingClientRect()
    dragRef.current = { dx: e.clientX - rect.left, dy: e.clientY - rect.top }

    const onMove = (ev: MouseEvent) => {
      if (!dragRef.current) return
      const w = rect.width || WIN_WIDTH
      const h = rect.height || WIN_HEIGHT
      setPos(clampToViewport(ev.clientX - dragRef.current.dx, ev.clientY - dragRef.current.dy, w, h))
    }
    const onUp = () => {
      dragRef.current = null
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
  }

  // 右下角拖拽缩放
  const onResizeStart = (e: React.MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    if (fullscreen) return
    const rect = winRef.current?.getBoundingClientRect()
    if (!rect) return
    resizeRef.current = { sx: e.clientX, sy: e.clientY, w: rect.width, h: rect.height }

    const onMove = (ev: MouseEvent) => {
      const r = resizeRef.current
      if (!r) return
      const maxW = window.innerWidth - 24
      const maxH = window.innerHeight - 32
      setSize({
        w: Math.min(Math.max(MIN_W, r.w + (ev.clientX - r.sx)), maxW),
        h: Math.min(Math.max(MIN_H, r.h + (ev.clientY - r.sy)), maxH),
      })
    }
    const onUp = () => {
      resizeRef.current = null
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
  }

  // 悬浮球拖动：位移超过阈值视为拖动（否则视为点击开合），位置 localStorage 记忆
  const onFabDown = (e: React.MouseEvent) => {
    if (e.button !== 0) return
    e.preventDefault()
    const start = fabPos
    let moved = false
    const onMove = (ev: MouseEvent) => {
      const nx = ev.clientX - FAB_SIZE / 2
      const ny = ev.clientY - FAB_SIZE / 2
      if (!moved && Math.abs(nx - start.x) + Math.abs(ny - start.y) < 5) return
      moved = true
      setFabPos({
        x: Math.min(Math.max(nx, 8), window.innerWidth - FAB_SIZE - 8),
        y: Math.min(Math.max(ny, 8), window.innerHeight - FAB_SIZE - 8),
      })
    }
    const onUp = () => {
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
      if (!moved) {
        // 视为点击：开合悬浮窗
        if (agentOpen && !agentDocked) closeAgent()
        else useAppStore.getState().openAgent()
      }
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
  }

  const currentSession = sessions.find((s) => s.id === currentId) ?? null

  // 停靠（侧边栏）模式：悬浮球与悬浮窗都隐藏，由 MainLayout 渲染停靠面板
  if (agentDocked) return null

  const winStyle: React.CSSProperties = fullscreen || isMobile
    ? {}
    : {
        left: pos?.x ?? 12,
        top: pos?.y ?? 12,
        width: size.w,
        height: size.h,
      }

  return (
    <>
      {/* 悬浮球：可自由拖动，hover 弹跳动画，右键收起到侧边栏 */}
      <Tooltip title="智能助手（可拖动 · 右键更多）" placement="left">
        <button
          className={styles.fab}
          style={{ left: fabPos.x, top: fabPos.y, right: 'auto', bottom: 'auto' }}
          onMouseDown={onFabDown}
          onContextMenu={(e) => {
            e.preventDefault()
            setFabMenu({ x: e.clientX, y: e.clientY })
          }}
          aria-label="打开智能助手"
        >
          <span className={styles.fabPing} />
          <Badge dot color="#16c784" offset={[-4, 4]}>
            <img src={MASCOT} alt="助手" className={styles.fabImg} draggable={false} />
          </Badge>
        </button>
      </Tooltip>

      {/* 悬浮球右键菜单 */}
      {fabMenu && (
        <div className={styles.fabMenu} style={{ left: fabMenu.x, top: fabMenu.y }}>
          <button
            className={styles.fabMenuItem}
            onClick={() => {
              setFabMenu(null)
              useAppStore.getState().openAgentDocked()
            }}
          >
            <PushpinOutlined /> 收起到侧边栏
          </button>
          <button
            className={styles.fabMenuItem}
            onClick={() => {
              setFabMenu(null)
              useAppStore.getState().openAgent()
            }}
          >
            <MenuOutlined /> 打开助手
          </button>
        </div>
      )}

      {/* 悬浮窗（打开时渲染并生长动画） */}
      {agentOpen && (
        <div
          ref={winRef}
          className={`${styles.window} ${mounted ? styles.open : ''} ${fullscreen ? styles.fullscreen : ''}`}
          style={winStyle}
        >
          {/* 拖动条 / 窗口顶栏 */}
          <div className={styles.titlebar} onMouseDown={onHeaderDown}>
            <button
              className={`${styles.hamburger} ${sideOpen ? styles.hamburgerActive : ''}`}
              onClick={() => setSideOpen((v) => !v)}
              aria-label="切换侧边栏"
            >
              <MenuOutlined />
            </button>
            <div className={styles.brand}>
              <img className={styles.brandImg} src={MASCOT} alt="BCDD" draggable={false} onDragStart={(e) => e.preventDefault()} />
              <span className={styles.brandName}>BCDD</span>
              <span className={styles.brandTag}>HARNESS</span>
            </div>
            <div className={styles.titleSpacer} />
            <span className={styles.online}>
              <span className={styles.onlineDot} /> 在线
            </span>
            <div className={styles.winCtrl}>
              <button
                className={styles.ctrlBtn}
                onClick={() => setFullscreen((v) => !v)}
                title={fullscreen ? '退出全屏' : '全屏'}
              >
                {fullscreen ? <CompressOutlined /> : <ExpandOutlined />}
              </button>
              <button className={styles.ctrlBtn} onClick={closeAgent} title="收起">
                <MinusOutlined />
              </button>
            </div>
          </div>

          {/* 主体：对话列表侧边栏 + 对话面板 */}
          <div className={styles.body}>
            <div className={`${styles.sideWrap} ${sideOpen ? styles.sideOpen : ''}`}>
              <AgentSidebar
                sessions={sessions}
                currentId={currentId}
                onSelect={(id) => setCurrentId(id)}
                onCreated={onSessionUpsert}
                onDeleted={onSessionDeleted}
                onCloseSide={() => setSideOpen(false)}
              />
              {/* 移动端抽屉遮罩 */}
              <div className={styles.sideMask} onClick={() => setSideOpen(false)} />
            </div>
            <div className={styles.main}>
              <AgentChatPanel
                sessionId={currentId ?? 0}
                sessionTitle={currentSession?.title}
                onSessionResolved={onSessionResolved}
                onTitleGenerated={onTitleGenerated}
              />
            </div>
          </div>

          {/* 右下角缩放手柄（全屏/移动端隐藏） */}
          {!fullscreen && !isMobile && <div className={styles.resize} onMouseDown={onResizeStart} aria-hidden="true" />}
        </div>
      )}
    </>
  )
}
