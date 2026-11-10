import { createBrowserRouter, Navigate } from 'react-router-dom'
import { lazy } from 'react'

const LandingPage = lazy(() => import('@/pages/landing/LandingPage'))
const MainLayout = lazy(() => import('@/layout/MainLayout'))
const DashboardPage = lazy(() => import('@/pages/dashboard/DashboardPage'))
const DetectionPage = lazy(() => import('@/pages/detect/DetectionPage'))
const RecordsPage = lazy(() => import('@/pages/records/RecordsPage'))
const SettingsPage = lazy(() => import('@/pages/settings/SettingsPage'))
const AgentConsolePage = lazy(() => import('@/pages/agent/AgentConsolePage'))

export const router = createBrowserRouter([
  // 精美首页（落地页）
  { path: '/', element: <LandingPage /> },

  // 控制台（数据大屏 + 缺陷检测 + 记录查询 + 其他）
  {
    element: <MainLayout />,
    children: [
      { path: '/dashboard', element: <DashboardPage /> },
      { path: '/detect', element: <DetectionPage /> },
      { path: '/records', element: <RecordsPage /> },
      { path: '/settings', element: <SettingsPage /> },
      { path: '/agent', element: <AgentConsolePage /> },
    ],
  },

  { path: '*', element: <Navigate to="/" replace /> },
])
