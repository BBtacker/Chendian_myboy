package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// storagePathToLocal 将数据库中存储的图片路径归一化为宿主 Windows 可直接读取的路径。
// 兼容两种形态：WSL 路径(/mnt/c/.../file.png) 与 Windows 路径(C:\\... 或 C:/...)。
func storagePathToLocal(p string) string {
	if p == "" {
		return p
	}
	p = strings.ReplaceAll(p, "\\", "/")
	// WSL 路径：/mnt/<盘符>/... → <盘符>:\...
	if strings.HasPrefix(p, "/mnt/") {
		rest := strings.TrimPrefix(p, "/mnt/")
		drive := ""
		if len(rest) >= 2 && rest[1] == '/' {
			drive = strings.ToUpper(rest[:1]) + ":"
			rest = rest[1:]
		}
		return filepath.FromSlash(drive + rest)
	}
	// 已含盘符(如 C:/... 或 /C:/...)则直接转换斜杠
	return filepath.FromSlash(p)
}

// fileReadable 判断路径对应文件是否可读。
func fileReadable(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
