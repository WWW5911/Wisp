//go:build windows

package schedule

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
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

// AutostartEntries 讀回兩種方式各自註冊的內容；未註冊者為 nil。
func AutostartEntries() (reg, task *Entry, err error) {
	ok, err := registryInstalled()
	if err != nil {
		return nil, nil, err
	}
	if ok {
		reg = &Entry{}
		if k, kerr := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE); kerr == nil {
			defer k.Close()
			if v, _, verr := k.GetStringValue(runValueName); verr == nil {
				reg = parseCommandLine(v)
			}
		}
	}
	if out, qerr := exec.Command("schtasks", "/Query", "/TN", TaskName, "/XML").Output(); qerr == nil {
		task = parseTaskXML(decodeOEM(out))
	}
	return reg, task, nil
}

// parseCommandLine 解析 commandLine 產生的命令列。
func parseCommandLine(s string) *Entry {
	argv, err := windows.DecomposeCommandLine(s)
	if err != nil || len(argv) == 0 {
		return &Entry{}
	}
	e := &Entry{Exe: argv[0]}
	for i := 1; i+1 < len(argv); i++ {
		if argv[i] == "-config" {
			e.Config = argv[i+1]
		}
	}
	return e
}

func parseTaskXML(s string) *Entry {
	// 宣告寫的是 UTF-16，但 schtasks 導向輸出時並非如此；去掉宣告以免解析失敗。
	if i := strings.Index(s, "?>"); i >= 0 {
		s = s[i+2:]
	}
	var t struct {
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
	}
	if err := xml.Unmarshal([]byte(s), &t); err != nil {
		return &Entry{}
	}
	return parseCommandLine(fmt.Sprintf(`"%s" %s`, strings.Trim(t.Command, `"`), t.Arguments))
}

// decodeOEM 將主控台程式以 OEM 字碼頁（如 cp950）輸出的內容轉為 UTF-8。
func decodeOEM(b []byte) string {
	const cpOEM = 1 // CP_OEMCP
	if len(b) == 0 {
		return ""
	}
	n, err := windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil || n == 0 {
		return string(b)
	}
	w := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), &w[0], n); err != nil {
		return string(b)
	}
	return windows.UTF16ToString(w)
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
