//go:build !windows

package singleton

import (
	"os"
	"path/filepath"
	"syscall"
)

// Acquire 以檔案鎖（flock, 非阻塞）實作，供 macOS/Linux 的 wsserver 等使用。
func Acquire(key string) (release func(), acquired bool, err error) {
	path := filepath.Join(os.TempDir(), "lrssh-"+shortHash(key)+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false, nil // 已被其他實例鎖住
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true, nil
}
