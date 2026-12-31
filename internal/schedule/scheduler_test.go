package schedule

import (
	"context"
	"io"
	"log"
	"sync"
	"testing"
	"time"
)

type fakeSched struct{ interval time.Duration }

func (f fakeSched) Next(t time.Time) time.Time { return t.Add(f.interval) }

type fakeOpener struct {
	mu  sync.Mutex
	n   int
	dur time.Duration
}

func (o *fakeOpener) Run(ctx context.Context) {
	o.mu.Lock()
	o.n++
	o.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(o.dur):
	}
}

func (o *fakeOpener) count() int { o.mu.Lock(); defer o.mu.Unlock(); return o.n }

func TestLoop_RepeatsOnSchedule(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	op := &fakeOpener{dur: 10 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	Loop(ctx, fakeSched{interval: 30 * time.Millisecond}, op, false, logger)

	if got := op.count(); got < 3 {
		t.Fatalf("預期排程多次觸發(>=3)，實得 %d", got)
	}
}

func TestLoop_NilScheduleRunsOnce(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	op := &fakeOpener{dur: 5 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	Loop(ctx, nil, op, false, logger)

	if got := op.count(); got != 1 {
		t.Fatalf("nil 排程應只開一次，實得 %d", got)
	}
}

func TestLoop_NowSkipsFirstWait(t *testing.T) {
	op := &fakeOpener{dur: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	Loop(ctx, fakeSched{interval: time.Hour}, op, true, log.New(io.Discard, "", 0))

	if got := op.count(); got != 1 {
		t.Fatalf("now 應不等排程先開一次，實得 %d", got)
	}
}

func TestParseCron(t *testing.T) {
	s, err := ParseCron("0 9 * * *")
	if err != nil {
		t.Fatalf("解析失敗: %v", err)
	}
	base := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	next := s.Next(base)
	if next.Hour() != 9 || next.Minute() != 0 {
		t.Fatalf("下次時間應為 09:00，實得 %s", next)
	}
	if _, err := ParseCron("這不是cron"); err == nil {
		t.Fatal("無效式應回錯誤")
	}
}
