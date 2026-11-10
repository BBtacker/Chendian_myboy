package handler

import (
	"net/http"
	"strconv"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// HistoryHandler 历史记录处理器
type HistoryHandler struct {
	svc *service.HistoryService
}

func NewHistoryHandler(svc *service.HistoryService) *HistoryHandler {
	return &HistoryHandler{svc: svc}
}

// List 获取历史记录列表
func (h *HistoryHandler) List(c *gin.Context) {
	var query model.ListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("参数错误"))
		return
	}

	results, total, err := h.svc.List(&query)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}

	page := query.Page
	size := query.Size
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}

	c.JSON(http.StatusOK, model.PageSuccess(results, total, page, size))
}

// GetDetail 获取检测详情
func (h *HistoryHandler) GetDetail(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("无效的ID"))
		return
	}

	result, err := h.svc.GetDetail(uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, model.Fail(err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success(result))
}

// Delete 删除记录
func (h *HistoryHandler) Delete(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("无效的ID"))
		return
	}

	if err := h.svc.Delete(uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail(err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success("删除成功"))
}

// SimilarCases 相似缺陷案例检索（GET /history/:id/similar?k=4）
func (h *HistoryHandler) SimilarCases(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("无效的ID"))
		return
	}

	k := 4
	if kStr := c.Query("k"); kStr != "" {
		if kv, err := strconv.Atoi(kStr); err == nil && kv >= 1 && kv <= 10 {
			k = kv
		}
	}

	results, err := h.svc.SimilarCases(uint(id), k)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, model.Fail(err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success(results))
}

// Backfill 将全部历史记录回填到 Milvus（POST /history/backfill，异步执行）
func (h *HistoryHandler) Backfill(c *gin.Context) {
	if err := h.svc.Backfill(); err != nil {
		c.JSON(http.StatusServiceUnavailable, model.Fail(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success("回填任务已启动，进度查看服务日志"))
}
