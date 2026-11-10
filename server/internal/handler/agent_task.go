package handler

import (
	"net/http"
	"strconv"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// AgentTaskHandler Agent 定时任务处理器（增删改查 / 手动运行 / 运行历史）。
type AgentTaskHandler struct {
	svc *service.SchedulerService
}

func NewAgentTaskHandler(svc *service.SchedulerService) *AgentTaskHandler {
	return &AgentTaskHandler{svc: svc}
}

// List 全量任务列表。GET /agent/scheduled-tasks
func (h *AgentTaskHandler) List(c *gin.Context) {
	c.JSON(http.StatusOK, model.Success(h.svc.ListTasks()))
}

// Create 新建任务。POST /agent/scheduled-tasks
func (h *AgentTaskHandler) Create(c *gin.Context) {
	var req model.AgentScheduledTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	task, err := h.svc.CreateTask(&req)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(task))
}

// Update 编辑任务。PUT /agent/scheduled-tasks/:id
func (h *AgentTaskHandler) Update(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	var req model.AgentScheduledTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	task, err := h.svc.UpdateTask(id, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(task))
}

// Toggle 启停任务。PUT /agent/scheduled-tasks/:id/toggle
func (h *AgentTaskHandler) Toggle(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	task, err := h.svc.ToggleTask(id, req.Enabled)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(task))
}

// Delete 删除任务。DELETE /agent/scheduled-tasks/:id
func (h *AgentTaskHandler) Delete(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteTask(id); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("删除失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(true))
}

// RunNow 立即运行一次（异步），返回运行记录 ID。POST /agent/scheduled-tasks/:id/run
func (h *AgentTaskHandler) RunNow(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	runID, err := h.svc.RunNow(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(gin.H{"run_id": runID}))
}

// Runs 某任务的运行历史。GET /agent/scheduled-tasks/:id/runs
func (h *AgentTaskHandler) Runs(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	c.JSON(http.StatusOK, model.Success(h.svc.ListRuns(id, limit)))
}

// GetRun 单条运行记录（手动运行后轮询）。GET /agent/task-runs/:id
func (h *AgentTaskHandler) GetRun(c *gin.Context) {
	id, ok := parseUintParam(c)
	if !ok {
		return
	}
	run, err := h.svc.GetRun(id)
	if err != nil {
		c.JSON(http.StatusNotFound, model.Fail("运行记录不存在"))
		return
	}
	c.JSON(http.StatusOK, model.Success(run))
}

// parseUintParam 解析 :id 路径参数；非法时直接写回 400 响应。
func parseUintParam(c *gin.Context) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, model.Fail("无效的 ID"))
		return 0, false
	}
	return uint(id64), true
}
