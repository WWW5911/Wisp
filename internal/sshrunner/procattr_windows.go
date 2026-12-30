//go:build windows

package sshrunner

import (
	"os/exec"
	"syscall"
)

// createNoWindow：CREATE_NO_WINDOW，避免背景/GUI 模式啟動 ssh 時閃出主控台視窗。
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
