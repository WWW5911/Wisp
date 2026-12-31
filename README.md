# Wisp — 長連線反向 SSH 通道

> 指令與模組名稱為 `lrssh`；**Wisp** 為專案／發布名稱。

在無固定 IP 的機器（A）上常駐，主動連到有固定 IP 的機器（B），建立 `ssh -R` 反向通道，
讓 B 能回連 A 做**遠端資料備份同步**等用途。以原生 ssh 承載、流量偽裝成 HTTPS(WSS)，
低調、穩定、佔用小。

- 需求與設計：見 [REQUIREMENTS.md](REQUIREMENTS.md)、[ARCHITECTURE.md](ARCHITECTURE.md)
- B 端部署：見 [server/README.md](server/README.md)

## 快速開始

1. 解壓縮後，在 Windows 雙擊 **`Wisp.exe`**。瀏覽器會打開設定畫面，右下角出現圖示。
2. 照畫面上的六步做：填 Mac 位址 → 準備這台電腦 → 準備 Mac → 設定路由器 → 核對指紋並接通 → 試拿一個檔案。
   每一步都會說明要在哪一台做、為什麼要做，並實際檢查結果。
3. 之後按「縮到右下角」或直接關掉視窗，線路會在背景保持。點右下角的圖示就能重新打開；圖示出現紅點，代表需要處理。

畫面只在本機開啟（`127.0.0.1`，附一次性權杖），不需要網路，也不會送出任何資料。
Wisp 只負責線路，**不知道備份是否成功**；請看備份軟體自己的紀錄。

## 下載

各平台預編譯檔見 [Releases](../../releases)：Windows 壓縮檔含 `lrssh.exe`（CLI）與
`Wisp.exe`（GUI），Linux/macOS 壓縮檔含 `lrssh`（B 端 wsserver）。
以 `SHA256SUMS` 核對後解壓即用；版本可用 `lrssh --version` 查看。

## 建置

需要 Go 1.27+。產出兩個 binary：

```powershell
# A 端 CLI / 無頭 daemon（主控台子系統）
go build -ldflags "-s -w" -o bin\lrssh.exe ./cmd/lrssh

# A 端 GUI（systray，windowsgui 子系統，自啟不閃主控台）
go build -ldflags "-s -w -H windowsgui" -o bin\Wisp.exe ./cmd/lrssh
```

> 兩者功能相同，差別在子系統：`Wisp.exe` 無主控台視窗，適合 GUI/自啟；
> `lrssh.exe` 有主控台，適合 CLI 與除錯。GUI 版由終端機執行 CLI 子命令時，
> 會 AttachConsole 到父主控台以顯示輸出。

### 發布

CI 於 `main`/`master` 與 PR 跑 `go vet` + `go test`（Linux/Windows）並驗證六平台交叉編譯。
推送 `vX.Y.Z` 標籤即由 GitHub Actions 建置全平台產物並建立 Release：

```bash
git tag v1.0.0 && git push origin v1.0.0
```

本機預演：`VERSION=v1.0.0 scripts/build-release.sh`（產物在 `dist/`）。

## 子命令

| 命令 | 說明 |
|------|------|
| `lrssh --init [-config p]` | 產生範例設定檔 |
| `lrssh --keygen [-config p]` | 產生 ed25519 金鑰（私鑰 DPAPI 加密）＋印出 B 端 authorized_keys 行 |
| `lrssh --pin-host [-config p]` | 首次記錄 B 的 host key（accept-new）並印出指紋供帶外核對 |
| `lrssh --daemon [-config p]` | 啟動無頭守護（WSS 偽裝 + 重連 + 閒置關閉 + 排程） |
| `Wisp --gui [-config p]` | 啟動並打開畫面，可縮到系統匣（等同雙擊）|
| `Wisp --tray [-config p]` | 啟動後先縮在系統匣（登入自啟用）|
| `lrssh --install [--tray] [--method registry\|task]` | 註冊登入自啟 |
| `lrssh --uninstall` | 移除登入自啟（registry 與 task 皆清） |
| `lrssh --status` | 查詢自啟狀態 |
| `lrssh --wstunnel <wss-url> [--insecure]` | ssh ProxyCommand 用的 WSS 轉接（內部用） |
| `lrssh --wsserver [...]` | B 端：WebSocket → sshd 橋接 |

## A 端：用命令列設定（進階）

一般使用看上面的「快速開始」即可；以下是等效的命令列流程。

```powershell
# 1) 產生設定並編輯（server.wss_url、user、host、known_hosts_file、forwards）
lrssh --init -config lrssh.json
notepad lrssh.json

# 2) 產生金鑰（私鑰以 DPAPI 加密存放），把印出的 authorized_keys 行貼到 B 端
lrssh --keygen -config lrssh.json

# 3) 記錄並核對 B 的 host key 指紋
lrssh --pin-host -config lrssh.json

# 4) 前景試跑
lrssh --daemon -config lrssh.json      # 看到 state -> CONNECTED 即通

# 5) 滿意後：GUI + 登入自啟
Wisp.exe --install --tray -config C:\path\lrssh.json
Wisp.exe --gui -config C:\path\lrssh.json    # 本次先手動開
```

> 金鑰由 DPAPI 綁定「當前 Windows 使用者＋本機」加密，換機或換帳號無法解密，需重新 `--keygen`。
> 執行時私鑰才短暫解密到暫存檔供 ssh 使用，結束即刪。

### 設定重點（lrssh.json）

```jsonc
{
  "server": {
    "host": "b.example.com",
    "wss_url": "wss://b.example.com/tunnel",  // 走 WSS 偽裝；留空則 443/22 直連
    "user": "tunnel",
    "identity_dpapi": "./keys/id_ed25519.dpapi",  // --keygen 產生；相對路徑以本設定檔資料夾為基準
    "known_hosts_file": "./keys/known_hosts"
  },
  "forwards": [ { "remote": 7022, "local": 22 } ],  // 多埠：再加項目
  "idle": { "window_seconds": 0 },                  // 0 = 一直保持（預設）；>0 = 沒人使用這麼多秒後關閉
  "schedule": { "open_cron": "" }                   // 填 "0 9 * * *" 則排程開啟
}
```

## 現況

核心骨架完成並有測試：config / sshrunner / supervisor（狀態機・退避重連・閒置關閉・白話失敗原因）/
stats（免 admin TCP 計量）/ transport（WSS 偽裝）/ schedule（cron・自啟）/ gui（systray）/
webui（設定精靈與首頁）/ activity（最近動態）。
`go test ./...` 全綠；直連與 WSS 兩種模式都以真的 ssh.exe 對模擬的 sshd 走過完整流程。
尚待：在實體 Mac 上驗證 `server/setup-macos.sh` 與完整精靈流程。
