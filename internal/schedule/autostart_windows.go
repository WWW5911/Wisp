//go:build windows

package schedule

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// TaskName 為 Task Scheduler 中的工作名稱。
const TaskName = "lrssh-daemon"

const (
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "lrssh"
)

func commandLine(exe, cfg, mode string) string {
	return fmt.Sprintf(`"%s" %s -config "%s"`, exe, mode, cfg)
}

// InstallAutostart 依方式註冊登入自啟。mode 為啟動旗標（"--daemon" 或 "--tray"）。
func InstallAutostart(exe, cfg string, m Method, mode string) error {
	switch m {
	case MethodTask:
		return installTask(exe, cfg, mode)
	default:
		return installRegistry(exe, cfg, mode)
	}
}

// UninstallAutostart 移除兩種方式的自啟（不存在者略過）。
func UninstallAutostart() error {
	var errs []error
	if err := removeRegistry(); err != nil {
		errs = append(errs, err)
	}
	if err := removeTask(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// AutostartStatus 回報兩種方式各自是否已註冊。
func AutostartStatus() (reg bool, task bool, err error) {
	reg, err = registryInstalled()
	if err != nil {
		return false, false, err
	}
	task = taskInstalled()
	return reg, task, nil
}

// --- 登錄檔 Run 鍵（免 admin，以 Windows API 直接寫，無引號解析問題）---

func installRegistry(exe, cfg, mode string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("開啟 Run 機碼失敗: %w", err)
	}
	defer k.Close()
	return k.SetStringValue(runValueName, commandLine(exe, cfg, mode))
}

func removeRegistry() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return nil // 機碼不存在即視為已清除
	}
	defer k.Close()
	if err := k.DeleteValue(runValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("刪除 Run 值失敗: %w", err)
	}
	return nil
}

func registryInstalled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false, nil
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValueName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// --- Task Scheduler（選用，可能需較高權限）---

func installTask(exe, cfg, mode string) error {
	out, err := exec.Command("schtasks", "/Create",
		"/SC", "ONLOGON", "/TN", TaskName, "/TR", commandLine(exe, cfg, mode),
		"/RL", "LIMITED", "/F",
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks 建立失敗（可能需系統管理員，可改用 --method registry）: %v: %s",
			err, strings.TrimSpace(string(out)))
	}
	return nil
}

func removeTask() error {
	out, err := exec.Command("schtasks", "/Delete", "/TN", TaskName, "/F").CombinedOutput()
	if err != nil {
		// 不存在時 schtasks 回非 0；不視為錯誤。
		if strings.Contains(string(out), "cannot find") || strings.Contains(string(out), "找不到") {
			return nil
		}
		return nil // 保守：移除失敗不阻斷（多半因不存在或權限）
	}
	return nil
}

func taskInstalled() bool {
	return exec.Command("schtasks", "/Query", "/TN", TaskName).Run() == nil
}
