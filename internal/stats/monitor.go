package stats

import (
	"fmt"
	"net"
)

// Target 為 A 端一個轉發目標（ssh 會對它開連線以服務被轉發的 session）。
type Target struct {
	Host string // 通常 localhost
	Port int
}

// Sample 為一次取樣結果。
type Sample struct {
	Connected      bool // ssh 對 B 有 ESTABLISHED 連線
	ActiveSessions int  // ssh 對轉發目標的 ESTABLISHED 連線數（使用中的 session）
}

// Monitor 針對特定 ssh 行程觀察連線狀態。
type Monitor struct {
	pid        uint32
	serverIPs  map[string]bool
	serverPort uint16
	targets    map[string]bool // "ip|port"
}

// NewMonitor 建立觀察器。serverHost 可為主機名或 IP。
func NewMonitor(pid int, serverHost string, serverPort int, targets []Target) (*Monitor, error) {
	sIPs, err := resolveSet(serverHost)
	if err != nil {
		return nil, fmt.Errorf("解析 server 位址失敗: %w", err)
	}
	m := &Monitor{
		pid:        uint32(pid),
		serverIPs:  sIPs,
		serverPort: uint16(serverPort),
		targets:    map[string]bool{},
	}
	for _, t := range targets {
		ips, err := resolveSet(t.Host)
		if err != nil {
			return nil, fmt.Errorf("解析轉發目標 %s 失敗: %w", t.Host, err)
		}
		for ip := range ips {
			m.targets[key(ip, uint16(t.Port))] = true
		}
	}
	return m, nil
}

// Sample 取一次連線快照並彙整。
func (m *Monitor) Sample() (Sample, error) {
	conns, err := Snapshot()
	if err != nil {
		return Sample{}, err
	}
	var s Sample
	for _, c := range conns {
		if c.PID != m.pid || !c.Established() {
			continue
		}
		if m.serverIPs[c.RemoteIP.String()] && c.RemotePort == m.serverPort {
			s.Connected = true
		}
		if m.targets[key(c.RemoteIP.String(), c.RemotePort)] {
			s.ActiveSessions++
		}
	}
	return s, nil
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
	// localhost 保險：補上 IPv4 loopback。
	if host == "localhost" {
		out["127.0.0.1"] = true
	}
	return out, nil
}

func key(ip string, port uint16) string {
	return fmt.Sprintf("%s|%d", ip, port)
}
