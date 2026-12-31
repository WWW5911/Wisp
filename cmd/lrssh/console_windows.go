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
	procGetConsoleWnd = kernel32.NewProc("GetConsoleWindow")
)

// init：當以 windowsgui 子系統建置（Wisp.exe）且由終端機啟動時，
// 附著父行程主控台，使 --init/--status 等 CLI 輸出仍可見；
// 若無父主控台（tray/自啟），則維持無視窗、不動作。
//
// 已經接好的輸入輸出絕不可換掉：ssh 以 ProxyCommand 啟動本程式時，
// 通道的資料就走 stdin/stdout，換成主控台會讓 WSS 完全不通。
func init() {
	in, out, errw := connected(os.Stdin), connected(os.Stdout), connected(os.Stderr)
	if in && out && errw {
		return
	}
	r, _, _ := procAttachConsole.Call(attachParentProcess)
	if r == 0 {
		return // 無父主控台
	}
	if h, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		if !out {
			os.Stdout = h
		}
		if !errw {
			os.Stderr = h
		}
	}
	if !in {
		if h, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
			os.Stdin = h
		}
	}
}

// connected 回報 f 是否已接到管線、檔案或主控台。
func connected(f *os.File) bool {
	if f == nil {
		return false
	}
	t, err := windows.GetFileType(windows.Handle(f.Fd()))
	return err == nil && t != windows.FILE_TYPE_UNKNOWN
}

// doubleClicked 回報是否為無視窗版（Wisp.exe）且不帶參數、不從終端機啟動，
// 也就是從檔案總管雙擊。
func doubleClicked() bool {
	h, _, _ := procGetConsoleWnd.Call()
	return h == 0 && len(os.Args) == 1
}
