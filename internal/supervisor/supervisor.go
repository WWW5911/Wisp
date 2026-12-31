// Package supervisor 實作通道生命週期狀態機與 autossh 式重連。
//
// 狀態： Closed -> Opening -> Connected -> (閒置/手動) Closed
//
//	連不上時 Opening <-> Waiting（退避中），連續失敗過多轉 Degraded。
//
// 判定： 以 ssh 自己回報「轉發成功」為準，而非觀察 TCP 連線——
//
//	WSS 模式的 TCP 屬於 ProxyCommand 子行程；直連時 TCP 通了也不代表已通過認證。
//
// 重連： 指數退避 1,2,4..上限，加 ±20% jitter；穩活歸零。重試無益的原因（如指紋改變）直接停下。
// 閒置： 由 stats 觀察「使用中的轉發 session 數」，整個窗內為 0 即關閉（不重連，等排程）。
package supervisor

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"lrssh/internal/i18n"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lrssh/internal/activity"
	"lrssh/internal/config"
	"lrssh/internal/proc"
	"lrssh/internal/sshrunner"
	"lrssh/internal/stats"
)

type State int

const (
	Closed State = iota
	Opening
	Waiting
	Connected
	Degraded
)

func (s State) String() string {
	switch s {
	case Closed:
		return "CLOSED"
	case Opening:
		return "OPENING"
	case Waiting:
		return "WAITING"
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

// Reason 說明通道為何處於關閉狀態。
type Reason string

const (
	ReasonNone    Reason = ""
	ReasonIdle    Reason = "idle"    // 閒置關閉
	ReasonStopped Reason = "stopped" // 使用者或程式要求停止
	ReasonBlocked Reason = "blocked" // 重試無益，等人處理
)

// Snapshot 為某一刻的完整狀態，介面只依此呈現。
type Snapshot struct {
	State       State
	Stage       Stage  // 這次（或最近一次）連線走到哪一步
	Code        string // 最近一次失敗的代碼；接通後清空
	Detail      string // ssh 原文
	Failures    int    // 連續失敗次數
	NextRetry   time.Time
	ConnectedAt time.Time
	Reason      Reason
	Sessions    int       // Mac 目前連進來的連線數
	VisitSince  time.Time // 這次連入開始的時間；沒有則為零值
	LocalFailed time.Time // 最近一次「Mac 連進來了，但這台沒有服務接應」
}

// Supervisor 守護單一 ssh 通道。
type Supervisor struct {
	cfg    *config.Config
	log    *log.Logger
	events *activity.Log

	mu   sync.RWMutex
	snap Snapshot
}

// New 建立 Supervisor；events 可為 nil。
func New(cfg *config.Config, logger *log.Logger, events *activity.Log) *Supervisor {
	if events == nil {
		events = activity.Open("")
	}
	return &Supervisor{cfg: cfg, log: logger, events: events}
}

// Snapshot 回傳目前狀態的複本（執行緒安全）。
func (s *Supervisor) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// State 回傳目前狀態。
func (s *Supervisor) State() State { return s.Snapshot().State }

// update 修改狀態；狀態改變時寫日誌。
func (s *Supervisor) update(f func(*Snapshot)) {
	s.mu.Lock()
	before := s.snap.State
	f(&s.snap)
	after := s.snap.State
	s.mu.Unlock()
	if before != after {
		s.log.Printf("state -> %s", after)
	}
}

func (s *Supervisor) close(r Reason) {
	s.update(func(n *Snapshot) {
		n.State, n.Reason, n.NextRetry = Closed, r, time.Time{}
	})
}

// Run 持續守護通道，直到 ctx 取消、閒置關閉，或遇到重試無益的失敗。
func (s *Supervisor) Run(ctx context.Context) {
	backoff := time.Second
	lastCode := ""

	for {
		if ctx.Err() != nil {
			s.close(ReasonStopped)
			return
		}

		s.update(func(n *Snapshot) {
			n.State, n.Stage, n.Reason, n.NextRetry = Opening, StageNone, ReasonNone, time.Time{}
		})
		start := time.Now()
		res := s.runOnce(ctx)
		uptime := time.Since(start)
		s.endVisit()

		if ctx.Err() != nil {
			s.close(ReasonStopped)
			return
		}
		if res.idle {
			s.log.Print(i18n.Sprintf("閒置關閉（%ds 內無使用），等待排程/手動再起", s.cfg.Idle.WindowSeconds))
			s.events.Add(activity.Event{Kind: activity.Idle})
			s.close(ReasonIdle)
			return
		}

		if res.stage == StageTunnel {
			s.events.Add(activity.Event{Kind: activity.Lost, Code: res.code, Seconds: int(uptime.Seconds())})
		} else if res.code != lastCode {
			s.events.Add(activity.Event{Kind: activity.Failed, Code: res.code})
		}
		lastCode = res.code

		failures := s.Snapshot().Failures + 1
		if uptime >= stableThreshold && res.stage == StageTunnel {
			backoff, failures = time.Second, 1
			s.log.Print(i18n.Sprintf("連線存活 %s 後中斷，退避重置", uptime.Round(time.Second)))
		} else {
			s.log.Print(i18n.Sprintf("連線於 %s 內中斷 (原因=%s, err=%v)，第 %d 次失敗",
				uptime.Round(time.Second), res.code, res.err, failures))
		}

		wait := withJitter(backoff)
		s.update(func(n *Snapshot) {
			n.Code, n.Detail, n.Failures = res.code, res.detail, failures
			n.ConnectedAt = time.Time{}
			n.NextRetry = time.Now().Add(wait)
			n.State = Waiting
			if failures >= s.cfg.Reconnect.DegradedAfterFailures {
				n.State = Degraded
			}
		})
		if fatal(res.code) {
			s.log.Print(i18n.Sprintf("此問題重試也不會好，已停止，等待處理"))
			s.close(ReasonBlocked)
			return
		}

		s.log.Print(i18n.Sprintf("%s 後重連…", wait.Round(time.Millisecond)))
		select {
		case <-ctx.Done():
			s.close(ReasonStopped)
			return
		case <-time.After(wait):
		}
		backoff = min(backoff*2, time.Duration(s.cfg.Reconnect.MaxBackoffSeconds)*time.Second)
	}
}

// result 為一次 ssh 執行的結局。
type result struct {
	idle   bool
	stage  Stage
	code   string
	detail string
	err    error
}

// runOnce 啟動一次 ssh 並守護到它結束。
func (s *Supervisor) runOnce(parent context.Context) result {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	cmd, cleanup, err := sshrunner.Prepare(ctx, s.cfg)
	if err != nil {
		return result{code: CodeKey, detail: err.Error(), err: err}
	}
	defer cleanup()
	s.log.Printf("exec: %s", sshrunner.Describe(s.cfg))

	// 用自己的 pipe 而非 StderrPipe：後者會在 Wait 時關閉，可能漏讀最後的失敗原因。
	r, w, err := os.Pipe()
	if err != nil {
		return result{code: CodeOther, detail: err.Error(), err: err}
	}
	defer r.Close()
	cmd.Stderr = w
	err = cmd.Start()
	w.Close()
	if err != nil {
		code := CodeOther
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			code = CodeNoSSH
		}
		return result{code: code, detail: err.Error(), err: err}
	}
	if err := proc.KillWithParent(cmd.Process); err != nil {
		s.log.Print(i18n.Sprintf("警告：無法讓 ssh 隨本程式結束: %v", err))
	}

	a := &attempt{forwards: len(s.cfg.Forwards)}
	a.onTrust = cleanup // 認證完成就用不到暫存私鑰，立刻刪掉
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		s.readOutput(r, a)
	}()

	idle := false
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		if idle = s.pollLoop(ctx, cmd.Process.Pid); idle {
			cancel() // ssh 隨之被終止
		}
	}()

	err = cmd.Wait()
	cancel()
	<-pollDone
	select { // ProxyCommand 子行程可能還握著 pipe，不無限等待
	case <-readDone:
	case <-time.After(time.Second):
		r.Close()
		<-readDone
	}

	res := result{idle: idle, stage: a.stage, code: a.code, detail: strings.Join(a.detail, "\n"), err: err}
	switch {
	case res.stage == StageTunnel:
		res.code = CodeLost
	case res.code == "" && res.stage == StageNone:
		res.code = "no_sshd"
	case res.code == "":
		res.code = CodeOther
	}
	return res
}

// readOutput 逐行判讀 ssh 輸出，即時更新進度。
func (s *Supervisor) readOutput(r io.Reader, a *attempt) {
	br := bufio.NewReader(r)
	for {
		raw, err := br.ReadBytes('\n')
		if len(raw) > 0 {
			line := string(raw)
			if !utf8.ValidString(line) {
				line = proc.DecodeOEM(raw)
			}
			s.handleLine(strings.TrimRight(line, "\r\n"), a)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				s.log.Print(i18n.Sprintf("讀取 ssh 輸出失敗: %v", err))
			}
			return
		}
	}
}

func (s *Supervisor) handleLine(line string, a *attempt) {
	before := a.stage
	if a.feed(line) {
		s.log.Printf("ssh: %s", line)
	}
	if strings.HasPrefix(line, "connect_to ") && strings.Contains(line, "failed") {
		s.update(func(n *Snapshot) { n.LocalFailed = time.Now() })
	}
	if a.stage == before {
		return
	}
	if a.stage >= StageTrust && a.onTrust != nil {
		a.onTrust()
	}
	s.update(func(n *Snapshot) {
		n.Stage = a.stage
		if a.stage == StageTunnel {
			n.State, n.ConnectedAt = Connected, time.Now()
			n.Code, n.Detail, n.Failures = "", "", 0
		}
	})
	if a.stage == StageTunnel {
		s.events.Add(activity.Event{Kind: activity.Connected})
	}
}

// pollLoop 週期取樣：記錄 Mac 連入，並判閒置（回傳 true 表示應閒置關閉）。
func (s *Supervisor) pollLoop(ctx context.Context, pid int) (idle bool) {
	targets := make([]stats.Target, 0, len(s.cfg.Forwards))
	for _, f := range s.cfg.Forwards {
		targets = append(targets, stats.Target{Host: f.LocalHost, Port: f.Local})
	}
	mon, err := stats.NewMonitor(pid, targets)
	if err != nil {
		s.log.Print(i18n.Sprintf("stats 初始化失敗，閒置偵測停用: %v", err))
		return false
	}

	window := time.Duration(s.cfg.Idle.WindowSeconds) * time.Second
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var lastActive time.Time

	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
		if s.State() != Connected {
			continue // 尚未連上，不計閒置。
		}
		if lastActive.IsZero() {
			lastActive = time.Now()
		}
		n, err := mon.Sessions()
		if err != nil {
			s.log.Print(i18n.Sprintf("stats 取樣失敗: %v", err))
			lastActive = time.Now() // 看不到就不能斷定沒人在用
			continue
		}
		s.setSessions(n)
		if n > 0 {
			lastActive = time.Now()
		}
		if window > 0 && time.Since(lastActive) >= window {
			return true
		}
	}
}

func (s *Supervisor) setSessions(n int) {
	if n == 0 {
		s.endVisit()
		return
	}
	s.update(func(sn *Snapshot) {
		sn.Sessions = n
		if sn.VisitSince.IsZero() {
			sn.VisitSince = time.Now()
		}
	})
}

// endVisit 結束並記錄目前的連入（若有）。
func (s *Supervisor) endVisit() {
	var since time.Time
	s.update(func(n *Snapshot) {
		since = n.VisitSince
		n.Sessions, n.VisitSince = 0, time.Time{}
	})
	if !since.IsZero() {
		s.events.Add(activity.Event{
			At: since, Kind: activity.Visit, Seconds: int(time.Since(since).Seconds()),
		})
	}
}

func withJitter(d time.Duration) time.Duration {
	j := rand.Float64()*0.4 - 0.2 // ±20%
	return time.Duration(float64(d) * (1 + j))
}
