package schedule

import (
	"os"
	"path/filepath"
	"strings"
)

// Entry 為已註冊的自啟項目所指向的執行檔與設定檔；無法解析時欄位為空。
type Entry struct {
	Exe    string
	Config string
}

// Launches 回報此項目是否會以 cfgPath 啟動，且執行檔仍存在。
// 不比對執行檔名稱：自啟通常註冊 lrssh-tray，而診斷由 lrssh 執行。
func (e *Entry) Launches(cfgPath string) bool {
	if e == nil || e.Exe == "" || e.Config == "" {
		return false
	}
	if _, err := os.Stat(e.Exe); err != nil {
		return false
	}
	abs, err := filepath.Abs(cfgPath)
	return err == nil && strings.EqualFold(filepath.Clean(e.Config), abs)
}
