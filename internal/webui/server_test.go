package webui

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/logbuf"
	"lrssh/internal/manager"
)

func TestServerStatusAndAuth(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "lrssh.json")
	if err := os.WriteFile(cfgPath, config.Sample(), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := manager.New(cfgPath, log.New(io.Discard, "", 0))
	s := New(mgr, logbuf.New(10, nil))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Start(ctx)

	var url string
	for i := 0; i < 200 && url == ""; i++ {
		time.Sleep(10 * time.Millisecond)
		url = s.URL()
	}
	if url == "" {
		t.Fatal("伺服器未提供 URL")
	}
	parts := strings.SplitN(url, "/?t=", 2)
	base, tok := parts[0], parts[1]

	// 無權杖 → 401
	r, err := http.Get(base + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("無權杖應 401，得 %d", r.StatusCode)
	}

	// 有權杖 → 200 + JSON
	r2, err := http.Get(base + "/api/status?t=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("有權杖應 200，得 %d", r2.StatusCode)
	}
	var m map[string]any
	if err := json.NewDecoder(r2.Body).Decode(&m); err != nil {
		t.Fatalf("回應非 JSON: %v", err)
	}
	if _, ok := m["state"]; !ok {
		t.Fatalf("狀態回應缺 state 欄位: %v", m)
	}
	if m["running"] != false {
		t.Fatalf("未啟動時 running 應為 false，得 %v", m["running"])
	}
}
