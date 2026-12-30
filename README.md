# lrssh — 長連線反向 SSH 通道

在無固定 IP 的機器（A）上常駐，主動連到有固定 IP 的機器（B），建立 `ssh -R` 反向通道，
讓 B 能回連 A 做**遠端資料備份同步**等用途。以原生 ssh 承載、流量偽裝成 HTTPS(WSS)，
低調、穩定、佔用小。

- 需求與設計：見 [REQUIREMENTS.md](REQUIREMENTS.md)、[ARCHITECTURE.md](ARCHITECTURE.md)
- B 端部署：見 [server/README.md](server/README.md)

## 建置

需要 Go 1.27+。產出兩個 binary：

```powershell
# A 端 CLI / 無頭 daemon（主控台子系統）
go build -ldflags "-s -w" -o bin\lrssh.exe ./cmd/lrssh

# A 端 GUI（systray，windowsgui 子系統，自啟不閃主控台）
go build -ldflags "-s -w -H windowsgui" -o bin\lrssh-tray.exe ./cmd/lrssh
```

> 兩者功能相同，差別在子系統：`lrssh-tray.exe` 無主控台視窗，適合 GUI/自啟；
> `lrssh.exe` 有主控台，適合 CLI 與除錯。GUI 版由終端機執行 CLI 子命令時，
> 會 AttachConsole 到父主控台以顯示輸出。

## 子命令

| 命令 | 說明 |
|------|------|
| `lrssh --init [-config p]` | 產生範例設定檔 |
| `lrssh --daemon [-config p]` | 啟動無頭守護（WSS 偽裝 + 重連 + 閒置關閉 + 排程） |
| `lrssh-tray --tray [-config p]` | 啟動系統匣 GUI（含守護）|
| `lrssh --install [--tray] [--method registry\|task]` | 註冊登入自啟 |
| `lrssh --uninstall` | 移除登入自啟（registry 與 task 皆清） |
| `lrssh --status` | 查詢自啟狀態 |
| `lrssh --wstunnel <wss-url> [--insecure]` | ssh ProxyCommand 用的 WSS 轉接（內部用） |
| `lrssh --wsserver [...]` | B 端：WebSocket → sshd 橋接 |

## A 端快速上手

```powershell
lrssh --init -config lrssh.json
# 編輯 lrssh.json：server.wss_url、user、identity_file、known_hosts_file、forwards
notepad lrssh.json

# 前景試跑
lrssh --daemon -config lrssh.json      # 看到 state -> CONNECTED 即通

# 滿意後：GUI + 登入自啟
lrssh-tray.exe --install --tray -config C:\path\lrssh.json
lrssh-tray.exe --tray -config C:\path\lrssh.json   # 本次先手動開
```

### 設定重點（lrssh.json）

```jsonc
{
  "server": {
    "host": "b.example.com",
    "wss_url": "wss://b.example.com/tunnel",  // 走 WSS 偽裝；留空則 443/22 直連
    "user": "tunnel",
    "identity_file": "./keys/id_ed25519",
    "known_hosts_file": "./keys/known_hosts"
  },
  "forwards": [ { "remote": 7022, "local": 22 } ],  // 多埠：再加項目
  "idle": { "window_seconds": 300, "min_kb": 8 },   // 300s 無使用 session 自動關
  "schedule": { "open_cron": "" }                   // 填 "0 9 * * *" 則排程開啟
}
```

## 現況

核心骨架完成並有測試：config / sshrunner / supervisor（狀態機・退避重連・閒置關閉）/
stats（免 admin TCP 計量）/ transport（WSS 偽裝）/ schedule（cron・自啟）/ gui（systray）。
`go test ./...` 全綠。尚待：金鑰管理流程、單一實例鎖、真 ssh-over-WSS 端到端測試（需 sshd）。
