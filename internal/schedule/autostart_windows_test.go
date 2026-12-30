//go:build windows

package schedule

import (
	"os"
	"testing"
)

func TestParseAutostart(t *testing.T) {
	const exe, cfg = `C:\John Doe\lrssh-tray.exe`, `D:\設定 檔\lrssh.json`
	want := Entry{Exe: exe, Config: cfg}

	if got := parseCommandLine(commandLine(exe, cfg, "--tray")); *got != want {
		t.Errorf("registry: %+v", *got)
	}
	for _, cmd := range []string{exe, `"` + exe + `"`} {
		x := `<?xml version="1.0" encoding="UTF-16"?>
<Task xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task"><Actions><Exec><Command>` + cmd +
			`</Command><Arguments>--tray -config "` + cfg + `"</Arguments></Exec></Actions></Task>`
		if got := parseTaskXML(x); *got != want {
			t.Errorf("task: %+v", *got)
		}
	}
}

func TestEntryLaunches(t *testing.T) {
	self, _ := os.Executable()
	cfg := t.TempDir() + `\lrssh.json`
	if !(&Entry{self, cfg}).Launches(cfg) {
		t.Error("相同設定且執行檔存在，應為 true")
	}
	if (&Entry{self, cfg + "x"}).Launches(cfg) || (&Entry{self + "x", cfg}).Launches(cfg) || (*Entry)(nil).Launches(cfg) {
		t.Error("設定不同、執行檔不存在或未註冊，應為 false")
	}
}
