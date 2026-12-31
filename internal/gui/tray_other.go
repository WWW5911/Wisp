//go:build !windows

package gui

import (
	"context"
	"lrssh/internal/i18n"
)

// ErrUnsupported 表示此平台尚未提供 tray。
var ErrUnsupported = i18n.Errorf("tray 目前僅支援 Windows")

// RunTray 在非 Windows 平台為 no-op（N6 預留）。
func RunTray(ctx context.Context, p Provider, onQuit func(), onOpen func()) {
	_, _ = headline(p.Health())
	if onQuit != nil {
		onQuit()
	}
}
