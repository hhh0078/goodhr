//go:build windows

// Package runtime 文件作用：查询 Windows 安装目录所在卷对当前账号可用的字节数。
package runtime

import "goodhr5/local-agent-go-new/internal/system/files"

// runtimeAvailableBytes 使用目录而非固定盘符，按 Windows 用户配额读取可用空间。
func runtimeAvailableBytes(dir string) (uint64, error) {
	return files.AvailableBytes(dir)
}
