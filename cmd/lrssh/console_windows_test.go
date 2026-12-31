//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 無視窗版不可換掉已接好的管線，否則 ssh 以它作 ProxyCommand 時 WSS 完全不通。
func TestWindowlessKeepsPipes(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Wisp.exe")
	if out, err := exec.Command("go", "build", "-ldflags", "-H windowsgui", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Skipf("無法建置: %v %s", err, out)
	}
	out, err := exec.Command(exe, "--version").Output()
	if err != nil || !strings.HasPrefix(string(out), "lrssh ") {
		t.Fatalf("輸出應寫到管線，得到 %q (%v)", out, err)
	}
}
