// Package manager 掌管通道的生命週期，提供可由 GUI 控制的 Start/Stop/Restart。
package manager

import (
	"context"
	"log"
	"sync"

	"lrssh/internal/config"
	"lrssh/internal/schedule"
	"lrssh/internal/stats"
	"lrssh/internal/supervisor"
)

type Manager struct {
	cfgPath string
	logger  *log.Logger

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	sup     *supervisor.Supervisor
	done    chan struct{}
}

func New(cfgPath string, logger *log.Logger) *Manager {
	return &Manager{cfgPath: cfgPath, logger: logger}
}

// CfgPath 回傳使用的設定檔路徑。
func (m *Manager) CfgPath() string { return m.cfgPath }

// Start 載入設定並於背景啟動通道守護。已在執行則為 no-op。
func (m *Manager) Start() error {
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
		s, err := schedule.ParseCron(cfg.Schedule.OpenCron)
		if err != nil {
			return err
		}
		sched = s
	}
	sup := supervisor.New(cfg, m.logger)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel, m.sup, m.running, m.done = cancel, sup, true, done

	m.logger.Printf("通道啟動：%s@%s", cfg.Server.User, cfg.Server.Host)
	go func() {
		schedule.Loop(ctx, sched, sup, m.logger)
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
		close(done)
	}()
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

	m.logger.Printf("通道停止中…")
	cancel()
	<-done
}

// Restart 先停再起。
func (m *Manager) Restart() error {
	m.Stop()
	return m.Start()
}

// Running 回報是否執行中。
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// State 回傳目前通道狀態（供 GUI / tray）。
func (m *Manager) State() supervisor.State {
	m.mu.Lock()
	sup := m.sup
	running := m.running
	m.mu.Unlock()
	if sup == nil || !running {
		return supervisor.Closed
	}
	return sup.State()
}

// LastSample 回傳最近一次連線取樣。
func (m *Manager) LastSample() stats.Sample {
	m.mu.Lock()
	sup := m.sup
	m.mu.Unlock()
	if sup == nil {
		return stats.Sample{}
	}
	return sup.LastSample()
}
