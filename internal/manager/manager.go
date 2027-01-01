// Package manager 掌管通道的生命週期，提供可由 GUI 控制的 Start/Stop/Restart。
package manager

import (
	"context"
	"log"
	"lrssh/internal/i18n"
	"net"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"time"

	"lrssh/internal/activity"
	"lrssh/internal/config"
	"lrssh/internal/schedule"
	"lrssh/internal/supervisor"
)

type Manager struct {
	cfgPath string
	logger  *log.Logger
	events  *activity.Log

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	sup     *supervisor.Supervisor
	sched   schedule.Schedule
	done    chan struct{}
	applied *config.Config // 目前通道所用的設定
}

// New 建立 Manager；事件紀錄放在設定檔旁。
func New(cfgPath string, logger *log.Logger) *Manager {
	return &Manager{
		cfgPath: cfgPath,
		logger:  logger,
		events:  activity.Open(filepath.Join(filepath.Dir(cfgPath), "lrssh.activity.json")),
	}
}

// CfgPath 回傳使用的設定檔路徑。
func (m *Manager) CfgPath() string { return m.cfgPath }

// Events 回傳事件紀錄。
func (m *Manager) Events() *activity.Log { return m.events }

// Start 載入設定並於背景啟動通道守護。已在執行則為 no-op。
// now 為 true 時不等排程，立即連線（使用者主動要求）。
func (m *Manager) Start(now bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return nil
	}
	cfg, err := config.Load(m.cfgPath)
	if err != nil {
		return err
	}
	var sched schedule.Schedule
	if cfg.Schedule.OpenCron != "" {
		if sched, err = schedule.ParseCron(cfg.Schedule.OpenCron); err != nil {
			return err
		}
	}
	sup := supervisor.New(cfg, m.logger, m.events)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel, m.sup, m.sched, m.running, m.done, m.applied = cancel, sup, sched, true, done, cfg

	m.logger.Print(i18n.Sprintf("通道啟動：%s@%s", cfg.Server.User, cfg.Server.Host))
	go func() {
		var next schedule.Schedule
		if sched != nil {
			next = current{m}
		}
		schedule.Loop(ctx, next, sup, now, m.logger)
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
		close(done)
	}()
	return nil
}

// current 每次都問 Manager 目前的排程，線路開著時改排程才不必重新連線。
type current struct{ m *Manager }

func (c current) Next(t time.Time) time.Time {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	return c.m.sched.Next(t)
}

// Reschedule 讓剛儲存的排程生效，但不中斷開著的線路：
// 正在等排程就重新開始等；線路開著且只改了排程，就從下一次起套用。
// 其餘情況維持原樣，由 Stale 提醒使用者重新連線。
func (m *Manager) Reschedule() error {
	cfg, err := config.Load(m.cfgPath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	if n := m.sup.Snapshot(); n.State == supervisor.Closed && n.Reason != supervisor.ReasonBlocked {
		m.mu.Unlock()
		m.Stop()
		return m.Start(false)
	}
	defer m.mu.Unlock()
	same := *m.applied
	same.Schedule = cfg.Schedule
	if m.sched == nil || cfg.Schedule.OpenCron == "" || !reflect.DeepEqual(&same, cfg) {
		return nil
	}
	sched, err := schedule.ParseCron(cfg.Schedule.OpenCron)
	if err != nil {
		return err
	}
	m.sched, m.applied = sched, cfg
	return nil
}

// Stop 停止通道並等待結束。
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.running || m.cancel == nil {
		m.mu.Unlock()
		return
	}
	cancel, done := m.cancel, m.done
	m.mu.Unlock()

	m.logger.Print(i18n.Sprintf("通道停止中…"))
	cancel()
	<-done
}

// Pause 依使用者要求暫停，並留下紀錄。程式結束或重新連線則直接用 Stop／Restart，不算暫停。
func (m *Manager) Pause() {
	was := m.Snapshot().State == supervisor.Connected
	m.Stop()
	if was {
		m.events.Add(activity.Event{Kind: activity.Stopped})
	}
}

// Restart 先停再起，並立即連線。
func (m *Manager) Restart() error {
	m.Stop()
	return m.Start(true)
}

// Running 回報是否執行中（含等待排程）。
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Snapshot 回傳目前（或最後一次）的通道狀態。
func (m *Manager) Snapshot() supervisor.Snapshot {
	m.mu.Lock()
	sup := m.sup
	m.mu.Unlock()
	if sup == nil {
		return supervisor.Snapshot{}
	}
	return sup.Snapshot()
}

// NextOpen 回傳排程的下次開啟時間；沒有排程、未執行，或線路開著且不會自己關閉，則為零值。
func (m *Manager) NextOpen() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running || m.sched == nil {
		return time.Time{}
	}
	if m.applied.Idle.WindowSeconds <= 0 && m.sup.State() != supervisor.Closed {
		return time.Time{}
	}
	return m.sched.Next(time.Now())
}

// LocalReady 回報 Mac 連進來後，這台是否有服務接應。
func LocalReady(c *config.Config) bool {
	f := c.Forwards[0]
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(f.LocalHost, strconv.Itoa(f.Local)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Health 為系統匣需要的完整狀況。
type Health struct {
	supervisor.Snapshot
	Configured  bool
	PeerOS      string // 對方的系統，供顯示稱呼
	LocalReady  bool
	IdleMinutes int // 沒人用多久後關閉；0 代表一直保持
	NextOpen    time.Time
}

// Health 讀取設定並實際探測本機服務，故不宜每秒呼叫。
func (m *Manager) Health() Health {
	h := Health{Snapshot: m.Snapshot(), NextOpen: m.NextOpen()}
	if c, err := config.Load(m.cfgPath); err == nil && len(c.Server.UneditedFields()) == 0 {
		h.Configured, h.PeerOS, h.LocalReady, h.IdleMinutes = true, c.Server.OS, LocalReady(c), max(c.Idle.WindowSeconds, 0)/60
	}
	return h
}

// Stale 回報設定檔在通道啟動後是否改過（需重新連線才生效）。
func (m *Manager) Stale() bool {
	m.mu.Lock()
	running, applied := m.running, m.applied
	m.mu.Unlock()
	if !running {
		return false
	}
	now, err := config.Load(m.cfgPath)
	return err == nil && !reflect.DeepEqual(now, applied) // 只是排版不同不算改過
}
