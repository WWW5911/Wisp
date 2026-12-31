//go:build windows

// Package stats 透過 Windows IP Helper 讀取 TCP 連線表（不需系統管理員權限）。
//
// 用途：數 ssh.exe 對本機轉發目標的 ESTABLISHED 連線數（活動 session 數，
// 供「Mac 連入」紀錄與閒置判定）。是否接通則由 ssh 自己的輸出判讀，見 supervisor。
//
// 註：精算收發位元組需 GetPerTcpConnectionEStats，通常要 admin，故此處不採。
// 同時讀 IPv4 與 IPv6：Windows 的 localhost 常優先解析為 ::1，漏讀會誤判閒置。
package stats

import (
	"encoding/binary"
	"lrssh/internal/i18n"
	"net"
	"syscall"
	"unsafe"
)

const (
	afINET              = 2
	afINET6             = 23
	tcpTableOwnerPIDAll = 5
	tcpStateEstablished = 5
	errInsufficientBuf  = 122 // ERROR_INSUFFICIENT_BUFFER
)

var (
	iphlpapi                = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

// mibTCPRowOwnerPID 對應 Windows MIB_TCPROW_OWNER_PID。
type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

// mibTCP6RowOwnerPID 對應 Windows MIB_TCP6ROW_OWNER_PID。
type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

// Conn 為一條 TCP 連線的精簡資訊。
type Conn struct {
	LocalIP    net.IP
	LocalPort  uint16
	RemoteIP   net.IP
	RemotePort uint16
	State      uint32
	PID        uint32
}

// Established 回報此連線是否為 ESTABLISHED。
func (c Conn) Established() bool { return c.State == tcpStateEstablished }

// Snapshot 取得目前 IPv4 與 IPv6 TCP 連線表。
func Snapshot() ([]Conn, error) {
	v4, err := table[mibTCPRowOwnerPID](afINET)
	if err != nil {
		return nil, err
	}
	v6, err := table[mibTCP6RowOwnerPID](afINET6)
	if err != nil {
		return nil, err
	}
	out := make([]Conn, 0, len(v4)+len(v6))
	for _, r := range v4 {
		out = append(out, Conn{
			LocalIP: decodeAddr(r.LocalAddr), LocalPort: decodePort(r.LocalPort),
			RemoteIP: decodeAddr(r.RemoteAddr), RemotePort: decodePort(r.RemotePort),
			State: r.State, PID: r.OwningPID,
		})
	}
	for _, r := range v6 {
		out = append(out, Conn{
			LocalIP: net.IP(r.LocalAddr[:]), LocalPort: decodePort(r.LocalPort),
			RemoteIP: net.IP(r.RemoteAddr[:]), RemotePort: decodePort(r.RemotePort),
			State: r.State, PID: r.OwningPID,
		})
	}
	return out, nil
}

// table 讀取指定位址族的連線表；T 為對應的列結構。
func table[T any](family uintptr) ([]T, error) {
	var size uint32
	// 兩次呼叫之間連線數可能增加，故緩衝不足時以新大小重試。
	for range 5 {
		var p uintptr
		buf := make([]byte, size)
		if size > 0 {
			p = uintptr(unsafe.Pointer(&buf[0]))
		}
		r, _, _ := procGetExtendedTCPTable.Call(
			p, uintptr(unsafe.Pointer(&size)), 0, family, tcpTableOwnerPIDAll, 0)
		switch {
		case r == errInsufficientBuf:
			continue
		case r != 0:
			return nil, i18n.Errorf("GetExtendedTcpTable 失敗: %d", r)
		case len(buf) < 4:
			return nil, nil
		}
		n := *(*uint32)(unsafe.Pointer(&buf[0]))
		if n == 0 {
			return nil, nil
		}
		rows := unsafe.Slice((*T)(unsafe.Pointer(&buf[4])), int(n))
		return append([]T(nil), rows...), nil
	}
	return nil, i18n.Errorf("GetExtendedTcpTable：連線表持續變動，讀取失敗")
}

// decodeAddr 將網路位元組序的 DWORD 轉為 net.IP。
func decodeAddr(a uint32) net.IP {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, a)
	return net.IPv4(b[0], b[1], b[2], b[3])
}

// decodePort 取低 16 位（網路位元組序）為埠號。
func decodePort(p uint32) uint16 {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, p)
	return binary.BigEndian.Uint16(b[0:2])
}
