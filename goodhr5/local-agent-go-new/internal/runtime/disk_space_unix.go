//go:build darwin || linux

// Package runtime 文件作用：读取 Apple 芯片、Intel Mac 和 Linux 上安装目录的可用空间。
package runtime

import "golang.org/x/sys/unix"

// runtimeAvailableBytes 只计算普通用户可用的块，不把系统保留空间算进去。
func runtimeAvailableBytes(dir string) (uint64, error) {
	var info unix.Statfs_t
	if err := unix.Statfs(dir, &info); err != nil {
		return 0, err
	}
	return uint64(info.Bavail) * uint64(info.Bsize), nil
}
