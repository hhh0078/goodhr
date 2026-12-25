//go:build windows

// Package files 文件作用：为 Windows 本体升级和运行组件安装提供同一套可用空间查询。
package files

import "golang.org/x/sys/windows"

// AvailableBytes 查询目录所在卷对当前账号可用的字节数，包含用户配额限制。
func AvailableBytes(dir string) (uint64, error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var available uint64
	if err := windows.GetDiskFreeSpaceEx(path, &available, nil, nil); err != nil {
		return 0, err
	}
	return available, nil
}
