// ============================================================
// AgentSidebar — DeepSeek 深色左侧栏（need.md）
// 「+ 新对话」（可命名，默认"新对话"）+ 历史对话列表（最多 15 个，
// 超限自动删最老并提示）+ 底部智能体管理入口。
// 双击对话可重命名；悬停显示删除按钮（带二次确认）。
// ============================================================
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  PlusOutlined,
  SettingOutlined,
  RightOutlined,
  DeleteOutlined,
  EditOutlined,
  MessageOutlined,
} from '@ant-design/icons'
import { App, Input, Modal } from 'antd'
import {
  listAgentSessions,
  createAgentSession,
  renameAgentSession,
  deleteAgentSession,
  type AgentChatSession,
} from '@/api/agent'
import styles from './AgentSidebar.module.scss'

interface AgentSidebarProps {
  /** 对话列表（最近活跃在前） */
  sessions: AgentChatSession[]
  /** 当前选中的对话 ID */
  currentId: number | null
  /** 选中某个对话 */
  onSelect: (id: number) => void
  /** 新对话已创建（父组件刷新列表并选中） */
  onCreated: (session: AgentChatSession, trimmed: string[]) => void
  /** 对话已删除（父组件刷新列表并修正选中） */
  onDeleted: (id: number) => void
  /** 关闭抽屉（移动端） */
  onCloseSide?: () => void
}

export default function AgentSidebar({
  sessions,
  currentId,
  onSelect,
  onCreated,
  onDeleted,
  onCloseSide,
}: AgentSidebarProps) {
  const navigate = useNavigate()
  const { message, modal } = App.useApp()

  // 「新对话」命名弹窗（留空则用默认名"新对话"）
  const [newOpen, setNewOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [creating, setCreating] = useState(false)

  // 重命名弹窗
  const [renameId, setRenameId] = useState<number | null>(null)
  const [renameName, setRenameName] = useState('')

  /** 创建新对话；超出上限时后端自动删最老，这里 toast 提示 */
  const handleCreate = async () => {
    if (creating) return
    setCreating(true)
    try {
      const { session, trimmed } = await createAgentSession(newName.trim())
      onCreated(session, trimmed)
      for (const t of trimmed) {
        message.warning(`对话数量已达上限（15 个），已自动删除最早的对话「${t}」`)
      }
      setNewOpen(false)
      setNewName('')
      onCloseSide?.()
    } catch (err) {
      message.error(err instanceof Error ? err.message : '新建对话失败')
    } finally {
      setCreating(false)
    }
  }

  /** 删除对话（二次确认） */
  const confirmDelete = (s: AgentChatSession) => {
    modal.confirm({
      // 悬浮窗 z-index=1001 高于 antd Modal 默认 1000，弹窗会被压在悬浮窗下层
      // 导致按钮点击被拦截，这里统一抬高层级
      zIndex: 3000,
      title: '删除对话',
      content: `确定删除对话「${s.title}」吗？该对话的全部消息将被清除，且无法恢复。`,
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        try {
          await deleteAgentSession(s.id)
          onDeleted(s.id)
          message.success('对话已删除')
        } catch (err) {
          message.error(err instanceof Error ? err.message : '删除失败')
        }
      },
    })
  }

  /** 双击重命名 */
  const handleRename = async () => {
    if (renameId == null) return
    const title = renameName.trim() || '新对话'
    try {
      await renameAgentSession(renameId, title)
      // 重命名后回读列表交由父组件刷新：这里直接用 onCreated 通道刷新列表
      onCreated({ id: renameId, title, record_id: 0, created_at: '', updated_at: '' }, [])
      setRenameId(null)
      setRenameName('')
      message.success('已重命名')
    } catch (err) {
      message.error(err instanceof Error ? err.message : '重命名失败')
    }
  }

  return (
    <aside className={styles.sidebar}>
      {/* 新对话（可命名） */}
      <button className={styles.newBtn} onClick={() => setNewOpen(true)}>
        <PlusOutlined style={{ fontSize: 16 }} /> 新对话
      </button>

      {/* 历史对话列表 */}
      <div className={styles.groupTitle}>历史对话</div>
      <div className={styles.taskList}>
        {sessions.map((s) => (
          <div
            key={s.id}
            className={`${styles.task} ${currentId === s.id ? styles.taskActive : ''}`}
            onClick={() => {
              onSelect(s.id)
              onCloseSide?.()
            }}
            onDoubleClick={() => {
              setRenameId(s.id)
              setRenameName(s.title)
            }}
            title={`${s.title}\n双击重命名`}
          >
            <span className={styles.taskIcon}>
              <MessageOutlined />
            </span>
            <span className={styles.taskName}>{s.title || '新对话'}</span>
            <span
              className={styles.taskOps}
              onClick={(e) => {
                e.stopPropagation()
                setRenameId(s.id)
                setRenameName(s.title)
              }}
              role="button"
              aria-label="重命名对话"
            >
              <EditOutlined />
            </span>
            <span
              className={styles.taskOps}
              onClick={(e) => {
                e.stopPropagation()
                confirmDelete(s)
              }}
              role="button"
              aria-label="删除对话"
            >
              <DeleteOutlined />
            </span>
          </div>
        ))}
        {sessions.length === 0 && (
          <div className={styles.taskEmpty}>暂无历史对话 · 点击上方「新对话」开始</div>
        )}
        {sessions.length > 0 && (
          <div className={styles.sessionCount}>{sessions.length} / 15 个对话</div>
        )}
      </div>

      {/* 底部设置：跳转到「智能体管理」页 */}
      <button className={styles.footer} onClick={() => { navigate('/agent'); onCloseSide?.() }} title="智能体管理">
        <span className={styles.footerIcon}><SettingOutlined /></span>
        <span className={styles.footerText}>智能体管理</span>
        <RightOutlined className={styles.footerArrow} />
      </button>

      {/* 新对话命名弹窗（zIndex 需高于悬浮窗 1001，否则按钮点击被拦截） */}
      <Modal
        title="新建对话"
        open={newOpen}
        zIndex={3000}
        okText="创建"
        cancelText="取消"
        confirmLoading={creating}
        onOk={handleCreate}
        onCancel={() => { setNewOpen(false); setNewName('') }}
        destroyOnHidden
      >
        <Input
          placeholder="给对话起个名字（留空则使用默认名「新对话」，首轮提问后 AI 会自动生成标题）"
          value={newName}
          maxLength={30}
          onChange={(e) => setNewName(e.target.value)}
          onPressEnter={handleCreate}
          allowClear
        />
      </Modal>

      {/* 重命名弹窗 */}
      <Modal
        title="重命名对话"
        open={renameId != null}
        zIndex={3000}
        okText="保存"
        cancelText="取消"
        onOk={handleRename}
        onCancel={() => { setRenameId(null); setRenameName('') }}
        destroyOnHidden
      >
        <Input
          placeholder="输入新的对话名称"
          value={renameName}
          maxLength={30}
          onChange={(e) => setRenameName(e.target.value)}
          onPressEnter={handleRename}
          allowClear
        />
      </Modal>
    </aside>
  )
}

/** 供父组件刷新列表使用（拉取最新对话列表） */
export async function fetchSessions(): Promise<AgentChatSession[]> {
  return listAgentSessions()
}
