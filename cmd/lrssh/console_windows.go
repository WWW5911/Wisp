//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// ATTACH_PARENT_PROCESS
const attachParentProcess = ^uintptr(0)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
)

// init：當以 windowsgui 子系統建置（tray 二進位）且由終端機啟動時，
// 附著父行程主控台，使 --init/--status 等 CLI 輸出仍可見；
// 若無父主控台（tray/自啟），則維持無視窗、不動作。
func init() {
	r, _, _ := procAttachConsole.Call(attachParentProcess)
	if r == 0 {
		return // 無父主控台
	}
	if h, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = h
		os.Stderr = h
	}
	if h, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
		os.Stdin = h
	}
}
