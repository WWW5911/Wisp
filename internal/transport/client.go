// Package transport 把 SSH 位元組流包進 WebSocket(TLS)，使其在網路上看起來像 HTTPS。
//
// client 端作為 ssh 的 ProxyCommand：stdin/stdout <-> WSS <-> B 端 bridge <-> sshd。
package transport

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"

	"github.com/coder/websocket"
)

// ClientOptions 為 WSS client 選項。
type ClientOptions struct {
	InsecureSkipVerify bool              // 僅自簽憑證測試用
	Header             http.Header       // 額外標頭（可用於偽裝/驗證）
}

// RunClient 連上 wsURL，升級為 WebSocket，並雙向轉接 stdin/stdout。
// 任一方向結束（EOF 或錯誤）即回傳。
func RunClient(ctx context.Context, wsURL string, stdin io.Reader, stdout io.Writer, opt ClientOptions) error {
	dialOpt := &websocket.DialOptions{HTTPHeader: opt.Header}
	if opt.InsecureSkipVerify {
		dialOpt.HTTPClient = &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // 僅測試
			},
		}
	}

	c, _, err := websocket.Dial(ctx, wsURL, dialOpt)
	if err != nil {
		return fmt.Errorf("WSS 連線失敗: %w", err)
	}
	c.SetReadLimit(-1) // 關閉單一訊息大小上限：大量備份傳輸用（NetConn 自行分幀）
	conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
	defer conn.Close()

	errc := make(chan error, 2)
	go func() { _, e := io.Copy(conn, stdin); errc <- e }() // ssh → ws
	go func() { _, e := io.Copy(stdout, conn); errc <- e }() // ws → ssh
	e := <-errc
	if e == io.EOF {
		return nil
	}
	return e
}
