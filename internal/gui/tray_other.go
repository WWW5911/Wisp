//go:build !windows

package gui

import (
	"context"
	"errors"

	"lrssh/internal/stats"
	"lrssh/internal/supervisor"
)

// Provider 定義與 Windows 版一致。
type Provider interface {
	State() supervisor.State
	LastSample() stats.Sample
}

// ErrUnsupported 表示此平台尚未提供 tray。
var ErrUnsupported = errors.New("tray 目前僅支援 Windows")

// RunTray 在非 Windows 平台為 no-op（N6 預留）。
func RunTray(ctx context.Context, p Provider, onQuit func(), onOpen func()) {
	if onQuit != nil {
		onQuit()
	}
}
