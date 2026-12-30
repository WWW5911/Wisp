// Package webui 提供本機（127.0.0.1）管理主控台：狀態、控制、設定、金鑰、自啟、日誌。
// 以隨機權杖保護，僅限本機存取。
package webui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	_ "embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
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
	ln    net.Listener
}

func New(mgr *manager.Manager, logs *logbuf.Buffer) *Server {
	return &Server{mgr: mgr, logs: logs}
}

// URL 回傳含權杖的管理介面網址（需先 Start）。
func (s *Server) URL() string {
	if s.ln == nil {
		return ""
	}
	return fmt.Sprintf("http://%s/?t=%s", s.ln.Addr().String(), s.token)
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
	s.ln = ln

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.auth(s.handleIndex))
	mux.HandleFunc("/api/status", s.auth(s.handleStatus))
	mux.HandleFunc("/api/control", s.auth(s.handleControl))
	mux.HandleFunc("/api/config", s.auth(s.handleConfig))
	mux.HandleFunc("/api/keygen", s.auth(s.handleKeygen))
	mux.HandleFunc("/api/pinhost", s.auth(s.handlePinHost))
	mux.HandleFunc("/api/autostart", s.auth(s.handleAutostart))
	mux.HandleFunc("/api/logs", s.auth(s.handleLogs))

	srv := &http.Server{Handler: mux}
	go func() { <-ctx.Done(); srv.Close() }()
	return srv.Serve(ln)
}

// auth 檢查權杖（query ?t= 或標頭 X-Token）。
func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != s.token && r.Header.Get("X-Token") != s.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(indexHTML)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	sm := s.mgr.LastSample()
	reg, task, _ := schedule.AutostartStatus()
	resp := map[string]any{
		"running":        s.mgr.Running(),
		"state":          s.mgr.State().String(),
		"connected":      sm.Connected,
		"activeSessions": sm.ActiveSessions,
		"cfgPath":        s.mgr.CfgPath(),
		"autostart":      map[string]bool{"registry": reg, "task": task},
	}
	if cfg, err := config.Load(s.mgr.CfgPath()); err == nil {
		resp["config"] = map[string]any{
			"host": cfg.Server.Host, "user": cfg.Server.User,
			"wssUrl": cfg.Server.WSSURL, "forwards": cfg.Forwards,
			"idleWindow": cfg.Idle.WindowSeconds, "cron": cfg.Schedule.OpenCron,
		}
	}
	writeJSON(w, resp)
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	action := r.URL.Query().Get("action")
	var err error
	switch action {
	case "start":
		err = s.mgr.Start()
	case "stop":
		s.mgr.Stop()
	case "restart":
		err = s.mgr.Restart()
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	path := s.mgr.CfgPath()
	if r.Method == http.MethodGet {
		b, err := os.ReadFile(path)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "text": string(b)})
		return
	}
	// PUT/POST：驗證後存檔
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body.Text), 0o600); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if _, err := config.Load(tmp); err != nil {
		os.Remove(tmp)
		writeJSON(w, map[string]any{"ok": false, "error": "設定無效: " + err.Error()})
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "note": "已儲存；重啟通道後生效"})
}

func (s *Server) handleKeygen(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	dest := cfg.Server.IdentityDPAPI
	if dest == "" {
		writeJSON(w, map[string]any{"ok": false, "error": "設定未指定 identity_dpapi"})
		return
	}
	if _, err := os.Stat(dest); err == nil {
		writeJSON(w, map[string]any{"ok": false, "error": "金鑰已存在，拒絕覆寫: " + dest})
		return
	}
	priv, pub, err := keystore.GenerateEd25519(cfg.SSHKeygenPath(),
		fmt.Sprintf("lrssh %s@%s", cfg.Server.User, cfg.Server.Host))
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := keystore.SaveEncrypted(dest, priv); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	os.WriteFile(strings.TrimSuffix(dest, ".dpapi")+".pub", pub, 0o644)
	writeJSON(w, map[string]any{"ok": true, "authLine": keystore.AuthorizedKeysLine(pub)})
}

func (s *Server) handlePinHost(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if cfg.Server.KnownHostsFile == "" {
		writeJSON(w, map[string]any{"ok": false, "error": "未設定 known_hosts_file"})
		return
	}
	if dir := filepath.Dir(cfg.Server.KnownHostsFile); dir != "" {
		os.MkdirAll(dir, 0o700)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd, cleanup, err := sshrunner.PreparePin(ctx, cfg)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer cleanup()
	cmd.Run()

	kg := cfg.SSHKeygenPath()
	if exec.Command(kg, "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).Run() != nil {
		writeJSON(w, map[string]any{"ok": false, "error": "未能記錄 host key（B 是否可連線？）"})
		return
	}
	out, _ := exec.Command(kg, "-l", "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).CombinedOutput()
	writeJSON(w, map[string]any{"ok": true, "fingerprint": strings.TrimSpace(string(out))})
}

func (s *Server) handleAutostart(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		reg, task, _ := schedule.AutostartStatus()
		writeJSON(w, map[string]any{"registry": reg, "task": task})
		return
	}
	action := r.URL.Query().Get("action")
	switch action {
	case "uninstall":
		if err := schedule.UninstallAutostart(); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	case "install":
		exe, err := os.Executable()
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		method := schedule.Method(r.URL.Query().Get("method"))
		if method != schedule.MethodRegistry && method != schedule.MethodTask {
			method = schedule.MethodRegistry
		}
		mode := r.URL.Query().Get("mode")
		if mode != "--daemon" && mode != "--tray" {
			mode = "--tray"
		}
		if err := schedule.InstallAutostart(exe, s.mgr.CfgPath(), method, mode); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"lines": s.logs.Lines()})
}
