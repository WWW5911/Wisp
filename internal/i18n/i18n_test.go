package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	wide    = regexp.MustCompile(`[\x{3000}-\x{9fff}\x{ff00}-\x{ffef}]`)
	literal = regexp.MustCompile("//[^\n]*|`[^`]*`|\"(?:\\\\.|[^\"\\\\\n])*\"")
	comment = regexp.MustCompile(`(?s)<!--.*?-->|/\*.*?\*/|(?m:(?:^|\s)//.*$)`)
	marks   = regexp.MustCompile(`\{\d\}|%[a-z]`)
	tags    = regexp.MustCompile(`</?[a-z][^>]*>`)
)

// 介面沒有翻到的中文：漏翻時測試會指出是哪一段。
func TestEverythingTranslated(t *testing.T) {
	// 不是顯示用的文字。
	skip := map[string]bool{"找不到": true}
	files, _ := filepath.Glob("../*/*.go")
	more, _ := filepath.Glob("../../cmd/*/*.go")
	for _, f := range append(files, more...) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range literal.FindAllString(string(b), -1) {
			if strings.HasPrefix(m, "//") {
				continue
			}
			s, err := strconv.Unquote(m)
			if err == nil && wide.MatchString(s) && !skip[s] && english[s] == "" {
				t.Errorf("%s 沒有英譯：%q", f, s)
			}
		}
	}

	b, err := os.ReadFile("../webui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := comment.ReplaceAllString(string(b), "")
	keys := make([]string, 0, len(english))
	for k := range english {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) }) // 先消去長的，短的才不會切碎它
	for _, k := range keys {
		for _, form := range []string{k, strings.ReplaceAll(k, `\`, `\\`)} {
			for _, q := range [][2]string{{">", "<"}, {"'", "'"}, {`"`, `"`}} {
				page = strings.ReplaceAll(page, q[0]+form+q[1], q[0]+q[1])
			}
		}
	}
	for i, line := range strings.Split(page, "\n") {
		line = strings.NewReplacer("'中文'", "", "'　'", "").Replace(line)
		if wide.MatchString(line) {
			t.Errorf("index.html 沒有英譯（約第 %d 行）：%s", i+1, strings.TrimSpace(line))
		}
	}
}

// 參數與標籤兩邊要一致，否則畫面會缺字或壞掉。
func TestTranslationsMatch(t *testing.T) {
	sorted := func(s []string) []string { slices.Sort(s); return s }
	for zh, en := range english {
		if !slices.Equal(sorted(marks.FindAllString(zh, -1)), sorted(marks.FindAllString(en, -1))) {
			t.Errorf("參數不一致：%q → %q", zh, en)
		}
		if !slices.Equal(sorted(tags.FindAllString(zh, -1)), sorted(tags.FindAllString(en, -1))) {
			t.Errorf("標籤不一致：%q → %q", zh, en)
		}
		if wide.MatchString(en) {
			t.Errorf("英譯裡有中文：%q", en)
		}
	}
}

func TestPeer(t *testing.T) {
	defer Use(Lang())
	const s = "線路通了，但 {B} 拿不到檔案"
	for _, c := range []struct{ lang, os, want string }{
		{ZH, "mac", "線路通了，但 Mac 拿不到檔案"},
		{ZH, "linux", "線路通了，但 Linux 電腦拿不到檔案"},
		{ZH, "windows", "線路通了，但另一台 Windows 拿不到檔案"},
		{EN, "windows", "The line is up, but your other PC can't get files"},
	} {
		Use(c.lang)
		if got := Peer(c.os, s); got != c.want {
			t.Errorf("%s/%s：%q", c.lang, c.os, got)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{"zh-TW": ZH, "zh_TW.UTF-8": ZH, "en-US": EN, "en": EN, "ja-JP": "", "": ""} {
		if got := parse(in); got != want {
			t.Errorf("%q 得到 %q", in, got)
		}
	}
}
