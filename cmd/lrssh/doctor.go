package main

import (
	"errors"
	"fmt"
	"io/fs"
	"lrssh/internal/i18n"
	"os"
	"strings"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
	"lrssh/internal/schedule"
	"lrssh/internal/sshrunner"
)

func mark(ok bool) string {
	if ok {
		return "[✓]"
	}
	return "[ ]"
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// doctorState 為診斷結果；下一步建議僅依此決定。
type doctorState struct {
	cfgPath    string
	server     config.Server
	unedited   []string // 仍為範例佔位值的欄位
	keyErr     error    // nil 表示私鑰可用；fs.ErrNotExist 表示檔案不存在
	defaultKey bool     // 預設位置已有 DPAPI 金鑰（可能尚未寫入設定）
	pinned     bool
	autostart  bool // 有自啟項目會以此設定啟動
	staleAuto  bool // 有自啟項目，但指向其他設定或不存在的執行檔
}

// checkKey 依 sshrunner 的實際規則檢查私鑰：設定了 identity_dpapi 就只用它，不會退回 identity_file。
func checkKey(s config.Server) error {
	if s.IdentityDPAPI != "" {
		_, err := keystore.LoadDecrypted(s.IdentityDPAPI)
		return err
	}
	if s.IdentityFile == "" {
		return fs.ErrNotExist
	}
	_, err := os.Stat(s.IdentityFile)
	return err
}

// runDoctor 檢查目前設定/金鑰/pin/自啟狀態，並印出下一步。
func runDoctor(cfgPath string) {
	fmt.Print(i18n.Sprintf("lrssh 診斷（設定檔：%s）\n\n", cfgPath))

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Print(i18n.Sprintf("%s 設定檔\n    ✗ %v\n\n下一步：%s\n", mark(false), err, loadErrorAdvice(cfgPath, err)))
		return
	}
	transport := i18n.T("直連") + " " + cfg.Server.Host
	if cfg.Server.WSSURL != "" {
		transport = "WSS " + cfg.Server.WSSURL
	}
	fmt.Print(i18n.Sprintf("%s 設定檔（傳輸：%s）\n", mark(true), transport))

	st := doctorState{
		cfgPath:    cfgPath,
		server:     cfg.Server,
		unedited:   cfg.Server.UneditedFields(),
		keyErr:     checkKey(cfg.Server),
		defaultKey: fileExists(config.ResolvePath(cfgPath, config.DefaultIdentityDPAPI)),
		pinned:     sshrunner.HostPinned(cfg),
	}
	reg, task, _ := schedule.AutostartEntries()
	st.autostart = reg.Launches(cfgPath) || task.Launches(cfgPath)
	st.staleAuto = !st.autostart && (reg != nil || task != nil)

	fmt.Print(i18n.Sprintf("%s 伺服器資訊已填寫（%s@%s）\n", mark(len(st.unedited) == 0), cfg.Server.User, cfg.Server.Host))
	fmt.Print(i18n.Sprintf("%s 私鑰存在且可用\n", mark(st.keyErr == nil)))
	if st.keyErr != nil && !errors.Is(st.keyErr, fs.ErrNotExist) {
		fmt.Printf("    ✗ %v\n", st.keyErr)
	}
	fmt.Print(i18n.Sprintf("%s B 的 host key 已記錄（pin）\n", mark(st.pinned)))
	fmt.Print(i18n.Sprintf("%s 登入自啟（registry=%v, task=%v）\n", mark(st.autostart), reg != nil, task != nil))
	if st.staleAuto {
		fmt.Print(i18n.Sprintf("    ✗ 已註冊的項目指向其他設定檔，或其執行檔已不存在\n"))
	}

	fmt.Print(i18n.Sprintf("\n下一步：\n%s", nextSteps(st)))
}

func loadErrorAdvice(cfgPath string, err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return i18n.Sprintf("執行  lrssh --init -config \"%s\"  後編輯它。", cfgPath)
	}
	return i18n.Sprintf("依上述訊息修正 %s 後，再執行一次 --doctor。", cfgPath)
}

// nextSteps 依診斷結果回傳下一步建議。
func nextSteps(st doctorState) string {
	var b strings.Builder
	p := func(format string, a ...any) { b.WriteString(i18n.Sprintf(format, a...) + "\n") }
	cfgArg := fmt.Sprintf(`-config "%s"`, st.cfgPath)
	dpapi := st.server.IdentityDPAPI

	switch {
	case len(st.unedited) > 0:
		p("  1) 編輯 %s，把 %s 改成 B 端的實際值。", st.cfgPath, strings.Join(st.unedited, ", "))
		p("     （不走 WSS 時，將 server.wss_url 留空。）")

	case errors.Is(st.keyErr, fs.ErrNotExist) && dpapi == "" && st.defaultKey:
		p("  1) 金鑰已產生但設定檔未指定。編輯 %s，在 server 加入：", st.cfgPath)
		p("     \"identity_dpapi\": %q", config.DefaultIdentityDPAPI)

	case errors.Is(st.keyErr, fs.ErrNotExist):
		p("  1) 產生金鑰：   lrssh --keygen %s", cfgArg)
		p("     再把印出的 authorized_keys 行貼到 B 端對應帳號。")
		if dpapi == "" {
			p("  2) 編輯 %s，在 server 加入： \"identity_dpapi\": %q", st.cfgPath, config.DefaultIdentityDPAPI)
			if st.server.IdentityFile != "" {
				p("     （若要沿用自己的金鑰，改把它放到 %s 即可。）", st.server.IdentityFile)
			}
		}

	case st.keyErr != nil && dpapi != "":
		p("  1) 私鑰無法解密（DPAPI 綁定原本的 Windows 使用者與電腦）。先移走或改名：")
		p("     %s", dpapi)
		p("  2) 重新產生：   lrssh --keygen %s", cfgArg)
		p("     再把 B 端 authorized_keys 的舊行換成新印出的那一行。")

	case st.keyErr != nil:
		p("  1) 確認私鑰可讀取： %s", st.server.IdentityFile)

	case st.server.KnownHostsFile == "":
		p("  1) 編輯 %s，在 server 加入： \"known_hosts_file\": \"./keys/known_hosts\"", st.cfgPath)

	case !st.pinned:
		if line := authLine(st.server); line != "" {
			p("  （B 端 authorized_keys 行：）\n  %s", line)
		}
		p("  1) 確認 B 端 wsserver/sshd 已啟動、憑證就緒。")
		p("  2) 記錄 host key： lrssh --pin-host %s", cfgArg)

	case !st.autostart:
		p("  1) 前景試跑：     lrssh --daemon %s   （應看到 state -> CONNECTED）", cfgArg)
		p("  2) 設定登入自啟： Wisp --install --tray %s", cfgArg)

	default:
		p("  一切就緒。啟動： Wisp --tray %s", cfgArg)
	}
	return b.String()
}

func authLine(s config.Server) string {
	keyPath := s.IdentityFile
	if s.IdentityDPAPI != "" {
		keyPath = strings.TrimSuffix(s.IdentityDPAPI, ".dpapi")
	}
	pub, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		return ""
	}
	return keystore.AuthorizedKeysLine(pub)
}
