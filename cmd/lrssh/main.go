// Command lrssh：反向 SSH 通道工具。
//
// 子命令：
//
//	lrssh --init [-config path]                 產生範例設定檔
//	lrssh --daemon [-config path]               A 端：啟動守護（含 WSS 偽裝、重連、閒置關閉）
//	lrssh --wstunnel <wss-url> [--insecure]     A 端：ssh ProxyCommand 用的 WSS 轉接
//	lrssh --wsserver [flags]                    B 端：WebSocket -> sshd 橋接
//	lrssh --install [-config path]              A 端：註冊登入自啟（Task Scheduler）
//	lrssh --uninstall                           A 端：移除登入自啟
//	lrssh --status                              A 端：查詢自啟是否已註冊
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"lrssh/internal/i18n"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/gui"
	"lrssh/internal/keystore"
	"lrssh/internal/logbuf"
	"lrssh/internal/manager"
	"lrssh/internal/proc"
	"lrssh/internal/schedule"
	"lrssh/internal/singleton"
	"lrssh/internal/sshrunner"
	"lrssh/internal/supervisor"
	"lrssh/internal/transport"
	"lrssh/internal/webui"
)

// version 於建置時以 -ldflags "-X main.version=..." 注入；本機建置為 dev。
var version = "dev"

func main() {
	var (
		cfgPath  = flag.String("config", "lrssh.json", i18n.T("設定檔路徑"))
		showVer  = flag.Bool("version", false, i18n.T("印出版本後結束"))
		daemon   = flag.Bool("daemon", false, i18n.T("A 端：啟動守護行程（無頭）"))
		tray     = flag.Bool("tray", false, i18n.T("A 端：啟動後先縮在系統匣（登入自啟用；還沒設定完仍會打開畫面）"))
		guiMode  = flag.Bool("gui", false, i18n.T("A 端：啟動並打開畫面，可縮到系統匣"))
		doInit   = flag.Bool("init", false, i18n.T("產生範例設定檔後結束"))
		keygen   = flag.Bool("keygen", false, i18n.T("產生 ed25519 金鑰（DPAPI 加密存放）並印出 B 端 authorized_keys 行"))
		pinHost  = flag.Bool("pin-host", false, i18n.T("首次連線以 accept-new 記錄 B 的 host key 並印出指紋"))
		doctor   = flag.Bool("doctor", false, i18n.T("診斷目前設定狀態並列出接下來該做的步驟"))
		wstunnel = flag.Bool("wstunnel", false, i18n.T("A 端：作為 ssh ProxyCommand 的 WSS 轉接"))
		insecure = flag.Bool("insecure", false, i18n.T("WSS 略過 TLS 憑證驗證（僅測試）"))

		install   = flag.Bool("install", false, i18n.T("A 端：註冊登入自啟"))
		uninstall = flag.Bool("uninstall", false, i18n.T("A 端：移除登入自啟"))
		status    = flag.Bool("status", false, i18n.T("A 端：查詢自啟狀態"))
		method    = flag.String("method", "registry", i18n.T("自啟方式: registry(免 admin,預設) 或 task(Task Scheduler)"))

		wsserver = flag.Bool("wsserver", false, i18n.T("B 端：啟動 WebSocket -> sshd 橋接"))
		listen   = flag.String("listen", ":8022", i18n.T("wsserver 監聽位址"))
		target   = flag.String("target", "127.0.0.1:22", i18n.T("wsserver 後端 sshd 位址"))
		path     = flag.String("path", "/tunnel", i18n.T("wsserver WebSocket 路徑"))
		tlsCert  = flag.String("tls-cert", "", i18n.T("wsserver TLS 憑證（留空則走明文，置於 Caddy 後）"))
		tlsKey   = flag.String("tls-key", "", i18n.T("wsserver TLS 私鑰"))
	)
	flag.Parse()

	logs := logbuf.New(1000, os.Stderr)
	logger := log.New(logs, "", log.LstdFlags)

	switch {
	case *showVer:
		fmt.Printf("lrssh %s\n", version)
	case *doInit:
		runInit(*cfgPath, logger)
	case *keygen:
		runKeygen(*cfgPath, logger)
	case *pinHost:
		runPinHost(*cfgPath, logger)
	case *doctor:
		runDoctor(*cfgPath)
	case *install:
		mode := "--daemon"
		if *tray {
			mode = "--tray"
		}
		runInstall(*cfgPath, *method, mode, logger)
	case *uninstall:
		runUninstall(logger)
	case *status:
		runStatus(logger)
	case *wstunnel:
		runWSTunnel(flag.Arg(0), *insecure, logger)
	case *wsserver:
		runWSServer(*listen, *target, *path, *tlsCert, *tlsKey, logger)
	case *daemon:
		runDaemon(*cfgPath, logger)
	case *tray, *guiMode:
		runTray(*cfgPath, !*guiMode, logger, logs) // --tray 供登入自啟：不主動彈出視窗
	case doubleClicked():
		// 從檔案總管雙擊：直接打開畫面。
		if exe, err := os.Executable(); err == nil {
			*cfgPath = defaultConfig(filepath.Dir(exe), stateDir())
		}
		runTray(*cfgPath, false, logger, logs)
	default:
		runGuide()
	}
}

func runGuide() {
	fmt.Print(i18n.T(`lrssh — 反向 SSH 通道工具

常用命令（A 端，這台無固定 IP 的機器）：
  lrssh --init            產生設定檔 lrssh.json
  lrssh --keygen          產生金鑰（DPAPI 加密）並印出 B 端 authorized_keys 行
  lrssh --pin-host        首次記錄 B 的 host key 指紋
  lrssh --daemon          啟動無頭守護
  Wisp --gui              啟動並打開畫面，可縮到系統匣
  lrssh --install --tray  登入自啟
  lrssh --status          查詢自啟狀態
  lrssh --doctor          ★ 診斷目前狀態並告訴你下一步該做什麼

B 端（從外面連得到的那台）：見 server/README-macos.md（macOS）、server/README-windows.md（Windows）或 server/README.md（Linux）。

不想用命令列？雙擊 Wisp.exe，跟著畫面走即可。
先跑： lrssh --doctor   它會依你目前的進度指路。
`))
}

func runInit(path string, logger *log.Logger) {
	if _, err := os.Stat(path); err == nil {
		logger.Fatal(i18n.Sprintf("設定檔已存在，拒絕覆寫: %s", path))
	}
	if err := os.WriteFile(path, config.Sample(), 0o600); err != nil {
		logger.Fatal(i18n.Sprintf("寫入範例設定失敗: %v", err))
	}
	fmt.Print(i18n.Sprintf("已產生範例設定: %s\n請編輯後執行: lrssh --doctor -config \"%s\"\n", path, path))
}

// prepare 載入設定、組出排程與 supervisor（daemon 與 tray 共用）。
func prepare(path string, logger *log.Logger) (*config.Config, schedule.Schedule, *supervisor.Supervisor) {
	cfg, err := config.Load(path)
	if err != nil {
		logger.Fatal(i18n.Sprintf("設定載入失敗: %v", err))
	}
	tmode := i18n.T("443/22 直連")
	if cfg.Server.WSSURL != "" {
		tmode = "WSS(" + cfg.Server.WSSURL + ")"
	}
	logger.Print(i18n.Sprintf("目標 %s@%s，傳輸 %s，轉發 %d 條",
		cfg.Server.User, cfg.Server.Host, tmode, len(cfg.Forwards)))

	var sched schedule.Schedule
	if cfg.Schedule.OpenCron != "" {
		s, err := schedule.ParseCron(cfg.Schedule.OpenCron)
		if err != nil {
			logger.Fatal(i18n.Sprintf("排程式 %q 解析失敗: %v", cfg.Schedule.OpenCron, err))
		}
		sched = s
		logger.Print(i18n.Sprintf("排程已啟用: %q", cfg.Schedule.OpenCron))
	}
	return cfg, sched, supervisor.New(cfg, logger, nil)
}

func runKeygen(cfgPath string, logger *log.Logger) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Fatal(i18n.Sprintf("設定載入失敗（請先 lrssh --init）: %v", err))
	}
	dest := cfg.Server.IdentityDPAPI
	if dest == "" {
		dest = config.ResolvePath(cfgPath, config.DefaultIdentityDPAPI)
	}
	if _, err := os.Stat(dest); err == nil {
		logger.Fatal(i18n.Sprintf("金鑰已存在，拒絕覆寫: %s", dest))
	}

	comment := fmt.Sprintf("lrssh %s@%s", cfg.Server.User, cfg.Server.Host)
	priv, pub, err := keystore.GenerateEd25519(cfg.SSHKeygenPath(), comment)
	if err != nil {
		logger.Fatal(i18n.Sprintf("產生金鑰失敗: %v", err))
	}
	if err := keystore.SaveEncrypted(dest, priv); err != nil {
		logger.Fatal(i18n.Sprintf("加密存放私鑰失敗: %v", err))
	}

	pubPath := strings.TrimSuffix(dest, ".dpapi") + ".pub"
	if err := os.WriteFile(pubPath, pub, 0o644); err != nil {
		logger.Fatal(i18n.Sprintf("寫入公鑰失敗: %v", err))
	}

	fmt.Print(i18n.Sprintf("已產生金鑰：\n  私鑰(DPAPI 加密): %s\n  公鑰:            %s\n\n", dest, pubPath))
	if cfg.Server.IdentityDPAPI == "" {
		fmt.Print(i18n.Sprintf("★ 設定檔尚未指定此金鑰，請加入： \"identity_dpapi\": %q\n\n", config.DefaultIdentityDPAPI))
	}
	fmt.Print(i18n.Sprintf("在 B 端 %s 的 ~/.ssh/authorized_keys 加入下列一行：\n\n%s\n",
		cfg.Server.User, keystore.AuthorizedKeysLine(pub)))
}

func runPinHost(cfgPath string, logger *log.Logger) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Fatal(i18n.Sprintf("設定載入失敗: %v", err))
	}
	if cfg.Server.KnownHostsFile == "" {
		logger.Fatal(i18n.Sprintf("請先於設定檔設定 server.known_hosts_file"))
	}
	if dir := filepath.Dir(cfg.Server.KnownHostsFile); dir != "" {
		_ = os.MkdirAll(dir, 0o700)
	}

	logger.Print(i18n.Sprintf("連線 %s 以記錄 host key（accept-new，最多等 15s）…", cfg.Server.Host))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd, cleanup, err := sshrunner.PreparePin(ctx, cfg)
	if err != nil {
		logger.Fatal(i18n.Sprintf("準備連線失敗: %v", err))
	}
	defer cleanup()
	_ = cmd.Run() // 認證可能因 B 尚未加入公鑰而失敗，但 host key 於 KEX 階段即已記錄

	kg := cfg.SSHKeygenPath()
	if !sshrunner.HostPinned(cfg) {
		logger.Fatal(i18n.Sprintf("未能記錄 host key（B 是否可連線？傳輸設定是否正確？）"))
	}
	out, _ := proc.Command(kg, "-l", "-F", cfg.Server.KnownHostsName(), "-f", cfg.Server.KnownHostsFile).CombinedOutput()
	fmt.Print(i18n.Sprintf("已記錄 host key 至 %s：\n%s\n請帶外核對上述指紋無誤後，再執行 --daemon（之後將嚴格比對）。\n",
		cfg.Server.KnownHostsFile, strings.TrimSpace(string(out))))
}

// lockSingleton 確保同一設定只有一個實例；已有實例則結束。
func lockSingleton(path string, logger *log.Logger) func() {
	rel, ok, err := singleton.Acquire(absOr(path, logger))
	if err != nil {
		logger.Print(i18n.Sprintf("警告：單一實例檢查失敗，繼續執行: %v", err))
		return func() {}
	}
	if !ok {
		logger.Fatal(i18n.Sprintf("另一個 lrssh 實例已在使用此設定（%s），結束", path))
	}
	return rel
}

func runDaemon(path string, logger *log.Logger) {
	logger.Print(i18n.Sprintf("lrssh daemon 啟動（無頭）"))
	defer lockSingleton(path, logger)()
	_, sched, sup := prepare(path, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	schedule.Loop(ctx, sched, sup, false, logger)
	logger.Print(i18n.Sprintf("已停止 (最終狀態 %s)", sup.State()))
}

// runTray 執行系統匣與管理主控台。quiet 為 true 時，設定完成後不主動打開視窗。
func runTray(path string, quiet bool, logger *log.Logger, logs *logbuf.Buffer) {
	logger.Print(i18n.Sprintf("lrssh tray + 管理主控台 啟動"))
	path = absOr(path, logger)
	urlFile := consoleFile(path)
	rel, first, err := singleton.Acquire(path)
	if err == nil && !first {
		// 已經開著：叫出既有的視窗，而不是默默結束。
		if b, err := os.ReadFile(urlFile); err == nil {
			openConsole(string(b))
			return
		}
		logger.Fatal(i18n.Sprintf("另一個 lrssh 實例已在使用此設定（%s），結束", path))
	}
	if err == nil {
		defer rel()
	}

	_ = os.MkdirAll(stateDir(), 0o700)
	if err := os.WriteFile(filepath.Join(stateDir(), lastConfigFile), []byte(path), 0o600); err != nil {
		logger.Print(i18n.Sprintf("警告：無法記住設定檔位置: %v", err))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mgr := manager.New(path, logger)
	sshrunner.SweepTempKeys()
	if cfg, err := config.Load(path); err != nil {
		quiet = false
		logger.Print(i18n.Sprintf("尚無可用設定（請在管理介面完成設定）: %v", err))
	} else if len(cfg.Server.UneditedFields()) > 0 {
		quiet = false
		logger.Print(i18n.Sprintf("設定仍是範例值，先不連線"))
	} else if err := mgr.Start(false); err != nil {
		logger.Print(i18n.Sprintf("通道啟動失敗（可在管理介面修正設定後重連）: %v", err))
	}

	ui := webui.New(mgr, logs)
	go func() {
		if err := ui.Start(ctx); err != nil && ctx.Err() == nil {
			logger.Print(i18n.Sprintf("管理介面啟動失敗: %v", err))
		}
	}()

	var url string
	for i := 0; i < 100 && url == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		url = ui.URL()
	}
	if url != "" {
		// 供第二次開啟時找回這個視窗；檔案只有目前使用者能讀。
		if err := os.WriteFile(urlFile, []byte(url), 0o600); err == nil {
			defer os.Remove(urlFile)
		}
		logger.Print(i18n.Sprintf("管理主控台已就緒"))
		if !quiet {
			openConsole(url)
		}
	}

	gui.RunTray(ctx, mgr, stop, func() { openConsole(url) })
	mgr.Stop()
	logger.Print(i18n.Sprintf("tray 已退出"))
}

// stateDir 為存放本機狀態（視窗網址、上次的設定檔位置）的資料夾。
func stateDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "Wisp")
}

const lastConfigFile = "last-config"

// defaultConfig 決定雙擊時用哪份設定：程式旁邊的優先，其次是上次用過的；
// 都沒有就在程式旁邊建立新的。
func defaultConfig(exeDir, state string) string {
	beside := filepath.Join(exeDir, "lrssh.json")
	if _, err := os.Stat(beside); err == nil {
		return beside
	}
	if b, err := os.ReadFile(filepath.Join(state, lastConfigFile)); err == nil {
		if last := string(b); filepath.IsAbs(last) {
			if _, err := os.Stat(last); err == nil {
				return last
			}
		}
	}
	return beside
}

// consoleFile 為存放管理主控台網址的檔案，依設定檔區分。
func consoleFile(cfgPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(cfgPath)))
	return filepath.Join(stateDir(), hex.EncodeToString(sum[:8])+".url")
}

// openConsole 以瀏覽器開啟管理主控台；優先用 Edge/Chrome 的 app 視窗模式。
func openConsole(url string) {
	if url == "" {
		return
	}
	switch runtime.GOOS {
	case "windows":
		for _, b := range browsers() {
			if p, err := exec.LookPath(b); err == nil {
				_ = exec.Command(p, "--app="+url, "--window-size=1080,860").Start()
				return
			}
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}

// browsers 列出支援獨立視窗模式的瀏覽器；它們通常不在 PATH，故另列安裝位置。
func browsers() []string {
	out := []string{"msedge", "chrome"}
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
		if d := os.Getenv(env); d != "" {
			out = append(out,
				filepath.Join(d, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(d, `Google\Chrome\Application\chrome.exe`))
		}
	}
	return out
}

func absOr(path string, logger *log.Logger) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		logger.Fatal(i18n.Sprintf("解析路徑失敗: %v", err))
	}
	return abs
}

func runInstall(cfgPath, method, mode string, logger *log.Logger) {
	exe, err := os.Executable()
	if err != nil {
		logger.Fatal(i18n.Sprintf("取得執行檔路徑失敗: %v", err))
	}
	cfgAbs := absOr(cfgPath, logger)
	if _, err := os.Stat(cfgAbs); err != nil {
		logger.Fatal(i18n.Sprintf("設定檔不存在: %s（請先 lrssh --init）", cfgAbs))
	}
	m := schedule.Method(method)
	if m != schedule.MethodRegistry && m != schedule.MethodTask {
		logger.Fatal(i18n.Sprintf("未知的 --method %q（可用: registry, task）", method))
	}
	if err := schedule.InstallAutostart(exe, cfgAbs, m, mode); err != nil {
		logger.Fatal(i18n.Sprintf("註冊自啟失敗: %v", err))
	}
	fmt.Print(i18n.Sprintf("已註冊登入自啟 (方式=%s, 模式=%s)\n  執行檔: %s\n  設定檔: %s\n", m, mode, exe, cfgAbs))
}

func runUninstall(logger *log.Logger) {
	if err := schedule.UninstallAutostart(); err != nil {
		logger.Fatal(i18n.Sprintf("移除自啟失敗: %v", err))
	}
	fmt.Print(i18n.Sprintf("已移除登入自啟（registry 與 task 皆清除）\n"))
}

func runStatus(logger *log.Logger) {
	reg, task, err := schedule.AutostartStatus()
	if err != nil {
		logger.Fatal(i18n.Sprintf("查詢自啟失敗: %v", err))
	}
	fmt.Print(i18n.Sprintf("登入自啟狀態：\n  registry(Run 鍵): %s\n  task(排程器):     %s\n",
		yesNo(reg), yesNo(task)))
}

func yesNo(b bool) string {
	if b {
		return i18n.T("已註冊")
	}
	return i18n.T("未註冊")
}

// runWSTunnel 作為 ssh 的 ProxyCommand：把 stdin/stdout 接到 WSS。
func runWSTunnel(wsURL string, insecure bool, logger *log.Logger) {
	if wsURL == "" {
		logger.Fatal(i18n.T("--wstunnel 需要 WSS URL 參數，例如 wss://b.example.com/tunnel"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := transport.RunClient(ctx, wsURL, os.Stdin, os.Stdout,
		transport.ClientOptions{InsecureSkipVerify: insecure})
	if err != nil {
		// 代碼供上層判讀失敗原因（見 supervisor/diagnose.go）。
		logger.Fatalf("wstunnel[%s]: %v", transport.CodeOf(err), err)
	}
}

// runWSServer 作為 B 端橋接：WebSocket -> sshd。
func runWSServer(listen, target, path, cert, key string, logger *log.Logger) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &transport.Server{
		Listen:  listen,
		Path:    path,
		TLSCert: cert,
		TLSKey:  key,
		Bridge:  &transport.Bridge{Target: target, Log: logger},
	}
	tlsMode := i18n.T("明文(置於反向代理後)")
	if cert != "" {
		tlsMode = "TLS"
	}
	logger.Print(i18n.Sprintf("wsserver 啟動；監聽 %s%s (%s) -> %s", listen, path, tlsMode, target))
	if err := srv.Run(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("wsserver: %v", err)
	}
}
