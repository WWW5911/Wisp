// Package logbuf 提供一個環形日誌緩衝，同時鏡射到底層 writer（如 stderr）。
// 供管理介面讀取最近日誌。
package logbuf

import (
	"io"
	"strings"
	"sync"
)

type Buffer struct {
	mu     sync.Mutex
	lines  []string
	max    int
	mirror io.Writer
}

// New 建立緩衝，最多保留 max 行，並把寫入同時鏡射到 mirror（可為 nil）。
func New(max int, mirror io.Writer) *Buffer {
	if max <= 0 {
		max = 500
	}
	return &Buffer{max: max, mirror: mirror}
}

// Write 實作 io.Writer：每次寫入視為一則日誌（去掉尾端換行）。
func (b *Buffer) Write(p []byte) (int, error) {
	if b.mirror != nil {
		b.mirror.Write(p)
	}
	line := strings.TrimRight(string(p), "\r\n")
	b.mu.Lock()
	b.lines = append(b.lines, line)
	if len(b.lines) > b.max {
		b.lines = b.lines[len(b.lines)-b.max:]
	}
	b.mu.Unlock()
	return len(p), nil
}

// Lines 回傳目前保留的日誌（複本）。
func (b *Buffer) Lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}
