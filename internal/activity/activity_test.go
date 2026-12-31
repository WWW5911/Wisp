package activity

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPersistAndTrim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	l := Open(path)
	l.Add(Event{Kind: Visit, Seconds: 7})
	for range maxEvents + 10 {
		l.Add(Event{Kind: Failed})
	}
	r := Open(path)
	if n := len(r.Events()); n != maxEvents {
		t.Fatalf("應只保留 %d 則，得到 %d", maxEvents, n)
	}
	// 大量重連失敗不可擠掉「上次 Mac 連進來」。
	if e, ok := r.Last(Visit); !ok || e.Seconds != 7 || r.LastStay().IsZero() {
		t.Fatalf("應保留最後一次連入，得到 %+v %v", e, ok)
	}
}

func TestDays(t *testing.T) {
	now := time.Now()
	l := Open("")
	l.r.Since = now.AddDate(0, 0, -3)
	l.Add(Event{Kind: Visit, At: now.AddDate(0, 0, -2), Seconds: 60})
	l.Add(Event{Kind: Visit, At: now.AddDate(0, 0, -1), Seconds: StaySeconds - 1}) // 密碼錯
	l.Add(Event{Kind: Visit, At: now, Seconds: 60})
	l.Add(Event{Kind: Visit, At: now, Seconds: 60})

	var got []int
	for _, d := range l.Days(now, 6) {
		if !d.Known {
			got = append(got, -1)
		} else {
			got = append(got, d.Visits)
		}
	}
	want := []int{-1, -1, 0, 1, 0, 2}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("得到 %v，應為 %v", got, want)
		}
	}
}
