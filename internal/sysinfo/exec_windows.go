//go:build windows

package sysinfo

import (
	"os/exec"
	"syscall"
)

// hideWindow stops console windows flashing up when we run programs.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
