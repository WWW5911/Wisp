package supervisor

import (
	"regexp"
	"strings"
)

// Stage 為一次連線走到哪一步；介面據此逐段點亮路徑。
type Stage int

const (
	StageNone   Stage = iota // 還沒找到 Mac
	StageFound               // Mac 的 SSH 服務有回應
	StageTrust               // 雙方身分都確認
	StageTunnel              // 反向通道已開
)

// 失敗代碼（另含 transport 的 dns/refused/timeout/tls/path/no_sshd）。
const (
	CodeHostChanged = "host_changed" // Mac 的指紋和記錄不同
	CodeHostUnknown = "host_unknown" // 尚未確認過 Mac 的指紋
	CodeAuth        = "auth"         // Mac 不接受這把金鑰
	CodePortBusy    = "port_busy"    // Mac 上的轉發埠已被占用
	CodeKey         = "key"          // 這台的私鑰讀不到或解不開
	CodeNoSSH       = "no_ssh"       // 這台沒有 OpenSSH 用戶端
	CodeLost        = "lost"         // 連上後中斷
	CodeOther       = "other"
)

var wstunnelCode = regexp.MustCompile(`wstunnel\[(\w+)\]`)

// classify 由一行 ssh 輸出判讀失敗原因；無關者回傳空字串。
func classify(line string) string {
	if m := wstunnelCode.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	for _, r := range []struct{ sub, code string }{
		{"REMOTE HOST IDENTIFICATION HAS CHANGED", CodeHostChanged},
		{"host key is known for", CodeHostUnknown},
		{"Permission denied", CodeAuth},
		{"remote port forwarding failed", CodePortBusy},
		{"Could not resolve hostname", "dns"},
		{"Connection refused", "refused"},
		{"Connection timed out", "timeout"},
		{"Operation timed out", "timeout"},
		{"kex_exchange_identification", "no_sshd"},
	} {
		if strings.Contains(line, r.sub) {
			return r.code
		}
	}
	return ""
}

// fatal 回報此原因重試也不會好，必須由人處理。
func fatal(code string) bool {
	switch code {
	case CodeHostChanged, CodeHostUnknown, CodeKey, CodeNoSSH:
		return true
	}
	return false
}

// attempt 逐行判讀一次 ssh 執行的輸出。
type attempt struct {
	forwards int // 需成功的轉發數
	ok       int
	stage    Stage
	code     string
	detail   []string // ssh 原文（不含 debug 行）
	onTrust  func()
}

// feed 處理一行輸出；visible 表示該行值得寫入日誌。
func (a *attempt) feed(line string) (visible bool) {
	switch {
	case strings.HasPrefix(line, "debug1: Remote protocol version"):
		a.stage = max(a.stage, StageFound)
	case strings.HasPrefix(line, "Authenticated to "):
		a.stage = max(a.stage, StageTrust)
	case strings.HasPrefix(line, "debug1: remote forward success"):
		if a.ok++; a.ok >= a.forwards {
			a.stage = StageTunnel
		}
	}
	if strings.HasPrefix(line, "debug") || strings.HasPrefix(line, "OpenSSH_") || strings.TrimSpace(line) == "" {
		return false
	}
	// 第一個明確原因最接近根因，後續訊息多半是它的結果。
	if a.code == "" {
		a.code = classify(line)
	}
	if len(a.detail) < 20 {
		a.detail = append(a.detail, line)
	}
	return true
}

// Diagnose 由一段完整的 ssh 輸出判讀失敗原因與可讀的原文。
func Diagnose(output string) (code, detail string) {
	a := &attempt{}
	for line := range strings.Lines(output) {
		a.feed(strings.TrimRight(line, "\r\n"))
	}
	if a.code == "" {
		a.code = CodeOther
		if a.stage == StageNone {
			a.code = "no_sshd"
		}
	}
	return a.code, strings.Join(a.detail, "\n")
}
