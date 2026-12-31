//go:build !windows

package schedule

import (
	"lrssh/internal/i18n"
)

// TaskName 佔位，保持跨平台 API 一致。
const TaskName = "lrssh-daemon"

var errUnsupported = i18n.Errorf(
	"自啟註冊目前僅支援 Windows；其他平台請用 systemd（見 server/README.md）")

func InstallAutostart(exe, cfg string, m Method, mode string) error { return errUnsupported }
func UninstallAutostart() error                                     { return errUnsupported }
func AutostartEntries() (reg, task *Entry, err error)               { return nil, nil, errUnsupported }
func AutostartStatus() (reg bool, task bool, err error)             { return false, false, errUnsupported }
