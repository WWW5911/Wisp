# long-reverse-ssh — 需求規格

> 反向 SSH 通道工具。在「無固定 IP 的機器（A）」上常駐運行，主動連到「有固定 IP 的機器（B）」，
> 建立 `ssh -R` 反向通道，讓 B 能回連 A。設計目標：**低調、穩定、佔用小**。
>
> **最初目的：遠端資料備份同步。** 讓有固定 IP 的 B 能主動連回無固定 IP 的 A，
> 執行備份/同步（rsync over SSH、SMB、資料庫 dump 傳輸等）。此目的影響數項設計：
> - 閒置判定以「使用中的轉發 session 數」為準 → 備份傳輸期間持有 session，傳完才關，不會中途斷線。
> - 多埠（F6）支援資料通道與控制通道分離。
> - 走 SSH 本身即可承載 rsync/scp/sftp，無需額外協定。

## 角色

| 角色 | 說明 | 本工具運行 |
|------|------|-----------|
| **Client（A）** | 無固定 IP、要被連入、主要運行端 | ✅ tray + daemon |
| **Server（B）** | 有固定 IP、跑 sshd、可從此 ssh 連入 A | sshd + TLS 前置（Caddy/nginx） |

## 功能需求（Functional）

| # | 需求 | 落地方式 | 狀態 |
|---|------|----------|------|
| F1 | GUI | 系統匣（tray）常駐，點開才渲染視窗；無 Electron | 定案 |
| F2 | 呼叫原生 ssh 作反向通道 | 呼叫 `C:\Windows\System32\OpenSSH\ssh.exe -R`，自管子行程 | 定案（ssh 已在） |
| F3 | 排程開啟 + 背景守護 | Task Scheduler 觸發 +  常駐 daemon 管連線/重連 | 定案 |
| F4 | 連線狀態 + 往來流量 | 狀態機 + 傳輸層位元組（KB 等級）、即時速率 | 定案 |
| F5 | 閒置自動關閉 | 可設定「N 秒窗內 < X KB → 關閉通道」 | 定案 |
| F6 | 多埠 | 單一 ssh 連線帶多個 `-R`（SSH 自身多工） | 定案 |

## 非功能需求（Non-Functional）

| # | 需求 | 設計涵義 | 狀態 |
|---|------|----------|------|
| N1 | 不被資安風控偵測；用標準協定、低調，**盡量偽裝成 HTTP/HTTPS 流量** | SSH 走 `ProxyCommand` → WSS(443)；B 端 Caddy/nginx 以 TLS 接入再轉 sshd。不裝 TUN/TAP 驅動、不自建協定（這正是 ZeroTier/WireGuard 被盯的原因） | 定案 |
| N2 | 安全性高（即使走 443 也要保證） | 僅金鑰認證（禁密碼）、host key pinning、金鑰加密存放、B 端帳號限制只能 port-forward；TLS 外層 + SSH 內層雙重加密 | 定案 |
| N3 | 穩定度高 | 原生 ssh 不自動重連 → daemon 做 autossh 式健康檢查 + 退避重連（見 ARCHITECTURE.md） | 定案 |
| N4 | 佔用極小（目標越低越好） | Go 單一 binary；GUI 不開時幾近零負擔。務實目標：idle RSS < ~15 MB、binary < ~15 MB（非真「KB 等級」，見備註） | 定案 |
| N5 | 開機自啟動 | Task Scheduler（開機即起、失敗重試，優於登錄檔 Run） | 定案 |
| N6 | 跨平台預留 | 先 Windows；OS 相關（自啟、tray、TCP 統計）隔離成介面 | 定案 |

## 生命週期狀態機（依使用者定義）

```
          排程觸發 / 手動開
  CLOSED ─────────────────────▶ OPENING ──成功──▶ CONNECTED
    ▲                              │                  │
    │                           失敗│退避重連           │ daemon 守護 + 重連
    │                              └──────────────────┤
    │                                                 │
    └──────────── 閒置逾時（N 秒內 < X KB）────────────┘

規則：
1. 若通道為 CLOSED，排程時間到 → OPENING。
2. OPENING / CONNECTED 期間，daemon 全程守護（斷線自動重連）。
3. CONNECTED 期間閒置逾時 → 關閉回 CLOSED，等下個排程或手動再起。
4. 若一直都沒閒置（持續有流量）→ 排程不重複觸發，維持現有連線不動作。
```

## 決策備註

- **技術棧 = Go**。tray + daemon 同一支 binary。
- **流量統計 = KB 等級**：讀 Windows TCP 連線統計（`GetTcpTable2` / EStats）加總 ssh.exe 對 B:443 連線的位元組量，不做 byte 精算代理。閒置判斷即基於此傳輸層計量。
- **「最低 kb」務實化**：單一行程 RAM 無法真到 KB 等級；以「idle 時極小、GUI 懶載入」為目標，數字見 N4。若需更低，可把 daemon 與 tray 拆兩支、tray 不開時不啟動。
- **走 443**：預設 B 的 22 也開著作為備援/直連路徑；443 為低調主路徑。

## 合法性前提

用途為：在**使用者本人有權限**的機器之間做遠端維運，繞過會誤報 VPN 協定的網路環境。工具以「標準協定 + 低調」為目標，**不**實作規避入侵偵測、攻擊性偽裝或繞過無權限網路管控的功能。
