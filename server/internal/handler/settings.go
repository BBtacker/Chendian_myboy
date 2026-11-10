package handler

import (
	"net/http"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// SettingsHandler 系统设置处理器
type SettingsHandler struct {
	svc *service.SettingsService
}

func NewSettingsHandler(svc *service.SettingsService) *SettingsHandler {
	return &SettingsHandler{svc: svc}
}

// SaveMySQL 保存 MySQL 配置（测试连接 + 自动建库 + 持久化）
func (h *SettingsHandler) SaveMySQL(c *gin.Context) {
	var req model.MySQLConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}

	if err := h.svc.SaveMySQLConfig(req); err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("MySQL 配置失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success("MySQL 配置已保存并连接成功"))
}

// GetMySQL 读取已保存的 MySQL 配置
func (h *SettingsHandler) GetMySQL(c *gin.Context) {
	cfg, err := h.svc.GetMySQLConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("读取配置失败: "+err.Error()))
		return
	}
	if cfg == nil {
		c.JSON(http.StatusOK, model.Success(nil))
		return
	}
	c.JSON(http.StatusOK, model.Success(cfg))
}
