package webui

import (
	"fmt"
	"net/http"
	"os/user"
	"strings"

	"lrssh/internal/config"
	"lrssh/internal/i18n"
	"lrssh/internal/keystore"
)

const (
	windowsSSHD = "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0\n" +
		"Set-Service sshd -StartupType Automatic\n" +
		"Start-Service sshd"
	linuxSSHD = "if command -v apt-get >/dev/null; then sudo apt-get install -y openssh-server; else sudo dnf install -y openssh-server; fi\n" +
		"sudo systemctl enable --now ssh 2>/dev/null || sudo systemctl enable --now sshd"
)

// handleGuide 依目前設定產生要在兩台電腦上執行的指令。
func (s *Server) handleGuide(w http.ResponseWriter, r *http.Request) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	pub, err := s.ensureKey()
	if err != nil {
		s.failKey(w, err)
		return
	}
	name := i18n.T("Windows帳號")
	if u, err := user.Current(); err == nil {
		name = u.Username[strings.LastIndex(u.Username, `\`)+1:]
	}
	ours := c.Server.IdentityDPAPI != ""
	g := map[string]any{
		"ok":          true,
		"command":     unixCommand(c.Server.User, pub, ours),
		"install":     "sudo bash setup-macos.sh",
		"sshd":        "",
		"fingerprint": unixFingerprint(),
		"windows":     windowsSSHD,
		"firewall":    "Disable-NetFirewallRule -Name OpenSSH-Server-In-TCP",
		"winUser":     name,
		"port":        c.Forwards[0].Remote,
		"sftp":        fmt.Sprintf("sftp -P %d %s@localhost", c.Forwards[0].Remote, shQuote(name)),
	}
	switch c.Server.OS {
	case config.Linux:
		g["install"], g["sshd"] = "sudo bash setup-linux.sh", linuxSSHD
	case config.Windows:
		g["command"] = windowsCommand(c.Server.User, pub, ours)
		g["install"] = `powershell -ExecutionPolicy Bypass -File .\setup-windows.ps1`
		g["sshd"], g["fingerprint"] = windowsSSHD, windowsFingerprint()
		// 單引號在 cmd 裡不是引號；整個目的地一起包，PowerShell 才不會拆成兩個參數。
		g["sftp"] = fmt.Sprintf(`sftp -P %d "%s@localhost"`, c.Forwards[0].Remote, name)
	}
	writeJSON(w, g)
}

func sshdOff() string { return i18n.T("SSH 還沒開。請先打開它，再貼一次。") }
func wrongUser(u string) string {
	return i18n.Sprintf("這不是 %s 的帳號，請先切換到 %s 再貼一次。", u, u)
}

// unixFingerprint 印出對方自己的指紋。用 ssh-keyscan 連自己而非直接讀檔：
// 全新的 Mac 在第一次有人連入時才會產生 host key，而且這樣順便驗證 SSH 真的開了。
func unixFingerprint() string {
	return "ssh-keyscan -T 15 -t ed25519 localhost 2>/dev/null | ssh-keygen -lf - 2>/dev/null || echo " + shQuote(sshdOff())
}

// windowsFingerprint 同上；一般使用者讀不到 host key 檔案，所以也只能連自己。
func windowsFingerprint() string {
	return "$k = ssh-keyscan -T 15 -t ed25519 localhost 2>$null; if ($k) { $k | ssh-keygen -lf - } else { " + psQuote(sshdOff()) + " }"
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// keyBody 取出公鑰本體，用來找出同一把鑰匙的舊行。
func keyBody(pub []byte) string {
	body := strings.TrimSpace(string(pub))
	if f := strings.Fields(body); len(f) >= 2 {
		return f[1]
	}
	return body
}

// unixCommand 產生可整段貼上的指令：記住這台電腦的鑰匙，並印出對方的指紋。不需要 sudo。
//   - 包在 if 裡，shell 會先讀完整段才執行；不放註解，因為互動式 zsh 不認得 #。
//   - 先移除同一把鑰匙的舊行：sshd 只看第一個符合的，舊的寬鬆限制會蓋過新的。
//   - ours 為 false 代表使用者自備的鑰匙，可能另有用途，只在沒有時加入。
func unixCommand(name string, pub []byte, ours bool) string {
	line, body := keystore.AuthorizedKeysLine(pub), keyBody(pub)
	var write string
	if ours {
		write = "  cp ~/.ssh/authorized_keys ~/.ssh/authorized_keys.bak\n" +
			"  grep -vF " + shQuote(body) + " ~/.ssh/authorized_keys.bak > ~/.ssh/authorized_keys\n" +
			"  printf '%s\\n' " + shQuote(line) + " >> ~/.ssh/authorized_keys\n"
	} else {
		write = "  grep -qF " + shQuote(body) + " ~/.ssh/authorized_keys || printf '\\n%s\\n' " + shQuote(line) + " >> ~/.ssh/authorized_keys\n"
	}
	return "if [ \"$(whoami)\" = " + shQuote(name) + " ]; then\n" +
		"  mkdir -p ~/.ssh && touch ~/.ssh/authorized_keys\n" + write +
		"  chmod 700 ~/.ssh && chmod 600 ~/.ssh/authorized_keys\n" +
		"  " + unixFingerprint() + "\n" +
		"else echo " + shQuote(wrongUser(name)) + "\nfi"
}

// windowsCommand 為 unixCommand 的 PowerShell 版。
//   - 系統管理員的授權檔在 ProgramData，且 sshd 只接受僅限管理員與 SYSTEM 可寫的檔案。
//   - 用 .NET 讀寫以固定 UTF-8（無 BOM）；PowerShell 5.1 的 Set-Content 會寫成別的編碼。
//   - 群組以 SID 判斷，名稱會隨系統語言改變。
func windowsCommand(name string, pub []byte, ours bool) string {
	line, body := keystore.AuthorizedKeysLine(pub), keyBody(pub)
	merge := "  $new = @($old | Where-Object { -not $_.Contains(" + psQuote(body) + ") }) + " + psQuote(line) + "\n"
	if !ours {
		merge = "  $new = $old; if (-not ($old -join ' ').Contains(" + psQuote(body) + ")) { $new += " + psQuote(line) + " }\n"
	}
	return "& {\n" +
		"  if ($env:USERNAME -ne " + psQuote(name) + ") { " + psQuote(wrongUser(name)) + "; return }\n" +
		"  $f = \"$HOME\\.ssh\\authorized_keys\"\n" +
		"  $admin = [bool]((& \"$env:SystemRoot\\System32\\whoami.exe\" /groups) -match 'S-1-5-32-544')\n" +
		"  if ($admin) {\n" +
		"    $me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()\n" +
		"    if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { " + psQuote(i18n.T("請改用「系統管理員」開啟 PowerShell，再貼一次。")) + "; return }\n" +
		"    $f = \"$env:ProgramData\\ssh\\administrators_authorized_keys\"\n" +
		"  }\n" +
		"  New-Item -ItemType Directory -Force (Split-Path $f) | Out-Null\n" +
		"  $old = @()\n" +
		"  if (Test-Path $f) { Copy-Item $f \"$f.bak\" -Force; $old = @([IO.File]::ReadAllLines($f)) }\n" +
		merge +
		"  [IO.File]::WriteAllLines($f, [string[]]$new)\n" +
		"  if ($admin) { icacls $f /inheritance:r /grant '*S-1-5-32-544:F' '*S-1-5-18:F' | Out-Null }\n" +
		"  " + windowsFingerprint() + "\n" +
		"}"
}
