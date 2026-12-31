//go:build windows

// Package gui 提供系統匣（tray）介面：常駐，一眼看出 Mac 現在進不進得來。
package gui

import (
	"context"
	_ "embed"
	"lrssh/internal/i18n"
	"time"

	"fyne.io/systray"
)

//go:embed icon.ico
var iconData []byte

// iconAlert 為同一圖示加紅點：不打開畫面也看得出需要處理。
//
//go:embed icon-alert.ico
var iconAlert []byte

// RunTray 於目前 goroutine 執行系統匣訊息迴圈（須在 main goroutine 呼叫）。
// ctx 取消或使用者點「結束」時結束；結束時呼叫 onQuit（用於取消背景工作）。
func RunTray(ctx context.Context, p Provider, onQuit func(), onOpen func()) {
	onReady := func() {
		systray.SetIcon(iconData)
		systray.SetTitle("Wisp")
		systray.SetTooltip("Wisp")

		mState := systray.AddMenuItem(i18n.T("啟動中…"), "")
		mState.Disable()
		if onOpen != nil {
			systray.SetOnTapped(func() { go onOpen() }) // 左鍵直接打開，右鍵才是選單
		}
		systray.AddSeparator()
		mOpen := systray.AddMenuItem(i18n.T("打開 Wisp"), "")
		mQuit := systray.AddMenuItem(i18n.T("結束（線路會關閉）"), "")

		go func() {
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			last, alert, lang := "", false, i18n.Lang()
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
					if l := i18n.Lang(); l != lang { // 在介面換了語言
						lang = l
						mOpen.SetTitle(i18n.T("打開 Wisp"))
						mQuit.SetTitle(i18n.T("結束（線路會關閉）"))
					}
					h, trouble := headline(p.Health())
					if h != last {
						last = h
						mState.SetTitle(h)
						systray.SetTooltip(i18n.T("Wisp：") + h)
					}
					if trouble != alert {
						alert = trouble
						if alert {
							systray.SetIcon(iconAlert)
						} else {
							systray.SetIcon(iconData)
						}
					}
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
