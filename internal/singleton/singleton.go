// Package singleton 提供「同一設定只允許一個實例」的鎖，避免自啟 + 手動重複開。
package singleton

import (
	"crypto/sha1"
	"encoding/hex"
)

// shortHash 由鍵（通常為設定檔絕對路徑）導出穩定的短識別碼，供鎖命名。
func shortHash(key string) string {
	sum := sha1.Sum([]byte(key))
	return hex.EncodeToString(sum[:])[:16]
}
