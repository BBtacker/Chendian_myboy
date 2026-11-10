import { create } from 'zustand'

interface UserState {
  userName: string
}

// 本系统不启用登录鉴权，仅保留一个展示用的用户名
export const useUserStore = create<UserState>(() => ({
  userName: '管理员',
}))