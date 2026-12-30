//go:build windows

package stats

import "testing"

func TestSnapshot(t *testing.T) {
	conns, err := Snapshot()
	if err != nil {
		t.Fatalf("Snapshot 失敗: %v", err)
	}
	if len(conns) == 0 {
		t.Fatal("預期至少一條 TCP 連線，得到 0（解析可能有誤）")
	}
	var established int
	for _, c := range conns {
		if c.LocalPort == 0 && c.RemotePort == 0 {
			t.Fatalf("連線埠解析異常：%+v", c)
		}
		if c.Established() {
			established++
		}
	}
	t.Logf("TCP 連線共 %d 條，其中 ESTABLISHED %d 條", len(conns), established)

	// 抽樣印前幾條 ESTABLISHED，肉眼確認位址/埠合理。
	shown := 0
	for _, c := range conns {
		if !c.Established() {
			continue
		}
		t.Logf("  pid=%d  %s:%d -> %s:%d", c.PID,
			c.LocalIP, c.LocalPort, c.RemoteIP, c.RemotePort)
		if shown++; shown >= 5 {
			break
		}
	}
}
