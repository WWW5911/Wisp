//go:build windows

// Package stats 透過 Windows IP Helper 讀取 TCP 連線表（不需系統管理員權限）。
//
// 用途：
//  1. 判定 ssh.exe 是否已和 B 建立 ESTABLISHED 連線（CONNECTED 訊號）。
//  2. 數 ssh.exe 對本機轉發目標的 ESTABLISHED 連線數（活動 session 數，供閒置判定）。
//
// 註：精算收發位元組需 GetPerTcpConnectionEStats，通常要 admin，故此處不採。
// 目前僅實作 IPv4（AF_INET）；IPv6 為 TODO。
package stats

import (
	"encoding/binary"
	"fmt"
	"net"
	"syscall"
	"unsafe"
)

const (
	afINET               = 2
	tcpTableOwnerPIDAll  = 5
	tcpStateEstablished  = 5
	errInsufficientBuf   = 122 // ERROR_INSUFFICIENT_BUFFER
	rowSize              = 24  // sizeof(MIB_TCPROW_OWNER_PID)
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

// Snapshot 取得目前 IPv4 TCP 連線表。
func Snapshot() ([]Conn, error) {
	var size uint32
	// 第一次呼叫取得所需大小。
	r, _, _ := procGetExtendedTCPTable.Call(
		0, uintptr(unsafe.Pointer(&size)), 0,
		afINET, tcpTableOwnerPIDAll, 0)
	if r != 0 && r != errInsufficientBuf {
		return nil, fmt.Errorf("GetExtendedTcpTable 取大小失敗: %d", r)
	}
	if size == 0 {
		return nil, nil
	}

	buf := make([]byte, size)
	r, _, _ = procGetExtendedTCPTable.Call(
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0,
		afINET, tcpTableOwnerPIDAll, 0)
	if r != 0 {
		return nil, fmt.Errorf("GetExtendedTcpTable 讀取失敗: %d", r)
	}

	n := *(*uint32)(unsafe.Pointer(&buf[0]))
	if n == 0 {
		return nil, nil
	}
	rows := unsafe.Slice((*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[4])), int(n))

	out := make([]Conn, 0, n)
	for i := range rows {
		rw := rows[i]
		out = append(out, Conn{
			LocalIP:    decodeAddr(rw.LocalAddr),
			LocalPort:  decodePort(rw.LocalPort),
			RemoteIP:   decodeAddr(rw.RemoteAddr),
			RemotePort: decodePort(rw.RemotePort),
			State:      rw.State,
			PID:        rw.OwningPID,
		})
	}
	return out, nil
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
