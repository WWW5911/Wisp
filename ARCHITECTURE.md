# long-reverse-ssh — 架構設計

## 1. 總覽

```
┌─────────────────────── Client A（無固定 IP） ───────────────────────┐
│                                                                      │
│  tray GUI ──IPC──▶ daemon（supervisor）                              │
│                      │                                               │
│                      │ 啟動並守護子行程                                │
│                      ▼                                               │
│            ssh.exe -R <多埠>  -o ProxyCommand="wstunnel → WSS(443)"   │
│                      │                                               │
└──────────────────────┼───────────────────────────────────────────────┘
                        │  看起來像一條 HTTPS/WSS 連線
                        ▼
┌─────────────────────── Server B（固定 IP） ─────────────────────────┐
│  Caddy / nginx :443  ──(TLS 終結, WS upgrade, path 比對)──▶ sshd:22   │
│                                                                      │
│  從 B： ssh -p <forwarded_port> user@localhost  → 連回 A             │
└──────────────────────────────────────────────────────────────────────┘
```

- **對 DPI / 風控的外觀**：A→B 只有一條到 `:443` 的 TLS/WebSocket 連線，與一般 HTTPS 無異。
- **加密**：外層 TLS（Caddy 憑證） + 內層 SSH 端到端，雙重。
- **多埠**：一條 ssh 連線上掛多個 `-R`，共用同一條 WSS 傳輸。

## 2. 模組

```
├─ cmd/lrssh/            # 進入點：畫面、daemon、命令列、B 端 wsserver 同一支 binary，以旗標分流
├─ internal/
│  ├─ supervisor/        # 生命週期狀態機、重連、失敗原因判讀
│  ├─ manager/           # 供畫面操作的 Start/Stop/Restart 與健康狀態
│  ├─ sshrunner/         # 組裝 ssh 參數、ProxyCommand、host key、啟停 ssh
│  ├─ transport/         # WSS client 與 B 端橋接
│  ├─ stats/             # 從 TCP 連線表判斷對方有沒有連進來
│  ├─ activity/          # 最近動態與 14 天紀錄
│  ├─ schedule/          # cron 排程與登入自啟
│  ├─ config/            # 設定讀取、預設值、驗證
│  ├─ keystore/          # 私鑰 DPAPI 加密、authorized_keys 行
│  ├─ webui/             # 本機畫面（index.html）、API、各系統要貼的指令（guide.go）
│  ├─ i18n/              # 繁中與英文，畫面、系統匣、命令列共用一份 en.json
│  ├─ gui/               # 系統匣
│  ├─ proc/              # 子行程：不閃視窗、隨主程式結束
│  ├─ singleton/         # 同一份設定只允許一個實例
│  └─ logbuf/            # 日誌緩衝
├─ server/               # B 端部署文件、Caddyfile、三種系統的安裝腳本
└─ scripts/              # 發布建置
```

跨平台：Windows 專屬的部分放在 `*_windows.go`，其他平台為 `*_other.go`。

## 3. ssh 叫用規格（sshrunner）

```
ssh.exe
  -N                                  # 不開 shell，只做轉發
  -T                                  # 不要 pty
  -R 0.0.0.0:7001:localhost:3389      # 多埠：重複 -R（埠對由 config 給）
  -R 0.0.0.0:7022:localhost:22
  -o ExitOnForwardFailure=yes         # 轉發建不起來就退出（讓 supervisor 重連）
  -o ServerAliveInterval=30           # 每 30s 心跳
  -o ServerAliveCountMax=3            # 連 3 次無回應(90s) 判死 → ssh 退出
  -o StrictHostKeyChecking=yes        # host key 必須已知（pinning）
  -o UserKnownHostsFile=<pinned>      # 專屬 known_hosts，不用使用者預設
  -o IdentitiesOnly=yes
  -o BatchMode=yes                    # 禁互動（禁密碼輸入）
  -o ProxyCommand="lrssh --wstunnel %h %p"   # 走 WSS 偽裝成 HTTPS
  -i <加密金鑰>
  tunnel-user@B
```

> B 端 `sshd_config` 需 `GatewayPorts clientspecified`（若要 `0.0.0.0` 綁定對外），否則預設只綁 localhost（更安全，B 本機 ssh 連入即可——符合「B 端可使用 ssh 連入」）。預設採 **localhost 綁定**。

## 4. 重連策略（supervisor，由本工具定義）

**狀態**：`CLOSED → OPENING → CONNECTED`，失敗後在 `WAITING` 等退避時間，連續多次失敗為 `DEGRADED`。
- 進度取自 `ssh -v` 的輸出（找到主機 → 確認身分 → 轉發建立），只有 ssh 回報轉發成功才算 `CONNECTED`。
  不看 TCP 連線，因為走 ProxyCommand 時 ssh.exe 自己沒有對外連線。
- 失敗歸類為固定代碼（`timeout`、`auth`、`host_changed`…，見 `supervisor/diagnose.go`），介面再翻成白話。
- 重試也不會好的失敗（host key 改變或未確認、金鑰打不開）直接停止，等使用者處理。

**健康判定**
- 子行程存活監看：`ssh.exe` 行程 exit → 立即判為斷線。
- 連線存活：靠 `ServerAliveInterval=30 / CountMax=3`（90s 無回應 ssh 自行退出）。
- 轉發健全：`ExitOnForwardFailure=yes`，埠綁不上即退出重來。
- （可選加強）B 端設一個監看埠，daemon 週期性經既有通道自探，失敗計入。

**退避重連**
- 指數退避：`1s, 2s, 4s, 8s … 上限 60s`，每次加 ±20% jitter 抖動。
- 連線穩定存活 ≥ 60s → 退避計數歸零。
- 連續失敗達門檻（預設 10 次）→ 狀態標記 `DEGRADED`，tray 告警、持續以上限間隔重試。
- 重連僅在生命週期允許時進行（CLOSED/閒置關閉後不自動重連，等排程）。

**關閉**
- 閒置關閉或手動關閉：送 ssh.exe 正常終止（Windows `taskkill` / job object），不觸發重連。

## 5. 流量統計 / 閒置判定（stats）

- 來源：Windows IP Helper `GetTcpTable2`（或 `GetPerTcpConnectionEStats` 取得精確收發位元組），
  鎖定 `ssh.exe` PID 對 `B:443` 的連線，週期（預設 5s）取樣。
- 計算：上/下行累計位元組、即時速率（KB/s），供 F4 顯示。
- 閒置：`idle.window_seconds` 秒內沒有任何使用中的 session → 關閉通道。預設 0，代表一直保持。
  - 以 session 數而非流量判斷，備份傳輸期間持有 session，不會中途被關。

## 6. 安全模型（N2）

- 認證：僅公鑰；`BatchMode=yes` + `PasswordAuthentication no`（B 端）禁密碼。
- host key：專屬 `known_hosts` 做 pinning，`StrictHostKeyChecking=yes`。
- 金鑰存放：A 端私鑰以 DPAPI（Windows）加密靜態保護；檔案權限收斂。
- B 端帳號收斂（`sshd_config` / `authorized_keys` 選項）：
  ```
  # authorized_keys 前綴
  restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false" ssh-ed25519 AAAA... tunnel
  # sshd_config
  Match User tunnel
      PasswordAuthentication no
      AllowTcpForwarding remote
      PermitTTY no
      X11Forwarding no
  ```
- TLS 外層：Caddy 自動憑證（Let's Encrypt），僅暴露 443；sshd 的 22 可只綁內網/防火牆限制來源，443 為低調主路徑。

## 7. 排程與自啟（schedule）

**排程開啟（F3）在 daemon 內部處理**，不靠外部排程器：
- daemon 讀 `schedule.open_cron`，以 `schedule.Loop` 驅動：等到下個 cron 時間 → 開通道
  → （閒置關閉後）回迴圈等下次。通道開著期間 cron 到點自然略過（正忙）。
- cron「下次時間」計算用 `robfig/cron/v3`（標準 5 欄位）。
- `open_cron` 留空 → 不排程，開機即維持（`idle.window_seconds=0` 為預設，不自動關）。

**開機自啟（N5）**：`lrssh --install / --uninstall / --status`，兩種方式：
- **registry（預設，免系統管理員）**：寫 HKCU `…\CurrentVersion\Run`，以 `x/sys/windows/registry`
  API 直寫（無 reg.exe 引號問題）。登入時啟動 daemon。✅ 實測可用。
- **task（選用）**：Task Scheduler ONLOGON；支援失敗重啟，但建立可能需較高權限
  （受限環境會 Access denied，故非預設）。
- daemon 單一實例（具名 mutex）避免多開 —— TODO。

## 8. 設定檔（config，草案）

```yaml
server:
  host: b.example.com
  wss_url: wss://b.example.com/tunnel      # ProxyCommand 目標
  ssh_fallback_port: 22                    # 443 不通時直連 22
forwards:                                   # 多埠
  - { remote: 7022, local: 22 }
  - { remote: 7389, local: 3389 }
idle:
  window_seconds: 0                        # 0 = 一直保持；>0 = 閒置這麼多秒後關閉
schedule:
  open_cron: "0 9 * * *"                    # 範例：每天 09:00 開
reconnect:
  max_backoff_seconds: 60
  degraded_after_failures: 10
```

## 9. 待辦 / 下一步

- [x] 安裝 Go toolchain（go 1.27.5）。
- [x] `cmd/lrssh` + `supervisor` + `sshrunner`：直連 PoC、重連狀態機。
- [x] `stats`：TCP 表（免 admin）→ 真實 CONNECTED 判定 + session-based 閒置關閉。
- [x] `transport`（WSS）：client ProxyCommand + B 端 Bridge/wsserver + Caddy 範本；
      100KB 往返測試通過。
- [x] `schedule`：內部 cron 排程開啟 + 登入自啟（registry 免 admin / task 選用）。
- [x] `gui`：systray 狀態 + 使用中 session 顯示（F1/F4）；windowsgui 子系統免閃窗 +
      AttachConsole 保留 CLI；ssh 子行程 CREATE_NO_WINDOW。
- [x] 金鑰管理：`--keygen`（ssh-keygen 產 ed25519 + DPAPI 加密存放 + authorized_keys 行）、
      執行時解密到暫存檔、`--pin-host`（accept-new 記錄 host key + 指紋）。
- [x] daemon 單一實例鎖；第二次開啟會叫出既有畫面。
- [x] `webui`：設定精靈（先核對指紋才寫入 known_hosts）、首頁、設定、說明。
- [x] ssh-over-WSS 端到端（真 ssh.exe 對模擬 sshd）。
- [ ] 在實體 Mac 上跑完整精靈與 `setup-macos.sh`。
- [ ] tray 圖示/選單的桌面目視驗證（無頭環境無法確認）。

### 測試現況
- `go test ./...`：config（BOM 容錯）、sshrunner（參數/ProxyCommand 組裝）、
  stats（syscall 解析）、transport（WSS 端到端往返）、schedule（cron 迴圈/解析）皆綠。
- 手動實測：registry 自啟 install/status/uninstall round-trip 正常。
- 未測：實體 Mac 的 sshd（目前以模擬 sshd 驗證握手、轉發、指紋改變與授權失敗）。
