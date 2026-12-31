package gui

import (
	"testing"

	"lrssh/internal/i18n"
	"lrssh/internal/manager"
	"lrssh/internal/supervisor"
)

func TestHeadline(t *testing.T) {
	i18n.Use(i18n.ZH)
	snap := func(st supervisor.State, f int) supervisor.Snapshot {
		return supervisor.Snapshot{State: st, Failures: f}
	}
	for _, c := range []struct {
		name    string
		h       manager.Health
		text    string
		trouble bool
	}{
		{"未設定", manager.Health{}, "還沒設定完", false},
		{"正常", manager.Health{Configured: true, LocalReady: true, Snapshot: snap(supervisor.Connected, 0)}, "已接通，Mac 隨時進得來", false},
		{"本機服務沒開", manager.Health{Configured: true, Snapshot: snap(supervisor.Connected, 0)}, "線路通了，但 Mac 拿不到檔案", true},
		{"會自動關閉", manager.Health{Configured: true, LocalReady: true, IdleMinutes: 30, Snapshot: snap(supervisor.Connected, 0)}, "已接通，沒人用 30 分鐘後關閉", false},
		{"等待重試", manager.Health{Configured: true, Snapshot: snap(supervisor.Waiting, 3)}, "連不到 Mac，會自動再試", true},
		{"重試中不跳字", manager.Health{Configured: true, Snapshot: snap(supervisor.Opening, 3)}, "連不到 Mac，會自動再試", true},
	} {
		if text, trouble := headline(c.h); text != c.text || trouble != c.trouble {
			t.Errorf("%s：得到 %q %v", c.name, text, trouble)
		}
	}
}
