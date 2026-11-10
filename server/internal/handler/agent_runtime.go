package handler

import (
	"net/http"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// AgentRuntimeHandler 运行模式与插件管理处理器。
type AgentRuntimeHandler struct {
	svc *service.AgentRuntimeService
}

func NewAgentRuntimeHandler(svc *service.AgentRuntimeService) *AgentRuntimeHandler {
	return &AgentRuntimeHandler{svc: svc}
}

// Status 运行状态快照。
// GET /api/v1/agent/runtime/status
func (h *AgentRuntimeHandler) Status(c *gin.Context) {
	status, err := h.svc.GetRuntimeStatus()
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(status))
}

// ListPlugins 列出全部插件。
// GET /api/v1/agent/plugins
func (h *AgentRuntimeHandler) ListPlugins(c *gin.Context) {
	rows, err := h.svc.ListPlugins()
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// TogglePlugin 设置插件启用状态。
// PUT /api/v1/agent/plugins/:name  body: {"enabled": bool}
func (h *AgentRuntimeHandler) TogglePlugin(c *gin.Context) {
	name := c.Param("name")
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	if err := h.svc.TogglePlugin(name, req.Enabled); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	var plugin model.AgentPlugin
	plugin.Name = name
	plugin.Enabled = req.Enabled
	c.JSON(http.StatusOK, model.Success(plugin))
}

// ListModes 列出全部运行模式。
// GET /api/v1/agent/modes
func (h *AgentRuntimeHandler) ListModes(c *gin.Context) {
	rows, err := h.svc.ListModes()
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(rows))
}

// SetActiveMode 切换当前运行模式。
// PUT /api/v1/agent/modes/select  body: {"name": string}
func (h *AgentRuntimeHandler) SetActiveMode(c *gin.Context) {
	var req struct {
		Name string `json:"name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	if err := h.svc.SetActiveMode(req.Name); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(map[string]string{"name": req.Name}))
}

// GetLLM 读取已保存的 LLM 配置。
// GET /api/v1/agent/llm
func (h *AgentRuntimeHandler) GetLLM(c *gin.Context) {
	cfg, err := h.svc.GetLLMConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(cfg))
}

// SaveLLM 保存 LLM 配置（即时生效，无需重启；api_key 留空则保留旧密钥）。
// PUT /api/v1/agent/llm
func (h *AgentRuntimeHandler) SaveLLM(c *gin.Context) {
	var req model.LLMConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}
	cfg, err := h.svc.SaveLLMConfig(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("保存失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(cfg))
}
