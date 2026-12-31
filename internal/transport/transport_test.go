package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// startEcho 啟動一個 TCP echo 伺服器，模擬 B 端 sshd 後端。
func startEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { defer c.Close(); io.Copy(c, c) }(c)
		}
	}()
	return ln.Addr().String()
}

// TestWSSRoundTrip 驗證 client -> WSS(TLS) -> Bridge -> 後端 的雙向資料正確往返。
func TestWSSRoundTrip(t *testing.T) {
	backend := startEcho(t)

	bridge := &Bridge{Target: backend}
	ts := httptest.NewTLSServer(bridge)
	t.Cleanup(ts.Close)

	wssURL := "wss" + strings.TrimPrefix(ts.URL, "https") + "/tunnel"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stdinR, stdinW := io.Pipe()   // 測試寫入 -> client stdin
	stdoutR, stdoutW := io.Pipe() // client stdout -> 測試讀取

	clientDone := make(chan error, 1)
	go func() {
		clientDone <- RunClient(ctx, wssURL, stdinR, stdoutW,
			ClientOptions{InsecureSkipVerify: true})
	}()

	// 送一塊隨機資料（大於單一 io.Copy 緩衝，驗證分幀）。
	payload := make([]byte, 100*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand: %v", err)
	}
	go func() { stdinW.Write(payload) }()

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(stdoutR, got); err != nil {
		t.Fatalf("讀回應失敗: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("往返資料不一致：送 %d bytes，收到的內容不符", len(payload))
	}

	cancel()
	stdinW.Close()
	stdoutW.Close()
	select {
	case <-clientDone:
	case <-time.After(3 * time.Second):
		t.Fatal("client 未在取消後結束")
	}
}

// CI 在真的系統上裝好對方那台之後，用它確認整條路走得到 sshd。
func TestProbeInstalled(t *testing.T) {
	url := os.Getenv("WISP_PROBE")
	if url == "" {
		t.Skip("只在設定 WISP_PROBE 時執行")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ProbeWSS(ctx, url, true); err != nil {
		t.Fatal(err)
	}
}
