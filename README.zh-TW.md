# Wisp

繁體中文 | [English](README.md)

> 讓家裡的電腦隨時連回在外面的 Windows 電腦拿檔案，不必動外面那邊的路由器。

Windows 電腦在公司、宿舍或別人的路由器後面時，家裡的電腦沒辦法主動找到它。Wisp 常駐在這台 Windows，主動用 SSH 接一條線路回家，家裡那台的備份軟體就能沿著線路連回來。斷線會自動重接。

家裡那台可以是 **Mac、Linux 或 Windows**，設定畫面會跟著換成對應的步驟和指令。介面有繁體中文和英文。

**不適合這些情況：**

- 你要的是備份軟體。Wisp 只負責線路，不搬檔案，也不知道備份有沒有成功。
- 兩端都在路由器後面，而且都不能開對外的埠。至少家裡那台要能從外面連到。
- 在外面的那台不是 Windows。Wisp 的畫面和系統匣只有 Windows 版。
- 你想連的機器或網路，你沒有權限使用。

## 狀態

**Beta。** 直連和加密網頁（WSS）兩種模式，都用真的 `ssh.exe` 對模擬的對方電腦走過完整流程；直連模式也已經接到實體的 Mac 上使用；**加密網頁模式，以及對方是 Linux 或另一台 Windows 時，還沒在實體電腦上驗證**。每一版都可能有不相容的變更，請固定用你試過的版本。

## 需要準備

| 哪一邊 | 需要 |
| --- | --- |
| 在外面的 Windows | Windows 10 或 11（只在 11 測過），以及一次系統管理員權限，用來打開內建的 OpenSSH 伺服器 |
| 家裡的電腦 | Mac、使用 systemd 的 Linux，或 Windows 10／11。要能用 `ssh` 登入（設定時會教你打開）、有從外面連得到的 IP 或網域，還有支援 SFTP 的備份軟體，例如 FreeFileSync |
| 家裡的路由器 | 家裡那台自己有固定 IP 就不用動。接在路由器後面、沒有自己的固定 IP 時，才要加一條規則，把外部的埠轉過去 |

## 安裝

1. 到 [Releases](https://github.com/WWW5911/Wisp/releases/latest) 下載 zip：一般電腦選 `windows_amd64`，ARM 電腦選 `windows_arm64`。
2. 解壓到一個不會再搬動的資料夾。設定檔 `lrssh.json` 和鑰匙會放在程式旁邊。

程式沒有簽章，第一次打開時 Windows 可能會跳出警告。可以用同一頁的 `SHA256SUMS` 核對下載的檔案。

想自己建置，先裝 [Go](https://go.dev/dl/) 1.27 以上，再到 PowerShell 執行：

```powershell
git clone https://github.com/WWW5911/Wisp.git
cd Wisp
go build -ldflags "-s -w -H windowsgui" -o bin\Wisp.exe ./cmd/lrssh
```

## 開始使用

1. 雙擊 `Wisp.exe`，會打開設定畫面。先選家裡那台是哪一種電腦；右上角可以切換語言。
2. 照畫面走六步，大約 20 分鐘。每一步都會說明在哪一台做、為什麼要做。家裡那台不在身邊的話，第 3 步可以選擇全程用 SSH 設定。
3. 接通後，在家裡那台的終端機（Windows 用 PowerShell）確認。把 `amy` 換成你的 Windows 帳號，密碼是 Windows 的密碼：

   ```bash
   sftp -P 7022 amy@localhost
   ```

   預期輸出：

   ```text
   Connected to localhost.
   sftp>
   ```

之後可以縮到右下角，線路會繼續保持。圖示出現紅點，代表需要處理。

![Wisp 首頁：顯示線路已接通，以及最近 14 天對方哪幾天連進來過（示意資料）](docs/images/home.png)

## 常見問題

| 狀況 | 原因 |
| --- | --- |
| 路由器設好了還是連不到 | 電信商可能讓很多家庭共用一個 IP。路由器顯示的外部 IP 和「我的 IP」查到的不同，就是這種情況 |
| 兩台在同一個網路時連不到 | 多數路由器不能從裡面連自己的外部 IP，換手機熱點再試 |
| 半夜沒有備份 | 任一台電腦睡著，線路就會斷，醒來才會重接 |
| 重開機後連不進來 | 要登入 Windows，Wisp 才會啟動；並在「設定」打開自動接通 |

其他狀況看程式裡的「說明」頁，或執行[診斷指令](docs/cli.md#診斷)。

## 安全

- Wisp 的鑰匙在對方電腦上只能接線路，不能執行指令。私鑰用 Windows DPAPI 加密存放。
- 第一次連線要先核對對方的指紋；之後指紋不同，Wisp 會停止連線。
- 畫面只在本機打開（`127.0.0.1`，附權杖）。
- 對方是用你的 Windows 帳號連回來的，能讀寫、刪除這個帳號的檔案。請只接你信任的電腦。

設計細節見[安全模型](ARCHITECTURE.md#6-安全模型n2)。

## 文件

- [命令列與設定檔](docs/cli.md)
- 對方電腦的部署：[Mac](server/README-macos.md)、[Linux](server/README.md)、[Windows](server/README-windows.md)
- [開發、測試與發布](docs/development.md)
- [架構](ARCHITECTURE.md)、[原始需求](REQUIREMENTS.md)

## 求助與貢獻

問題和建議請開 [Issue](https://github.com/WWW5911/Wisp/issues)，附上「說明」頁的診斷報告；報告裡有對方的網址和登入名稱，貼出前請先遮掉。安全漏洞請只在 Issue 說「有安全問題」，不要公開細節，等維護者提供私下的聯絡方式。

歡迎 PR，送出前請先跑過[檢查](docs/development.md#檢查)。

## 授權

Copyright (C) 2026 Astria

Wisp 是自由軟體，採用 [GNU 通用公共授權條款](LICENSE)第 3 版，或你選擇的任何更新版本（`GPL-3.0-or-later`）。不提供任何擔保。

你可以使用、修改和分享。散布 Wisp 或修改後的版本時，必須以相同授權提供原始碼。
