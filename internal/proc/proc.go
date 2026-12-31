// Package proc 啟動不會閃出主控台視窗的子行程，並處理其輸出編碼。
package proc

import "os/exec"

// Command 同 exec.Command，但在 Windows GUI 模式下不會閃出黑視窗。
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	Hide(cmd)
	return cmd
}
