package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/keystore"
	"lrssh/internal/sshrunner"
	"lrssh/internal/supervisor"
	"lrssh/internal/transport"
)

const tunnelPath = "/tunnel"

var (
	// 這些值會進到 ssh 的命令列與 ProxyCommand，故只收必要字元。
	validHost = regexp.MustCompile(`^[A-Za-z0-9:]([A-Za-z0-9.:_-]*[A-Za-z0-9])?$`)
	validUser = regexp.MustCompile(`^[\pL\pN_][\pL\pN._-]*$`)
	validPath = regexp.MustCompile(`^/[A-Za-z0-9/._~-]*$`)
)

// setupRequest 為精靈第一步與「自訂」欄位。零值代表使用者沒有指定，沿用既有值或預設。
type setupRequest struct {
	Host, User string
	Direct     bool // true：直接連 Mac 的 SSH；false：走加密網頁連線（wss）
	WSSURL     string
	Port       int
	Remote     int
	Local      int
}

// cleanHost 容忍使用者貼上整段網址或「主機:埠」；沒有寫埠則 port 為 0。
func cleanHost(h string) (host string, port int) {
	h = strings.TrimSpace(h)
	scheme := ""
	if i := strings.Index(h, "://"); i >= 0 {
		scheme, h = h[:i], h[i+3:]
	}
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	if name, p, err := net.SplitHostPort(h); err == nil {
		h = name
		if scheme == "" || scheme == "ssh" { // https://… 的埠是網頁的，不是 SSH 的
			port, _ = strconv.Atoi(p)
		}
	}
	return strings.TrimRight(h, "."), port
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, "other", err.Error())
		return
	}
	before, _ := config.Load(s.mgr.CfgPath())
	if code, err := s.applySetup(req); err != nil {
		fail(w, code, err.Error())
		return
	}
	// 金鑰不需要使用者決定任何事，直接備妥。
	if _, err := s.ensureKey(); err != nil {
		s.failKey(w, err)
		return
	}
	after, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	// 線路用的還是舊設定：對方已核對過就直接重接，否則後面的步驟會一直看到舊線路的狀態。
	// 尚未核對的新對象要先走指紋那一步，不可在此接通。
	if s.mgr.Stale() && s.hostPinned(after) {
		if err := s.mgr.Restart(); err != nil {
			fail(w, "config", err.Error())
			return
		}
	}
	writeJSON(w, map[string]any{"ok": true, "changed": !reflect.DeepEqual(before, after)})
}

// failKey 回報金鑰相關的失敗，並分辨「鑰匙打不開」與「這台根本沒有 OpenSSH」。
func (s *Server) failKey(w http.ResponseWriter, err error) {
	code := supervisor.CodeKey
	if c, e := config.Load(s.mgr.CfgPath()); e == nil {
		if _, e := exec.LookPath(c.SSHKeygenPath()); e != nil {
			code = supervisor.CodeNoSSH
		}
	}
	fail(w, code, err.Error())
}

func (s *Server) applySetup(req setupRequest) (code string, err error) {
	host, port := cleanHost(req.Host)
	name := strings.TrimSpace(req.User)
	if port > 0 {
		req.Port = port
	}
	if !validHost.MatchString(host) {
		return "bad_host", errors.New("網址格式不對")
	}
	if !validUser.MatchString(name) {
		return "bad_user", errors.New("登入名稱格式不對")
	}
	custom := strings.TrimSpace(req.WSSURL)
	if !req.Direct && custom != "" {
		u, err := url.Parse(custom)
		if err != nil || u.Scheme != "wss" || u.User != nil || u.RawQuery != "" ||
			!validHost.MatchString(u.Hostname()) || !validPath.MatchString(u.Path) {
			return "bad_wss", errors.New("加密網頁網址需為 wss://網域/路徑 的格式")
		}
	}
	return "config", s.editConfig(true, func(c *config.Config) error {
		hostChanged := c.Server.Host != host
		c.Server.Host, c.Server.User = host, name
		switch {
		case req.Direct:
			c.Server.WSSURL = ""
		case custom != "":
			c.Server.WSSURL = custom
		case c.Server.WSSURL == "" || hostChanged:
			c.Server.WSSURL = "wss://" + host + tunnelPath
		}
		if req.Port > 0 {
			c.Server.Port = req.Port
		}
		// 只動第一條轉發，其餘是使用者自己加的，不可遺失。
		if len(c.Forwards) == 0 {
			c.Forwards = []config.Forward{{Remote: 7022, Local: 22}}
		}
		if req.Remote > 0 {
			c.Forwards[0].Remote = req.Remote
		}
		if req.Local > 0 {
			c.Forwards[0].Local = req.Local
		}
		if c.Server.IdentityDPAPI == "" && c.Server.IdentityFile == "" {
			c.Server.IdentityDPAPI = config.DefaultIdentityDPAPI
		}
		if c.Server.KnownHostsFile == "" {
			c.Server.KnownHostsFile = "./keys/known_hosts"
		}
		return nil
	})
}

// editConfig 讀出設定檔、套用 f、驗證後寫回。內容無法解析時拒絕動它，以免毀掉使用者的資料。
// create 為 true 時，檔案不存在就從空白設定開始。
func (s *Server) editConfig(create bool, f func(*config.Config) error) error {
	var c config.Config
	b, err := os.ReadFile(s.mgr.CfgPath())
	switch {
	case err == nil:
		if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &c); err != nil {
			return fmt.Errorf("設定檔內容已損壞，為免資料遺失先不改它；請到「設定 → 原始設定檔」修正: %w", err)
		}
	case !create || !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := f(&c); err != nil {
		return err
	}
	out, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return err
	}
	return s.writeConfig(append(out, '\n'))
}

// writeConfig 驗證後以置換方式寫入，並保留上一版為 .bak。
func (s *Server) writeConfig(data []byte) error {
	path := s.mgr.CfgPath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := config.Load(tmp); err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && !bytes.Equal(old, data) {
		if err := os.WriteFile(path+".bak", old, 0o600); err != nil {
			return err
		}
	}
	return os.Rename(tmp, path)
}

func (s *Server) handleConfigGet(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "text": string(b), "path": s.mgr.CfgPath()})
}

func (s *Server) handleConfigPut(w http.ResponseWriter, r *http.Request) {
	var body struct{ Text string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, "other", err.Error())
		return
	}
	if err := s.writeConfig([]byte(body.Text)); err != nil {
		fail(w, "config", err.Error())
		return
	}
	ok(w)
}

// keep 為「什麼時候保持連線」。
type keep struct {
	Mode    string `json:"mode"`           // always / idle / daily / custom
	Minutes int    `json:"minutes"`        // 無人使用幾分鐘後關閉
	Time    string `json:"time,omitempty"` // daily 的開啟時間 HH:MM
	Cron    string `json:"cron,omitempty"` // custom 的原始排程
}

var dailyCron = regexp.MustCompile(`^(\d{1,2}) (\d{1,2}) \* \* \*$`)

func keepOf(c *config.Config) keep {
	k := keep{Mode: "always", Minutes: max(c.Idle.WindowSeconds, 0) / 60}
	if c.Idle.WindowSeconds > 0 {
		k.Mode, k.Minutes = "idle", max(k.Minutes, 1)
	}
	if cron := c.Schedule.OpenCron; cron != "" {
		if m := dailyCron.FindStringSubmatch(cron); m != nil {
			mm, _ := strconv.Atoi(m[1])
			hh, _ := strconv.Atoi(m[2])
			k.Mode, k.Time = "daily", fmt.Sprintf("%02d:%02d", hh, mm)
		} else {
			k.Mode, k.Cron = "custom", cron
		}
	}
	return k
}

func (s *Server) handleKeep(w http.ResponseWriter, r *http.Request) {
	var k keep
	if err := json.NewDecoder(r.Body).Decode(&k); err != nil {
		fail(w, "other", err.Error())
		return
	}
	err := s.editConfig(false, func(c *config.Config) error {
		if k.Mode != "always" && (k.Minutes < 1 || k.Minutes > 24*60) {
			return errors.New("分鐘數需在 1 到 1440 之間")
		}
		switch k.Mode {
		case "always":
			c.Idle.WindowSeconds, c.Schedule.OpenCron = 0, ""
		case "idle":
			c.Idle.WindowSeconds, c.Schedule.OpenCron = k.Minutes*60, ""
		case "daily":
			t, err := time.Parse("15:04", k.Time)
			if err != nil {
				return errors.New("時間格式需為 HH:MM")
			}
			c.Idle.WindowSeconds = k.Minutes * 60
			c.Schedule.OpenCron = fmt.Sprintf("%d %d * * *", t.Minute(), t.Hour())
		default:
			return errors.New("未知的模式")
		}
		return nil
	})
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	ok(w)
}

func pubPath(c *config.Config) string {
	if c.Server.IdentityDPAPI != "" {
		return strings.TrimSuffix(c.Server.IdentityDPAPI, ".dpapi") + ".pub"
	}
	return c.Server.IdentityFile + ".pub"
}

func keyReady(c *config.Config) bool {
	p := c.Server.IdentityDPAPI
	if p == "" {
		p = c.Server.IdentityFile
	}
	_, err := os.Stat(p)
	return p != "" && err == nil
}

// ensureKey 確保這台有可用的金鑰並回傳公鑰；已有的私鑰絕不覆寫。
func (s *Server) ensureKey() (pub []byte, err error) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		return nil, err
	}
	dest := c.Server.IdentityDPAPI
	if dest == "" { // 使用者自備的一般金鑰
		return os.ReadFile(pubPath(c))
	}
	var priv []byte
	if keyReady(c) {
		if priv, err = keystore.LoadDecrypted(dest); err != nil {
			return nil, err
		}
		if pub, err = os.ReadFile(pubPath(c)); err == nil {
			return pub, nil
		}
		if pub, err = keystore.PublicFromPrivate(c.SSHKeygenPath(), priv); err != nil {
			return nil, err
		}
	} else {
		priv, pub, err = keystore.GenerateEd25519(c.SSHKeygenPath(), "wisp")
		if err != nil {
			return nil, err
		}
		if err = keystore.SaveEncrypted(dest, priv); err != nil {
			return nil, err
		}
	}
	return pub, os.WriteFile(pubPath(c), pub, 0o644)
}

// handleKey 重新產生金鑰（舊的改名保留）。僅在現有金鑰解不開時由介面提供。
func (s *Server) handleKey(w http.ResponseWriter, r *http.Request) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	if _, err := s.ensureKey(); err == nil {
		ok(w) // 現有金鑰其實可用，不動它
		return
	}
	if dest := c.Server.IdentityDPAPI; dest != "" && keyReady(c) {
		suffix := time.Now().Format(".20060102-150405.old")
		if err := os.Rename(dest, dest+suffix); err != nil {
			s.failKey(w, err)
			return
		}
		_ = os.Rename(pubPath(c), pubPath(c)+suffix)
	}
	if _, err := s.ensureKey(); err != nil {
		s.failKey(w, err)
		return
	}
	ok(w)
}

// macCheck 為檢查 Mac 連不連得到的結果。
type macCheck struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
	Target string `json:"target"`
	At     int64  `json:"at"`
}

func macTarget(c *config.Config) string {
	if c.Server.WSSURL != "" {
		return c.Server.WSSURL
	}
	return net.JoinHostPort(c.Server.Host, strconv.Itoa(c.Server.Port))
}

// handleCheckMac 走和正式連線相同的路徑，確認另一頭真的有 SSH 服務回應。
// 只在使用者按下時檢查：新版 sshd 會懲罰頻繁連入卻不登入的來源。
func (s *Server) handleCheckMac(w http.ResponseWriter, r *http.Request) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	m := &macCheck{Target: macTarget(c), At: time.Now().UnixMilli()}
	if c.Server.WSSURL != "" {
		err = transport.ProbeWSS(ctx, c.Server.WSSURL, c.Server.WSSInsecure)
	} else {
		err = transport.ProbeTCP(ctx, m.Target)
	}
	m.OK, m.Code = err == nil, transport.CodeOf(err)
	if err != nil {
		m.Detail = err.Error()
	}
	s.mu.Lock()
	s.mac = m
	s.mu.Unlock()
	writeJSON(w, map[string]any{"ok": m.OK, "code": m.Code, "error": m.Detail})
}

// handleIdentity 取得 Mac 的指紋供核對；此時尚未信任任何東西。
func (s *Server) handleIdentity(w http.ResponseWriter, r *http.Request) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	hk, output, err := sshrunner.ScanHostKey(ctx, c)
	if errors.Is(err, sshrunner.ErrNoHostKey) {
		code, detail := supervisor.Diagnose(output)
		if ctx.Err() != nil {
			code = transport.CodeTimeout
		}
		fail(w, code, detail)
		return
	}
	if err != nil {
		s.failKey(w, err)
		return
	}
	s.mu.Lock()
	s.pending = &hk
	s.mu.Unlock()
	writeJSON(w, map[string]any{"ok": true, "fingerprint": hk.Fingerprint})
}

// handleTrust 在使用者核對後才寫入 known_hosts。
func (s *Server) handleTrust(w http.ResponseWriter, r *http.Request) {
	var body struct{ Fingerprint string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, "other", err.Error())
		return
	}
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	s.mu.Lock()
	hk := s.pending
	s.mu.Unlock()
	if hk == nil || hk.Fingerprint != body.Fingerprint || hk.Name != c.Server.KnownHostsName() {
		fail(w, "stale", "指紋已過期，請重新取得")
		return
	}
	if err := sshrunner.TrustHostKey(c, *hk); err != nil {
		fail(w, "other", err.Error())
		return
	}
	s.mu.Lock()
	s.pending = nil
	s.mu.Unlock()
	ok(w)
}

// handleGuide 依目前設定產生要在兩台電腦上執行的指令。
func (s *Server) handleGuide(w http.ResponseWriter, r *http.Request) {
	c, err := config.Load(s.mgr.CfgPath())
	if err != nil {
		fail(w, "config", err.Error())
		return
	}
	pub, err := s.ensureKey()
	if err != nil {
		s.failKey(w, err)
		return
	}
	name := "Windows帳號"
	if u, err := user.Current(); err == nil {
		name = u.Username[strings.LastIndex(u.Username, `\`)+1:]
	}
	writeJSON(w, map[string]any{
		"ok":          true,
		"macCommand":  macCommand(c.Server.User, pub, c.Server.IdentityDPAPI != ""),
		"macInstall":  "sudo bash setup-macos.sh",
		"fingerprint": fingerprintCommand,
		"windows": "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0\n" +
			"Set-Service sshd -StartupType Automatic\n" +
			"Start-Service sshd",
		"firewall": "Disable-NetFirewallRule -Name OpenSSH-Server-In-TCP",
		"winUser":  name,
		"port":     c.Forwards[0].Remote,
		"sftp":     fmt.Sprintf("sftp -P %d %s@localhost", c.Forwards[0].Remote, shQuote(name)),
	})
}

// fingerprintCommand 印出 Mac 自己的指紋。用 ssh-keyscan 連自己而非直接讀檔：
// 全新的 Mac 在第一次有人連入時才會產生 host key，而且這樣順便驗證「遠端登入」真的開了。
const fingerprintCommand = "ssh-keyscan -T 15 -t ed25519 localhost 2>/dev/null | ssh-keygen -lf - 2>/dev/null" +
	" || echo '遠端登入還沒開。請先到系統設定打開它，再貼一次。'"

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// macCommand 產生可整段貼上的指令：記住這台電腦的鑰匙，並印出 Mac 的指紋。不需要 sudo。
//   - 包在 if 裡，shell 會先讀完整段才執行；不放註解，因為互動式 zsh 不認得 #。
//   - 先移除同一把鑰匙的舊行：sshd 只看第一個符合的，舊的寬鬆限制會蓋過新的。
//   - ours 為 false 代表使用者自備的鑰匙，可能另有用途，只在沒有時加入。
func macCommand(macUser string, pub []byte, ours bool) string {
	line := keystore.AuthorizedKeysLine(pub)
	body := strings.TrimSpace(string(pub))
	if f := strings.Fields(body); len(f) >= 2 {
		body = f[1]
	}
	var write string
	if ours {
		write = "  cp ~/.ssh/authorized_keys ~/.ssh/authorized_keys.bak\n" +
			"  grep -vF " + shQuote(body) + " ~/.ssh/authorized_keys.bak > ~/.ssh/authorized_keys\n" +
			"  printf '%s\\n' " + shQuote(line) + " >> ~/.ssh/authorized_keys\n"
	} else {
		write = "  grep -qF " + shQuote(body) + " ~/.ssh/authorized_keys || printf '\\n%s\\n' " + shQuote(line) + " >> ~/.ssh/authorized_keys\n"
	}
	return "if [ \"$(whoami)\" = " + shQuote(macUser) + " ]; then\n" +
		"  mkdir -p ~/.ssh && touch ~/.ssh/authorized_keys\n" + write +
		"  chmod 700 ~/.ssh && chmod 600 ~/.ssh/authorized_keys\n" +
		"  " + fingerprintCommand + "\n" +
		"else echo " + shQuote("這不是 "+macUser+" 的帳號，請先切換到 "+macUser+" 再貼一次。") + "\nfi"
}
