# 設計筆記：A 端支援 Mac 與 Linux

狀態：**方向已確認，尚未實作**（2027-01-01）

A 端是執行 Wisp、要被備份的那台；B 端是連進來拿檔案的那台。B 端已經可以選 Mac、Linux 或 Windows，A 端目前只有 Windows。這不是技術限制，A 端也應該能是 Mac 或 Linux。

## 現況

核心（SSH 連線、自動重連、設定畫面）在 Mac 和 Linux 上能編譯。但是：

- `--gui`、`--tray` 會立刻結束，因為非 Windows 的 `gui.RunTray` 一執行就呼叫結束。
- `--daemon` 也許能連上，但沒有測過；`--keygen` 在非 Windows 不能用，要自己準備 `identity_file`。

## 要補的部分

| 項目 | 現在 | Mac / Linux 的做法 | 難度 |
| --- | --- | --- | --- |
| 判斷 B 有沒有連進來（`internal/stats`） | 查 Windows 的 TCP 連線表，其他平台未實作 | 改用[流量設計](traffic-limit.md)的中繼，不分平台 | 已包含在流量第一階段 |
| 鑰匙存放（`internal/keystore`） | DPAPI | 只有本人能讀的檔案（0600），和 `ssh` 平常的做法相同 | 低 |
| 登入後自動接通（`internal/schedule`） | 登錄檔、工作排程器 | Mac 用 launchd，Linux 用 systemd 使用者服務 | 低到中 |
| Wisp 異常結束時收掉 `ssh`（`internal/proc`） | Job Object；其他平台未實作 | 各系統另做，否則舊線路會占住 B 的入口埠 | 中 |
| 清除殘留的暫存私鑰 | 其他平台把所有行程都當成還活著，不會清 | 實作 `proc.Alive`；直接用 0600 的鑰匙檔就不需要暫存 | 低 |
| 畫面文案與第 2 步 | 寫死 Windows | 依 A 的系統換步驟、密碼說明和錯誤修法，含英譯 | 中，工作量最大 |
| 系統匣（`internal/gui`） | 只有 Windows | `fyne.io/systray` 支援 Mac 和 Linux；GNOME 等桌面要裝擴充才看得到 | 中 |

## Mac 的額外問題

- **打包**：系統匣在 Mac 上需要 CGO，不能再從 Linux 交叉編譯，發布流程要加一台 Mac 雲端機器。
- **簽章**：沒有 Apple 簽章，第一次打開會被擋，要手動允許。想免除得加入付費的 Apple 開發者計畫。
- **檔案權限**：B 要拿「桌面」「文件」這類資料夾，可能得在「遠端登入」另外允許完整磁碟取用。第 2 步要教，並在實體 Mac 上確認。

## 建議順序

1. 流量設計的第一階段（中繼與計量），順便拿掉一個 Windows 限制。
2. A 端支援 Linux 和 Mac：瀏覽器畫面加登入後自動接通，不做系統匣。
3. 系統匣與 Mac 的打包。

## 待決定

- Mac 和 Linux 先做哪一種，或一起做。
- 沒有系統匣時，怎麼讓使用者知道 Wisp 還在執行、怎麼結束它。
