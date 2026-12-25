// Package runtime 文件作用：在关闭浏览器、下载组件和解压前检查实际安装卷的可用空间。
package runtime

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const runtimeMiB uint64 = 1 << 20

// installBudget 预留压缩包、解压目录和写入余量；Mac 使用轻量 Vision 而非 Windows 模型。
func installBudget(component, platform string) uint64 {
	switch component {
	case "camoufox":
		return 2048 * runtimeMiB
	case "ocr":
		if strings.HasPrefix(platform, "darwin-") {
			return 64 * runtimeMiB
		}
	}
	return 256 * runtimeMiB
}

// checkRuntimeSpace 检查实际数据目录所在卷；读取失败时不继续下载，也不替用户清理文件。
func (m *Manager) checkRuntimeSpace(required uint64) error {
	if required == 0 {
		return nil
	}
	if err := os.MkdirAll(m.runtimeDir, 0755); err != nil {
		return fmt.Errorf("无法创建组件目录，请检查磁盘空间和写入权限：%w", err)
	}
	read := m.availableBytes
	if read == nil {
		read = runtimeAvailableBytes
	}
	available, err := read(m.runtimeDir)
	if err != nil {
		return fmt.Errorf("没能读取 %s 所在盘的可用空间，请检查目录权限后重试：%w", m.runtimeDir, err)
	}
	if available >= required {
		return nil
	}
	location := m.runtimeDir + " 所在磁盘"
	if volume := filepath.VolumeName(m.runtimeDir); len(volume) == 2 && volume[1] == ':' {
		location = volume[:1] + " 盘"
	}
	return fmt.Errorf("%s空间不足。当前可用 %d MB，安装需要 %d MB，请再清理至少 %d MB 后重试安装。",
		location, available/runtimeMiB, (required+runtimeMiB-1)/runtimeMiB, (required-available+runtimeMiB-1)/runtimeMiB)
}

// checkExtractionSpace 在压缩包已占用磁盘后复查；ZIP 读取目录中的实际解压量，tar.gz 沿用组件预算。
func (m *Manager) checkExtractionSpace(path string, component string) error {
	if !strings.HasSuffix(strings.ToLower(path), ".zip") {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		budget := installBudget(component, platformKey())
		return m.checkRuntimeSpace(budget - min(uint64(info.Size()), budget/2))
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	required := 32 * runtimeMiB
	for _, entry := range archive.File {
		if entry.UncompressedSize64 > (1<<63-1)-required {
			return fmt.Errorf("压缩包标记的解压大小异常")
		}
		required += entry.UncompressedSize64
	}
	return m.checkRuntimeSpace(required)
}
