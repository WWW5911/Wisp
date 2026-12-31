// Package sshrunner 組裝原生 ssh 參數並管理 ssh 子行程。
//
// PoC：443（或 22）直連，尚未套用 WSS ProxyCommand 偽裝（見 ARCHITECTURE.md §3）。
package sshrunner

import (
	"context"
	"fmt"
	"lrssh/internal/i18n"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
	"lrssh/internal/proc"
)

// selfExe 回傳本程式執行檔路徑，供 WSS ProxyCommand 自我呼叫。可於測試覆寫。
var selfExe = func() string {
	p, err := os.Executable()
	if err != nil {
		return "lrssh"
	}
	return p
}

// pathOption 組出值為單一字面路徑的 ssh 選項。
// 不加引號時 OpenSSH 會以空白切成多個檔案；% 則會被當成 token 展開，需寫成 %%。
// （不用 -i：它會先以未展開的字串檢查檔案是否存在，無法搭配 %% 轉義。）
func pathOption(name, path string) string {
	p := filepath.ToSlash(path) // 引號內的反斜線是轉義字元，Windows 路徑改用 /
	p = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(p)
	return fmt.Sprintf(`%s="%s"`, name, p)
}

// BuildArgs 依設定組出 ssh 參數（host key 嚴格比對）。
func BuildArgs(c *config.Config) []string { return buildArgsMode(c, "yes") }

// buildArgsMode 允許指定 StrictHostKeyChecking 模式（yes / accept-new）。
func buildArgsMode(c *config.Config, hostKeyMode string) []string {
	bind := "localhost"
	if c.Server.GatewayPorts {
		bind = "0.0.0.0"
	}

	args := []string{
		"-v", // 連線進度與失敗原因由 stderr 判讀（見 supervisor/diagnose.go）
		"-N", // 只轉發，不開 shell
		"-T", // 不要 pty
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		"-o", "StrictHostKeyChecking=" + hostKeyMode,
		"-o", "IdentitiesOnly=yes",
		"-o", "BatchMode=yes",
		"-p", fmt.Sprintf("%d", c.Server.Port),
	}
	if c.Server.KnownHostsFile != "" {
		args = append(args, "-o", pathOption("UserKnownHostsFile", c.Server.KnownHostsFile))
	}
	if c.Server.IdentityFile != "" {
		args = append(args, "-o", pathOption("IdentityFile", c.Server.IdentityFile))
	}
	if c.Server.WSSURL != "" {
		// 以本程式作為 ProxyCommand，把連線走 WSS 偽裝成 HTTPS。
		// exe 路徑以雙引號包裹，容忍路徑含空白（OpenSSH 會自行解析引號）。
		// --insecure 必須放在網址之前：flag 套件遇到第一個位置參數就停止解析。
		insecure := ""
		if c.Server.WSSInsecure {
			insecure = "--insecure "
		}
		args = append(args, "-o",
			fmt.Sprintf(`ProxyCommand="%s" --wstunnel %s%s`, selfExe(), insecure, c.Server.WSSURL))
	}
	for _, f := range c.Forwards {
		// -R [bind:]remote:localhost:local
		args = append(args, "-R",
			fmt.Sprintf("%s:%d:%s:%d", bind, f.Remote, f.LocalHost, f.Local))
	}
	args = append(args, fmt.Sprintf("%s@%s", c.Server.User, c.Server.Host))
	return args
}

// Command 建立 ssh 子行程（尚未啟動）。stderr/stdout 交由呼叫端處理。
func Command(ctx context.Context, c *config.Config) *exec.Cmd {
	return command(ctx, c, "yes")
}

func command(ctx context.Context, c *config.Config, hostKeyMode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.SSHPath, buildArgsMode(c, hostKeyMode)...)
	proc.Hide(cmd) // 背景/GUI 模式下不要閃主控台視窗
	return cmd
}

// Prepare 建立 ssh 子行程（host key 嚴格比對），DPAPI 金鑰會先解密到暫存檔。
// 回傳的 cleanup 必須於行程結束後呼叫，以刪除暫存私鑰。
func Prepare(ctx context.Context, c *config.Config) (*exec.Cmd, func(), error) {
	return prepare(ctx, c, "yes")
}

// PreparePin 同 Prepare，但以 accept-new 記錄尚未 pin 的 host key（首次 pinning 用）。
func PreparePin(ctx context.Context, c *config.Config) (*exec.Cmd, func(), error) {
	return prepare(ctx, c, "accept-new")
}

const tempKeyPrefix = "lrssh-key-p"

// SweepTempKeys 刪除先前被強制結束的實例留下的暫存私鑰。
// 檔名帶有行程編號，只刪該行程已不存在的。
func SweepTempKeys() {
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), tempKeyPrefix+"*"))
	for _, f := range files {
		var pid int
		if _, err := fmt.Sscanf(filepath.Base(f), tempKeyPrefix+"%d-", &pid); err == nil && !proc.Alive(pid) {
			_ = os.Remove(f)
		}
	}
}

func prepare(ctx context.Context, c *config.Config, hostKeyMode string) (cmd *exec.Cmd, cleanup func(), err error) {
	cleanup = func() {}
	eff := c

	if c.Server.IdentityDPAPI != "" {
		plain, derr := keystore.LoadDecrypted(c.Server.IdentityDPAPI)
		if derr != nil {
			return nil, cleanup, i18n.Errorf("解密私鑰失敗: %w", derr)
		}
		f, ferr := os.CreateTemp("", fmt.Sprintf("%s%d-", tempKeyPrefix, os.Getpid()))
		if ferr != nil {
			return nil, cleanup, ferr
		}
		name := f.Name()
		if _, werr := f.Write(plain); werr != nil {
			f.Close()
			os.Remove(name)
			return nil, cleanup, werr
		}
		f.Close()
		cleanup = func() { os.Remove(name) }

		cp := *c // 淺層複製：僅覆寫 IdentityFile 指向暫存私鑰
		cp.Server.IdentityFile = name
		eff = &cp
	}

	return command(ctx, eff, hostKeyMode), cleanup, nil
}

// Describe 回傳可讀的命令字串（供日誌/除錯）。
func Describe(c *config.Config) string {
	return c.SSHPath + " " + joinArgs(BuildArgs(c))
}

func joinArgs(a []string) string {
	s := ""
	for i, x := range a {
		if i > 0 {
			s += " "
		}
		s += x
	}
	return s
}
