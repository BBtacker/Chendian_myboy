package model

import "time"

// AgentScheduledTask Agent 定时任务（对应表 agent_scheduled_tasks）。
// 定时调度器按 CronExpr 周期触发：把 PromptTemplate 渲染为用户提问，
// 以无人值守方式喂给 Agent 内核（只读工具白名单，危险工具直接拒绝），
// 运行结果落在 AgentTaskRun 运行历史中，供前端「定时任务」页签查看与下载报告。
type AgentScheduledTask struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`                // 任务名（如「每日 NG 巡检汇总」）
	CronExpr       string     `json:"cron_expr"`           // 标准 5 段 cron，如 0 8 * * *（也支持 @every 1h）
	PromptTemplate string     `json:"prompt_template"`     // 提示词模板，支持 {{today}}/{{yesterday}}/{{now}} 变量
	ToolWhitelist  string     `json:"tool_whitelist"`      // 允许使用的工具名 JSON 数组；空 = 全部只读工具
	ReportEnabled  bool       `json:"report_enabled"`      // 是否提示模型在运行中导出报告文件（docx/xlsx/md）
	Enabled        bool       `json:"enabled"`             // 启用状态（停用后不再调度）
	LastRunAt      *time.Time `json:"last_run_at"`         // 上次触发时间
	NextRunAt      *time.Time `json:"next_run_at"`         // 下次触发时间（调度器维护，仅展示用）
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// TableName 表名
func (AgentScheduledTask) TableName() string { return "agent_scheduled_tasks" }

// 任务运行状态常量
const (
	TaskRunRunning = "running"
	TaskRunSuccess = "success"
	TaskRunFailed  = "failed"
)

// AgentTaskRun 定时任务的一次运行记录（对应表 agent_task_runs）。
type AgentTaskRun struct {
	ID            uint       `json:"id"`
	TaskID        uint       `json:"task_id"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	Status        string     `json:"status"`         // running / success / failed
	ResultSummary string     `json:"result_summary"` // 最终助手 Markdown 结果（或失败原因）
	ReportFile    string     `json:"report_file"`    // 运行中导出的报告文件名（/reports/ 下），空表示无
	ErrorMsg      string     `json:"error_msg"`      // 失败原因（status=failed 时）
}

// TableName 表名
func (AgentTaskRun) TableName() string { return "agent_task_runs" }

// AgentScheduledTaskRequest 创建/编辑定时任务的请求体。
type AgentScheduledTaskRequest struct {
	Name           string   `json:"name" binding:"required"`
	CronExpr       string   `json:"cron_expr" binding:"required"`
	PromptTemplate string   `json:"prompt_template" binding:"required"`
	ToolWhitelist  []string `json:"tool_whitelist"`
	ReportEnabled  bool     `json:"report_enabled"`
	Enabled        bool     `json:"enabled"`
}