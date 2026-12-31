package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
)

func TestSetupPeerOS(t *testing.T) {
	s, path := newServer(t, "")
	if _, err := s.applySetup(setupRequest{OS: "windows", Host: "home.example.com", User: "Amy Lin", Direct: true}); err != nil {
		t.Fatalf("Windows 帳號可以有空白：%v", err)
	}
	if c, err := config.Load(path); err != nil || c.Server.OS != config.Windows {
		t.Fatalf("應記住對方的系統：%+v %v", c, err)
	}
	// 沒有指定時沿用；舊設定檔沒有這一欄，視為 Mac。
	if _, err := s.applySetup(setupRequest{Host: "home.example.com", User: "amy", Direct: true}); err != nil {
		t.Fatal(err)
	}
	if c, _ := config.Load(path); c.Server.OS != config.Windows {
		t.Errorf("沒有指定時應沿用，得到 %q", c.Server.OS)
	}
	for _, r := range []setupRequest{
		{OS: "beos", Host: "h", User: "amy"},
		{OS: "linux", Host: "h", User: "a b"},
		{OS: "windows", Host: "h", User: "a -oProxyCommand=calc"},
		{OS: "windows", Host: "h", User: `a" & calc`},
	} {
		if _, err := s.applySetup(r); err == nil {
			t.Errorf("應拒絕 %+v", r)
		}
	}
}

// 以真的 PowerShell 執行：舊的授權行要換掉，別人的行（含中文註解）留著，重複執行結果相同。
func TestWindowsCommandRuns(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("需要 PowerShell")
	}
	home := t.TempDir()
	auth := filepath.Join(home, ".ssh", "authorized_keys")
	os.MkdirAll(filepath.Dir(auth), 0o700)
	os.WriteFile(auth, []byte("ssh-rsa OTHER 小明\nrestrict,port-forwarding ssh-ed25519 AAAAkey wisp"), 0o600)
	pub := []byte("ssh-ed25519 AAAAkey wisp\n")
	run := func(name string, ours bool) string {
		// 換掉家目錄、不走系統管理員那條路，測試才不會動到真正的授權檔。
		c := strings.Replace(windowsCommand(name, pub, ours), "$HOME", home, 1)
		c = regexp.MustCompile(`\$admin = .*`).ReplaceAllLiteralString(c, "$admin = $false")
		if strings.Contains(c, "$HOME") || !strings.Contains(c, "$admin = $false") {
			t.Fatal("測試沒有隔離成功")
		}
		out, err := exec.Command("powershell", "-NoProfile", "-Command", c).CombinedOutput()
		if err != nil {
			t.Logf("%v: %s", err, out)
		}
		b, _ := os.ReadFile(auth)
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	want := "ssh-rsa OTHER 小明\n" + keystore.AuthorizedKeysLine(pub) + "\n"
	for i := range 2 {
		if got := run(os.Getenv("USERNAME"), true); got != want {
			t.Fatalf("第 %d 次後內容為：\n%s", i+1, got)
		}
	}
	if got := run(os.Getenv("USERNAME"), false); got != want {
		t.Errorf("已經登記的鑰匙不應重複加入：\n%s", got)
	}
	if got := run("not-me", true); got != want {
		t.Errorf("帳號不對時不應改動授權檔：\n%s", got)
	}
}
