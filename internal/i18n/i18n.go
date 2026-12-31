// Package i18n 提供介面語言。
//
// 以中文原文為鍵，英譯集中在 en.json，網頁、系統匣與命令列共用同一份。
// 新增中文字串後，i18n_test.go 會指出漏翻的地方。
package i18n

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	ZH = "zh-Hant"
	EN = "en"
)

//go:embed en.json
var enJSON []byte

var english = func() map[string]string {
	m := map[string]string{}
	if err := json.Unmarshal(enJSON, &m); err != nil {
		panic("en.json: " + err.Error())
	}
	return m
}()

var (
	mu   sync.Mutex
	lang string
)

// Catalog 回傳英譯對照表（JSON），供網頁內嵌。
func Catalog() []byte { return enJSON }

// parse 將各種寫法（zh-TW、zh_TW.UTF-8、en-US…）歸為支援的語言；不認得時回傳空字串。
func parse(s string) string {
	switch s = strings.ToLower(s); {
	case strings.HasPrefix(s, "zh"):
		return ZH
	case strings.HasPrefix(s, "en"):
		return EN
	}
	return ""
}

func file() (string, error) {
	dir, err := os.UserCacheDir()
	return filepath.Join(dir, "Wisp", "lang"), err
}

// Lang 回傳目前語言：WISP_LANG → 使用者選過的 → 系統語言 → 英文。
func Lang() string {
	mu.Lock()
	defer mu.Unlock()
	if lang == "" {
		lang = parse(os.Getenv("WISP_LANG"))
	}
	if lang == "" {
		if p, err := file(); err == nil {
			b, _ := os.ReadFile(p)
			lang = parse(string(b))
		}
	}
	if lang == "" {
		lang = parse(systemLang())
	}
	if lang == "" {
		lang = EN
	}
	return lang
}

// Use 只在這次執行切換語言。
func Use(l string) error {
	if l = parse(l); l == "" {
		return errors.New("unsupported language")
	}
	mu.Lock()
	lang = l
	mu.Unlock()
	return nil
}

// Save 切換語言並記住選擇。
func Save(l string) error {
	if err := Use(l); err != nil {
		return err
	}
	p, err := file()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(parse(l)), 0o600)
}

// T 回傳 zh 在目前語言的說法。
func T(zh string) string {
	if Lang() == EN {
		if s, ok := english[zh]; ok {
			return s
		}
	}
	return zh
}

// Sprintf 為先翻譯格式字串的 fmt.Sprintf。
func Sprintf(zh string, a ...any) string { return fmt.Sprintf(T(zh), a...) }

// Errorf 為先翻譯格式字串的 fmt.Errorf。
func Errorf(zh string, a ...any) error { return fmt.Errorf(T(zh), a...) }

// 對方電腦的稱呼；網頁的 PEER（index.html）需一致。
var peers = map[string]string{"mac": "Mac", "linux": "Linux 電腦", "windows": "另一台 Windows"}

var slot = regexp.MustCompile(` ?\{B\} ?`)

// Peer 翻譯 zh，並把 {B} 換成對方電腦的稱呼。中文相鄰處不留空白。
func Peer(os, zh string, a ...any) string {
	name, ok := peers[os]
	if !ok {
		name = peers["mac"]
	}
	name = T(name)
	s := slot.ReplaceAllStringFunc(T(zh), func(m string) string {
		first, _ := utf8.DecodeRuneInString(name)
		last, _ := utf8.DecodeLastRuneInString(name)
		out := name
		if strings.HasPrefix(m, " ") && first < 0x3000 {
			out = " " + out
		}
		if strings.HasSuffix(m, " ") && last < 0x3000 {
			out += " "
		}
		return out
	})
	if len(a) == 0 {
		return s
	}
	return fmt.Sprintf(s, a...)
}
