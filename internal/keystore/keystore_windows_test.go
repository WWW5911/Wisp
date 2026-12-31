//go:build windows

package keystore

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDPAPIRoundTrip(t *testing.T) {
	secret := []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----\n")
	enc, err := protect(secret)
	if err != nil {
		t.Fatalf("protect: %v", err)
	}
	if bytes.Contains(enc, secret) {
		t.Fatal("加密後不應含明文")
	}
	dec, err := unprotect(enc)
	if err != nil {
		t.Fatalf("unprotect: %v", err)
	}
	if !bytes.Equal(dec, secret) {
		t.Fatal("round-trip 內容不符")
	}
}

func TestSaveLoadEncrypted(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "key.dpapi")
	secret := []byte("super-secret-key-bytes")
	if err := SaveEncrypted(p, secret); err != nil {
		t.Fatalf("SaveEncrypted: %v", err)
	}
	raw, _ := os.ReadFile(p)
	if bytes.Contains(raw, secret) {
		t.Fatal("磁碟上不應有明文")
	}
	got, err := LoadDecrypted(p)
	if err != nil {
		t.Fatalf("LoadDecrypted: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatal("載入內容不符")
	}
}

func TestGenerateEd25519(t *testing.T) {
	kg := `C:\Windows\System32\OpenSSH\ssh-keygen.exe`
	if _, err := os.Stat(kg); err != nil {
		t.Skip("ssh-keygen 不存在，略過")
	}
	priv, pub, err := GenerateEd25519(kg, "lrssh-test")
	if err != nil {
		t.Fatalf("GenerateEd25519: %v", err)
	}
	if !strings.Contains(string(priv), "OPENSSH PRIVATE KEY") {
		t.Fatalf("私鑰格式異常: %.40s", priv)
	}
	if !strings.HasPrefix(string(pub), "ssh-ed25519 ") {
		t.Fatalf("公鑰格式異常: %.40s", pub)
	}
	line := AuthorizedKeysLine(pub)
	if !strings.HasPrefix(line, `restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false" ssh-ed25519 `) {
		t.Fatalf("authorized_keys 行異常: %s", line)
	}
}
