package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lrssh/internal/config"
	"lrssh/internal/i18n"
)

func TestNextSteps(t *testing.T) {
	i18n.Use(i18n.ZH)
	dpapi := config.Server{IdentityDPAPI: "k.dpapi", KnownHostsFile: "kh"}
	plain := config.Server{IdentityFile: "k", KnownHostsFile: "kh"}
	cases := []struct {
		name      string
		st        doctorState
		want, not string
	}{
		{"未編輯", doctorState{server: dpapi, unedited: []string{"server.user"}}, "server.user", "--pin-host"},
		{"無金鑰", doctorState{server: dpapi, keyErr: fs.ErrNotExist}, "--keygen", "identity_dpapi"},
		{"無金鑰且未設 dpapi", doctorState{server: plain, keyErr: fs.ErrNotExist}, `"identity_dpapi"`, "一切就緒"},
		{"金鑰已產生但未設定", doctorState{server: plain, keyErr: fs.ErrNotExist, defaultKey: true}, `"identity_dpapi"`, "--keygen"},
		{"無法解密", doctorState{server: dpapi, keyErr: errors.New("x"), pinned: true, autostart: true}, "移走", "一切就緒"},
		{"未 pin", doctorState{server: dpapi}, "--pin-host", "--install"},
		{"未自啟", doctorState{server: dpapi, pinned: true, staleAuto: true}, "--install", "一切就緒"},
		{"就緒", doctorState{server: dpapi, pinned: true, autostart: true}, "一切就緒", "--install"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.st.cfgPath = `C:\John Doe\lrssh.json`
			got := nextSteps(c.st)
			if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
				t.Errorf("應含 %q 且不含 %q；得到:\n%s", c.want, c.not, got)
			}
			if strings.Contains(got, "-config") && !strings.Contains(got, `-config "C:\John Doe\lrssh.json"`) {
				t.Errorf("-config 路徑未加引號:\n%s", got)
			}
		})
	}
}

// identity_dpapi 已設定但不存在時，不可因 identity_file 存在而視為可用。
func TestCheckKey_NoFallback(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "k")
	if err := os.WriteFile(key, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := config.Server{IdentityFile: key}
	if err := checkKey(s); err != nil {
		t.Errorf("identity_file 應可用: %v", err)
	}
	s.IdentityDPAPI = filepath.Join(dir, "missing.dpapi")
	if err := checkKey(s); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("應回報不存在；得到 %v", err)
	}
}

func TestLoadErrorAdvice(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{,}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, wantInit := range map[string]bool{bad: false, bad + ".missing": true} {
		_, err := config.Load(path)
		if got := strings.Contains(loadErrorAdvice(path, err), "--init"); got != wantInit {
			t.Errorf("%s: 建議 --init = %v，應為 %v", path, got, wantInit)
		}
	}
}
