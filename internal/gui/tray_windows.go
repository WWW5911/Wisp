//go:build windows

// Package gui 提供系統匣（tray）介面：常駐、點開才看選單，顯示連線狀態與使用中 session 數。
package gui

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"fyne.io/systray"

	"lrssh/internal/stats"
	"lrssh/internal/supervisor"
)

//go:embed icon.ico
var iconData []byte

// Provider 提供 tray 要顯示的即時狀態。supervisor.Supervisor 即符合。
type Provider interface {
	State() supervisor.State
	LastSample() stats.Sample
}

// RunTray 於目前 goroutine 執行系統匣訊息迴圈（須在 main goroutine 呼叫）。
// ctx 取消或使用者點「結束」時結束；結束時呼叫 onQuit（用於取消背景工作）。
func RunTray(ctx context.Context, p Provider, onQuit func(), onOpen func()) {
	onReady := func() {
		systray.SetIcon(iconData)
		systray.SetTitle("lrssh")
		systray.SetTooltip("lrssh 反向通道")

		mState := systray.AddMenuItem("狀態: 啟動中…", "目前連線狀態")
		mState.Disable()
		mInfo := systray.AddMenuItem("連線: —", "連線與使用中 session")
		mInfo.Disable()
		systray.AddSeparator()
		mOpen := systray.AddMenuItem("開啟管理介面", "開啟管理主控台")
		mQuit := systray.AddMenuItem("結束", "停止通道並退出")

		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					systray.Quit()
					return
				case <-mOpen.ClickedCh:
					if onOpen != nil {
						go onOpen()
					}
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				case <-t.C:
					st := p.State()
					sm := p.LastSample()
					mState.SetTitle("狀態: " + st.String())
					conn := "未連線"
					if sm.Connected {
						conn = "已連線"
					}
					mInfo.SetTitle(fmt.Sprintf("連線: %s · 使用中 session: %d", conn, sm.ActiveSessions))
					systray.SetTooltip("lrssh " + st.String())
				}
			}
		}()
	}

	systray.Run(onReady, func() {
		if onQuit != nil {
			onQuit()
		}
	})
}
