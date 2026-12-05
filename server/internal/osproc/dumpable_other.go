//go:build !linux

package osproc

// DisableCoreDump 在非 Linux 平台为空操作（macOS 由 Hardened Runtime / 签名保护）。
func DisableCoreDump() error {
	return nil
}
