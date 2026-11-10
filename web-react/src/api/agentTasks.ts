// ============================================================
// 智能体定时任务 API（cron 调度 / 手动运行 / 运行历史）
// ============================================================
import { del, get, post, put } from './index'
import type { AgentScheduledTask, AgentScheduledTaskRequest, AgentTaskRun } from '@/types'

/** 全量定时任务列表——后台预取，静默降级 */
export function listScheduledTasks(): Promise<AgentScheduledTask[]> {
  return get('/agent/scheduled-tasks', undefined, { silent: true })
}

/** 新建定时任务 */
export function createScheduledTask(req: AgentScheduledTaskRequest): Promise<AgentScheduledTask> {
  return post('/agent/scheduled-tasks', req)
}

/** 编辑定时任务 */
export function updateScheduledTask(id: number, req: AgentScheduledTaskRequest): Promise<AgentScheduledTask> {
  return put(`/agent/scheduled-tasks/${id}`, req)
}

/** 启停定时任务 */
export function toggleScheduledTask(id: number, enabled: boolean): Promise<AgentScheduledTask> {
  return put(`/agent/scheduled-tasks/${id}/toggle`, { enabled })
}

/** 删除定时任务（连同运行历史） */
export function deleteScheduledTask(id: number): Promise<boolean> {
  return del(`/agent/scheduled-tasks/${id}`)
}

/** 立即运行一次（异步），返回运行记录 ID 供轮询 */
export function runScheduledTaskNow(id: number): Promise<{ run_id: number }> {
  return post(`/agent/scheduled-tasks/${id}/run`)
}

/** 某任务的运行历史（时间倒序） */
export function listTaskRuns(taskId: number, limit = 20): Promise<AgentTaskRun[]> {
  return get(`/agent/scheduled-tasks/${taskId}/runs`, { limit }, { silent: true })
}

/** 单条运行记录（手动运行后轮询用） */
export function getTaskRun(runId: number): Promise<AgentTaskRun> {
  return get(`/agent/task-runs/${runId}`, undefined, { silent: true })
}
