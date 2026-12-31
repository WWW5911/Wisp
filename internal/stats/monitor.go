package stats

import (
	"fmt"
	"lrssh/internal/i18n"
	"net"
)

// Target 為 A 端一個轉發目標（ssh 會對它開連線以服務被轉發的 session）。
type Target struct {
	Host string // 通常 localhost
	Port int
}

// Monitor 計算特定 ssh 行程目前服務中的轉發 session 數。
type Monitor struct {
	pid     uint32
	targets map[string]bool // "ip|port"
}

// NewMonitor 建立觀察器；pid 為 ssh 行程。
func NewMonitor(pid int, targets []Target) (*Monitor, error) {
	m := &Monitor{pid: uint32(pid), targets: map[string]bool{}}
	for _, t := range targets {
		ips, err := resolveSet(t.Host)
		if err != nil {
			return nil, i18n.Errorf("解析轉發目標 %s 失敗: %w", t.Host, err)
		}
		for ip := range ips {
			m.targets[key(ip, uint16(t.Port))] = true
		}
	}
	return m, nil
}

// Sessions 回傳 ssh 對轉發目標的 ESTABLISHED 連線數，即 Mac 目前連進來幾條。
func (m *Monitor) Sessions() (int, error) {
	conns, err := Snapshot()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range conns {
		if c.PID == m.pid && c.Established() && m.targets[key(c.RemoteIP.String(), c.RemotePort)] {
			n++
		}
	}
	return n, nil
}

func resolveSet(host string) (map[string]bool, error) {
	out := map[string]bool{}
	if ip := net.ParseIP(host); ip != nil {
		out[ip.String()] = true
		return out, nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		out[ip.String()] = true
	}
	// localhost 保險：補上兩種 loopback。
	if host == "localhost" {
		out["127.0.0.1"] = true
		out["::1"] = true
	}
	return out, nil
}

func key(ip string, port uint16) string {
	return fmt.Sprintf("%s|%d", ip, port)
}
