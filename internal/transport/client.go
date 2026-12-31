// Package transport 把 SSH 位元組流包進 WebSocket(TLS)，使其在網路上看起來像 HTTPS。
//
// client 端作為 ssh 的 ProxyCommand：stdin/stdout <-> WSS <-> B 端 bridge <-> sshd。
package transport

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// dialTimeout 限制建立連線的時間，讓「沒回應」能及早回報。
const dialTimeout = 12 * time.Second

// ClientOptions 為 WSS client 選項。
type ClientOptions struct {
	InsecureSkipVerify bool        // 僅自簽憑證測試用
	Header             http.Header // 額外標頭（可用於偽裝/驗證）
}

// RunClient 連上 wsURL，升級為 WebSocket，並雙向轉接 stdin/stdout。
// 任一方向結束（EOF 或錯誤）即回傳。
func RunClient(ctx context.Context, wsURL string, stdin io.Reader, stdout io.Writer, opt ClientOptions) error {
	c, err := dial(ctx, wsURL, opt)
	if err != nil {
		return err
	}
	conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
	defer conn.Close()

	errc := make(chan error, 2)
	go func() { _, e := io.Copy(conn, stdin); errc <- e }()  // ssh → ws
	go func() { _, e := io.Copy(stdout, conn); errc <- e }() // ws → ssh
	e := <-errc
	if e == io.EOF {
		return nil
	}
	return e
}
