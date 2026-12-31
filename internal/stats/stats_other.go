//go:build !windows

package stats

import (
	"lrssh/internal/i18n"
	"net"
	"runtime"
)

// Conn 定義與 Windows 版一致，供跨平台編譯。
type Conn struct {
	LocalIP    net.IP
	LocalPort  uint16
	RemoteIP   net.IP
	RemotePort uint16
	State      uint32
	PID        uint32
}

const tcpStateEstablished = 1

func (c Conn) Established() bool { return c.State == tcpStateEstablished }

// Snapshot 在非 Windows 平台尚未實作（N6 預留）。
func Snapshot() ([]Conn, error) {
	return nil, &notImplementedError{os: runtime.GOOS}
}

type notImplementedError struct{ os string }

func (e *notImplementedError) Error() string {
	return i18n.Sprintf("stats.Snapshot 尚未支援平台: %s", e.os)
}
