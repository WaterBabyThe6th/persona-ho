//go:build linux

package osproc

import "golang.org/x/sys/unix"

// DisableCoreDump 设置当前进程不可被同 UID 其他非特权进程 ptrace 附加或读取 /proc/<pid>/environ。
func DisableCoreDump() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
