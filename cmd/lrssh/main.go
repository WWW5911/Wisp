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
	"os/signal"
	"path/filepath"
	"syscall"

	"lrssh/internal/config"
	"lrssh/internal/gui"
	"lrssh/internal/schedule"
	"lrssh/internal/supervisor"
	"lrssh/internal/transport"
)

func main() {
	var (
		cfgPath  = flag.String("config", "lrssh.json", "設定檔路徑")
		daemon   = flag.Bool("daemon", false, "A 端：啟動守護行程（無頭）")
		tray     = flag.Bool("tray", false, "A 端：啟動系統匣 GUI（含守護）")
		doInit   = flag.Bool("init", false, "產生範例設定檔後結束")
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
		flag.Usage()
		os.Exit(2)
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

func runDaemon(path string, logger *log.Logger) {
	logger.Printf("lrssh daemon 啟動（無頭）")
	_, sched, sup := prepare(path, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	schedule.Loop(ctx, sched, sup, logger)
	logger.Printf("已停止 (最終狀態 %s)", sup.State())
}

func runTray(path string, logger *log.Logger) {
	logger.Printf("lrssh tray 啟動")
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
