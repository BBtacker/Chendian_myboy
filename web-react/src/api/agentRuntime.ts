import { get, put } from './index'
import type { AgentMode, AgentPlugin, LLMConfig, RuntimeStatus } from '@/types'

/** 获取运行状态（当前模式、插件、工具、LLM 配置）——后台预取，静默降级 */
export function getRuntimeStatus(): Promise<RuntimeStatus> {
  return get('/agent/runtime/status', undefined, { silent: true })
}

/** 读取已保存的 LLM 接口配置——后台预取，静默降级 */
export function getLLMConfig(): Promise<LLMConfig | null> {
  return get('/agent/llm', undefined, { silent: true })
}

/** 保存 LLM 接口配置（api_key 留空则保留旧密钥） */
export function saveLLMConfig(cfg: Partial<LLMConfig>): Promise<LLMConfig> {
  return put('/agent/llm', cfg)
}

/** 列出全部插件 */
export function listAgentPlugins(): Promise<AgentPlugin[]> {
  return get('/agent/plugins', undefined, { silent: true })
}

/** 设置插件启用状态 */
export function toggleAgentPlugin(name: string, enabled: boolean): Promise<AgentPlugin> {
  return put(`/agent/plugins/${encodeURIComponent(name)}`, { enabled })
}

/** 列出全部运行模式——后台预取，静默降级 */
export function listAgentModes(): Promise<AgentMode[]> {
  return get('/agent/modes', undefined, { silent: true })
}

/** 切换当前运行模式 */
export function setActiveMode(name: string): Promise<{ name: string }> {
  return put('/agent/modes/select', { name })
}