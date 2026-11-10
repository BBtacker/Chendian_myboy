// ============================================================
// 全局 message 实例桥接
// antd v5 中，静态 message.error() 无法消费 <App> context，
// 需在 <App> 内部通过 useApp() 获取实例并存入全局变量，
// 供非组件代码（如 axios 拦截器）使用。
// ============================================================
import type { MessageInstance } from 'antd/es/message/interface'

let instance: MessageInstance | null = null

export function setGlobalMessage(msg: MessageInstance) {
  instance = msg
}

export function getGlobalMessage(): MessageInstance {
  if (!instance) {
    // 兜底：实例尚未注入时返回一个 no-op，避免崩溃
    return {
      success: () => {},
      error: () => {},
      warning: () => {},
      info: () => {},
      loading: () => () => {},
    } as unknown as MessageInstance
  }
  return instance
}
