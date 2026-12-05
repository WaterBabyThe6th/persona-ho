//go:build !windows

package osproc

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// SessionID 返回目标进程的 OS 会话 ID（SID），用于将宿主机人类终端 Operator Lease 绑定到当前交互式终端会话。
func SessionID(pid int) (int, error) {
	if pid <= 0 {
		return 0, fmt.Errorf("invalid pid %d", pid)
	}
	return unix.Getsid(pid)
}

// ProcessTTY 尽量从内核只读视图获取目标进程的控制终端路径（例如 /dev/pts/3），获取不到时返回空字符串。
func ProcessTTY(pid int) string {
	if pid <= 0 || runtime.GOOS != "linux" {
		return ""
	}
	for _, fd := range []string{"0", "1", "2"} {
		target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, "/dev/pts/") || strings.HasPrefix(target, "/dev/tty") {
			return target
		}
	}
	return ""
}
