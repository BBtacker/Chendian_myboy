package model

import "time"

// AgentConversation Agent 对话记录（对应表 agent_conversations）。
// 每次问答的 user / assistant 消息都会落库，作为多轮追问的记忆来源。
type AgentConversation struct {
	ID              uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID          uint      `gorm:"index" json:"user_id"`              // 提问用户
	SessionID       uint      `gorm:"index;default:0" json:"session_id"` // 所属对话（agent_chat_sessions.id；0 为历史遗留数据）
	Role            string    `gorm:"size:20" json:"role"`               // user / assistant
	Content         string    `gorm:"type:text" json:"content"`          // 消息文本
	RelatedRecordID *uint     `gorm:"index" json:"related_record_id"`    // 关联的检测记录
	CreatedAt       time.Time `json:"created_at"`
}

// TableName 指定表名（与 init.sql 中预建的 agent_conversations 一致）
func (AgentConversation) TableName() string {
	return "agent_conversations"
}

// 默认对话标题：新建未命名对话 / AI 未生成标题前的占位名
const DefaultSessionTitle = "新对话"

// AgentChatSession Agent 对话（会话）维度表（对应表 agent_chat_sessions）。
// 每个对话独立保存标题与消息列表；每个用户最多保留 MaxSessionsPerUser 个对话，
// 超出后创建新对话时自动删除最老的对话及其消息。
type AgentChatSession struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`
	Title     string    `gorm:"size:128;default:'新对话'" json:"title"` // 对话标题（首轮问答后可由 AI 自动生成）
	RecordID  uint      `gorm:"default:0" json:"record_id"`          // 绑定的检测记录（0=不绑定）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 指定表名
func (AgentChatSession) TableName() string { return "agent_chat_sessions" }

// AgentChatRequest 智能问答请求
type AgentChatRequest struct {
	RecordID uint `json:"record_id"` // 关联检测记录 ID；0 表示不绑定记录（新建对话时可指定）
	// 对话 ID；0 表示新建一个对话（新建时若 Title 为空则用默认标题）
	SessionID uint   `json:"session_id"`
	Title     string `json:"title"` // 新建对话时的自定义标题（可选）
	Question  string `json:"question" binding:"required"`
	// 待分析图片（data URL，如 data:image/png;base64,...），随文本一起发送给多模态 LLM
	Images []string `json:"images"`
}

// 审批状态常量
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"
	ApprovalRejected  = "rejected"
	ApprovalConsumed  = "consumed" // 已批准且已放行执行（防重放）
	ApprovalCancelled = "cancelled"
	ApprovalExpired   = "expired" // 超时未处理，自动失效（不可再批准/执行）
)

// AgentApproval 危险操作的审批单（对应表 agent_approvals）。
// 当 LLM 尝试执行"需人工批准"的工具（如写入/删除文件）时，loop 层不直接执行，
// 而是落一条 pending 审批单并推送 tool_confirmation 事件；前端批准后，
// loop 层据 ArgsKey 命中已批准记录放行执行（消费后置 consumed，防重放）。
type AgentApproval struct {
	ID        uint       `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID    uint       `gorm:"index" json:"user_id"`
	RecordID  uint       `gorm:"default:0;index" json:"record_id"`
	ToolName  string     `gorm:"size:64" json:"tool_name"`
	Args      string     `gorm:"type:text" json:"args"`        // 模型原始参数（JSON）
	ArgsKey   string     `gorm:"size:512;default:''" json:"-"` // 规范化执行键（如 write:/sandbox/a.txt），用于批准放行匹配
	ArgsHuman string     `gorm:"type:text" json:"args_human"`  // 人类可读的参数摘要（前端展示）
	Status    string     `gorm:"size:20;default:pending;index" json:"status"`
	ExpiresAt *time.Time `json:"expires_at"` // 审批单过期时间；过期后不可批准/执行（nil 视为永不过期，兼容历史数据）
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TableName 指定表名
func (AgentApproval) TableName() string { return "agent_approvals" }

// 通知类型常量
const (
	NotifyTypeApproval = "approval" // 危险操作待审批
	NotifyTypeTask     = "task"     // 定时任务运行结果
)

// AgentNotification 通知中心消息（对应表 agent_notifications）。
// 触达入口：前端 Header 铃铛轮询未读数；点击按 type 跳转
// （approval → 打开智能助手处理审批；task → 查看运行结果）。
type AgentNotification struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`
	Type      string    `gorm:"size:20;index" json:"type"` // approval / task
	Title     string    `gorm:"size:128" json:"title"`     // 一句话标题
	Body      string    `gorm:"type:text" json:"body"`     // 详情（人类可读摘要）
	RefID     uint      `gorm:"default:0" json:"ref_id"`   // 关联业务 ID（审批单 ID / 任务运行 ID）
	IsRead    bool      `gorm:"default:false;index" json:"is_read"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName 指定表名
func (AgentNotification) TableName() string { return "agent_notifications" }

// 记忆来源常量
const (
	MemorySourceChat = "chat" // 对话中由 LLM 异步提炼
	MemorySourceTask = "task" // 定时任务运行沉淀
	MemorySourceUser = "user" // 用户手动添加
)

// MemoryMaxPerUser 单用户长期记忆上限（超出滚动删除最老）
const MemoryMaxPerUser = 20

// AgentMemory 用户长期记忆（对应表 agent_memories）。
// 每轮问答结束后异步沉淀值得跨会话记住的偏好/结论（如"用户习惯把 stain 翻译成污渍"），
// 下一轮对话注入 system prompt，实现跨会话个性化。
type AgentMemory struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`
	Content   string    `gorm:"size:200;index" json:"content"` // 单条记忆（≤30 字短句）
	Source    string    `gorm:"size:20;default:chat" json:"source"`
	SessionID uint      `gorm:"default:0" json:"session_id"` // 沉淀来源对话（0=非对话来源）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 指定表名
func (AgentMemory) TableName() string { return "agent_memories" }

// Token 用量来源
const (
	TokenKindChat = "chat" // 交互对话 TurnLoop
	TokenKindTask = "task" // 无人值守任务（定时任务/事件触发）
)

// AgentTokenUsage 每轮 TurnLoop / 无人值守运行的 token 消耗（对应表 agent_token_usages）。
// 用于智能体管理页展示消耗曲线，防止定时任务失控烧钱。
type AgentTokenUsage struct {
	ID               uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID           uint      `gorm:"index" json:"user_id"`
	SessionID        uint      `gorm:"default:0" json:"session_id"` // 交互对话 ID（任务为 0）
	Kind             string    `gorm:"size:10;index" json:"kind"`   // chat / task
	Model            string    `gorm:"size:64" json:"model"`
	PromptTokens     int       `gorm:"default:0" json:"prompt_tokens"`
	CompletionTokens int       `gorm:"default:0" json:"completion_tokens"`
	CreatedAt        time.Time `gorm:"index" json:"created_at"`
}

// TableName 指定表名
func (AgentTokenUsage) TableName() string { return "agent_token_usages" }
