// Package activity 記錄通道的重要事件（接通、中斷、Mac 連入…），並存到磁碟，
// 讓使用者重開程式後仍能回答「上次 Mac 連進來是什麼時候」。
package activity

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// Kind 為事件種類。
type Kind string

const (
	Connected Kind = "connected" // 通道接通
	Lost      Kind = "lost"      // 接通後中斷
	Failed    Kind = "failed"    // 連不上（同一原因只記第一次）
	Idle      Kind = "idle"      // 閒置關閉
	Stopped   Kind = "stopped"   // 使用者暫停
	Visit     Kind = "visit"     // Mac 連進來一次（結束時記錄）
)

// Event 為一則事件。Seconds 為持續秒數（Visit／Lost 適用）。
type Event struct {
	At      time.Time `json:"at"`
	Kind    Kind      `json:"kind"`
	Code    string    `json:"code,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
}

const (
	maxEvents = 500
	keepDays  = 60
	dayFormat = "2006-01-02"

	// StaySeconds 以下的連入多半是密碼錯誤或只是探測，不能當成有人來拿備份。
	StaySeconds = 5
)

// record 為存檔內容。最後一次與每日彙總另存，才不會被大量重連事件擠掉。
type record struct {
	Since  time.Time      `json:"since"` // 從何時開始記錄
	Last   map[Kind]Event `json:"last"`
	Stay   *Event         `json:"stay,omitempty"` // 最近一次待得夠久的連入
	Days   map[string]int `json:"days"`           // 日期 → 待得夠久的連入次數
	Events []Event        `json:"events"`
}

// Log 為附磁碟備份的事件紀錄；path 為空則只留在記憶體。
type Log struct {
	mu   sync.Mutex
	path string
	r    record
}

// Open 讀回既有紀錄；檔案不存在或損壞時從空白開始。
func Open(path string) *Log {
	l := &Log{path: path}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &l.r) != nil {
			l.r = record{}
		}
	}
	if l.r.Since.IsZero() {
		l.r.Since = time.Now()
	}
	if l.r.Last == nil {
		l.r.Last = map[Kind]Event{}
	}
	if l.r.Days == nil {
		l.r.Days = map[string]int{}
	}
	return l
}

// Add 附加事件並寫入磁碟（寫入失敗不影響通道運作）。
func (l *Log) Add(e Event) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.r.Last[e.Kind] = e
	if e.Kind == Visit && e.Seconds >= StaySeconds {
		l.r.Stay = &e
		l.r.Days[e.At.Format(dayFormat)]++
		oldest := time.Now().AddDate(0, 0, -keepDays).Format(dayFormat)
		for d := range l.r.Days {
			if d < oldest {
				delete(l.r.Days, d)
			}
		}
	}
	l.r.Events = append(l.r.Events, e)
	if n := len(l.r.Events); n > maxEvents {
		l.r.Events = append([]Event(nil), l.r.Events[n-maxEvents:]...)
	}
	if l.path == "" {
		return
	}
	if b, err := json.Marshal(l.r); err == nil {
		tmp := l.path + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil {
			_ = os.Rename(tmp, l.path)
		}
	}
}

// Events 回傳所有事件（舊到新，複本）。
func (l *Log) Events() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Event(nil), l.r.Events...)
}

// Last 回傳最近一則指定種類的事件。
func (l *Log) Last(k Kind) (Event, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.r.Last[k]
	return e, ok
}

// LastStay 回傳最近一次待得夠久的連入時間；沒有則為零值。
func (l *Log) LastStay() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.r.Stay == nil {
		return time.Time{}
	}
	return l.r.Stay.At
}

// Day 為某一天的連入情形；Known 為 false 代表那天還沒開始記錄。
type Day struct {
	Date   time.Time
	Visits int
	Known  bool
}

// Days 回傳截至 now 的最近 n 天（舊到新）。
func (l *Log) Days(now time.Time, n int) []Day {
	l.mu.Lock()
	defer l.mu.Unlock()
	since := l.r.Since.In(now.Location()).Format(dayFormat)
	out := make([]Day, n)
	for i := range out {
		d := time.Date(now.Year(), now.Month(), now.Day()-(n-1-i), 0, 0, 0, 0, now.Location())
		key := d.Format(dayFormat)
		out[i] = Day{Date: d, Visits: l.r.Days[key], Known: key >= since}
	}
	return out
}
