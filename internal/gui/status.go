package gui

import (
	"fmt"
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
	if !h.Configured {
		return "還沒設定完", false
	}
	switch h.State {
	case supervisor.Connected:
		switch {
		case !h.LocalReady:
			return "線路通了，但 Mac 拿不到檔案", true
		case h.Sessions > 0:
			return "Mac 正連著這台電腦", false
		case h.IdleMinutes > 0:
			return fmt.Sprintf("已接通，沒人用 %d 分鐘後關閉", h.IdleMinutes), false
		}
		return "已接通，Mac 隨時進得來", false
	case supervisor.Opening, supervisor.Waiting, supervisor.Degraded:
		if h.Failures == 0 {
			return "正在連到你的 Mac…", false
		}
		return "連不到 Mac，會自動再試", true // 重試期間不來回跳字
	}
	switch {
	case h.Reason == supervisor.ReasonBlocked:
		return "Mac 進不來，需要你處理", true
	case !h.NextOpen.IsZero():
		return "等 " + clock(h.NextOpen) + " 自動接通", false
	case h.Reason == supervisor.ReasonIdle:
		return "太久沒人用，線路已關閉", false
	}
	return "已暫停，Mac 進不來", false
}

func clock(t time.Time) string {
	if t.Format("0102") == time.Now().Format("0102") {
		return t.Format("15:04")
	}
	return t.Format("1/2 15:04")
}
