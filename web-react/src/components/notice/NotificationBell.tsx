// ============================================================
// NotificationBell — 顶栏通知铃铛（通知中心入口）
// 轮询未读数（30s）触达用户；点击通知按 type 跳转处理：
//   approval → 打开智能助手悬浮窗处理审批；task → 查看定时任务运行结果
// ============================================================
import { useCallback, useEffect, useRef, useState } from 'react'
import { Badge, Popover, Empty } from 'antd'
import { BellOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import {
  listNotifications,
  getUnreadCount,
  markNotificationsRead,
  type AgentNotification,
} from '@/api/notification'
import { useAppStore } from '@/stores/app'
import styles from './NotificationBell.module.scss'

const POLL_INTERVAL = 30_000 // 未读数轮询间隔（30s）

/** 时间显示：今天显示时分，其余显示月日 */
function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  if (sameDay) return `${hh}:${mm}`
  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`
}

export default function NotificationBell() {
  const [items, setItems] = useState<AgentNotification[]>([])
  const [unread, setUnread] = useState(0)
  const [open, setOpen] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const navigate = useNavigate()
  const openAgentFloat = useAppStore((s) => s.openAgentFloat)
  const timerRef = useRef<number | null>(null)

  const refreshUnread = useCallback(() => {
    getUnreadCount().then(setUnread).catch(() => {})
  }, [])

  // 轮询未读数（30s），通知写失败静默
  useEffect(() => {
    refreshUnread()
    timerRef.current = window.setInterval(refreshUnread, POLL_INTERVAL)
    return () => {
      if (timerRef.current) window.clearInterval(timerRef.current)
    }
  }, [refreshUnread])

  // 打开面板时拉取列表
  const handleOpenChange = (next: boolean) => {
    setOpen(next)
    if (next) {
      listNotifications(20)
        .then((rows) => {
          setItems(rows)
          setLoaded(true)
        })
        .catch(() => setLoaded(true))
    }
  }

  // 点击通知：标记已读 → 按类型跳转（approval 开助手 / task 去智能体控制台）
  const handleClick = async (n: AgentNotification) => {
    if (!n.is_read) {
      setItems((prev) => prev.map((x) => (x.id === n.id ? { ...x, is_read: true } : x)))
      markNotificationsRead([n.id]).then(refreshUnread).catch(() => {})
    }
    setOpen(false)
    if (n.type === 'approval') {
      openAgentFloat()
    } else {
      navigate('/agent')
    }
  }

  // 全部已读
  const handleMarkAll = async () => {
    await markNotificationsRead(undefined, true).catch(() => {})
    setItems((prev) => prev.map((x) => ({ ...x, is_read: true })))
    refreshUnread()
  }

  const content = (
    <div className={styles.panel}>
      <div className={styles.panelHead}>
        <span className={styles.panelTitle}>通知中心</span>
        {unread > 0 && (
          <button className={styles.markAll} onClick={handleMarkAll}>
            全部已读
          </button>
        )}
      </div>
      <div className={styles.list}>
        {items.length === 0 ? (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={loaded ? '暂无通知' : '加载中…'}
            className={styles.empty}
          />
        ) : (
          items.map((n) => (
            <button
              key={n.id}
              className={`${styles.item} ${n.is_read ? '' : styles.itemUnread}`}
              onClick={() => handleClick(n)}
            >
              <span className={`${styles.dot} ${n.type === 'approval' ? styles.dotApproval : styles.dotTask}`} />
              <span className={styles.itemBody}>
                <span className={styles.itemTitle}>{n.title}</span>
                {n.body && <span className={styles.itemDesc}>{n.body}</span>}
              </span>
              <span className={styles.itemTime}>{formatTime(n.created_at)}</span>
            </button>
          ))
        )}
      </div>
    </div>
  )

  return (
    <Popover
      content={content}
      trigger="click"
      placement="bottomRight"
      open={open}
      onOpenChange={handleOpenChange}
      arrow={false}
      styles={{ content: { padding: 0 } }}
    >
      <button className={styles.bellBtn} aria-label="通知中心">
        <Badge count={unread} size="small" offset={[2, -2]}>
          <BellOutlined className={styles.bellIcon} />
        </Badge>
      </button>
    </Popover>
  )
}
