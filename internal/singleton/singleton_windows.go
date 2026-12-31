//go:build windows

package singleton

import (
	"lrssh/internal/i18n"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	procCloseHandle  = kernel32.NewProc("CloseHandle")
)

const errAlreadyExists = syscall.Errno(183) // ERROR_ALREADY_EXISTS

// Acquire 嘗試取得此鍵的單一實例鎖。
//   - acquired=true：取得成功，請在結束前呼叫 release。
//   - acquired=false, err=nil：已有其他實例持有。
func Acquire(key string) (release func(), acquired bool, err error) {
	name := `Local\lrssh-` + shortHash(key) // Local：限當前登入工作階段（per-user）
	p, e := syscall.UTF16PtrFromString(name)
	if e != nil {
		return nil, false, e
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return nil, false, i18n.Errorf("CreateMutex 失敗: %v", callErr)
	}
	if en, ok := callErr.(syscall.Errno); ok && en == errAlreadyExists {
		procCloseHandle.Call(h) // 釋放本次控制代碼；首個實例仍持有其鎖
		return nil, false, nil
	}
	return func() { procCloseHandle.Call(h) }, true, nil
}
