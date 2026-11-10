package handler

import (
	"net/http"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// AuthHandler 认证处理器
type AuthHandler struct {
	svc *service.AuthService
}

func NewAuthHandler(svc *service.AuthService) *AuthHandler {
	return &AuthHandler{svc: svc}
}

// Login 登录
func (h *AuthHandler) Login(c *gin.Context) {
	var req model.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}

	resp, err := h.svc.Login(&req)
	if err != nil {
		c.JSON(http.StatusUnauthorized, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(resp))
}

// Register 注册
func (h *AuthHandler) Register(c *gin.Context) {
	var req model.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}

	resp, err := h.svc.Register(&req)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(resp))
}

// GetUserInfo 获取用户信息
func (h *AuthHandler) GetUserInfo(c *gin.Context) {
	userID := c.GetUint("user_id")
	// 无鉴权模式下，默认归属用户（ID=1），与检测接口保持一致
	if userID == 0 {
		userID = 1
	}
	user, err := h.svc.GetUserInfo(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success(user))
}

// UpdateUserInfo 更新用户信息
func (h *AuthHandler) UpdateUserInfo(c *gin.Context) {
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}

	var req struct {
		RealName string `json:"real_name"`
		Phone    string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误: "+err.Error()))
		return
	}

	if err := h.svc.UpdateUserInfo(userID, req.RealName, req.Phone); err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success("更新成功"))
}
