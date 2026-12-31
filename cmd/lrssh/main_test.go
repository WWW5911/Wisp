package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	exe, state, other := t.TempDir(), t.TempDir(), t.TempDir()
	beside, last := filepath.Join(exe, "lrssh.json"), filepath.Join(other, "lrssh.json")
	check := func(when, want string) {
		t.Helper()
		if got := defaultConfig(exe, state); got != want {
			t.Errorf("%s：得到 %s，應為 %s", when, got, want)
		}
	}
	check("第一次使用", beside)
	os.WriteFile(filepath.Join(state, lastConfigFile), []byte(last), 0o600)
	check("上次的設定檔已不在", beside)
	os.WriteFile(last, []byte("{}"), 0o600)
	check("沿用上次的設定檔", last)
	os.WriteFile(beside, []byte("{}"), 0o600)
	check("程式旁邊的優先", beside)
}
