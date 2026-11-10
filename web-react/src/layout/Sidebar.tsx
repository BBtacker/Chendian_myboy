import { useState } from 'react'
import { useNavigate, useLocation } from 'react-router-dom'
import { Menu } from 'antd'
import {
  HomeOutlined,
  DashboardOutlined,
  ScanOutlined,
  HistoryOutlined,
  RobotOutlined,
  SettingOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  MessageOutlined,
  PushpinOutlined,
} from '@ant-design/icons'
import { useAppStore } from '@/stores/app'
import styles from './Sidebar.module.scss'

const menuItems = [
  { key: '/', icon: <HomeOutlined />, label: '首页' },
  { key: '/dashboard', icon: <DashboardOutlined />, label: '数据大屏' },
  { key: '/detect', icon: <ScanOutlined />, label: '缺陷检测' },
  { key: '/records', icon: <HistoryOutlined />, label: '记录查询' },
  { key: '/agent', icon: <RobotOutlined />, label: '智能体管理' },
  { key: '/settings', icon: <SettingOutlined />, label: '系统设置' },
]

export default function Sidebar() {
  const navigate = useNavigate()
  const location = useLocation()
  const { sidebarCollapsed, toggleSidebar, agentDocked, openAgentDocked, openAgentFloat } = useAppStore()
  // 侧边栏「智能助手」入口的右键菜单位置
  const [entryMenu, setEntryMenu] = useState<{ x: number; y: number } | null>(null)

  const selectedKey = '/' + location.pathname.split('/')[1]

  // 点击其他位置关闭右键菜单
  const closeEntryMenu = () => setEntryMenu(null)

  return (
    <aside className={`${styles.sidebar} ${sidebarCollapsed ? styles.collapsed : ''}`} onClick={entryMenu ? closeEntryMenu : undefined}>
      {/* 顶部分割线光效 */}
      <div className={styles.topGlow} />

      {/* Logo */}
      <div className={styles.logo} onClick={() => navigate('/')}>
        <div className={styles.logoIcon}>
          <svg viewBox="0 0 36 36" fill="none" width="36" height="36">
            <defs>
              <linearGradient id="sbLogoGrad" x1="0" y1="0" x2="36" y2="36">
                <stop offset="0%" stopColor="#1a56db" />
                <stop offset="100%" stopColor="#3b82f6" />
              </linearGradient>
            </defs>
            <rect width="36" height="36" rx="10" fill="url(#sbLogoGrad)" />
            <rect x="9" y="11" width="18" height="13" rx="1.5" stroke="rgba(255,255,255,0.5)" strokeWidth="1.2" fill="none" />
            <circle cx="16" cy="16" r="2" fill="rgba(255,255,255,0.9)" />
            <rect x="20" y="14.5" width="2.5" height="2.5" rx="0.5" fill="rgba(255,255,255,0.9)" />
          </svg>
        </div>
        {!sidebarCollapsed && (
          <span className={styles.logoText}>
            BCDD
            <span className={styles.logoDot}>.</span>
          </span>
        )}
      </div>

      {/* 菜单 */}
      <Menu
        mode="inline"
        selectedKeys={[selectedKey]}
        items={menuItems}
        inlineCollapsed={sidebarCollapsed}
        onClick={({ key }) => navigate(key)}
        className={styles.menu}
        theme="dark"
      />

      {/* 智能助手停靠入口（位于系统设置下方）：点击在侧边栏右侧展开，右键切回悬浮窗 */}
      <button
        className={`${styles.agentEntry} ${agentDocked ? styles.agentEntryActive : ''}`}
        onClick={() => openAgentDocked()}
        onContextMenu={(e) => {
          e.preventDefault()
          setEntryMenu({ x: e.clientX, y: e.clientY })
        }}
        title={agentDocked ? '智能助手（停靠中）· 右键切回悬浮窗' : '智能助手 · 右键以悬浮窗打开'}
        aria-label="智能助手"
      >
        <MessageOutlined className={styles.agentEntryIcon} />
        {!sidebarCollapsed && <span className={styles.agentEntryText}>智能助手</span>}
        {!sidebarCollapsed && agentDocked && <span className={styles.agentEntryDot} />}
      </button>

      {/* 入口右键菜单：切换回悬浮窗模式 */}
      {entryMenu && (
        <div className={styles.entryMenu} style={{ left: entryMenu.x, top: entryMenu.y }} onClick={(e) => e.stopPropagation()}>
          <button
            className={styles.entryMenuItem}
            onClick={() => {
              closeEntryMenu()
              openAgentFloat()
            }}
          >
            <PushpinOutlined /> 悬浮窗模式
          </button>
        </div>
      )}

      {/* 底部 — 折叠按钮 */}
      <div className={styles.footer}>
        <button className={styles.collapseBtn} onClick={toggleSidebar} title={sidebarCollapsed ? '展开菜单' : '折叠菜单'}>
          {sidebarCollapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
        </button>
      </div>
    </aside>
  )
}