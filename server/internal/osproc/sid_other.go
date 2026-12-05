//go:build windows

package osproc

import "errors"

// SessionID 在 Windows 上暂不支持 POSIX SID 绑定。
func SessionID(pid int) (int, error) {
	return 0, errors.New("session id is not supported on windows")
}

// ProcessTTY 在 Windows 上返回空字符串。
func ProcessTTY(pid int) string {
	return ""
}
