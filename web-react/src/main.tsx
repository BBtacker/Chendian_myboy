import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from 'react-router-dom'
import { ConfigProvider, App as AntdApp, App } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import { router } from './router'
import { setGlobalMessage } from './utils/message'
import './styles/index.scss'

// 清理 Mock 时代残留的假批次数据（已切换真实后端，不存留任何假数据）
try {
  localStorage.removeItem('bcdd_batches_v1')
} catch {
  /* ignore */
}

// BCDD 精密实验室主题
const theme = {
  token: {
    colorPrimary: '#1a56db',
    colorSuccess: '#059669',
    colorWarning: '#d97706',
    colorError: '#dc2626',
    colorInfo: '#0891b2',
    borderRadius: 10,
    borderRadiusLG: 14,
    borderRadiusSM: 6,
    fontFamily: "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif",
    fontSize: 14,
    colorBgContainer: '#ffffff',
    colorBgLayout: '#f8fafc',
    colorBorder: '#e2e8f0',
    colorBorderSecondary: '#f1f5f9',
    colorText: '#0f172a',
    colorTextSecondary: '#64748b',
    colorTextTertiary: '#94a3b8',
    colorFillAlter: '#f1f5f9',
    colorFillContent: '#f8fafc',
    colorBgElevated: '#ffffff',
    boxShadow: '0 4px 6px -1px rgba(15, 23, 42, 0.07), 0 2px 4px -2px rgba(15, 23, 42, 0.05)',
    boxShadowSecondary: '0 1px 3px rgba(15, 23, 42, 0.06), 0 1px 2px rgba(15, 23, 42, 0.04)',
    controlHeight: 36,
    lineHeight: 1.6,
    wireframe: false,
    motion: true,
  },
  components: {
    Menu: {
      itemBorderRadius: 8,
      itemHeight: 40,
      iconSize: 18,
      collapsedIconSize: 20,
      darkItemBg: 'transparent',
      darkItemColor: '#64748b',
      darkItemHoverColor: '#ffffff',
      darkItemHoverBg: 'rgba(255,255,255,0.06)',
      darkItemSelectedBg: 'rgba(59,130,246,0.15)',
      darkItemSelectedColor: '#3b82f6',
    },
    Table: {
      headerBg: '#f1f5f9',
      headerColor: '#64748b',
      borderColor: '#f1f5f9',
      rowHoverBg: '#f1f4f9',
      cellPaddingBlock: 12,
      cellPaddingInline: 16,
    },
    Card: {
      borderRadiusLG: 14,
      paddingLG: 24,
    },
    Button: {
      borderRadius: 10,
      controlHeight: 36,
      fontWeight: 500,
    },
    Input: {
      borderRadius: 10,
      controlHeight: 36,
    },
    Select: {
      borderRadius: 10,
      controlHeight: 36,
    },
    DatePicker: {
      borderRadius: 10,
      controlHeight: 36,
    },
    Modal: {
      borderRadiusLG: 20,
    },
    Tag: {
      borderRadiusSM: 4,
    },
    Tabs: {
      inkBarColor: '#1a56db',
      itemActiveColor: '#1a56db',
      itemHoverColor: '#3b82f6',
    },
    Breadcrumb: {
      fontSize: 12.5,
      lastItemColor: '#64748b',
    },
  },
}

// 在 <App> 内部注入全局 message 实例，供非组件代码（axios 拦截器等）使用
function GlobalMessageInjector() {
  const { message } = App.useApp()
  setGlobalMessage(message)
  return null
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ConfigProvider theme={theme} locale={zhCN}>
      <AntdApp>
        <GlobalMessageInjector />
        <RouterProvider router={router} />
      </AntdApp>
    </ConfigProvider>
  </StrictMode>,
)