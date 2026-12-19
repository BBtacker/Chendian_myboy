package model

import (
	"database/sql"
	"time"
)

// RowScanner 统一 *sql.Row 与 *sql.Rows 的扫描接口。
type RowScanner interface {
	Scan(dest ...any) error
}

// 各表查询列清单（显式列名，避免 SELECT * 受表结构变化影响）。
const (
	DetectionRecordColumns = "id, user_id, image_path, result_image_path, thumbnail_path, blade_type, blade_id, object, result, defect_type, confidence, defect_area, defect_regions, description, source, created_at, updated_at, deleted_at"
	UserColumns            = "id, username, password, real_name, role, phone, created_at, updated_at, deleted_at"
	AgentConversationCols  = "id, user_id, session_id, role, content, related_record_id, created_at"
	AgentChatSessionCols   = "id, user_id, title, record_id, created_at, updated_at"
	AgentPluginColumns     = "id, name, version, description, enabled, is_builtin, updated_at"
	AgentModeColumns       = "id, name, description, plugin_names, is_active, updated_at"
	AgentApprovalColumns   = "id, user_id, record_id, tool_name, args, args_key, args_human, status, expires_at, created_at, updated_at"
	AgentScheduledCols     = "id, name, cron_expr, prompt_template, tool_whitelist, report_enabled, enabled, last_run_at, next_run_at, created_at, updated_at"
	AgentTaskRunColumns    = "id, task_id, started_at, finished_at, status, result_summary, report_file, error_msg"
	AgentNotificationCols  = "id, user_id, type, title, body, ref_id, is_read, created_at"
	AgentMemoryColumns     = "id, user_id, content, source, session_id, created_at, updated_at"
)

func nullTimePtr(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time
	return &t
}

// ScanDetectionRecord 扫描一条检测记录。
func ScanDetectionRecord(s RowScanner) (*DetectionRecord, error) {
	var r DetectionRecord
	var resultImagePath, thumbnailPath, bladeType, bladeID, object, defectType, defectRegions, description, source sql.NullString
	var confidence, defectArea sql.NullFloat64
	var created, updated, deleted sql.NullTime
	err := s.Scan(
		&r.ID, &r.UserID, &r.ImagePath, &resultImagePath, &thumbnailPath,
		&bladeType, &bladeID, &object, &r.Result, &defectType,
		&confidence, &defectArea, &defectRegions, &description, &source,
		&created, &updated, &deleted,
	)
	if err != nil {
		return nil, err
	}
	r.ResultImagePath = resultImagePath.String
	r.ThumbnailPath = thumbnailPath.String
	r.BladeType = bladeType.String
	r.BladeID = bladeID.String
	r.Object = object.String
	r.DefectType = DefectType(defectType.String)
	r.Confidence = confidence.Float64
	r.DefectArea = defectArea.Float64
	r.DefectRegions = defectRegions.String
	r.Description = description.String
	r.Source = source.String
	r.CreatedAt = created.Time
	r.UpdatedAt = updated.Time
	r.DeletedAt = nullTimePtr(deleted)
	return &r, nil
}

// ScanUser 扫描一条用户记录。
func ScanUser(s RowScanner) (*User, error) {
	var u User
	var realName, role, phone sql.NullString
	var created, updated, deleted sql.NullTime
	err := s.Scan(&u.ID, &u.Username, &u.Password, &realName, &role, &phone, &created, &updated, &deleted)
	if err != nil {
		return nil, err
	}
	u.RealName = realName.String
	u.Role = role.String
	u.Phone = phone.String
	u.CreatedAt = created.Time
	u.UpdatedAt = updated.Time
	u.DeletedAt = nullTimePtr(deleted)
	return &u, nil
}

// ScanAgentConversation 扫描一条对话消息。
func ScanAgentConversation(s RowScanner) (*AgentConversation, error) {
	var m AgentConversation
	var related sql.NullInt64
	var content sql.NullString
	var created sql.NullTime
	err := s.Scan(&m.ID, &m.UserID, &m.SessionID, &m.Role, &content, &related, &created)
	if err != nil {
		return nil, err
	}
	m.Content = content.String
	if related.Valid {
		v := uint(related.Int64)
		m.RelatedRecordID = &v
	}
	m.CreatedAt = created.Time
	return &m, nil
}

// ScanAgentChatSession 扫描一个会话。
func ScanAgentChatSession(s RowScanner) (*AgentChatSession, error) {
	var c AgentChatSession
	var title sql.NullString
	var recordID sql.NullInt64
	var created, updated sql.NullTime
	err := s.Scan(&c.ID, &c.UserID, &title, &recordID, &created, &updated)
	if err != nil {
		return nil, err
	}
	c.Title = title.String
	if recordID.Valid {
		c.RecordID = uint(recordID.Int64)
	}
	c.CreatedAt = created.Time
	c.UpdatedAt = updated.Time
	return &c, nil
}

// ScanAgentPlugin 扫描一个插件记录。
func ScanAgentPlugin(s RowScanner) (*AgentPlugin, error) {
	var p AgentPlugin
	var desc sql.NullString
	var updated sql.NullTime
	err := s.Scan(&p.ID, &p.Name, &p.Version, &desc, &p.Enabled, &p.IsBuiltin, &updated)
	if err != nil {
		return nil, err
	}
	p.Description = desc.String
	p.UpdatedAt = updated.Time
	return &p, nil
}

// ScanAgentMode 扫描一个运行模式。
func ScanAgentMode(s RowScanner) (*AgentMode, error) {
	var m AgentMode
	var desc, names sql.NullString
	var updated sql.NullTime
	err := s.Scan(&m.ID, &m.Name, &desc, &names, &m.IsActive, &updated)
	if err != nil {
		return nil, err
	}
	m.Description = desc.String
	m.PluginNames = names.String
	m.UpdatedAt = updated.Time
	return &m, nil
}

// ScanAgentApproval 扫描一张审批单。
func ScanAgentApproval(s RowScanner) (*AgentApproval, error) {
	var a AgentApproval
	var recordID sql.NullInt64
	var args, argsKey, argsHuman, status sql.NullString
	var expires, created, updated sql.NullTime
	err := s.Scan(&a.ID, &a.UserID, &recordID, &a.ToolName, &args, &argsKey, &argsHuman, &status, &expires, &created, &updated)
	if err != nil {
		return nil, err
	}
	if recordID.Valid {
		a.RecordID = uint(recordID.Int64)
	}
	a.Args = args.String
	a.ArgsKey = argsKey.String
	a.ArgsHuman = argsHuman.String
	a.Status = status.String
	a.ExpiresAt = nullTimePtr(expires)
	a.CreatedAt = created.Time
	a.UpdatedAt = updated.Time
	return &a, nil
}

// ScanAgentScheduledTask 扫描一个定时任务。
func ScanAgentScheduledTask(s RowScanner) (*AgentScheduledTask, error) {
	var t AgentScheduledTask
	var cronExpr, promptTpl, whitelist sql.NullString
	var lastRun, nextRun, created, updated sql.NullTime
	err := s.Scan(&t.ID, &t.Name, &cronExpr, &promptTpl, &whitelist, &t.ReportEnabled, &t.Enabled, &lastRun, &nextRun, &created, &updated)
	if err != nil {
		return nil, err
	}
	t.CronExpr = cronExpr.String
	t.PromptTemplate = promptTpl.String
	t.ToolWhitelist = whitelist.String
	t.LastRunAt = nullTimePtr(lastRun)
	t.NextRunAt = nullTimePtr(nextRun)
	t.CreatedAt = created.Time
	t.UpdatedAt = updated.Time
	return &t, nil
}

// ScanAgentTaskRun 扫描一条任务运行记录。
func ScanAgentTaskRun(s RowScanner) (*AgentTaskRun, error) {
	var r AgentTaskRun
	var started, finished sql.NullTime
	var status, summary, reportFile, errMsg sql.NullString
	err := s.Scan(&r.ID, &r.TaskID, &started, &finished, &status, &summary, &reportFile, &errMsg)
	if err != nil {
		return nil, err
	}
	r.StartedAt = started.Time
	r.FinishedAt = nullTimePtr(finished)
	r.Status = status.String
	r.ResultSummary = summary.String
	r.ReportFile = reportFile.String
	r.ErrorMsg = errMsg.String
	return &r, nil
}

// ScanAgentNotification 扫描一条通知。
func ScanAgentNotification(s RowScanner) (*AgentNotification, error) {
	var n AgentNotification
	var typ, title, body sql.NullString
	var refID sql.NullInt64
	var created sql.NullTime
	err := s.Scan(&n.ID, &n.UserID, &typ, &title, &body, &refID, &n.IsRead, &created)
	if err != nil {
		return nil, err
	}
	n.Type = typ.String
	n.Title = title.String
	n.Body = body.String
	if refID.Valid {
		n.RefID = uint(refID.Int64)
	}
	n.CreatedAt = created.Time
	return &n, nil
}

// ScanAgentMemory 扫描一条长期记忆。
func ScanAgentMemory(s RowScanner) (*AgentMemory, error) {
	var m AgentMemory
	var content, source sql.NullString
	var sessionID sql.NullInt64
	var created, updated sql.NullTime
	err := s.Scan(&m.ID, &m.UserID, &content, &source, &sessionID, &created, &updated)
	if err != nil {
		return nil, err
	}
	m.Content = content.String
	m.Source = source.String
	if sessionID.Valid {
		m.SessionID = uint(sessionID.Int64)
	}
	m.CreatedAt = created.Time
	m.UpdatedAt = updated.Time
	return &m, nil
}