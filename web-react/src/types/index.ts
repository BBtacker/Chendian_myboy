// ============================================================
// BCDD 全局类型定义
// ============================================================

export interface UserInfo {
  id: number
  username: string
  realName: string
  avatar?: string
  role: 'admin' | 'operator'
  token: string
}

export interface DetectionRecord {
  id: number
  imageName: string
  imageUrl: string
  resultUrl?: string
  detectTime: string
  defectType: string
  severity: 'low' | 'medium' | 'high' | 'critical'
  status: 'pending' | 'processing' | 'completed' | 'failed'
  remark?: string
  tags?: string[]
  report?: DetectionReport
  userId: number
}

export interface DetectionReport {
  id: number
  recordId: number
  summary: string
  defectDetails: DefectDetail[]
  confidence: number
  processingTime: number
  generatedAt: string
}

export interface DefectDetail {
  type: string
  location: string
  severity: 'low' | 'medium' | 'high' | 'critical'
  area: number
  description: string
  bbox?: { x: number; y: number; width: number; height: number }
}

export interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  timestamp: string
  isMarkdown?: boolean
  attachments?: { type: 'ppt' | 'word' | 'pdf'; name: string; url: string }[]
}

export type UploadSource = 'local' | 'oss'

export interface UploadFileItem {
  uid: string
  name: string
  status: 'ready' | 'uploading' | 'success' | 'error'
  progress: number
}

export interface PaginationQuery {
  page: number
  pageSize: number
  keyword?: string
  defectType?: string
  status?: string
  startTime?: string
  endTime?: string
  sortField?: string
  sortOrder?: 'asc' | 'desc'
}

export interface PaginatedResult<T> {
  list: T[]
  total: number
  page: number
  pageSize: number
}

export interface DefectStats {
  total: number
  pending: number
  processing: number
  completed: number
  failed: number
  byType: { type: string; count: number }[]
  bySeverity: { severity: string; count: number }[]
  trend: { date: string; count: number }[]
}

export interface ApiResponse<T = unknown> {
  code: number
  message: string
  data: T
}

// ============================================================
// 数据大屏（对齐后端 /dashboard 各接口）
// ============================================================
export interface DashboardStats {
  /** 累计检测数 */
  total_detections: number
  /** 合格数 */
  ok_count: number
  /** 不合格数 */
  ng_count: number
  /** 不合格率(%)，合格率 = 100 - ng_rate */
  ng_rate: number
  /** 今日检测数 */
  today_detections: number
  /** 今日不合格数 */
  today_ng_count: number
  /** 缺陷类型分布：defect_type -> 数量 */
  defect_distribution: Record<string, number>
}

export interface TrendData {
  /** 日期 YYYY-MM-DD */
  date: string
  /** 当日检测总数 */
  total: number
  /** 当日不合格数 */
  ng_count: number
}

// ============================================================
// 检测模式（黑 / 黄刀片涂层 + 通用物体）
// ============================================================
export type CoatingMode = 'black' | 'yellow' | 'general'

export interface ModeMeta {
  key: CoatingMode
  /** 模式一名称（暂定） */
  title: string
  /** 副标题 */
  subtitle: string
  /** 描述 */
  desc: string
  /** 主题色（用于渐变/强调） */
  color: string
  colorSoft: string
  /** 模式编号展示 */
  index: string
}

// ============================================================
// 批次（一次上传若干图片 → 跑一遍权重 → 存为一个批次）
// ============================================================
export interface DefectRegion {
  /** 圆心相对坐标 0-1 */
  cx: number
  cy: number
  /** 半径（相对图宽） */
  r: number
}

export interface BatchImage {
  id: number
  /** 原图 url（objectURL 或样图路径） */
  imageUrl: string
  /** 缺陷定位图 url（画圈后的输出图，Mock 用样图代替） */
  resultUrl: string
  /** 是否异常 */
  isDefect: boolean
  /** 缺陷类型（中文） */
  defectType: string
  /** 异常分数 0-1（越大越异常） */
  score: number
  /** 缺陷区域（画圈） */
  regions: DefectRegion[]
  /** 缺陷面积百分比 */
  area: number
}

export interface BatchRecord {
  id: number
  /** 批次名，如 BATCH-20260813-01 */
  name: string
  mode: CoatingMode
  /** 创建时间 ISO */
  createdAt: string
  images: BatchImage[]
  /** 统计 */
  total: number
  defectCount: number
  okCount: number
  /** 平均异常分数 */
  avgScore: number
}

// ============================================================
// 检测记录（对齐后端 /detection 与 /history 返回）
// ============================================================
export interface DetectionResult {
  id: number
  /** 原图 URL */
  image_url: string
  /** MoECLIP 标注图 URL（红色缺陷区域） */
  result_image_url: string
  /** ok / ng */
  result: 'ok' | 'ng'
  defect_type: string
  confidence: number
  defect_area: number
  defect_regions: string
  description: string
  blade_type: string
  blade_id: string
  created_at: string
}

// ============================================================
// 智能体运行模式 / 插件管理
// ============================================================

export interface AgentPlugin {
  id: number
  name: string
  version: string
  description: string
  enabled: boolean
  is_builtin: boolean
}

export interface AgentMode {
  id: number
  name: string
  description: string
  /** JSON 数组字符串，如 ["core-chat","defect-context"] */
  plugin_names: string
  is_active: boolean
}

export interface RuntimeStatus {
  active_mode?: AgentMode
  plugins: AgentPlugin[]
  registered_tools: string[]
  llm_configured: boolean
}

export interface LLMConfig {
  base_url: string
  api_key: string
  model: string
}

// ============================================================
// 智能体定时任务（cron 调度 + 无人值守运行 + 报告导出）
// ============================================================

export interface AgentScheduledTask {
  id: number
  name: string
  /** 标准 5 段 cron，如 0 8 * * *（也支持 @every 1h） */
  cron_expr: string
  /** 提示词模板，支持 {{today}}/{{yesterday}}/{{now}} 变量 */
  prompt_template: string
  /** 允许使用的工具名 JSON 数组；空 = 全部只读工具 */
  tool_whitelist: string
  report_enabled: boolean
  enabled: boolean
  last_run_at: string | null
  next_run_at: string | null
}

export interface AgentTaskRun {
  id: number
  task_id: number
  started_at: string
  finished_at: string | null
  status: 'running' | 'success' | 'failed'
  result_summary: string
  /** 运行中导出的报告文件名（/reports/ 下），空表示无 */
  report_file: string
  error_msg: string
}

export interface AgentScheduledTaskRequest {
  name: string
  cron_expr: string
  prompt_template: string
  tool_whitelist: string[]
  report_enabled: boolean
  enabled: boolean
}