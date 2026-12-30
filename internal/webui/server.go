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
	"net/url"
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
	mux.HandleFunc("/api/deployguide", s.auth(s.handleDeployGuide))
	mux.HandleFunc("/api/progress", s.auth(s.handleProgress))
	mux.HandleFunc("/api/setup", s.auth(s.handleSetup))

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
	pubPath := strings.TrimSuffix(dest, ".dpapi") + ".pub"

	// 已有金鑰：冪等處理——確保 .pub 存在（必要時由加密私鑰還原），回傳授權行，不覆寫私鑰。
	if fileExists(dest) {
		pub, e := os.ReadFile(pubPath)
		if e != nil {
			priv, de := keystore.LoadDecrypted(dest)
			if de != nil {
				writeJSON(w, map[string]any{"ok": false, "error": de.Error()})
				return
			}
			pub, e = keystore.PublicFromPrivate(cfg.SSHKeygenPath(), priv)
			if e != nil {
				writeJSON(w, map[string]any{"ok": false, "error": e.Error()})
				return
			}
			os.WriteFile(pubPath, pub, 0o644)
		}
		writeJSON(w, map[string]any{"ok": true, "authLine": keystore.AuthorizedKeysLine(pub), "existed": true})
		return
	}

	// 全新產生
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
	os.WriteFile(pubPath, pub, 0o644)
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

// handleDeployGuide 依目前設定動態產生 B 端(macOS) 部署逐步指令。
func (s *Server) handleDeployGuide(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	domain := cfg.Server.Host
	if cfg.Server.WSSURL != "" {
		if u, e := url.Parse(cfg.Server.WSSURL); e == nil && u.Hostname() != "" {
			domain = u.Hostname()
		}
	}
	user := cfg.Server.User
	remote := 7022
	local := 22
	if len(cfg.Forwards) > 0 {
		remote, local = cfg.Forwards[0].Remote, cfg.Forwards[0].Local
	}

	authLine := "（尚未產生金鑰，請先到「金鑰」分頁按『產生金鑰』）"
	pubPath := strings.TrimSuffix(cfg.Server.IdentityDPAPI, ".dpapi") + ".pub"
	if pub, e := os.ReadFile(pubPath); e == nil {
		authLine = keystore.AuthorizedKeysLine(pub)
	}

	type step struct {
		Title string `json:"title"`
		Desc  string `json:"desc"`
		Code  string `json:"code"`
	}
	steps := []step{
		{
			Title: "在 Mac：複製檔案",
			Desc:  "把 lrssh 的 macOS 執行檔（Intel 用 lrssh-darwin-amd64、Apple Silicon 用 lrssh-darwin-arm64）、TLS 憑證（domain.cert.pem、private.key.pem）、以及 setup-macos.sh 放到 Mac 同一個資料夾。",
			Code:  "",
		},
		{
			Title: "在 Mac：開啟遠端登入",
			Desc:  "讓安全通道能連入 Mac。",
			Code:  "sudo systemsetup -setremotelogin on",
		},
		{
			Title: "在 Mac：加入授權公鑰（" + user + " 帳號）",
			Desc:  "這把金鑰只能做轉發（restrict），不能登入 shell。在 Mac 上（以 " + user + " 登入）執行：",
			Code: "mkdir -p ~/.ssh && chmod 700 ~/.ssh\n" +
				"echo '" + authLine + "' >> ~/.ssh/authorized_keys\n" +
				"chmod 600 ~/.ssh/authorized_keys",
		},
		{
			Title: "在 Mac：安裝並啟動服務",
			Desc:  "在放檔案的資料夾執行安裝腳本，會裝好程式、憑證，並常駐背景服務（TLS :443 → 本機 sshd）。",
			Code:  "sudo bash setup-macos.sh",
		},
		{
			Title: "在 Mac：驗證對外正常",
			Desc:  "任何地方執行，應回 200 It works.（代表 " + domain + " 的 443 已就緒）。完成後回本視窗按「檢查 B 端是否就緒」。",
			Code:  "curl -I https://" + domain + "/",
		},
		{
			Title: "在這台 Windows：開啟檔案分享服務",
			Desc:  "備份時 Mac 會透過通道連回這台電腦拉資料，所以這台需要 OpenSSH Server。請開『以系統管理員執行的 PowerShell』：",
			Code: "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0\n" +
				"Set-Service sshd -StartupType Automatic\n" +
				"Start-Service sshd",
		},
		{
			Title: "回到本視窗：完成連線",
			Desc:  "以上都完成後，在步驟 4 按『記錄並顯示指紋』核對一致，再到步驟 5 按『立即連線』。",
			Code:  "",
		},
		{
			Title: "日後備份：用 FreeFileSync",
			Desc:  "通道建立後，在 Mac 用 FreeFileSync 以 SFTP 連到 localhost:" + itoa(remote) + "（通到這台 Windows），帳號密碼用這台 Windows 的登入帳密。",
			Code:  "",
		},
	}
	_ = local

	writeJSON(w, map[string]any{
		"ok":       true,
		"domain":   domain,
		"user":     user,
		"authLine": authLine,
		"steps":    steps,
	})
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

// probeB 以 TCP 連線探測 B 端 :443（或 WSS 指定埠）是否可達。
// 用可達性而非 HTTP，容忍自簽憑證、避免阻塞過久。
func probeB(hostport string) bool {
	if hostport == "" {
		return false
	}
	c, err := net.DialTimeout("tcp", hostport, 2*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// wssTarget 由設定推得要探測的 host:port。
func wssTarget(cfg *config.Config, domain string) string {
	if cfg.Server.WSSURL != "" {
		if u, e := url.Parse(cfg.Server.WSSURL); e == nil && u.Host != "" {
			h := u.Host
			if !strings.Contains(h, ":") {
				h += ":443"
			}
			return h
		}
	}
	if domain == "" {
		return ""
	}
	return domain + ":443"
}

func keyPresent(cfg *config.Config) bool {
	if cfg.Server.IdentityDPAPI == "" {
		return cfg.Server.IdentityFile != "" && fileExists(cfg.Server.IdentityFile)
	}
	pubPath := strings.TrimSuffix(cfg.Server.IdentityDPAPI, ".dpapi") + ".pub"
	return fileExists(cfg.Server.IdentityDPAPI) || fileExists(pubPath)
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func hostPinned(cfg *config.Config) bool {
	if cfg.Server.KnownHostsFile == "" {
		return false
	}
	return exec.Command(cfg.SSHKeygenPath(), "-F", cfg.Server.Host, "-f", cfg.Server.KnownHostsFile).Run() == nil
}

// handleProgress 以 doctor 式邏輯回傳每步完成狀態與「下一步」。
func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	type pstep struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Done  bool   `json:"done"`
	}
	cfg, err := config.Load(s.mgr.CfgPath())
	connected := s.mgr.State().String() == "CONNECTED"

	cfgOK := err == nil
	userSet := cfgOK && cfg.Server.User != "" && cfg.Server.User != "CHANGE_ME_mac_user" && cfg.Server.Host != ""
	hasKey := cfgOK && keyPresent(cfg)
	domain := ""
	if cfgOK {
		domain = cfg.Server.Host
		if cfg.Server.WSSURL != "" {
			if u, e := url.Parse(cfg.Server.WSSURL); e == nil && u.Hostname() != "" {
				domain = u.Hostname()
			}
		}
	}
	bReady := false
	pinned := false
	if cfgOK {
		bReady = probeB(wssTarget(cfg, domain))
		pinned = hostPinned(cfg)
	}

	steps := []pstep{
		{"config", "設定連線目標", userSet},
		{"key", "產生金鑰", hasKey},
		{"deployB", "部署 B 端（Mac）", bReady},
		{"pin", "核對 B 端身分", pinned},
		{"connect", "建立連線", connected},
	}
	next := ""
	nextHint := ""
	for _, st := range steps {
		if !st.Done {
			next = st.ID
			break
		}
	}
	switch next {
	case "config":
		nextHint = "填寫 B 端網址與帳號"
	case "key":
		nextHint = "產生這台電腦的身分金鑰"
	case "deployB":
		nextHint = "在 Mac 上完成部署（本頁有逐步指令）"
	case "pin":
		nextHint = "核對並記住 B 端的身分指紋"
	case "connect":
		nextHint = "建立通道連線"
	case "":
		nextHint = "全部完成，通道已連線"
	}
	writeJSON(w, map[string]any{
		"ok": cfgOK, "steps": steps, "next": next, "nextHint": nextHint,
		"connected": connected, "bReady": bReady, "domain": domain,
	})
}

// handleSetup 以表單欄位安全地寫入設定（保留其他欄位，自動帶入金鑰/known_hosts 預設路徑）。
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host, WSSURL, User string
		Remote, Local      int
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	path := s.mgr.CfgPath()
	var c config.Config
	if b, err := os.ReadFile(path); err == nil {
		b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
		json.Unmarshal(b, &c)
	} else {
		json.Unmarshal(config.Sample(), &c)
	}
	c.Server.Host = strings.TrimSpace(req.Host)
	c.Server.WSSURL = strings.TrimSpace(req.WSSURL)
	c.Server.User = strings.TrimSpace(req.User)
	if req.Remote > 0 && req.Local > 0 {
		c.Forwards = []config.Forward{{Remote: req.Remote, Local: req.Local, LocalHost: "localhost"}}
	}
	if c.Server.IdentityDPAPI == "" {
		c.Server.IdentityDPAPI = "./keys/id_ed25519.dpapi"
	}
	if c.Server.KnownHostsFile == "" {
		c.Server.KnownHostsFile = "./keys/known_hosts"
	}
	out, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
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
	writeJSON(w, map[string]any{"ok": true})
}
