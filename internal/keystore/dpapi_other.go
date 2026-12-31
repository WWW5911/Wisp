//go:build !windows

package keystore

import (
	"lrssh/internal/i18n"
)

var errUnsupported = i18n.Errorf("DPAPI 金鑰加密目前僅支援 Windows")

func protect(data []byte) ([]byte, error)   { return nil, errUnsupported }
func unprotect(data []byte) ([]byte, error) { return nil, errUnsupported }
