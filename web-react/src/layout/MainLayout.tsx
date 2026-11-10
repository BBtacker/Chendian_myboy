import { useNavigate, useLocation, Outlet } from 'react-router-dom'
import { Layout } from 'antd'
import Sidebar from './Sidebar'
import HeaderBar from './Header'
import AgentDock from '@/components/agent/AgentDock'
import AgentDockedPanel from '@/components/agent/AgentDockedPanel'
import { useAppStore } from '@/stores/app'
import styles from './MainLayout.module.scss'

const { Content } = Layout

export default function MainLayout() {
  const { sidebarCollapsed, mobileMenuOpen, closeMobileMenu, agentDocked, agentOpen } = useAppStore()

  return (
    <Layout className={styles.layout} hasSider>
      {/* 移动端遮罩 */}
      {mobileMenuOpen && <div className={styles.overlay} onClick={closeMobileMenu} />}
      <Sidebar />
      <Layout
        className={styles.mainArea}
        style={{ marginLeft: sidebarCollapsed ? 64 : 240 }}
      >
        <HeaderBar />
        {/* 内容区：停靠模式下右侧并排嵌入智能助手面板 */}
        <div className={styles.contentRow}>
          <Content className={styles.content}>
            <Outlet />
          </Content>
          {agentDocked && agentOpen && <AgentDockedPanel />}
        </div>
      </Layout>
      {/* 全局智能助手悬浮入口（停靠模式下悬浮球自动隐藏） */}
      <AgentDock />
    </Layout>
  )
}