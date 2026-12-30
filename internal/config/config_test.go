package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	abs := filepath.Join(dir, "abs")
	for in, want := range map[string]string{
		"":                  "",
		"none":              "none",
		"/dev/null":         "/dev/null",
		abs:                 abs,
		"./keys/k":          filepath.Join(dir, "keys", "k"),
		"~/.ssh/id_ed25519": filepath.Join(home, ".ssh", "id_ed25519"),
		"%d/.ssh/id":        filepath.Join(home, ".ssh", "id"),
		"~backup/k":         filepath.Join(dir, "~backup", "k"),
	} {
		if got := ResolvePath(filepath.Join(dir, "lrssh.json"), in); got != want {
			t.Errorf("ResolvePath(%q) = %q，應為 %q", in, got, want)
		}
	}
}

func TestSampleIsUnedited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lrssh.json")
	if err := os.WriteFile(path, Sample(), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Server.UneditedFields(); len(got) != 3 {
		t.Errorf("範例設定應有 3 個未編輯欄位；得到 %v", got)
	}
	// tunnel 是 server/README.md 建議的帳號，必須視為有效。
	s := Server{User: "tunnel", Host: "real.host"}
	if got := s.UneditedFields(); len(got) != 0 {
		t.Errorf("不應有未編輯欄位；得到 %v", got)
	}
}

func TestKnownHostsName(t *testing.T) {
	if got := (Server{Host: "h", Port: 22}).KnownHostsName(); got != "h" {
		t.Error(got)
	}
	if got := (Server{Host: "h", Port: 443}).KnownHostsName(); got != "[h]:443" {
		t.Error(got)
	}
}
