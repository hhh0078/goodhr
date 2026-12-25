//go:build !windows

// Package updater 文件作用：保留非 Windows 系统原有的安装器空间管理流程。
package updater

// checkInstallSpace 不给 macOS 的原生 pkg 安装器附加 Windows 限制。
func checkInstallSpace() error {
	return nil
}
