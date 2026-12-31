// Package schedule 提供排程開啟（cron）與開機自啟（Task Scheduler）。
//
// 設計：排程邏輯在 daemon 內部。閒置關閉後回到迴圈等下個 cron 時間再開；
// 通道開著期間（opener.Run 尚未返回）cron 到點自然被略過（我們正忙）。
package schedule

import (
	"context"
	"log"
	"lrssh/internal/i18n"
	"time"

	"github.com/robfig/cron/v3"
)

// Method 為自啟註冊方式。
type Method string

const (
	// MethodRegistry：HKCU Run 鍵，免系統管理員，最通用（預設）。
	MethodRegistry Method = "registry"
	// MethodTask：Task Scheduler，支援失敗重啟，但建立可能需較高權限。
	MethodTask Method = "task"
)

// Schedule 回報下一次觸發時間。
type Schedule interface {
	Next(time.Time) time.Time
}

// ParseCron 解析 5 欄位標準 cron 式（如 "0 9 * * *"）。
func ParseCron(expr string) (Schedule, error) {
	return cron.ParseStandard(expr)
}

// Opener 代表「開啟一條通道並維持到閒置關閉或 ctx 取消」。
// supervisor.Supervisor.Run 即符合此介面。
type Opener interface {
	Run(ctx context.Context)
}

// Loop 依排程驅動 opener。
//   - sched 為 nil：不排程，直接開一次（維持到 idle/ctx）。
//   - sched 非 nil：等到下個 cron 時間 → 開 → （閒置關閉後）回迴圈等下次。
//   - now 為 true：不等第一個排程時間，先開一次（使用者按下「連線」時）。
func Loop(ctx context.Context, sched Schedule, opener Opener, now bool, logger *log.Logger) {
	if sched == nil {
		logger.Print(i18n.Sprintf("未設定排程，直接維持通道"))
		opener.Run(ctx)
		return
	}
	if now {
		opener.Run(ctx)
		if ctx.Err() != nil {
			return
		}
	}
	for {
		next := sched.Next(time.Now())
		wait := time.Until(next)
		logger.Print(i18n.Sprintf("排程：下次開啟 %s（%s 後）",
			next.Format("2006-01-02 15:04:05"), wait.Round(time.Second)))

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		logger.Print(i18n.Sprintf("排程觸發，開啟通道"))
		opener.Run(ctx) // 開著期間不理會後續 cron；idle 關閉後返回
		if ctx.Err() != nil {
			return
		}
	}
}
