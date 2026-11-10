package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// AgentHandler 智能体处理器
type AgentHandler struct {
	svc *service.AgentService
}

func NewAgentHandler(svc *service.AgentService) *AgentHandler {
	return &AgentHandler{svc: svc}
}

// Chat 单图智能问答（SSE 流式）
// 事件格式：data: {"type":"start|delta|reasoning|tool_start|tool_done|tool_confirmation|session_title|done|error",...}
// session_id=0 时自动新建对话（title 为可选自定义标题），start 事件携带对话信息与超限删除提示。
func (h *AgentHandler) Chat(c *gin.Context) {
	var req model.AgentChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	if strings.TrimSpace(req.Question) == "" {
		c.JSON(http.StatusBadRequest, model.Fail("问题不能为空"))
		return
	}

	// 无鉴权模式：默认归属用户 1（与检测接口保持一致）
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}

	// 会话开始（内核 TurnLoop 会自行输出 delta/tool_*/done/error）
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, model.Fail("当前环境不支持流式输出"))
		return
	}
	c.Writer.Flush()

	write := func(obj interface{}) {
		data, _ := json.Marshal(obj)
		c.Writer.WriteString("data: " + string(data) + "\n\n")
		flusher.Flush()
	}

	// session_id=0：新建对话（可带自定义标题 / 绑定检测记录），并把超限被删的对话标题随 start 事件告知前端
	trimmed := []string{}
	if req.SessionID == 0 {
		sess, tr, err := h.svc.CreateSession(userID, strings.TrimSpace(req.Title), req.RecordID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, model.Fail("新建对话失败: "+err.Error()))
			return
		}
		req.SessionID = sess.ID
		trimmed = tr
	}

	write(map[string]interface{}{
		"type":       "start",
		"session_id": req.SessionID,
		"trimmed":    trimmed,
	})

	emit := func(ev *agent.StreamEvent) {
		write(ev)
	}

	_, err := h.svc.Chat(c.Request.Context(), userID, req.SessionID, req.Question, req.Images, emit)
	if err != nil {
		// 客户端已断开则直接结束
		if c.Request.Context().Err() != nil {
			return
		}
		write(map[string]interface{}{"type": "error", "message": err.Error()})
	}
}

// ListSessions 返回该用户的对话列表（最近活跃在前，最多 15 个）。
// GET /api/v1/agent/chat/sessions
func (h *AgentHandler) ListSessions(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	rows := h.svc.ListSessions(userID)
	if rows == nil {
		rows = []model.AgentChatSession{}
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// CreateSession 新建对话（可自定义标题 / 绑定检测记录）；超限自动删最老并返回被删标题。
// POST /api/v1/agent/chat/sessions {"title":"...","record_id":0}
func (h *AgentHandler) CreateSession(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	var req struct {
		Title    string `json:"title"`
		RecordID uint   `json:"record_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	sess, trimmed, err := h.svc.CreateSession(userID, strings.TrimSpace(req.Title), req.RecordID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("新建对话失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"session": sess, "trimmed": trimmed}))
}

// UpdateSession 修改对话标题。
// PUT /api/v1/agent/chat/sessions/:id {"title":"..."}
func (h *AgentHandler) UpdateSession(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	var req struct {
		Title string `json:"title" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	if err := h.svc.RenameSession(userID, id, strings.TrimSpace(req.Title)); err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("重命名失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"ok": true}))
}

// DeleteSession 删除对话及其全部消息。
// DELETE /api/v1/agent/chat/sessions/:id
func (h *AgentHandler) DeleteSession(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	ok, err := h.svc.DeleteSession(userID, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("删除对话失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"deleted": ok}))
}

// parseUintQuery 解析查询参数为 uint（0 表示无效/未传）。
func parseUintQuery(v string) uint {
	var n uint64
	fmt.Sscanf(v, "%d", &n)
	return uint(n)
}

// History 返回某对话的历史消息（时间正序），供前端回显。
// GET /api/v1/agent/chat/history?session_id=&limit=50
func (h *AgentHandler) History(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	sessionID := parseUintQuery(c.Query("session_id"))
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	rows := h.svc.History(userID, sessionID, limit)
	if rows == nil {
		rows = []model.AgentConversation{}
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// ClearHistory 清空某对话的全部消息（用户/助手/工具消息一并删除）。
// DELETE /api/v1/agent/chat/history?session_id=
func (h *AgentHandler) ClearHistory(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	sessionID := parseUintQuery(c.Query("session_id"))
	n, err := h.svc.ClearHistory(userID, sessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("清空历史失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"deleted": n}))
}

// PendingApprovals 返回当前用户的待审批危险操作清单。
// GET /api/v1/agent/approval/pending
func (h *AgentHandler) PendingApprovals(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	rows := h.svc.PendingApprovals(userID)
	if rows == nil {
		rows = []model.AgentApproval{}
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// ---------- 通知中心 ----------

// ListNotifications 返回当前用户的通知列表（新→旧）。
// GET /api/v1/agent/notifications?limit=20
func (h *AgentHandler) ListNotifications(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	limit := parseUintQuery(c.Query("limit"))
	rows := h.svc.ListNotifications(userID, int(limit))
	if rows == nil {
		rows = []model.AgentNotification{}
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// UnreadCount 返回未读通知数。
// GET /api/v1/agent/notifications/unread-count
func (h *AgentHandler) UnreadCount(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"count": h.svc.UnreadNotifications(userID)}))
}

// markReadRequest 标记已读请求体：ids 精确标记，all 全部标记。
type markReadRequest struct {
	IDs []uint `json:"ids"`
	All bool   `json:"all"`
}

// MarkRead 标记通知已读。
// POST /api/v1/agent/notifications/mark-read {"ids":[1,2]} 或 {"all":true}
func (h *AgentHandler) MarkRead(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	var req markReadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	n := h.svc.MarkNotificationsRead(userID, req.IDs, req.All)
	c.JSON(http.StatusOK, model.Success(map[string]any{"marked": n}))
}

// approvalRequest 审批响应请求体。
type approvalRequest struct {
	ApprovalID uint   `json:"approval_id" binding:"required"`
	Action     string `json:"action" binding:"required"` // approve / reject
}

// ListMemories 用户长期记忆列表。
// GET /api/v1/agent/memories
func (h *AgentHandler) ListMemories(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	c.JSON(http.StatusOK, model.Success(h.svc.ListMemories(userID, 0)))
}

// DeleteMemory 删除一条长期记忆。
// DELETE /api/v1/agent/memories/:id
func (h *AgentHandler) DeleteMemory(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteMemory(userID, id); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]any{"deleted": true}))
}

// UsageDaily 最近 N 天 token 用量按日聚合（默认 14 天，最多 90）。
// GET /api/v1/agent/usage/daily?days=14
func (h *AgentHandler) UsageDaily(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	days := 14
	if d, err := strconv.Atoi(c.Query("days")); err == nil && d > 0 {
		days = d
	}
	c.JSON(http.StatusOK, model.Success(h.svc.UsageDaily(userID, days)))
}

// RespondApproval 处理一条待审批操作（批准/拒绝）。
// 批准后返回 resume 续聊指令，前端据此自动续发一轮对话继续执行。
// POST /api/v1/agent/approval/respond  {"approval_id":1,"action":"approve"}
func (h *AgentHandler) RespondApproval(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}
	var req approvalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	switch req.Action {
	case "approve":
		resume, err := h.svc.ApproveApproval(userID, req.ApprovalID)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
			return
		}
		c.JSON(http.StatusOK, model.Success(map[string]any{"approved": true, "resume": resume}))
	case "reject":
		if err := h.svc.RejectApproval(userID, req.ApprovalID); err != nil {
			c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
			return
		}
		c.JSON(http.StatusOK, model.Success(map[string]any{"approved": false}))
	default:
		c.JSON(http.StatusBadRequest, model.Fail("action 仅支持 approve / reject"))
	}
}
