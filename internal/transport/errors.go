package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"lrssh/internal/i18n"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// 失敗代碼：供介面對應成「一句白話＋一個動作」。
const (
	CodeDNS     = "dns"     // 網域解析不到
	CodeRefused = "refused" // 對方拒絕連線（埠沒開或服務沒跑）
	CodeTimeout = "timeout" // 沒有回應（多半是防火牆或路由器沒轉埠）
	CodeTLS     = "tls"     // 憑證無效、過期或網域不符
	CodePath    = "path"    // 網站有回應，但不是 Wisp 的入口
	CodeNoSSHD  = "no_sshd" // 連得到，但後面沒有 SSH 服務回應
	CodeOther   = "other"
)

const wsaeConnRefused = syscall.Errno(10061) // Windows 的 WSAECONNREFUSED

// Error 為帶有失敗代碼的連線錯誤。
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf 將連線錯誤歸類；nil 回傳空字串。
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var te *Error
	if errors.As(err, &te) {
		return te.Code
	}
	var (
		dns  *net.DNSError
		cert *tls.CertificateVerificationError
		ua   x509.UnknownAuthorityError
		hn   x509.HostnameError
		inv  x509.CertificateInvalidError
		rec  tls.RecordHeaderError
		no   syscall.Errno
	)
	switch {
	case errors.As(err, &dns):
		return CodeDNS
	case errors.As(err, &cert), errors.As(err, &ua), errors.As(err, &hn), errors.As(err, &inv), errors.As(err, &rec):
		return CodeTLS
	case errors.As(err, &no) && (no == syscall.ECONNREFUSED || no == wsaeConnRefused):
		return CodeRefused
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return CodeTimeout
	}
	return CodeOther
}

// dial 建立 WebSocket 連線；失敗時回傳 *Error。
func dial(ctx context.Context, wsURL string, opt ClientOptions) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	dialOpt := &websocket.DialOptions{HTTPHeader: opt.Header}
	if opt.InsecureSkipVerify {
		dialOpt.HTTPClient = &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // 僅測試
			},
		}
	}
	c, resp, err := websocket.Dial(ctx, wsURL, dialOpt)
	if err != nil {
		code := CodeOf(err)
		if resp != nil {
			code = CodePath
		}
		return nil, &Error{Code: code, Err: i18n.Errorf("WSS 連線失敗: %w", err)}
	}
	c.SetReadLimit(-1) // 關閉單一訊息大小上限：大量備份傳輸用（NetConn 自行分幀）
	return c, nil
}

// ProbeWSS 確認 wsURL 後面真的有 SSH 服務（讀到 SSH banner 才算）。
func ProbeWSS(ctx context.Context, wsURL string, insecure bool) error {
	c, err := dial(ctx, wsURL, ClientOptions{InsecureSkipVerify: insecure})
	if err != nil {
		return err
	}
	defer c.CloseNow()
	return expectBanner(websocket.NetConn(ctx, c, websocket.MessageBinary))
}

// ProbeTCP 確認 addr 上真的有 SSH 服務（讀到 SSH banner 才算）。
func ProbeTCP(ctx context.Context, addr string) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return &Error{Code: CodeOf(err), Err: err}
	}
	defer c.Close()
	return expectBanner(c)
}

func expectBanner(c net.Conn) error {
	_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
	b := make([]byte, 4)
	if _, err := io.ReadFull(c, b); err != nil {
		return &Error{Code: CodeNoSSHD, Err: i18n.Errorf("連得到，但沒有 SSH 服務回應: %w", err)}
	}
	if !strings.HasPrefix(string(b), "SSH-") {
		return &Error{Code: CodeNoSSHD, Err: i18n.Errorf("回應的不是 SSH 服務（開頭為 %q）", b)}
	}
	return nil
}
