package supervisor

import (
	"strings"
	"testing"
)

// 以下輸出擷取自 Windows OpenSSH 9.5 的實際執行結果。
func TestDiagnose(t *testing.T) {
	for name, tc := range map[string]struct{ out, code string }{
		"金鑰未授權": {"debug1: Remote protocol version 2.0, remote software version OpenSSH_9.6\r\ndebug1: No more authentication methods to try.\r\namy@mac: Permission denied (publickey).\r\n", CodeAuth},
		"拒絕連線":  {"debug1: connect to address 1.2.3.4 port 22: Connection refused\r\nssh: connect to host mac port 22: Connection refused\r\n", "refused"},
		"網域錯誤":  {"ssh: Could not resolve hostname nope.invalid: \ufffd\r\n", "dns"},
		"埠被占用":  {"Authenticated to mac ([1.2.3.4]:22) using \"publickey\".\r\nError: remote port forwarding failed for listen port 7022\r\n", CodePortBusy},
		"指紋改變":  {"@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\nHost key verification failed.\r\n", CodeHostChanged},
		"未核對":   {"No ED25519 host key is known for mac and you have requested strict checking.\r\nHost key verification failed.\r\n", CodeHostUnknown},
		"憑證":    {"2026/12/31 09:05:55 wstunnel[tls]: WSS 連線失敗: x509: certificate has expired\r\nConnection closed by UNKNOWN port 65535\r\n", "tls"},
		"沒有回應者": {"Connection closed by UNKNOWN port 65535\r\n", "no_sshd"},
	} {
		if code, detail := Diagnose(tc.out); code != tc.code || strings.Contains(detail, "debug1") {
			t.Errorf("%s：得到 %q（%s），應為 %q", name, code, detail, tc.code)
		}
	}
}

func TestAttemptStages(t *testing.T) {
	a := &attempt{forwards: 2}
	for _, s := range []struct {
		line string
		want Stage
	}{
		{"debug1: Connection established.", StageNone},
		{"debug1: Remote protocol version 2.0, remote software version OpenSSH_9.6", StageFound},
		{`Authenticated to mac ([1.2.3.4]:22) using "publickey".`, StageTrust},
		{"debug1: remote forward success for: listen localhost:7022, connect 127.0.0.1:22", StageTrust},
		{"debug1: remote forward success for: listen localhost:7389, connect 127.0.0.1:3389", StageTunnel},
	} {
		if a.feed(s.line); a.stage != s.want {
			t.Errorf("%q 之後 stage=%d，應為 %d", s.line, a.stage, s.want)
		}
	}
}
