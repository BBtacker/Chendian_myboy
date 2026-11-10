import { create } from 'zustand'

/** 智能助手当前绑定的检测目标（用于全局右侧对话抽屉注入检测上下文） */
export interface AgentTarget {
  recordId?: number
  title?: string
}

interface AppState {
  sidebarCollapsed: boolean
  mobileMenuOpen: boolean
  /** 智能助手抽屉是否打开 */
  agentOpen: boolean
  /** 智能助手当前绑定的检测记录（从检测页发起时注入，转为新对话的绑定记录） */
  agentTarget: AgentTarget | null
  /** 智能助手停靠模式：true 时嵌入主布局侧边栏右侧（非悬浮窗） */
  agentDocked: boolean
  toggleSidebar: () => void
  toggleMobileMenu: () => void
  closeMobileMenu: () => void
  openAgent: (target?: AgentTarget | null) => void
  closeAgent: () => void
  setAgentTarget: (t: AgentTarget | null) => void
  /** 切换到停靠（侧边栏）模式并打开 */
  openAgentDocked: () => void
  /** 从停靠模式切回悬浮窗模式并打开 */
  openAgentFloat: () => void
  closeAgentDocked: () => void
}

export const useAppStore = create<AppState>((set) => ({
  sidebarCollapsed: false,
  mobileMenuOpen: false,
  agentOpen: false,
  agentTarget: null,
  agentDocked: false,
  toggleSidebar: () => set((s) => ({ sidebarCollapsed: !s.sidebarCollapsed })),
  toggleMobileMenu: () => set((s) => ({ mobileMenuOpen: !s.mobileMenuOpen })),
  closeMobileMenu: () => set({ mobileMenuOpen: false }),
  openAgent: (target) => set((s) => ({
    agentOpen: true,
    agentDocked: false,
    agentTarget: target !== undefined ? target : s.agentTarget,
  })),
  closeAgent: () => set({ agentOpen: false }),
  setAgentTarget: (t) => set({ agentTarget: t }),
  openAgentDocked: () => set({ agentDocked: true, agentOpen: true }),
  openAgentFloat: () => set({ agentDocked: false, agentOpen: true }),
  closeAgentDocked: () => set({ agentOpen: false }),
}))