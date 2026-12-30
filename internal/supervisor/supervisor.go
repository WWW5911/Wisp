// Package supervisor 實作通道生命週期狀態機與 autossh 式重連。
//
// 狀態： Closed -> Opening -> Connected -> (閒置/手動) Closed
// 重連： 指數退避 1,2,4..上限，加 ±20% jitter；穩活歸零；連續失敗轉 Degraded。
// 閒置： 由 stats 觀察「使用中的轉發 session 數」，整個窗內為 0 即關閉（不重連，等排程）。
package supervisor

import (
	"context"
	"io"
	"log"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"lrssh/internal/config"
	"lrssh/internal/sshrunner"
	"lrssh/internal/stats"
)

type State int

const (
	Closed State = iota
	Opening
	Connected
	Degraded
)

func (s State) String() string {
	switch s {
	case Closed:
		return "CLOSED"
	case Opening:
		return "OPENING"
	case Connected:
		return "CONNECTED"
	case Degraded:
		return "DEGRADED"
	}
	return "UNKNOWN"
}

const (
	stableThreshold = 60 * time.Second // 連線存活超過此時間視為穩定，退避歸零。
	pollInterval    = 2 * time.Second  // stats 取樣間隔。
)

// Supervisor 守護單一 ssh 通道。
type Supervisor struct {
	cfg *config.Config
	log *log.Logger

	mu       sync.RWMutex
	state    State
	lastStat stats.Sample
}

func New(cfg *config.Config, logger *log.Logger) *Supervisor {
	return &Supervisor{cfg: cfg, log: logger, state: Closed}
}

// State 回傳目前狀態（執行緒安全）。
func (s *Supervisor) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// LastSample 回傳最近一次 stats 取樣（供 GUI 顯示）。
func (s *Supervisor) LastSample() stats.Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastStat
}

func (s *Supervisor) setState(st State) {
	s.mu.Lock()
	changed := s.state != st
	s.state = st
	s.mu.Unlock()
	if changed {
		s.log.Printf("state -> %s", st)
	}
}

func (s *Supervisor) setSample(sm stats.Sample) {
	s.mu.Lock()
	s.lastStat = sm
	s.mu.Unlock()
}

// Run 持續守護通道，直到 ctx 取消或發生閒置關閉。
func (s *Supervisor) Run(ctx context.Context) {
	backoff := time.Second
	failures := 0

	for {
		if ctx.Err() != nil {
			s.setState(Closed)
			return
		}

		s.setState(Opening)
		start := time.Now()
		idleClosed, err := s.runOnce(ctx)
		uptime := time.Since(start)

		if ctx.Err() != nil {
			s.setState(Closed)
			return
		}

		if idleClosed {
			s.setState(Closed)
			s.log.Printf("閒置關閉（%ds 內無使用），等待排程/手動再起",
				s.cfg.Idle.WindowSeconds)
			return
		}

		if uptime >= stableThreshold {
			backoff = time.Second
			failures = 0
			s.log.Printf("連線存活 %s 後中斷，退避重置", uptime.Round(time.Second))
		} else {
			failures++
			s.log.Printf("連線於 %s 內中斷 (err=%v)，第 %d 次失敗",
				uptime.Round(time.Second), err, failures)
		}

		if failures >= s.cfg.Reconnect.DegradedAfterFailures {
			s.setState(Degraded)
		} else {
			s.setState(Closed)
		}

		wait := withJitter(backoff)
		s.log.Printf("%s 後重連…", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			s.setState(Closed)
			return
		case <-time.After(wait):
		}

		max := time.Duration(s.cfg.Reconnect.MaxBackoffSeconds) * time.Second
		backoff *= 2
		if backoff > max {
			backoff = max
		}
	}
}

// runOnce 啟動一次 ssh 並守護，回傳是否因閒置而關閉。
func (s *Supervisor) runOnce(parent context.Context) (idleClosed bool, err error) {
	runCtx, cancel := context.WithCancel(parent)
	defer cancel()

	cmd, cleanup, perr := sshrunner.Prepare(runCtx, s.cfg)
	if perr != nil {
		return false, perr
	}
	defer cleanup()
	s.log.Printf("exec: %s", sshrunner.Describe(s.cfg))

	stderr, _ := cmd.StderrPipe()
	if e := cmd.Start(); e != nil {
		return false, e
	}
	if stderr != nil {
		go s.pumpStderr(stderr)
	}

	var idleFlag atomic.Bool
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		s.pollLoop(runCtx, cmd.Process.Pid, &idleFlag, cancel)
	}()

	err = cmd.Wait()
	cancel()
	<-pollDone
	return idleFlag.Load(), err
}

// pollLoop 週期取樣：更新 CONNECTED 狀態、顯示 session 數、判閒置。
func (s *Supervisor) pollLoop(ctx context.Context, pid int, idleFlag *atomic.Bool, stop context.CancelFunc) {
	targets := make([]stats.Target, 0, len(s.cfg.Forwards))
	for _, f := range s.cfg.Forwards {
		targets = append(targets, stats.Target{Host: f.LocalHost, Port: f.Local})
	}
	mon, err := stats.NewMonitor(pid, s.cfg.Server.Host, s.cfg.Server.Port, targets)
	if err != nil {
		s.log.Printf("stats 初始化失敗，閒置偵測停用: %v", err)
		return
	}

	window := time.Duration(s.cfg.Idle.WindowSeconds) * time.Second
	var connectedAt time.Time
	var lastActive time.Time
	established := false

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		sm, e := mon.Sample()
		if e != nil {
			s.log.Printf("stats 取樣失敗: %v", e)
			continue
		}
		s.setSample(sm)

		if sm.Connected && !established {
			established = true
			now := time.Now()
			connectedAt, lastActive = now, now
			s.setState(Connected)
		}
		if !established {
			continue // 尚未連上，不計閒置。
		}

		if sm.ActiveSessions > 0 {
			lastActive = time.Now()
		}
		if window > 0 && time.Since(lastActive) >= window {
			s.log.Printf("連線建立於 %s，持續 %s 無使用 session，判定閒置",
				connectedAt.Format("15:04:05"), window)
			idleFlag.Store(true)
			stop() // 取消 runCtx → ssh 被終止
			return
		}
	}
}

func (s *Supervisor) pumpStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.log.Printf("ssh: %s", trimNL(string(buf[:n])))
		}
		if err != nil {
			return
		}
	}
}

func withJitter(d time.Duration) time.Duration {
	j := rand.Float64()*0.4 - 0.2 // ±20%
	return time.Duration(float64(d) * (1 + j))
}

func trimNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
