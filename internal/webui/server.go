// Package webui 提供本機（127.0.0.1）管理主控台。以隨機權杖保護，僅限本機存取。
//
// 原則：介面顯示的每一件事都要有依據。能驗證的才說「已確認」，
// 只知道「Mac 連進來過」就不說「備份成功」。
package webui

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"lrssh/internal/i18n"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lrssh/internal/activity"
	"lrssh/internal/config"
	"lrssh/internal/logbuf"
	"lrssh/internal/manager"
	"lrssh/internal/schedule"
	"lrssh/internal/sshrunner"
)

//go:embed index.html
var indexHTML []byte

type Server struct {
	mgr   *manager.Manager
	logs  *logbuf.Buffer
	token string

	mu      sync.Mutex
	url     string
	auto    cached[autostart]
	pinned  cached[bool]
	pending *sshrunner.HostKey // 已取得、等使用者核對的 Mac 身分
	mac     *macCheck          // 最近一次檢查 Mac 的結果
}

func New(mgr *manager.Manager, logs *logbuf.Buffer) *Server {
	return &Server{mgr: mgr, logs: logs}
}

// URL 回傳含權杖的管理介面網址；尚未開始服務時為空字串。
func (s *Server) URL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.url
}

// Start 綁定 127.0.0.1 隨機埠並開始服務，直到 ctx 取消。
func (s *Server) Start(ctx context.Context) error {
	tok := make([]byte, 16)
	rand.Read(tok)
	s.token = hex.EncodeToString(tok)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.url = fmt.Sprintf("http://%s/?t=%s", ln.Addr(), s.token)
	s.mu.Unlock()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.auth(s.handleIndex))
	mux.HandleFunc("GET /api/status", s.auth(s.handleStatus))
	mux.HandleFunc("GET /api/guide", s.auth(s.handleGuide))
	mux.HandleFunc("GET /api/logs", s.auth(s.handleLogs))
	mux.HandleFunc("GET /api/config", s.auth(s.handleConfigGet))
	mux.HandleFunc("PUT /api/config", s.auth(s.handleConfigPut))
	mux.HandleFunc("POST /api/control", s.auth(s.handleControl))
	mux.HandleFunc("POST /api/setup", s.auth(s.handleSetup))
	mux.HandleFunc("POST /api/keep", s.auth(s.handleKeep))
	mux.HandleFunc("POST /api/key", s.auth(s.handleKey))
	mux.HandleFunc("POST /api/check-mac", s.auth(s.handleCheckMac))
	mux.HandleFunc("POST /api/identity", s.auth(s.handleIdentity))
	mux.HandleFunc("POST /api/trust", s.auth(s.handleTrust))
	mux.HandleFunc("POST /api/autostart", s.auth(s.handleAutostart))
	mux.HandleFunc("POST /api/lang", s.auth(s.handleLang))

	srv := &http.Server{Handler: mux}
	go func() { <-ctx.Done(); srv.Close() }()
	return srv.Serve(ln)
}

// auth 檢查權杖（query ?t= 或標頭 X-Token）。
func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != s.token && r.Header.Get("X-Token") != s.token {
			http.Error(w, i18n.T("這個網址已失效，請從系統匣的 Wisp 圖示重新開啟。"), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; img-src data:; "+
			"style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter) { writeJSON(w, map[string]any{"ok": true}) }

// fail 回報失敗；code 供介面對應修法，detail 為原文。
func fail(w http.ResponseWriter, code, detail string) {
	writeJSON(w, map[string]any{"ok": false, "code": code, "error": detail})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page := bytes.Replace(indexHTML, []byte(`<html lang="zh-Hant"`), []byte(`<html lang="`+i18n.Lang()+`"`), 1)
	var catalog bytes.Buffer
	json.HTMLEscape(&catalog, i18n.Catalog())
	w.Write(bytes.Replace(page, []byte("/*EN*/{}"), catalog.Bytes(), 1))
}

// cached 為短期快取，避免每次輪詢都啟動子行程。
type cached[T any] struct {
	at  time.Time
	key string
	val T
}

func (c *cached[T]) get(ttl time.Duration, key string, load func() T) T {
	if c.at.IsZero() || c.key != key || time.Since(c.at) > ttl {
		c.val, c.at, c.key = load(), time.Now(), key
	}
	return c.val
}

type autostart struct {
	On     bool `json:"on"`     // 會以目前設定啟動
	Broken bool `json:"broken"` // 有註冊，但指向別的設定或已不存在的程式
}

func (s *Server) autostart() autostart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auto.get(30*time.Second, "", func() autostart {
		reg, task, _ := schedule.AutostartEntries()
		on := reg.Launches(s.mgr.CfgPath()) || task.Launches(s.mgr.CfgPath())
		return autostart{On: on, Broken: !on && (reg != nil || task != nil)}
	})
}

func (s *Server) hostPinned(cfg *config.Config) bool {
	fi, err := os.Stat(cfg.Server.KnownHostsFile)
	if err != nil {
		return false
	}
	key := fmt.Sprint(cfg.Server.KnownHostsFile, cfg.Server.KnownHostsName(), fi.ModTime(), fi.Size())
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pinned.get(time.Hour, key, func() bool { return sshrunner.HostPinned(cfg) })
}

// ms 將時間轉為毫秒；零值回傳 0。
func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	n := s.mgr.Snapshot()
	last := func(k activity.Kind) any {
		if e, ok := s.mgr.Events().Last(k); ok {
			return map[string]any{"at": ms(e.At), "seconds": e.Seconds}
		}
		return nil
	}
	resp := map[string]any{
		"now":         time.Now().UnixMilli(),
		"running":     s.mgr.Running(),
		"state":       n.State.String(),
		"stage":       n.Stage,
		"code":        n.Code,
		"detail":      n.Detail,
		"failures":    n.Failures,
		"nextRetry":   ms(n.NextRetry),
		"connectedAt": ms(n.ConnectedAt),
		"reason":      n.Reason,
		"sessions":    n.Sessions,
		"visitSince":  ms(n.VisitSince),
		"localFailed": ms(n.LocalFailed),
		"nextOpen":    ms(s.mgr.NextOpen()),
		"stale":       s.mgr.Stale(),
		"lastVisit":   last(activity.Visit),
		"lastStay":    ms(s.mgr.Events().LastStay()),
		"lastConnect": last(activity.Connected),
		"days":        days(s.mgr.Events()),
		"autostart":   s.autostart(),
		"events":      recent(s.mgr.Events().Events(), 30),
	}

	_, statErr := os.Stat(s.mgr.CfgPath())
	resp["hasConfig"] = statErr == nil
	cfg, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		if statErr == nil {
			resp["configError"] = err.Error()
		}
		writeJSON(w, resp)
		return
	}
	configured := len(cfg.Server.UneditedFields()) == 0
	resp["configured"] = configured
	resp["config"] = map[string]any{
		"os": cfg.Server.OS, "host": cfg.Server.Host, "user": cfg.Server.User, "port": cfg.Server.Port,
		"wssUrl": cfg.Server.WSSURL, "forwards": cfg.Forwards, "keep": keepOf(cfg),
	}
	s.mu.Lock()
	mac := s.mac
	s.mu.Unlock()
	if mac != nil && mac.Target != macTarget(cfg) {
		mac = nil // 換了目標，舊的檢查結果不算數
	}
	resp["checks"] = map[string]any{
		"key":    keyReady(cfg),
		"local":  manager.LocalReady(cfg),
		"mac":    mac,
		"pinned": configured && s.hostPinned(cfg),
	}
	writeJSON(w, resp)
}

// days 回傳最近 14 天 Mac 每天連進來幾次；還沒開始記錄的日子為 -1。
func days(l *activity.Log) []map[string]any {
	out := []map[string]any{}
	for _, d := range l.Days(time.Now(), 14) {
		n := d.Visits
		if !d.Known {
			n = -1
		}
		out = append(out, map[string]any{"at": ms(d.Date), "n": n})
	}
	return out
}

// recent 取最後 n 則事件，新的在前。
func recent(ev []activity.Event, n int) []map[string]any {
	out := []map[string]any{}
	for i := len(ev) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, map[string]any{
			"at": ms(ev[i].At), "kind": ev[i].Kind, "code": ev[i].Code, "seconds": ev[i].Seconds,
		})
	}
	return out
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.URL.Query().Get("action") {
	case "connect":
		err = s.mgr.Restart()
	case "wait": // 不立刻接通，回去等排程
		err = s.mgr.Start(false)
	case "stop":
		s.mgr.Pause()
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	ok(w)
}

func (s *Server) handleAutostart(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.URL.Query().Get("action") {
	case "off":
		err = schedule.UninstallAutostart()
	case "on":
		// 必須用絕對路徑：登入時的工作目錄和現在不同。
		var exe, cfg string
		if exe, err = os.Executable(); err == nil {
			if cfg, err = filepath.Abs(s.mgr.CfgPath()); err == nil {
				err = schedule.InstallAutostart(exe, cfg, schedule.MethodRegistry, "--tray")
			}
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.auto = cached[autostart]{}
	s.mu.Unlock()
	if err != nil {
		fail(w, "autostart", err.Error())
		return
	}
	ok(w)
}

func (s *Server) handleLang(w http.ResponseWriter, r *http.Request) {
	if err := i18n.Save(r.URL.Query().Get("to")); err != nil {
		fail(w, "other", err.Error())
		return
	}
	ok(w)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true, "lines": s.logs.Lines()})
}
