package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/robfig/cron/v3"
)

// SchedulerService Agent 定时任务调度器。
// 借助 robfig/cron 按 cron 表达式周期触发：把任务提示词模板渲染后以无人值守方式
// 喂给 Agent 内核（RunHeadless：只读工具白名单 + 危险工具自动拒绝），结果落运行历史。
// 服务重启时自动恢复所有 Enabled 任务的注册（幂等，不重复调度）。
type SchedulerService struct {
	cfg     *config.Config
	kernel  *agent.AgentKernel
	db      *sql.DB
	c       *cron.Cron
	mu      sync.Mutex
	entries map[uint]cron.EntryID // 任务 ID → cron 条目
}

func NewSchedulerService(cfg *config.Config, kernel *agent.AgentKernel) *SchedulerService {
	return &SchedulerService{
		cfg:     cfg,
		kernel:  kernel,
		db:      database.DB,
		entries: map[uint]cron.EntryID{},
	}
}

// queryTasks 查询定时任务列表。
func (s *SchedulerService) queryTasks(query string, args ...any) ([]model.AgentScheduledTask, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AgentScheduledTask{}
	for rows.Next() {
		t, err := model.ScanAgentScheduledTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, nil
}

// Start 启动调度器并恢复已启用任务（服务重启后的任务恢复入口）。
func (s *SchedulerService) Start() error {
	if s.db == nil {
		log.Printf("[警告] 数据库未连接，Agent 定时任务调度不可用")
		return nil
	}
	s.c = cron.New()
	s.c.Start()

	// 内置巡检：每小时检查当日合格率，跌破阈值主动告警（通知中心去重防刷屏）
	if _, err := s.c.AddFunc("@every 1h", func() { s.checkDailyPassRate() }); err != nil {
		log.Printf("[警告] 注册合格率巡检失败: %v", err)
	} else {
		log.Printf("[Scheduler] 当日合格率巡检已启动（每小时一次，阈值 %.0f%%）", passRateThreshold*100)
	}

	tasks, err := s.queryTasks("SELECT " + model.AgentScheduledCols + " FROM agent_scheduled_tasks WHERE enabled = 1")
	if err != nil {
		return fmt.Errorf("加载定时任务失败: %w", err)
	}
	recovered := 0
	for i := range tasks {
		if err := s.register(&tasks[i]); err != nil {
			log.Printf("[警告] 恢复定时任务 %q 失败: %v", tasks[i].Name, err)
			continue
		}
		recovered++
	}
	log.Printf("[Scheduler] Agent 定时任务调度器已启动，恢复 %d/%d 个启用任务", recovered, len(tasks))
	return nil
}

// Stop 停止调度器（进程退出前调用）。
func (s *SchedulerService) Stop() {
	if s.c != nil {
		s.c.Stop()
	}
}

// register 把任务注册进 cron（幂等：重复注册前先移除旧条目）。
func (s *SchedulerService) register(task *model.AgentScheduledTask) error {
	sched, err := cron.ParseStandard(strings.TrimSpace(task.CronExpr))
	if err != nil {
		return fmt.Errorf("cron 表达式无效: %w", err)
	}
	s.mu.Lock()
	if old, ok := s.entries[task.ID]; ok {
		s.c.Remove(old)
	}
	id, err := s.c.AddFunc(task.CronExpr, func() { s.execute(task.ID) })
	if err != nil {
		return fmt.Errorf("注册 cron 条目失败: %w", err)
	}
	s.entries[task.ID] = id
	s.mu.Unlock()

	// 维护 NextRunAt（仅展示用）；失败不影响调度
	next := sched.Next(time.Now())
	_, _ = s.db.Exec("UPDATE agent_scheduled_tasks SET next_run_at = ?, updated_at = ? WHERE id = ?", next, time.Now(), task.ID)
	return nil
}

// unregister 移除任务的 cron 条目。
func (s *SchedulerService) unregister(taskID uint) {
	s.mu.Lock()
	if id, ok := s.entries[taskID]; ok {
		s.c.Remove(id)
		delete(s.entries, taskID)
	}
	s.mu.Unlock()
}

// reload 任务增改后重新调度：启用则注册，停用则摘除。
func (s *SchedulerService) reload(task *model.AgentScheduledTask) {
	if s.c == nil {
		return
	}
	if task.Enabled {
		if err := s.register(task); err != nil {
			log.Printf("[警告] 调度任务 %q 失败: %v", task.Name, err)
		}
	} else {
		s.unregister(task.ID)
	}
}

// ---------- CRUD ----------

// ListTasks 全量任务列表。
func (s *SchedulerService) ListTasks() []model.AgentScheduledTask {
	tasks := []model.AgentScheduledTask{}
	if s.db != nil {
		if rows, err := s.queryTasks("SELECT " + model.AgentScheduledCols + " FROM agent_scheduled_tasks ORDER BY id ASC"); err == nil {
			tasks = rows
		}
	}
	return tasks
}

// GetTask 按 ID 取任务。
func (s *SchedulerService) GetTask(id uint) (*model.AgentScheduledTask, error) {
	row := s.db.QueryRow("SELECT "+model.AgentScheduledCols+" FROM agent_scheduled_tasks WHERE id = ?", id)
	return model.ScanAgentScheduledTask(row)
}

// CreateTask 新建任务并按需调度。
func (s *SchedulerService) CreateTask(req *model.AgentScheduledTaskRequest) (*model.AgentScheduledTask, error) {
	if err := validateCron(req.CronExpr); err != nil {
		return nil, err
	}
	now := time.Now()
	task := &model.AgentScheduledTask{
		Name:           strings.TrimSpace(req.Name),
		CronExpr:       strings.TrimSpace(req.CronExpr),
		PromptTemplate: req.PromptTemplate,
		ToolWhitelist:  marshalStringList(req.ToolWhitelist),
		ReportEnabled:  req.ReportEnabled,
		Enabled:        req.Enabled,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	res, err := s.db.Exec(
		"INSERT INTO agent_scheduled_tasks (name, cron_expr, prompt_template, tool_whitelist, report_enabled, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		task.Name, task.CronExpr, task.PromptTemplate, task.ToolWhitelist, task.ReportEnabled, task.Enabled, task.CreatedAt, task.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	task.ID = uint(id)
	s.reload(task)
	return task, nil
}

// UpdateTask 编辑任务并重新调度。
func (s *SchedulerService) UpdateTask(id uint, req *model.AgentScheduledTaskRequest) (*model.AgentScheduledTask, error) {
	task, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if err := validateCron(req.CronExpr); err != nil {
		return nil, err
	}
	task.Name = strings.TrimSpace(req.Name)
	task.CronExpr = strings.TrimSpace(req.CronExpr)
	task.PromptTemplate = req.PromptTemplate
	task.ToolWhitelist = marshalStringList(req.ToolWhitelist)
	task.ReportEnabled = req.ReportEnabled
	task.Enabled = req.Enabled
	task.UpdatedAt = time.Now()
	if _, err := s.db.Exec(
		"UPDATE agent_scheduled_tasks SET name = ?, cron_expr = ?, prompt_template = ?, tool_whitelist = ?, report_enabled = ?, enabled = ?, updated_at = ? WHERE id = ?",
		task.Name, task.CronExpr, task.PromptTemplate, task.ToolWhitelist, task.ReportEnabled, task.Enabled, task.UpdatedAt, task.ID,
	); err != nil {
		return nil, err
	}
	s.reload(task)
	return task, nil
}

// DeleteTask 删除任务（连同运行历史）。
func (s *SchedulerService) DeleteTask(id uint) error {
	if _, err := s.GetTask(id); err != nil {
		return err
	}
	s.unregister(id)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM agent_task_runs WHERE task_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM agent_scheduled_tasks WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// ToggleTask 启停任务。
func (s *SchedulerService) ToggleTask(id uint, enabled bool) (*model.AgentScheduledTask, error) {
	task, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	task.Enabled = enabled
	task.UpdatedAt = time.Now()
	if _, err := s.db.Exec("UPDATE agent_scheduled_tasks SET enabled = ?, updated_at = ? WHERE id = ?", enabled, task.UpdatedAt, task.ID); err != nil {
		return nil, err
	}
	s.reload(task)
	return task, nil
}

// RunNow 立即触发一次运行（异步执行，返回运行记录 ID 供前端轮询）。
func (s *SchedulerService) RunNow(id uint) (uint, error) {
	task, err := s.GetTask(id)
	if err != nil {
		return 0, err
	}
	run := &model.AgentTaskRun{TaskID: task.ID, StartedAt: time.Now(), Status: model.TaskRunRunning}
	res, err := s.db.Exec(
		"INSERT INTO agent_task_runs (task_id, started_at, status) VALUES (?, ?, ?)",
		run.TaskID, run.StartedAt, run.Status,
	)
	if err != nil {
		return 0, err
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	go s.executeRun(task, uint(runID))
	return uint(runID), nil
}

// ListRuns 某任务的运行历史（时间倒序）。
func (s *SchedulerService) ListRuns(taskID uint, limit int) []model.AgentTaskRun {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	runs := []model.AgentTaskRun{}
	if s.db == nil {
		return runs
	}
	rows, err := s.db.Query(
		"SELECT "+model.AgentTaskRunColumns+" FROM agent_task_runs WHERE task_id = ? ORDER BY id DESC LIMIT ?",
		taskID, limit,
	)
	if err != nil {
		return runs
	}
	defer rows.Close()
	for rows.Next() {
		r, err := model.ScanAgentTaskRun(rows)
		if err != nil {
			continue
		}
		runs = append(runs, *r)
	}
	return runs
}

// GetRun 单条运行记录（前端轮询手动运行结果用）。
func (s *SchedulerService) GetRun(id uint) (*model.AgentTaskRun, error) {
	row := s.db.QueryRow("SELECT "+model.AgentTaskRunColumns+" FROM agent_task_runs WHERE id = ?", id)
	return model.ScanAgentTaskRun(row)
}

// ---------- 执行 ----------

// execute cron 触发入口：落运行记录后异步执行，避免阻塞调度器。
func (s *SchedulerService) execute(taskID uint) {
	task, err := s.GetTask(taskID)
	if err != nil || !task.Enabled {
		return
	}
	run := &model.AgentTaskRun{TaskID: task.ID, StartedAt: time.Now(), Status: model.TaskRunRunning}
	res, err := s.db.Exec(
		"INSERT INTO agent_task_runs (task_id, started_at, status) VALUES (?, ?, ?)",
		run.TaskID, run.StartedAt, run.Status,
	)
	if err != nil {
		log.Printf("[Scheduler] 落运行记录失败: %v", err)
		return
	}
	runID, err := res.LastInsertId()
	if err != nil {
		log.Printf("[Scheduler] 获取运行记录 ID 失败: %v", err)
		return
	}
	go s.executeRun(task, uint(runID))
}

// executeRun 执行一次任务：渲染模板 → 无人值守运行 → 回写运行记录与任务时间。
func (s *SchedulerService) executeRun(task *model.AgentScheduledTask, runID uint) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Scheduler] 任务 %q panic: %v", task.Name, r)
			now := time.Now()
			_, _ = s.db.Exec(
				"UPDATE agent_task_runs SET status = ?, finished_at = ?, error_msg = ? WHERE id = ?",
				model.TaskRunFailed, now, fmt.Sprintf("内部 panic: %v", r), runID,
			)
		}
	}()

	prompt := renderPromptTemplate(task.PromptTemplate)
	if task.ReportEnabled {
		prompt += "\n\n（本次运行需要留档：请在汇总分析后调用 export_report 工具为最后一条相关检测记录导出 xlsx 报告文件；若本次运行不涉及具体检测记录则跳过导出。）"
	}

	log.Printf("[Scheduler] 运行定时任务 %q (run=%d)", task.Name, runID)
	var whitelist []string
	_ = json.Unmarshal([]byte(task.ToolWhitelist), &whitelist)

	text, files, err := s.kernel.RunHeadless(context.Background(), 1, prompt, whitelist, log.Printf)
	now := time.Now()
	reportFile := ""
	if err != nil {
		if _, e := s.db.Exec(
			"UPDATE agent_task_runs SET status = ?, finished_at = ?, error_msg = ?, result_summary = ? WHERE id = ?",
			model.TaskRunFailed, now, truncateStr(err.Error(), 500), text, runID,
		); e != nil {
			log.Printf("[Scheduler] 回写失败记录失败: %v", e)
		}
		log.Printf("[Scheduler] 任务 %q 运行失败: %v", task.Name, err)
	} else {
		if len(files) > 0 {
			reportFile = strings.TrimPrefix(files[len(files)-1], "/reports/")
		}
		if _, e := s.db.Exec(
			"UPDATE agent_task_runs SET status = ?, finished_at = ?, result_summary = ?, report_file = ?, error_msg = '' WHERE id = ?",
			model.TaskRunSuccess, now, text, reportFile, runID,
		); e != nil {
			log.Printf("[Scheduler] 回写成功记录失败: %v", e)
		}
		log.Printf("[Scheduler] 任务 %q 运行完成 (run=%d, 报告=%d 个)", task.Name, runID, len(files))
	}
	_, _ = s.db.Exec("UPDATE agent_scheduled_tasks SET last_run_at = ?, updated_at = ? WHERE id = ?", now, now, task.ID)

	// 运行结果写入通知中心（成功/失败均触达，用户点击可查看运行详情）
	notify := func(title, body string) {
		agent.PushNotification(s.db, 1, model.NotifyTypeTask, title, body, runID)
	}
	if err != nil {
		notify("定时任务失败："+task.Name, truncateStr(err.Error(), 300))
	} else {
		summary := truncateStr(text, 300)
		if reportFile != "" {
			summary = "已生成报告文件：" + reportFile + "\n" + summary
		}
		notify("定时任务完成："+task.Name, summary)
	}
}

// ---------- 辅助 ----------

// validateCron 校验 cron 表达式（标准 5 段，兼容 @every）。
func validateCron(expr string) error {
	if _, err := cron.ParseStandard(strings.TrimSpace(expr)); err != nil {
		return fmt.Errorf("cron 表达式无效: %w", err)
	}
	return nil
}

// renderPromptTemplate 渲染模板变量：{{today}}/{{yesterday}}/{{now}}。
func renderPromptTemplate(tpl string) string {
	now := time.Now()
	r := strings.NewReplacer(
		"{{today}}", now.Format("2006-01-02"),
		"{{yesterday}}", now.AddDate(0, 0, -1).Format("2006-01-02"),
		"{{now}}", now.Format("2006-01-02 15:04:05"),
	)
	return r.Replace(tpl)
}

// marshalStringList 序列化字符串列表为 JSON（空列表存空串）。
func marshalStringList(list []string) string {
	clean := make([]string, 0, len(list))
	for _, s := range list {
		if t := strings.TrimSpace(s); t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	buf, _ := json.Marshal(clean)
	return string(buf)
}

func truncateStr(s string, n int) string {
	// 按 rune 截断：按字节切会把多字节汉字切成非法 UTF-8，MySQL utf8mb4 会报 1366 拒绝写入
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// ---------- 内置巡检：当日合格率告警 ----------

const (
	passRateThreshold = 0.8 // 当日合格率告警阈值
	passRateMinSample = 5   // 当日样本数下限（太少不告警，避免噪声）
)

// checkDailyPassRate 统计当日检测合格率，跌破阈值且当日尚未告警过时推送通知。
func (s *SchedulerService) checkDailyPassRate() {
	if s.db == nil {
		return
	}
	todayStart := time.Now().Format("2006-01-02") + " 00:00:00"
	var total, okCount int64
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND created_at >= ?",
		todayStart,
	).Scan(&total); err != nil || total == 0 {
		return
	}
	_ = s.db.QueryRow(
		"SELECT COUNT(*) FROM detection_records WHERE deleted_at IS NULL AND created_at >= ? AND result = ?",
		todayStart, "ok",
	).Scan(&okCount)

	rate := float64(okCount) / float64(total)
	if rate >= passRateThreshold || total < passRateMinSample {
		return
	}

	// 当日去重：同一标题的通知当天只发一次
	title := "当日合格率告警"
	var n int64
	_ = s.db.QueryRow(
		"SELECT COUNT(*) FROM agent_notifications WHERE title = ? AND created_at >= ?",
		title, todayStart,
	).Scan(&n)
	if n > 0 {
		return
	}

	body := fmt.Sprintf("截至 %s，今日共检测 %d 件，合格 %d 件，合格率 %.1f%%（阈值 %.0f%%）。建议排查近期工艺参数与来料批次。",
		time.Now().Format("15:04"), total, okCount, rate*100, passRateThreshold*100)
	agent.PushNotification(s.db, 1, model.NotifyTypeTask, title, body, 0)
	log.Printf("[Scheduler] 合格率告警已推送：%s", body)
}