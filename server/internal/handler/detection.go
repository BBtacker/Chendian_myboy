package handler

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/BBtacker/BCDD/server/internal/service"
	"github.com/gin-gonic/gin"
)

// DetectionHandler 检测处理器
type DetectionHandler struct {
	svc *service.DetectionService
}

func NewDetectionHandler(svc *service.DetectionService) *DetectionHandler {
	return &DetectionHandler{svc: svc}
}

// Upload 单张图片上传检测
func (h *DetectionHandler) Upload(c *gin.Context) {
	// 无鉴权模式下，记录归属默认用户（ID=1）
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}

	bladeType := c.PostForm("blade_type")
	bladeID := c.PostForm("blade_id")

	file, header, err := c.Request.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("请上传图片文件"))
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("读取文件失败"))
		return
	}

	// 保存文件
	imagePath, err := h.svc.SaveUploadedFile(data, header.Filename)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("保存文件失败"))
		return
	}

	// 执行检测
	req := &model.DetectionUploadRequest{
		BladeType: bladeType,
		BladeID:   bladeID,
		Object:    c.PostForm("object"),
	}

	mode := resolveMode(c, bladeType)
	result, err := h.svc.ProcessImage(imagePath, mode, req, userID, "web")
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.Fail("检测失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success(result))
}

// GetResult 获取检测结果
func (h *DetectionHandler) GetResult(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("无效的ID"))
		return
	}

	result, err := h.svc.GetResult(uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, model.Fail(err.Error()))
		return
	}

	c.JSON(http.StatusOK, model.Success(result))
}

// BatchUpload 批量上传检测
func (h *DetectionHandler) BatchUpload(c *gin.Context) {
	// 无鉴权模式下，记录归属默认用户（ID=1）
	userID := c.GetUint("user_id")
	if userID == 0 {
		userID = 1
	}

	form, err := c.MultipartForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, model.Fail("请上传图片文件"))
		return
	}

	files := form.File["images"]
	if len(files) == 0 {
		c.JSON(http.StatusBadRequest, model.Fail("请至少上传一张图片"))
		return
	}

	bladeType := c.PostForm("blade_type")
	bladeID := c.PostForm("blade_id")

	var imagePaths []string
	for _, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			continue
		}

		imagePath, err := h.svc.SaveUploadedFile(data, fileHeader.Filename)
		if err != nil {
			continue
		}
		imagePaths = append(imagePaths, imagePath)
	}

	req := &model.DetectionUploadRequest{
		BladeType: bladeType,
		BladeID:   bladeID,
		Object:    c.PostForm("object"),
	}

	mode := resolveMode(c, bladeType)
	result := h.svc.BatchProcess(imagePaths, mode, req, userID, "web")
	c.JSON(http.StatusOK, model.Success(result))
}

// resolveMode 解析检测模式：优先取表单 mode 字段（general 为 VisA 类任意物体），
// 其次由 blade_type 推断，默认 black
func resolveMode(c *gin.Context, bladeType string) string {
	switch strings.ToLower(c.PostForm("mode")) {
	case "yellow", "black", "general":
		return strings.ToLower(c.PostForm("mode"))
	}
	bt := strings.ToLower(bladeType)
	if strings.Contains(bt, "general") || strings.Contains(bt, "visa") || strings.Contains(bt, "通用") {
		return "general"
	}
	if strings.Contains(bt, "yellow") || strings.Contains(bt, "黄") {
		return "yellow"
	}
	return "black"
}
