// Package config loads and validates lrssh configuration.
//
// PoC 階段採 stdlib JSON（零外部相依）；YAML 可於後續加入。
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"lrssh/internal/i18n"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// DefaultIdentityDPAPI 為 --keygen 在未設定 identity_dpapi 時的存放位置（相對設定檔資料夾）。
	DefaultIdentityDPAPI = "./keys/id_ed25519.dpapi"

	// 範例設定的佔位值；--doctor 據此判斷使用者是否已編輯。
	placeholderPrefix = "CHANGE_ME"
	placeholderUser   = placeholderPrefix + "_user"
	placeholderHost   = "b.example.com"
)

// utf8BOM 為 Windows 編輯器常見的位元組順序標記。
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Forward 描述一條反向轉發： B:Remote -> A:LocalHost:Local
type Forward struct {
	Remote    int    `json:"remote"`               // B 端監聽埠
	Local     int    `json:"local"`                // A 端目標埠
	LocalHost string `json:"local_host,omitempty"` // A 端目標主機，預設 127.0.0.1
}

// B 端的系統；決定介面給的步驟與指令，不影響連線方式。
const (
	Mac     = "mac"
	Linux   = "linux"
	Windows = "windows"
)

// Server 為 B 端（固定 IP）連線資訊
type Server struct {
	OS           string `json:"os,omitempty"` // mac（預設）、linux 或 windows
	Host         string `json:"host"`
	Port         int    `json:"port"` // B 的 ssh 埠；WSS 模式下此值僅供 known_hosts 標示
	User         string `json:"user"`
	IdentityFile string `json:"identity_file,omitempty"`
	// IdentityDPAPI 若設定，私鑰以 DPAPI 加密存放於此路徑；執行時解密到暫存檔供 ssh 使用。
	// 優先於 IdentityFile。以 lrssh --keygen 產生。
	IdentityDPAPI  string `json:"identity_dpapi,omitempty"`
	KnownHostsFile string `json:"known_hosts_file,omitempty"`
	// GatewayPorts 為 true 時以 0.0.0.0 綁定（需 B 端 sshd 允許）；
	// 預設 false → localhost 綁定（較安全，B 本機 ssh 連入即可）。
	GatewayPorts bool `json:"gateway_ports,omitempty"`
	// WSSURL 若設定，ssh 將透過此 WebSocket(TLS) 端點走 ProxyCommand，
	// 把流量偽裝成 HTTPS（見 ARCHITECTURE.md §2）。留空則 443/22 直連。
	WSSURL string `json:"wss_url,omitempty"`
	// WSSInsecure 略過 TLS 憑證驗證，僅供自簽憑證測試，正式環境請勿開啟。
	WSSInsecure bool `json:"wss_insecure,omitempty"`
}

// Idle 閒置關閉設定
type Idle struct {
	WindowSeconds int `json:"window_seconds"` // 無人使用多久後關閉（秒）；0 = 一直保持連線
	MinKB         int `json:"min_kb"`         // 窗內增量低於此 KB 判閒置
}

// Reconnect 重連策略
type Reconnect struct {
	MaxBackoffSeconds     int `json:"max_backoff_seconds"`
	DegradedAfterFailures int `json:"degraded_after_failures"`
}

// Schedule 排程設定
type Schedule struct {
	// OpenCron 為 5 欄位 cron 式（如 "0 9 * * *"）。
	// 設定後：閒置關閉 → 等下個排程時間再開；開著時排程到點不動作。
	// 留空 → 不排程（開機即維持；若 idle 關閉則需手動/重啟再開）。
	OpenCron string `json:"open_cron,omitempty"`
}

// Config 為整體設定
type Config struct {
	Server    Server    `json:"server"`
	Forwards  []Forward `json:"forwards"`
	Idle      Idle      `json:"idle"`
	Reconnect Reconnect `json:"reconnect"`
	Schedule  Schedule  `json:"schedule"`
	SSHPath   string    `json:"ssh_path,omitempty"` // 留空則自動偵測
}

// Load 讀取設定檔並套用預設值與驗證。
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, i18n.Errorf("讀取設定檔失敗: %w", err)
	}
	b = bytes.TrimPrefix(b, utf8BOM) // 容忍 Windows 編輯器的 UTF-8 BOM
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, i18n.Errorf("解析設定檔失敗: %w", err)
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	// 設定檔中的相對路徑一律以「設定檔所在資料夾」為基準，
	// 避免自啟時工作目錄不同而找不到金鑰/known_hosts。
	c.Server.IdentityFile = ResolvePath(path, c.Server.IdentityFile)
	c.Server.IdentityDPAPI = ResolvePath(path, c.Server.IdentityDPAPI)
	c.Server.KnownHostsFile = ResolvePath(path, c.Server.KnownHostsFile)
	return &c, nil
}

// ResolvePath 將設定檔中的路徑 p 解析為字面路徑（不再含 ssh 會展開的語法）：
//   - 開頭的 ~ 與 %d 展開為家目錄（與 ssh 相同）
//   - 空字串、ssh 的 "none"、絕對路徑（含 /dev/null）維持原樣
//   - 其餘以設定檔 cfgPath 所在資料夾為基準
func ResolvePath(cfgPath, p string) string {
	if p == "" || strings.EqualFold(p, "none") {
		return p
	}
	for _, prefix := range []string{"~", "%d"} {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || (rest != "" && !os.IsPathSeparator(rest[0])) {
			continue
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
		return p
	}
	// Windows 的 IsAbs 不含無磁碟代號的 "/x"，故另外判斷開頭分隔符。
	if filepath.IsAbs(p) || os.IsPathSeparator(p[0]) {
		return p
	}
	base, err := filepath.Abs(filepath.Dir(cfgPath))
	if err != nil {
		return p
	}
	return filepath.Join(base, p)
}

// UneditedFields 回傳仍為範例佔位值的欄位名稱。
func (s Server) UneditedFields() []string {
	var out []string
	if strings.HasPrefix(s.User, placeholderPrefix) {
		out = append(out, "server.user")
	}
	if s.Host == placeholderHost {
		out = append(out, "server.host")
	}
	if strings.Contains(s.WSSURL, "//"+placeholderHost) {
		out = append(out, "server.wss_url")
	}
	return out
}

// KnownHostsName 回傳 ssh 在 known_hosts 中記錄此主機的名稱：
// 埠為 22 時是 host，否則是 [host]:port。
func (s Server) KnownHostsName() string {
	if s.Port == 0 || s.Port == 22 {
		return s.Host
	}
	return fmt.Sprintf("[%s]:%d", s.Host, s.Port)
}

func (c *Config) applyDefaults() {
	if c.Server.OS == "" {
		c.Server.OS = Mac
	}
	if c.Server.Port == 0 {
		c.Server.Port = 22
	}
	if c.Idle.MinKB == 0 {
		c.Idle.MinKB = 8
	}
	if c.Reconnect.MaxBackoffSeconds == 0 {
		c.Reconnect.MaxBackoffSeconds = 60
	}
	if c.Reconnect.DegradedAfterFailures == 0 {
		c.Reconnect.DegradedAfterFailures = 10
	}
	for i := range c.Forwards {
		// 固定用 IPv4：Windows 的 ssh 對 localhost 會先試 ::1，即使沒人在聽也當作
		// 已連上，只聽 IPv4 的服務就會變成「連得到卻拿不到資料」。
		if h := c.Forwards[i].LocalHost; h == "" || strings.EqualFold(h, "localhost") {
			c.Forwards[i].LocalHost = "127.0.0.1"
		}
	}
	if c.SSHPath == "" {
		c.SSHPath = DefaultSSHPath()
	}
}

func (c *Config) validate() error {
	switch c.Server.OS {
	case Mac, Linux, Windows:
	default:
		return i18n.Errorf("server.os 只能是 mac、linux 或 windows")
	}
	if c.Server.Host == "" {
		return i18n.Errorf("server.host 未設定")
	}
	if c.Server.User == "" {
		return i18n.Errorf("server.user 未設定")
	}
	if len(c.Forwards) == 0 {
		return i18n.Errorf("forwards 至少需一條")
	}
	for i, f := range c.Forwards {
		if f.Remote <= 0 || f.Local <= 0 {
			return i18n.Errorf("forwards[%d] 埠無效", i)
		}
	}
	return nil
}

// DefaultSSHPath 回傳平台預設 ssh 路徑。
func DefaultSSHPath() string {
	if runtime.GOOS == "windows" {
		return `C:\Windows\System32\OpenSSH\ssh.exe`
	}
	return "ssh"
}

// SSHKeygenPath 依 ssh 路徑推得同目錄的 ssh-keygen 路徑。
func (c *Config) SSHKeygenPath() string {
	dir := filepath.Dir(c.SSHPath)
	name := "ssh-keygen"
	if runtime.GOOS == "windows" {
		name = "ssh-keygen.exe"
	}
	if dir == "." || dir == "" {
		return name
	}
	return filepath.Join(dir, name)
}

// Sample 產生範例設定內容。
func Sample() []byte {
	c := Config{
		Server: Server{
			OS:             Mac,
			Host:           placeholderHost,
			Port:           22,
			User:           placeholderUser,
			IdentityFile:   "",
			IdentityDPAPI:  DefaultIdentityDPAPI,
			KnownHostsFile: "./keys/known_hosts",
			GatewayPorts:   false,
			WSSURL:         "wss://" + placeholderHost + "/tunnel",
			WSSInsecure:    false,
		},
		Forwards: []Forward{
			{Remote: 7022, Local: 22, LocalHost: "localhost"},
			{Remote: 7389, Local: 3389, LocalHost: "localhost"},
		},
		Idle:      Idle{WindowSeconds: 0, MinKB: 8},
		Reconnect: Reconnect{MaxBackoffSeconds: 60, DegradedAfterFailures: 10},
		Schedule:  Schedule{OpenCron: ""},
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return append(b, '\n')
}
