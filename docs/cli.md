# 命令列與設定檔

一般使用只要雙擊 `Wisp.exe`，見 [README](../README.zh-TW.md#開始使用)。這份文件給想用命令列、除錯，或要自己寫腳本的人。

文中的 A 是跑 Wisp 的 Windows 電腦，B 是它要連的機器（Mac、Linux 或另一台 Windows）。

## 兩個執行檔

功能相同，差在有沒有主控台視窗：

- `Wisp.exe`：沒有主控台，日常使用和登入自啟用這個。
- `lrssh.exe`：有主控台，適合命令列和除錯。建置方式見[開發文件](development.md#建置)。

## 用命令列設定

```powershell
# 1) 產生設定檔，再編輯 server.host、server.user、server.wss_url、forwards
lrssh --init -config lrssh.json
notepad lrssh.json

# 2) 產生金鑰，把印出的那一行貼到 B 的 ~/.ssh/authorized_keys
lrssh --keygen -config lrssh.json

# 3) 記錄 B 的指紋，並和 B 上顯示的核對
lrssh --pin-host -config lrssh.json

# 4) 前景試跑，看到 state -> CONNECTED 就是接通了
lrssh --daemon -config lrssh.json

# 5) 沒問題後，設定登入自啟並打開畫面
Wisp.exe --install --tray -config C:\path\lrssh.json
Wisp.exe --gui -config C:\path\lrssh.json
```

私鑰用 DPAPI 綁定目前的 Windows 使用者和這台電腦。換電腦或換帳號後無法解密，要重新 `--keygen`。

## 診斷

`--doctor` 會檢查目前做到哪裡，並告訴你下一步：

```powershell
lrssh --doctor -config lrssh.json
```

剛產生設定檔時的輸出：

```text
[✓] 設定檔（傳輸：WSS wss://b.example.com/tunnel）
[ ] 伺服器資訊已填寫（CHANGE_ME_user@b.example.com）
[ ] 私鑰存在且可用
[ ] B 的 host key 已記錄（pin）
[ ] 登入自啟（registry=false, task=false）
```

## 子命令

| 命令 | 說明 |
| --- | --- |
| `--gui` | 啟動並打開畫面，可縮到系統匣（等同雙擊） |
| `--tray` | 啟動後先縮在系統匣，登入自啟用；還沒設定完仍會打開畫面 |
| `--daemon` | 沒有畫面，只維持線路 |
| `--init` | 產生範例設定檔，不會覆寫既有的 |
| `--keygen` | 產生 ed25519 金鑰，並印出 B 端要貼的那一行 |
| `--pin-host` | 記錄 B 的 host key 並印出指紋 |
| `--doctor` | 診斷目前狀態 |
| `--install [--tray] [--method registry\|task]` | 註冊登入自啟，預設寫入目前使用者的登錄檔，不需要系統管理員 |
| `--uninstall`、`--status` | 移除、查詢登入自啟 |
| `--version` | 印出版本 |
| `--wsserver` | B 端：把 WebSocket 接到本機的 SSH 伺服器，見[伺服器部署](../server/README.md) |
| `--wstunnel <wss-url>` | 內部使用，由 `ssh` 當作 ProxyCommand 呼叫 |

會用到設定檔的命令，都可以加 `-config <路徑>`；不指定時用目前資料夾的 `lrssh.json`。

雙擊 `Wisp.exe` 時，會先找程式旁邊的 `lrssh.json`，沒有的話用上次用過的那份。

## 語言

訊息有繁體中文和英文，預設跟隨系統語言。在畫面右上角切換後會記住，命令列也會一起換。只想改這一次，就設環境變數 `WISP_LANG` 為 `zh` 或 `en`。

## 設定檔

格式是 JSON，不能寫註解。相對路徑以設定檔所在的資料夾為準。

| 欄位 | 型別 | 預設 | 說明 |
| --- | --- | --- | --- |
| `server.os` | 字串 | `mac` | B 的系統：`mac`、`linux` 或 `windows`，決定畫面上的步驟和指令 |
| `server.host` | 字串 | 必填 | B 的網址或 IP |
| `server.user` | 字串 | 必填 | B 上的登入名稱 |
| `server.port` | 數字 | `22` | B 的 SSH 埠 |
| `server.wss_url` | 字串 | 空 | 填了就改走加密網頁，例如 `wss://b.example.com/tunnel`；留空為直接用 SSH 連線 |
| `server.wss_insecure` | 布林 | `false` | 不驗證 TLS 憑證，只能用在自簽憑證的測試 |
| `server.identity_dpapi` | 字串 | 空 | `--keygen` 產生的加密私鑰，優先於 `identity_file` |
| `server.identity_file` | 字串 | 空 | 改用自己的私鑰檔 |
| `server.known_hosts_file` | 字串 | 空 | 存放 B 指紋的檔案 |
| `server.gateway_ports` | 布林 | `false` | 讓 B 以外的機器也能用這條線路，B 的 sshd 也要允許 |
| `forwards[].remote` | 數字 | 必填 | B 上的入口埠 |
| `forwards[].local` | 數字 | 必填 | A 上要開放的埠，SSH／SFTP 是 `22` |
| `forwards[].local_host` | 字串 | `127.0.0.1` | A 端的目標主機 |
| `idle.window_seconds` | 數字 | `0` | 沒人使用這麼多秒後關閉；`0` 為一直保持 |
| `schedule.open_cron` | 字串 | 空 | 5 欄 cron，例如 `0 2 * * *` 為每天 02:00 接通，`0 2 * * 1-5` 為週一到週五 |
| `reconnect.max_backoff_seconds` | 數字 | `60` | 重接的最長間隔 |
| `ssh_path` | 字串 | 自動 | 改用其他位置的 `ssh` |

最小的設定：

```json
{
  "server": {
    "host": "b.example.com",
    "user": "amy",
    "identity_dpapi": "./keys/id_ed25519.dpapi",
    "known_hosts_file": "./keys/known_hosts"
  },
  "forwards": [{ "remote": 7022, "local": 22 }]
}
```
