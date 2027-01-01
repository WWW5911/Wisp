package webui

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
	"lrssh/internal/logbuf"
	"lrssh/internal/manager"
)

func newServer(t *testing.T, cfg string) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lrssh.json")
	if cfg != "" {
		if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return New(manager.New(path, log.New(io.Discard, "", 0)), logbuf.New(10, nil)), path
}

func TestSetupFromScratch(t *testing.T) {
	s, path := newServer(t, "")
	if _, err := s.applySetup(setupRequest{Host: "https://mac.example.com/", User: "amy"}); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Host != "mac.example.com" || c.Server.WSSURL != "wss://mac.example.com/tunnel" {
		t.Errorf("網址處理有誤：%+v", c.Server)
	}
	if k := keepOf(c); k.Mode != "always" {
		t.Errorf("新設定應一直保持連線，得到 %+v", k)
	}
}

func TestSetupKeepsOtherForwards(t *testing.T) {
	s, path := newServer(t, `{"server":{"host":"old","user":"u","wss_url":""},
		"forwards":[{"remote":7022,"local":22,"local_host":"10.0.0.5"},{"remote":7389,"local":3389}],
		"idle":{"window_seconds":600}}`)
	if _, err := s.applySetup(setupRequest{Host: "new", User: "amy", Direct: true, Remote: 8022}); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Forwards) != 2 || c.Forwards[1].Remote != 7389 ||
		c.Forwards[0].Remote != 8022 || c.Forwards[0].LocalHost != "10.0.0.5" {
		t.Errorf("其他轉發或自訂欄位遺失：%+v", c.Forwards)
	}
	if c.Idle.WindowSeconds != 600 {
		t.Errorf("閒置設定被改掉：%d", c.Idle.WindowSeconds)
	}
	if b, err := os.ReadFile(path + ".bak"); err != nil || !strings.Contains(string(b), `"old"`) {
		t.Errorf("應保留上一版：%v", err)
	}
}

// 沒有改任何東西就儲存，不可被當成有改（否則會白白重接線路）；排版不同也一樣。
func TestSetupUnchanged(t *testing.T) {
	s, _ := newServer(t, `{"server":{"host":"a.example","user":"amy","port":22,"identity_dpapi":"./keys/id_ed25519.dpapi","known_hosts_file":"./keys/known_hosts"},"forwards":[{"remote":7022,"local":22}]}`)
	before, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.applySetup(setupRequest{Host: "a.example", User: "amy", Direct: true}); err != nil {
		t.Fatal(err)
	}
	after, err := config.Load(s.mgr.CfgPath())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("設定不應改變：\n%+v\n%+v (%v)", before, after, err)
	}
}

func TestSetupBadWSS(t *testing.T) {
	s, _ := newServer(t, "")
	if code, err := s.applySetup(setupRequest{Host: "a.example", User: "amy", WSSURL: "https://a.example"}); code != "bad_wss" || err == nil {
		t.Errorf("得到 %q %v", code, err)
	}
}

func TestSetupRefusesCorruptFile(t *testing.T) {
	const broken = `{"server":{"host":"x",`
	s, path := newServer(t, broken)
	if _, err := s.applySetup(setupRequest{Host: "mac", User: "amy"}); err == nil {
		t.Fatal("設定檔損壞時應拒絕寫入")
	}
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Errorf("原檔不應被動到：%s", b)
	}
}

// host、user、wss 網址會進到 ssh 命令列與 ProxyCommand，不可夾帶選項或指令。
func TestSetupRejectsInjection(t *testing.T) {
	for _, r := range []setupRequest{
		{Host: "-oProxyCommand=calc", User: "amy"},
		{Host: "mac", User: "-l root"},
		{Host: "mac", User: "a b"},
		{Host: "mac; calc", User: "amy"},
		{Host: "mac", User: "amy", WSSURL: "wss://mac/tunnel & calc"},
		{Host: "mac", User: "amy", WSSURL: "http://mac/tunnel"},
		{Host: "", User: "amy"},
	} {
		s, path := newServer(t, "")
		if _, err := s.applySetup(r); err == nil {
			t.Errorf("應拒絕 %+v", r)
		}
		if _, err := os.Stat(path); err == nil {
			t.Errorf("拒絕後不應留下設定檔：%+v", r)
		}
	}
}

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]struct {
		host string
		port int
	}{
		" mac.example.com ":             {"mac.example.com", 0},
		"mac.example.com:2222":          {"mac.example.com", 2222},
		"https://mac.example.com:8443/": {"mac.example.com", 0},
		"ssh://mac.example.com:2222":    {"mac.example.com", 2222},
		"203.0.113.9":                   {"203.0.113.9", 0},
		"2001:db8::1":                   {"2001:db8::1", 0},
	} {
		if h, p := cleanHost(in); h != want.host || p != want.port {
			t.Errorf("%q 得到 %q %d", in, h, p)
		}
	}
}

func TestKeepOf(t *testing.T) {
	for _, tc := range []struct {
		window int
		cron   string
		want   keep
	}{
		{0, "", keep{Mode: "always"}},
		{300, "", keep{Mode: "idle", Minutes: 5}},
		{1800, "5 2 * * *", keep{Mode: "daily", Minutes: 30, Time: "02:05", Days: []int{0, 1, 2, 3, 4, 5, 6}}},
		{1800, "5 2 * * 1-3,5", keep{Mode: "daily", Minutes: 30, Time: "02:05", Days: []int{1, 2, 3, 5}}},
		{0, "*/10 * * * 1", keep{Mode: "custom", Cron: "*/10 * * * 1"}},
	} {
		c := &config.Config{Idle: config.Idle{WindowSeconds: tc.window}, Schedule: config.Schedule{OpenCron: tc.cron}}
		if got := keepOf(c); !reflect.DeepEqual(got, tc.want) {
			a, _ := json.Marshal(got)
			t.Errorf("window=%d cron=%q 得到 %s", tc.window, tc.cron, a)
		}
	}
}

func TestDaysCron(t *testing.T) {
	for _, tc := range []struct {
		days []int
		want string
	}{
		{[]int{5, 1, 1}, "1,5"},
		{[]int{0, 1, 2, 3, 4, 5, 6}, "*"},
		{nil, ""},
		{[]int{7}, ""},
	} {
		got, err := daysCron(tc.days)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%v 得到 %q %v", tc.days, got, err)
		}
	}
}

func TestUnixCommandShape(t *testing.T) {
	got := unixCommand("amy", []byte("ssh-ed25519 AAAAkey it's\n"), true)
	if !strings.HasPrefix(got, "if ") || !strings.HasSuffix(got, "\nfi") || strings.Contains(got, "#") {
		t.Errorf("應為一整段複合指令且不含註解：\n%s", got)
	}
	if !strings.Contains(got, `it'\''s`) || !strings.Contains(got, `grep -vF 'AAAAkey'`) {
		t.Errorf("跳脫或移除舊行有誤：\n%s", got)
	}
	if strings.Contains(got, "sudo") {
		t.Error("這段不應需要 sudo")
	}
	if own := unixCommand("amy", []byte("ssh-ed25519 AAAAkey me"), false); strings.Contains(own, "grep -v") {
		t.Errorf("不可移除使用者自備鑰匙的既有授權：\n%s", own)
	}
}

// 以真的 shell 執行：舊的寬鬆授權行必須被換掉，別人的行必須留著，重複執行結果相同。
func TestUnixCommandRuns(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("沒有 sh")
	}
	home := t.TempDir()
	auth := filepath.Join(home, ".ssh", "authorized_keys")
	os.MkdirAll(filepath.Dir(auth), 0o700)
	os.WriteFile(auth, []byte("ssh-rsa OTHER someone\nrestrict,port-forwarding ssh-ed25519 AAAAkey wisp"), 0o600)
	who, err := exec.Command(sh, "-c", "whoami").Output()
	if err != nil {
		t.Skip("沒有 whoami")
	}
	pub := []byte("ssh-ed25519 AAAAkey wisp\n")
	want := "ssh-rsa OTHER someone\n" + keystore.AuthorizedKeysLine(pub) + "\n"
	for i := range 2 {
		cmd := exec.Command(sh, "-c", unixCommand(strings.TrimSpace(string(who)), pub, true))
		cmd.Env = append(os.Environ(), "HOME="+filepath.ToSlash(home))
		out, _ := cmd.CombinedOutput()
		if b, _ := os.ReadFile(auth); string(b) != want {
			t.Fatalf("第 %d 次後內容為：\n%s\n輸出：%s", i+1, b, out)
		}
	}
	cmd := exec.Command(sh, "-c", unixCommand("not-me", []byte("ssh-ed25519 NEW x"), true))
	cmd.Env = append(os.Environ(), "HOME="+filepath.ToSlash(home))
	cmd.Run()
	if b, _ := os.ReadFile(auth); string(b) != want {
		t.Errorf("帳號不對時不應改動授權檔：\n%s", b)
	}
}
