// Command lrssh：反向 SSH 通道工具。
//
// 子命令：
//
//	lrssh --init [-config path]                 產生範例設定檔
//	lrssh --daemon [-config path]               A 端：啟動守護（含 WSS 偽裝、重連、閒置關閉）
//	lrssh --wstunnel <wss-url> [--insecure]     A 端：ssh ProxyCommand 用的 WSS 轉接
//	lrssh --wsserver [flags]                    B 端：WebSocket -> sshd 橋接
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
	"syscall"

	"lrssh/internal/config"
	"lrssh/internal/supervisor"
	"lrssh/internal/transport"
)

func main() {
	var (
		cfgPath  = flag.String("config", "lrssh.json", "設定檔路徑")
		daemon   = flag.Bool("daemon", false, "A 端：啟動守護行程")
		doInit   = flag.Bool("init", false, "產生範例設定檔後結束")
		wstunnel = flag.Bool("wstunnel", false, "A 端：作為 ssh ProxyCommand 的 WSS 轉接")
		insecure = flag.Bool("insecure", false, "WSS 略過 TLS 憑證驗證（僅測試）")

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
	case *wstunnel:
		runWSTunnel(flag.Arg(0), *insecure, logger)
	case *wsserver:
		runWSServer(*listen, *target, *path, *tlsCert, *tlsKey, logger)
	case *daemon:
		runDaemon(*cfgPath, logger)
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

func runDaemon(path string, logger *log.Logger) {
	cfg, err := config.Load(path)
	if err != nil {
		logger.Fatalf("設定載入失敗: %v", err)
	}
	mode := "443/22 直連"
	if cfg.Server.WSSURL != "" {
		mode = "WSS(" + cfg.Server.WSSURL + ")"
	}
	logger.Printf("lrssh daemon 啟動；目標 %s@%s，傳輸 %s，轉發 %d 條",
		cfg.Server.User, cfg.Server.Host, mode, len(cfg.Forwards))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sup := supervisor.New(cfg, logger)
	sup.Run(ctx)
	logger.Printf("已停止 (最終狀態 %s)", sup.State())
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
