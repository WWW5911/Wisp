package manager

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lrssh/internal/supervisor"
)

func write(t *testing.T, path, cron string, idle int) {
	t.Helper()
	// 本機的 1 號埠沒有人在聽：ssh 會很快失敗並持續重試。
	body := fmt.Sprintf(`{"server":{"host":"127.0.0.1","port":1,"user":"u"},"forwards":[{"remote":7022,"local":22}],
		"idle":{"window_seconds":%d},"schedule":{"open_cron":%q}}`, idle, cron)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRescheduleWhileWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lrssh.json")
	write(t, path, "0 2 * * *", 60)
	m := New(path, log.New(io.Discard, "", 0))
	if err := m.Start(false); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	write(t, path, "30 5 * * 3", 120)
	if err := m.Reschedule(); err != nil {
		t.Fatal(err)
	}
	if n := m.NextOpen(); n.Weekday() != time.Wednesday || n.Format("15:04") != "05:30" {
		t.Errorf("應改等週三 05:30，得到 %s", n)
	}
	if m.Stale() || m.Snapshot().State != supervisor.Closed {
		t.Errorf("應已套用且仍在等待：stale=%v state=%v", m.Stale(), m.Snapshot().State)
	}
}

func TestRescheduleKeepsOpenLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lrssh.json")
	write(t, path, "0 2 * * *", 60)
	m := New(path, log.New(io.Discard, "", 0))
	if err := m.Start(true); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	for i := 0; m.Snapshot().State == supervisor.Closed; i++ {
		if i > 200 {
			t.Skipf("這裡的 ssh 無法啟動：%+v", m.Snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
	sup := m.sup

	write(t, path, "30 5 * * 3", 60)
	if err := m.Reschedule(); err != nil {
		t.Fatal(err)
	}
	if m.sup != sup || m.Stale() || m.NextOpen().Weekday() != time.Wednesday {
		t.Errorf("只改排程應原地套用：同一條=%v stale=%v next=%s", m.sup == sup, m.Stale(), m.NextOpen())
	}

	write(t, path, "30 5 * * 3", 0)
	if err := m.Reschedule(); err != nil {
		t.Fatal(err)
	}
	if m.sup != sup || !m.Stale() {
		t.Error("閒置時間也改了，應保留線路並提醒重新連線")
	}
}
