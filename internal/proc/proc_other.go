//go:build !windows

package proc

import (
	"os"
	"os/exec"
)

// Hide 於非 Windows 平台無需處理。
func Hide(cmd *exec.Cmd) {}

// KillWithParent 於非 Windows 平台未實作。
func KillWithParent(p *os.Process) error { return nil }

// Alive 於非 Windows 平台一律視為存在（保守）。
func Alive(pid int) bool { return true }

// DecodeOEM 於非 Windows 平台原樣回傳。
func DecodeOEM(b []byte) string { return string(b) }
