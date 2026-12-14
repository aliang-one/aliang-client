//go:build !linux

package services

import "errors"

// injectExternalTUIEscape 非 Linux 无 /proc 可寻 tty，也没有可移植的按键注入
// 通道：返回不支持，调用方回落 SIGINT（旧行为）。
func injectExternalTUIEscape(pid int) error {
	return errors.New("tty escape injection unsupported on this platform")
}
