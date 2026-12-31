package transport

import (
	"context"
	"io"
	"log"
	"lrssh/internal/i18n"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// Bridge 是一個 http.Handler：接受 WebSocket 升級，並把雙向流接到 Target（通常為 sshd）。
//
// 部署型態：
//   - 正式：置於 Caddy/nginx(:443, TLS) 後面，Listen 為本機 plain HTTP。
//   - 獨立：Bridge 自行以 TLS 監聽（見 ServeTLS）。
type Bridge struct {
	Target      string        // 後端位址，例如 127.0.0.1:22
	Log         *log.Logger   // 可為 nil
	DialTimeout time.Duration // 後端連線逾時，0 則用預設 10s
}

func (b *Bridge) logf(format string, a ...any) {
	if b.Log != nil {
		b.Log.Printf(format, a...)
	}
}

// ServeHTTP 實作 http.Handler。
func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		b.logf(i18n.T("WS 升級失敗: %v"), err)
		return
	}
	c.SetReadLimit(-1)
	ctx := r.Context()
	conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
	defer conn.Close()

	to := b.DialTimeout
	if to == 0 {
		to = 10 * time.Second
	}
	d := net.Dialer{Timeout: to}
	tcp, err := d.DialContext(ctx, "tcp", b.Target)
	if err != nil {
		b.logf(i18n.T("後端 %s 連線失敗: %v"), b.Target, err)
		c.Close(websocket.StatusInternalError, "backend dial failed")
		return
	}
	defer tcp.Close()
	b.logf(i18n.T("bridge 建立: %s <-> %s"), r.RemoteAddr, b.Target)

	errc := make(chan error, 2)
	go func() { _, e := io.Copy(tcp, conn); errc <- e }() // ws → sshd
	go func() { _, e := io.Copy(conn, tcp); errc <- e }() // sshd → ws
	<-errc
}

// Server 包裝 Bridge 成一個 HTTP 伺服器。
type Server struct {
	Listen  string // 監聽位址，例如 :8022 或 :443
	Path    string // WS 路徑，例如 /tunnel
	Bridge  *Bridge
	TLSCert string // 若設定則以 TLS 監聽
	TLSKey  string
}

// Run 啟動伺服器，直到 ctx 取消。
func (s *Server) Run(ctx context.Context) error {
	path := s.Path
	if path == "" {
		path = "/tunnel"
	}
	mux := http.NewServeMux()
	mux.Handle(path, s.Bridge)
	// 非通道路徑回一個無害頁面，讓這台對外更像普通 HTTPS 網站。
	if path != "/" {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("It works.\n"))
		})
	}

	srv := &http.Server{Addr: s.Listen, Handler: mux}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if s.TLSCert != "" && s.TLSKey != "" {
		return srv.ListenAndServeTLS(s.TLSCert, s.TLSKey)
	}
	return srv.ListenAndServe()
}
