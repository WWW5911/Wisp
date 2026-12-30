// Package sshrunner 組裝原生 ssh 參數並管理 ssh 子行程。
//
// PoC：443（或 22）直連，尚未套用 WSS ProxyCommand 偽裝（見 ARCHITECTURE.md §3）。
package sshrunner

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"lrssh/internal/config"
)

// selfExe 回傳本程式執行檔路徑，供 WSS ProxyCommand 自我呼叫。可於測試覆寫。
var selfExe = func() string {
	p, err := os.Executable()
	if err != nil {
		return "lrssh"
	}
	return p
}

// BuildArgs 依設定組出 ssh 參數（不含程式本身路徑）。
func BuildArgs(c *config.Config) []string {
	bind := "localhost"
	if c.Server.GatewayPorts {
		bind = "0.0.0.0"
	}

	args := []string{
		"-N", // 只轉發，不開 shell
		"-T", // 不要 pty
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "IdentitiesOnly=yes",
		"-o", "BatchMode=yes",
		"-p", fmt.Sprintf("%d", c.Server.Port),
	}
	if c.Server.KnownHostsFile != "" {
		args = append(args, "-o", "UserKnownHostsFile="+c.Server.KnownHostsFile)
	}
	if c.Server.IdentityFile != "" {
		args = append(args, "-i", c.Server.IdentityFile)
	}
	if c.Server.WSSURL != "" {
		// 以本程式作為 ProxyCommand，把連線走 WSS 偽裝成 HTTPS。
		// exe 路徑以雙引號包裹，容忍路徑含空白（OpenSSH 會自行解析引號）。
		proxy := fmt.Sprintf(`ProxyCommand="%s" --wstunnel %s`, selfExe(), c.Server.WSSURL)
		if c.Server.WSSInsecure {
			proxy += " --insecure"
		}
		args = append(args, "-o", proxy)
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
	cmd := exec.CommandContext(ctx, c.SSHPath, BuildArgs(c)...)
	hideWindow(cmd) // 背景/GUI 模式下不要閃主控台視窗
	return cmd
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
