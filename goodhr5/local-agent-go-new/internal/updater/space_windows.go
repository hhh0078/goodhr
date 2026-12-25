//go:build windows

// Package updater 文件作用：Windows 静默升级前检查原程序所在盘，不用下载目录代替。
package updater

import (
	"fmt"
	"os"
	"path/filepath"

	"goodhr5/local-agent-go-new/internal/system/files"
)

// checkInstallSpace 对 Windows 当前程序实际安装目录执行与安装器一致的 2 GB 预检。
func checkInstallSpace() error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("没能确认原安装目录，请重试更新：%w", err)
	}
	dir := filepath.Dir(executable)
	available, err := files.AvailableBytes(dir)
	if err != nil {
		return fmt.Errorf("没能读取 %s 所在盘的可用空间，请检查权限后重试：%w", dir, err)
	}
	return checkWindowsInstallBytes(filepath.VolumeName(dir), available)
}
