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
	"strings"
	"syscall"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/gui"
	"lrssh/internal/keystore"
	"lrssh/internal/schedule"
	"lrssh/internal/singleton"
	"lrssh/internal/sshrunner"
	"lrssh/internal/supervisor"
	"lrssh/internal/transport"
)

func main() {
	var (
		cfgPath  = flag.String("config", "lrssh.json", "設定檔路徑")
		daemon   = flag.Bool("daemon", false, "A 端：啟動守護行程（無頭）")
		tray     = flag.Bool("tray", false, "A 端：啟動系統匣 GUI（含守護）")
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

	logger := log.New(os.Stderr, "", log.LstdFlags)

	switch {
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
	case *tray:
		runTray(*cfgPath, logger)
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

// runDoctor 檢查目前設定/金鑰/pin/自啟狀態，並印出下一步。
func runDoctor(cfgPath string) {
	fmt.Printf("lrssh 診斷（設定檔：%s）\n\n", cfgPath)

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Printf("%s 設定檔\n    ✗ %v\n\n下一步：執行  lrssh --init -config %s  後編輯它。\n", mark(false), err, cfgPath)
		return
	}
	transport := "直連 " + cfg.Server.Host
	if cfg.Server.WSSURL != "" {
		transport = "WSS " + cfg.Server.WSSURL
	}
	fmt.Printf("%s 設定檔（傳輸：%s）\n", mark(true), transport)

	// server.user
	userSet := cfg.Server.User != "" && cfg.Server.User != "CHANGE_ME_mac_user"
	fmt.Printf("%s server.user = %q\n", mark(userSet), cfg.Server.User)

	// 金鑰
	keyPresent := fileExists(cfg.Server.IdentityDPAPI) || fileExists(cfg.Server.IdentityFile)
	keyDecrypts := false
	if cfg.Server.IdentityDPAPI != "" && fileExists(cfg.Server.IdentityDPAPI) {
		if _, e := keystore.LoadDecrypted(cfg.Server.IdentityDPAPI); e == nil {
			keyDecrypts = true
		}
	} else if fileExists(cfg.Server.IdentityFile) {
		keyDecrypts = true
	}
	fmt.Printf("%s 私鑰存在且可用\n", mark(keyPresent && keyDecrypts))

	// host key 是否已 pin
	pinned := false
	if cfg.Server.KnownHostsFile != "" {
		pinned = exec.Command(cfg.SSHKeygenPath(), "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).Run() == nil
	}
	fmt.Printf("%s B 的 host key 已記錄（pin）\n", mark(pinned))

	// 自啟
	reg, task, _ := schedule.AutostartStatus()
	fmt.Printf("%s 登入自啟（registry=%v, task=%v）\n", mark(reg || task), reg, task)

	// 下一步建議
	fmt.Printf("\n下一步：\n")
	switch {
	case !keyPresent:
		fmt.Printf("  1) 產生金鑰：   lrssh --keygen -config %s\n", cfgPath)
		fmt.Printf("     再把印出的 authorized_keys 行貼到 B 端對應帳號。\n")
	case !userSet:
		fmt.Printf("  1) 編輯 %s，把 server.user 改成 B(Mac) 上的登入帳號。\n", cfgPath)
	case !pinned:
		printAuthLine(cfg)
		fmt.Printf("  1) 確認 B 端 wsserver/sshd 已啟動、憑證就緒。\n")
		fmt.Printf("  2) 記錄 host key： lrssh --pin-host -config %s\n", cfgPath)
	case !(reg || task):
		fmt.Printf("  1) 前景試跑：     lrssh --daemon -config %s   （應看到 state -> CONNECTED）\n", cfgPath)
		fmt.Printf("  2) 設定登入自啟： lrssh-tray --install --tray -config %s\n", cfgPath)
	default:
		fmt.Printf("  一切就緒。啟動： lrssh-tray --tray -config %s\n", cfgPath)
	}
}

func printAuthLine(cfg *config.Config) {
	pubPath := strings.TrimSuffix(cfg.Server.IdentityDPAPI, ".dpapi") + ".pub"
	if pub, err := os.ReadFile(pubPath); err == nil {
		fmt.Printf("  （B 端 authorized_keys 行：）\n  %s\n", keystore.AuthorizedKeysLine(pub))
	}
}

func runInit(path string, logger *log.Logger) {
	if _, err := os.Stat(path); err == nil {
		logger.Fatalf("設定檔已存在，拒絕覆寫: %s", path)
	}
	if err := os.WriteFile(path, config.Sample(), 0o600); err != nil {
		logger.Fatalf("寫入範例設定失敗: %v", err)
	}
	fmt.Printf("已產生範例設定: %s\n請編輯後執行: lrssh --daemon -config %s\n", path, path)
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
		dest = "./keys/id_ed25519.dpapi"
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
	fmt.Printf("請確認設定檔 server.identity_dpapi = %q\n\n", dest)
	fmt.Printf("在 B 端 %s 的 ~/.ssh/authorized_keys 加入下列一行：\n\n%s\n",
		cfg.Server.User, keystore.AuthorizedKeysLine(pub))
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
	if exec.Command(kg, "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).Run() != nil {
		logger.Fatalf("未能記錄 host key（B 是否可連線？傳輸設定是否正確？）")
	}
	out, _ := exec.Command(kg, "-l", "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).CombinedOutput()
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

func runTray(path string, logger *log.Logger) {
	logger.Printf("lrssh tray 啟動")
	defer lockSingleton(path, logger)()
	_, sched, sup := prepare(path, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go schedule.Loop(ctx, sched, sup, logger) // 背景守護
	gui.RunTray(ctx, sup, stop)               // 主 goroutine 跑訊息迴圈；點「結束」→ stop()
	logger.Printf("tray 已退出 (最終狀態 %s)", sup.State())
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
