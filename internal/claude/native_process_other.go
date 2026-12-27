//go:build !windows

package claude

import (
	"os"
	"syscall"
)

func desktopDataDir() string {
	root, _ := os.UserConfigDir()
	return root
}

func nativeProcessAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
