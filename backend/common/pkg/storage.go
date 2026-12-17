package pkg

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// FileStorage 文件存储（本地存储，可扩展为OSS）
type FileStorage struct {
	basePath    string
	baseURL     string
	maxFileSize int64
}

// NewFileStorage 创建文件存储
func NewFileStorage(basePath, baseURL string) *FileStorage {
	// 确保目录存在
	if err := os.MkdirAll(basePath, 0755); err != nil {
		logx.Errorf("创建存储目录失败: %v", err)
	}

	return &FileStorage{
		basePath:    basePath,
		baseURL:     baseURL,
		maxFileSize: 10 << 20, // 10MB
	}
}

// sanitizeImage 解码图片并重新编码：统一格式、剥离 EXIF/GPS/设备信息等元数据。
// 仅接受可被标准库解码的 JPEG / PNG / GIF，其它格式（或伪造后缀的非图片文件）直接拒绝。
func sanitizeImage(data []byte) (clean []byte, ext string, err error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("无法解析图片（仅支持 JPEG/PNG/GIF）: %w", err)
	}

	var buf bytes.Buffer
	switch format {
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, "", fmt.Errorf("图片重新编码失败: %w", err)
		}
		ext = ".jpg"
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", fmt.Errorf("图片重新编码失败: %w", err)
		}
		ext = ".png"
	case "gif":
		// 取首帧重新编码为 PNG，避免动图与元数据残留
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", fmt.Errorf("图片重新编码失败: %w", err)
		}
		ext = ".png"
	default:
		return nil, "", fmt.Errorf("不支持的图片格式: %s", format)
	}
	return buf.Bytes(), ext, nil
}

// UploadFile 上传文件（multipart 表单）
func (fs *FileStorage) UploadFile(file multipart.File, header *multipart.FileHeader) (path, url string, err error) {
	if header.Size > fs.maxFileSize {
		return "", "", fmt.Errorf("文件大小超过限制（最大%dMB）", fs.maxFileSize>>20)
	}
	data, err := io.ReadAll(io.LimitReader(file, fs.maxFileSize+1))
	if err != nil {
		return "", "", fmt.Errorf("读取文件失败: %w", err)
	}
	return fs.UploadFromBytes(data, header.Filename)
}

// UploadFromBytes 从字节上传文件（不绑定用户，兼容旧调用）
func (fs *FileStorage) UploadFromBytes(data []byte, filename string) (path, url string, err error) {
	return fs.save(data, 0)
}

// UploadFromBytesForUser 从字节上传文件并归属到指定用户：
// 文件保存到 u_<userID>/YYYY/MM/<uuid>.<ext>，网关据此做“仅本人可见”的访问控制。
func (fs *FileStorage) UploadFromBytesForUser(data []byte, filename string, userID uint64) (path, url string, err error) {
	return fs.save(data, userID)
}

func (fs *FileStorage) save(data []byte, userID uint64) (path, url string, err error) {
	if int64(len(data)) > fs.maxFileSize {
		return "", "", fmt.Errorf("文件大小超过限制（最大%dMB）", fs.maxFileSize>>20)
	}
	if len(data) == 0 {
		return "", "", fmt.Errorf("文件内容为空")
	}

	// 重新编码：剥离 EXIF 等隐私元数据，同时避免非图片文件落盘
	clean, ext, err := sanitizeImage(data)
	if err != nil {
		return "", "", err
	}

	dateDir := time.Now().Format("2006/01")
	relativeDir := dateDir
	if userID > 0 {
		relativeDir = filepath.Join(fmt.Sprintf("u_%d", userID), dateDir)
	}
	newFileName := uuid.New().String() + ext
	relativePath := filepath.Join(relativeDir, newFileName)
	fullPath := filepath.Join(fs.basePath, relativePath)

	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return "", "", fmt.Errorf("创建目录失败: %w", err)
	}
	if err := os.WriteFile(fullPath, clean, 0644); err != nil {
		return "", "", fmt.Errorf("写入文件失败: %w", err)
	}

	path = filepath.ToSlash(relativePath)
	url = fmt.Sprintf("%s/%s", trimTrailingSlash(fs.baseURL), path)

	logx.Infof("图片保存成功: path=%s, original=%dB, sanitized=%dB", path, len(data), len(clean))
	return path, url, nil
}

// DeleteFile 删除文件（自动限制在 basePath 内，防止路径穿越）
func (fs *FileStorage) DeleteFile(path string) error {
	fullPath, err := fs.SafeFullPath(path)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除文件失败: %w", err)
	}
	return nil
}

// SafeFullPath 将相对路径解析为 basePath 下的绝对路径，拒绝越界路径
func (fs *FileStorage) SafeFullPath(path string) (string, error) {
	clean := filepath.Clean("/" + filepath.ToSlash(path))
	clean = filepath.FromSlash(clean)
	fullPath := filepath.Join(fs.basePath, clean)
	rel, err := filepath.Rel(fs.basePath, fullPath)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator) {
		return "", fmt.Errorf("非法文件路径")
	}
	return fullPath, nil
}

// FileExists 检查文件是否存在
func (fs *FileStorage) FileExists(path string) bool {
	fullPath, err := fs.SafeFullPath(path)
	if err != nil {
		return false
	}
	_, err = os.Stat(fullPath)
	return err == nil
}

// GetFullPath 获取文件完整路径（兼容旧接口，不校验越界）
func (fs *FileStorage) GetFullPath(path string) string {
	return filepath.Join(fs.basePath, path)
}

// BasePath 返回存储根目录
func (fs *FileStorage) BasePath() string {
	return fs.basePath
}

func trimTrailingSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}