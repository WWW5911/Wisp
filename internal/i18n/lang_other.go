//go:build !windows

package i18n

import (
	"cmp"
	"os"
)

func systemLang() string {
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}
