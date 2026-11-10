// ============================================================
// AgentDockedPanel — 智能助手「停靠模式」面板
// 由悬浮球右键「收起到侧边栏」或侧边栏「智能助手」入口触发；
// 嵌入 MainLayout 内容区右侧（非悬浮窗），对话体验与悬浮窗一致。
// 右键侧边栏入口选择「悬浮窗模式」即可切回。
// ============================================================
import { CloseOutlined } from '@ant-design/icons'
import AgentChatPanel from './AgentChatPanel'
import AgentSidebar from './AgentSidebar'
import { useAgentSessions } from './useAgentSessions'
import { useAppStore } from '@/stores/app'
import styles from './AgentDock.module.scss'

const MASCOT = '/agent-mascot-new.jpg'

export default function AgentDockedPanel() {
  const { agentOpen, closeAgentDocked } = useAppStore()
  // 停靠面板仅打开时渲染（父组件已控制），这里 enabled 恒 true
  const {
    sessions,
    currentId,
    setCurrentId,
    onSessionResolved,
    onTitleGenerated,
    onSessionUpsert,
    onSessionDeleted,
  } = useAgentSessions(true)

  if (!agentOpen) return null

  const currentSession = sessions.find((s) => s.id === currentId) ?? null

  return (
    <div className={styles.docked}>
      {/* 顶栏（非拖动条）：品牌 + 关闭 */}
      <div className={styles.dockedTitlebar}>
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
          <button className={styles.dockedClose} onClick={closeAgentDocked} title="关闭">
            <CloseOutlined />
          </button>
        </div>
      </div>

      {/* 主体：对话列表 + 对话面板 */}
      <div className={styles.body}>
        <div className={styles.sideWrap}>
          <AgentSidebar
            sessions={sessions}
            currentId={currentId}
            onSelect={(id) => setCurrentId(id)}
            onCreated={onSessionUpsert}
            onDeleted={onSessionDeleted}
          />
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
    </div>
  )
}
