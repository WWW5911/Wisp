package gui

import (
	"lrssh/internal/i18n"
	"time"

	"lrssh/internal/manager"
	"lrssh/internal/supervisor"
)

// Provider 提供系統匣要顯示的狀況。manager.Manager 即符合。
type Provider interface {
	Health() manager.Health
}

// headline 以一句白話說明 Mac 現在進不進得來；trouble 為 true 代表需要使用者注意。
// 說法與網頁首頁一致。
func headline(h manager.Health) (text string, trouble bool) {
	say := func(zh string, a ...any) string { return i18n.Peer(h.PeerOS, zh, a...) }
	if !h.Configured {
		return say("還沒設定完"), false
	}
	switch h.State {
	case supervisor.Connected:
		switch {
		case !h.LocalReady:
			return say("線路通了，但 {B} 拿不到檔案"), true
		case h.Sessions > 0:
			return say("{B} 正連著這台電腦"), false
		case h.IdleMinutes > 0:
			return say("已接通，沒人用 %d 分鐘後關閉", h.IdleMinutes), false
		}
		return say("已接通，{B} 隨時進得來"), false
	case supervisor.Opening, supervisor.Waiting, supervisor.Degraded:
		if h.Failures == 0 {
			return say("正在連到你的 {B}…"), false
		}
		return say("連不到 {B}，會自動再試"), true // 重試期間不來回跳字
	}
	switch {
	case h.Reason == supervisor.ReasonBlocked:
		return say("{B} 進不來，需要你處理"), true
	case !h.NextOpen.IsZero():
		return say("等 %s 自動接通", clock(h.NextOpen)), false
	case h.Reason == supervisor.ReasonIdle:
		return say("太久沒人用，線路已關閉"), false
	}
	return say("已暫停，{B} 進不來"), false
}

func clock(t time.Time) string {
	if t.Format("0102") == time.Now().Format("0102") {
		return t.Format("15:04")
	}
	return t.Format("1/2 15:04")
}
