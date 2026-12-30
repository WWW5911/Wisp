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
	"errors"
	"flag"
	"fmt"
	"log"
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
		cfgPath  = flag.String("config", "lrssh.json", "設定檔路徑")
		showVer  = flag.Bool("version", false, "印出版本後結束")
		daemon   = flag.Bool("daemon", false, "A 端：啟動守護行程（無頭）")
		tray     = flag.Bool("tray", false, "A 端：啟動系統匣 GUI + 管理主控台")
		guiMode  = flag.Bool("gui", false, "同 --tray：系統匣 + 管理主控台")
		doInit   = flag.Bool("init", false, "產生範例設定檔後結束")
		keygen   = flag.Bool("keygen", false, "產生 ed25519 金鑰（DPAPI 加密存放）並印出 B 端 authorized_keys 行")
		pinHost  = flag.Bool("pin-host", false, "首次連線以 accept-new 記錄 B 的 host key 並印出指紋")
		doctor   = flag.Bool("doctor", false, "診斷目前設定狀態並列出接下來該做的步驟")
		wstunnel = flag.Bool("wstunnel", false, "A 端：作為 ssh ProxyCommand 的 WSS 轉接")
		insecure = flag.Bool("insecure", false, "WSS 略過 TLS 憑證驗證（僅測試）")

		install   = flag.Bool("install", false, "A 端：註冊登入自啟")
		uninstall = flag.Bool("uninstall", false, "A 端：移除登入自啟")
		status    = flag.Bool("status", false, "A 端：查詢自啟狀態")
		method    = flag.String("method", "registry", "自啟方式: registry(免 admin,預設) 或 task(Task Scheduler)")

		wsserver = flag.Bool("wsserver", false, "B 端：啟動 WebSocket -> sshd 橋接")
		listen   = flag.String("listen", ":8022", "wsserver 監聽位址")
		target   = flag.String("target", "127.0.0.1:22", "wsserver 後端 sshd 位址")
		path     = flag.String("path", "/tunnel", "wsserver WebSocket 路徑")
		tlsCert  = flag.String("tls-cert", "", "wsserver TLS 憑證（留空則走明文，置於 Caddy 後）")
		tlsKey   = flag.String("tls-key", "", "wsserver TLS 私鑰")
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
		runTray(*cfgPath, logger, logs)
	default:
		runGuide()
	}
}

func runGuide() {
	fmt.Print(`lrssh — 反向 SSH 通道工具

常用命令（A 端，這台無固定 IP 的機器）：
  lrssh --init            產生設定檔 lrssh.json
  lrssh --keygen          產生金鑰（DPAPI 加密）並印出 B 端 authorized_keys 行
  lrssh --pin-host        首次記錄 B 的 host key 指紋
  lrssh --daemon          啟動無頭守護
  lrssh-tray --tray       啟動系統匣 GUI（含守護）
  lrssh --install --tray  登入自啟
  lrssh --status          查詢自啟狀態
  lrssh --doctor          ★ 診斷目前狀態並告訴你下一步該做什麼

B 端（有固定 IP）：見 server/README-macos.md（macOS）或 server/README.md。

先跑： lrssh --doctor   它會依你目前的進度指路。
`)
}

func runInit(path string, logger *log.Logger) {
	if _, err := os.Stat(path); err == nil {
		logger.Fatalf("設定檔已存在，拒絕覆寫: %s", path)
	}
	if err := os.WriteFile(path, config.Sample(), 0o600); err != nil {
		logger.Fatalf("寫入範例設定失敗: %v", err)
	}
	fmt.Printf("已產生範例設定: %s\n請編輯後執行: lrssh --doctor -config \"%s\"\n", path, path)
}

// prepare 載入設定、組出排程與 supervisor（daemon 與 tray 共用）。
func prepare(path string, logger *log.Logger) (*config.Config, schedule.Schedule, *supervisor.Supervisor) {
	cfg, err := config.Load(path)
	if err != nil {
		logger.Fatalf("設定載入失敗: %v", err)
	}
	tmode := "443/22 直連"
	if cfg.Server.WSSURL != "" {
		tmode = "WSS(" + cfg.Server.WSSURL + ")"
	}
	logger.Printf("目標 %s@%s，傳輸 %s，轉發 %d 條",
		cfg.Server.User, cfg.Server.Host, tmode, len(cfg.Forwards))

	var sched schedule.Schedule
	if cfg.Schedule.OpenCron != "" {
		s, err := schedule.ParseCron(cfg.Schedule.OpenCron)
		if err != nil {
			logger.Fatalf("排程式 %q 解析失敗: %v", cfg.Schedule.OpenCron, err)
		}
		sched = s
		logger.Printf("排程已啟用: %q", cfg.Schedule.OpenCron)
	}
	return cfg, sched, supervisor.New(cfg, logger)
}

func runKeygen(cfgPath string, logger *log.Logger) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Fatalf("設定載入失敗（請先 lrssh --init）: %v", err)
	}
	dest := cfg.Server.IdentityDPAPI
	if dest == "" {
		dest = config.ResolvePath(cfgPath, config.DefaultIdentityDPAPI)
	}
	if _, err := os.Stat(dest); err == nil {
		logger.Fatalf("金鑰已存在，拒絕覆寫: %s", dest)
	}

	comment := fmt.Sprintf("lrssh %s@%s", cfg.Server.User, cfg.Server.Host)
	priv, pub, err := keystore.GenerateEd25519(cfg.SSHKeygenPath(), comment)
	if err != nil {
		logger.Fatalf("產生金鑰失敗: %v", err)
	}
	if err := keystore.SaveEncrypted(dest, priv); err != nil {
		logger.Fatalf("加密存放私鑰失敗: %v", err)
	}

	pubPath := strings.TrimSuffix(dest, ".dpapi") + ".pub"
	if err := os.WriteFile(pubPath, pub, 0o644); err != nil {
		logger.Fatalf("寫入公鑰失敗: %v", err)
	}

	fmt.Printf("已產生金鑰：\n  私鑰(DPAPI 加密): %s\n  公鑰:            %s\n\n", dest, pubPath)
	if cfg.Server.IdentityDPAPI == "" {
		fmt.Printf("★ 設定檔尚未指定此金鑰，請加入： \"identity_dpapi\": %q\n\n", config.DefaultIdentityDPAPI)
	}
	fmt.Printf("在 B 端 %s 的 ~/.ssh/authorized_keys 加入下列一行：\n\n%s\n",
		cfg.Server.User, keystore.AuthorizedKeysLine(pub))
}

// hostPinned 回報 known_hosts 是否已有此伺服器的 host key。
func hostPinned(cfg *config.Config) bool {
	return cfg.Server.KnownHostsFile != "" &&
		exec.Command(cfg.SSHKeygenPath(), "-F", cfg.Server.KnownHostsName(), "-f", cfg.Server.KnownHostsFile).Run() == nil
}

func runPinHost(cfgPath string, logger *log.Logger) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Fatalf("設定載入失敗: %v", err)
	}
	if cfg.Server.KnownHostsFile == "" {
		logger.Fatalf("請先於設定檔設定 server.known_hosts_file")
	}
	if dir := filepath.Dir(cfg.Server.KnownHostsFile); dir != "" {
		_ = os.MkdirAll(dir, 0o700)
	}

	logger.Printf("連線 %s 以記錄 host key（accept-new，最多等 15s）…", cfg.Server.Host)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd, cleanup, err := sshrunner.PreparePin(ctx, cfg)
	if err != nil {
		logger.Fatalf("準備連線失敗: %v", err)
	}
	defer cleanup()
	_ = cmd.Run() // 認證可能因 B 尚未加入公鑰而失敗，但 host key 於 KEX 階段即已記錄

	kg := cfg.SSHKeygenPath()
	if !hostPinned(cfg) {
		logger.Fatalf("未能記錄 host key（B 是否可連線？傳輸設定是否正確？）")
	}
	out, _ := exec.Command(kg, "-l", "-F", cfg.Server.KnownHostsName(), "-f", cfg.Server.KnownHostsFile).CombinedOutput()
	fmt.Printf("已記錄 host key 至 %s：\n%s\n請帶外核對上述指紋無誤後，再執行 --daemon（之後將嚴格比對）。\n",
		cfg.Server.KnownHostsFile, strings.TrimSpace(string(out)))
}

// lockSingleton 確保同一設定只有一個實例；已有實例則結束。
func lockSingleton(path string, logger *log.Logger) func() {
	rel, ok, err := singleton.Acquire(absOr(path, logger))
	if err != nil {
		logger.Printf("警告：單一實例檢查失敗，繼續執行: %v", err)
		return func() {}
	}
	if !ok {
		logger.Fatalf("另一個 lrssh 實例已在使用此設定（%s），結束", path)
	}
	return rel
}

func runDaemon(path string, logger *log.Logger) {
	logger.Printf("lrssh daemon 啟動（無頭）")
	defer lockSingleton(path, logger)()
	_, sched, sup := prepare(path, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	schedule.Loop(ctx, sched, sup, logger)
	logger.Printf("已停止 (最終狀態 %s)", sup.State())
}

func runTray(path string, logger *log.Logger, logs *logbuf.Buffer) {
	logger.Printf("lrssh tray + 管理主控台 啟動")
	defer lockSingleton(path, logger)()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mgr := manager.New(path, logger)
	if err := mgr.Start(); err != nil {
		logger.Printf("通道啟動失敗（可在管理介面修正設定後重啟）: %v", err)
	}

	ui := webui.New(mgr, logs)
	go func() {
		if err := ui.Start(ctx); err != nil && ctx.Err() == nil {
			logger.Printf("管理介面啟動失敗: %v", err)
		}
	}()

	var url string
	for i := 0; i < 100 && url == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		url = ui.URL()
	}
	if url != "" {
		logger.Printf("管理主控台：%s", url)
		openConsole(url)
	}

	gui.RunTray(ctx, mgr, stop, func() { openConsole(url) })
	mgr.Stop()
	logger.Printf("tray 已退出")
}

// openConsole 以瀏覽器開啟管理主控台；優先用 Edge/Chrome 的 app 視窗模式。
func openConsole(url string) {
	if url == "" {
		return
	}
	switch runtime.GOOS {
	case "windows":
		for _, b := range []string{"msedge", "chrome"} {
			if p, err := exec.LookPath(b); err == nil {
				_ = exec.Command(p, "--app="+url).Start()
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

func absOr(path string, logger *log.Logger) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		logger.Fatalf("解析路徑失敗: %v", err)
	}
	return abs
}

func runInstall(cfgPath, method, mode string, logger *log.Logger) {
	exe, err := os.Executable()
	if err != nil {
		logger.Fatalf("取得執行檔路徑失敗: %v", err)
	}
	cfgAbs := absOr(cfgPath, logger)
	if _, err := os.Stat(cfgAbs); err != nil {
		logger.Fatalf("設定檔不存在: %s（請先 lrssh --init）", cfgAbs)
	}
	m := schedule.Method(method)
	if m != schedule.MethodRegistry && m != schedule.MethodTask {
		logger.Fatalf("未知的 --method %q（可用: registry, task）", method)
	}
	if err := schedule.InstallAutostart(exe, cfgAbs, m, mode); err != nil {
		logger.Fatalf("註冊自啟失敗: %v", err)
	}
	fmt.Printf("已註冊登入自啟 (方式=%s, 模式=%s)\n  執行檔: %s\n  設定檔: %s\n", m, mode, exe, cfgAbs)
}

func runUninstall(logger *log.Logger) {
	if err := schedule.UninstallAutostart(); err != nil {
		logger.Fatalf("移除自啟失敗: %v", err)
	}
	fmt.Printf("已移除登入自啟（registry 與 task 皆清除）\n")
}

func runStatus(logger *log.Logger) {
	reg, task, err := schedule.AutostartStatus()
	if err != nil {
		logger.Fatalf("查詢自啟失敗: %v", err)
	}
	fmt.Printf("登入自啟狀態：\n  registry(Run 鍵): %s\n  task(排程器):     %s\n",
		yesNo(reg), yesNo(task))
}

func yesNo(b bool) string {
	if b {
		return "已註冊"
	}
	return "未註冊"
}

// runWSTunnel 作為 ssh 的 ProxyCommand：把 stdin/stdout 接到 WSS。
func runWSTunnel(wsURL string, insecure bool, logger *log.Logger) {
	if wsURL == "" {
		logger.Fatal("--wstunnel 需要 WSS URL 參數，例如 wss://b.example.com/tunnel")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := transport.RunClient(ctx, wsURL, os.Stdin, os.Stdout,
		transport.ClientOptions{InsecureSkipVerify: insecure})
	if err != nil {
		logger.Fatalf("wstunnel: %v", err)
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
	tlsMode := "明文(置於反向代理後)"
	if cert != "" {
		tlsMode = "TLS"
	}
	logger.Printf("wsserver 啟動；監聽 %s%s (%s) -> %s", listen, path, tlsMode, target)
	if err := srv.Run(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("wsserver: %v", err)
	}
}
