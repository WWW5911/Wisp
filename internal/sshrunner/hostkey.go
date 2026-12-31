package sshrunner

import (
	"bytes"
	"context"
	"errors"
	"lrssh/internal/i18n"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/proc"
)

// HostKey 為 Mac 出示、但尚未被信任的身分。
type HostKey struct {
	Name        string // known_hosts 中的主機名
	Line        []byte // known_hosts 內容
	Fingerprint string // SHA256:…
}

// ErrNoHostKey 表示沒有取得 host key；原因見 ScanHostKey 回傳的 output。
var ErrNoHostKey = i18n.Errorf("沒有取得 Mac 的身分")

// ScanHostKey 向 Mac 取得 host key，但只放在暫存檔，不寫入正式的 known_hosts。
// 必須由使用者核對後再呼叫 TrustHostKey。output 為 ssh 原文，供判讀失敗原因。
func ScanHostKey(ctx context.Context, c *config.Config) (hk HostKey, output string, err error) {
	dir, err := os.MkdirTemp("", "lrssh-scan-")
	if err != nil {
		return hk, "", err
	}
	defer os.RemoveAll(dir)

	cp := *c
	cp.Server.KnownHostsFile = filepath.Join(dir, "known_hosts")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, cleanup, err := prepare(ctx, &cp, "accept-new")
	if err != nil {
		return hk, "", err
	}
	defer cleanup()
	var out bytes.Buffer
	cmd.Stderr = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return hk, "", err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()

	// host key 在認證之前就會寫下；一拿到就結束，不必等 ssh 逾時。
	for exited := false; ; {
		if b, e := os.ReadFile(cp.Server.KnownHostsFile); e == nil && bytes.HasSuffix(b, []byte("\n")) {
			hk.Line = b
			break
		}
		if exited {
			break
		}
		select {
		case <-done:
			exited = true // 再讀一次檔案後離開
		case <-time.After(80 * time.Millisecond):
		}
	}
	cancel()
	<-done
	output = out.String()
	if hk.Line == nil {
		return hk, output, ErrNoHostKey
	}

	hk.Name = c.Server.KnownHostsName()
	fp, err := proc.Command(c.SSHKeygenPath(), "-lf", cp.Server.KnownHostsFile).Output()
	if err != nil {
		return hk, output, err
	}
	for _, f := range strings.Fields(string(fp)) {
		if strings.HasPrefix(f, "SHA256:") {
			hk.Fingerprint = f
			return hk, output, nil
		}
	}
	return hk, output, ErrNoHostKey
}

// TrustHostKey 把已核對的 host key 寫入 known_hosts，取代同一主機的舊記錄。
func TrustHostKey(c *config.Config, hk HostKey) error {
	path := c.Server.KnownHostsFile
	if path == "" {
		return i18n.Errorf("設定未指定 known_hosts_file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if HostPinned(c) {
		if err := proc.Command(c.SSHKeygenPath(), "-R", hk.Name, "-f", path).Run(); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(hk.Line)
	return errors.Join(err, f.Close())
}

// HostPinned 回報 known_hosts 是否已有此主機的 host key。
func HostPinned(c *config.Config) bool {
	return c.Server.KnownHostsFile != "" && proc.Command(c.SSHKeygenPath(),
		"-F", c.Server.KnownHostsName(), "-f", c.Server.KnownHostsFile).Run() == nil
}
