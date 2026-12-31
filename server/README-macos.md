# B 端部署（macOS 12.6 Monterey）

B = 有固定 IP 的 Mac。分兩階段：**先直連 SSH 做真實測試**，確認整條通路，再**加 WSS 偽裝**。

二進位依晶片擇一（A 端交叉編譯好）：
- Intel Mac：`lrssh-darwin-amd64`
- Apple Silicon（M 系列）：`lrssh-darwin-arm64`

放到 Mac 後：
```bash
chmod +x lrssh-darwin-*
xattr -d com.apple.quarantine lrssh-darwin-*   # 解除 Gatekeeper 隔離（未簽章）
sudo mv lrssh-darwin-* /usr/local/bin/lrssh
```

---

## 階段 A：直連 SSH 反向通道（先驗證）

### A1. 開啟 Remote Login（sshd）

系統設定 →「一般 → 共享 → 遠端登入」開啟，並確認要被連入的帳號在允許名單裡。
（`systemsetup -setremotelogin` 在新版 macOS 需要先給終端機「完整磁碟取用權限」，所以不建議。）

### A2. 放入 A 端公鑰（最小權限）

把 A 端 `lrssh --keygen` 印出的那行，貼到 Mac 上**要被連入的使用者**的
`~/.ssh/authorized_keys`：
```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
cat >> ~/.ssh/authorized_keys <<'EOF'
restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false" ssh-ed25519 AAAA...（A 端 keygen 的輸出）... lrssh
EOF
chmod 600 ~/.ssh/authorized_keys
```
`restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false"` 使這把金鑰只能做轉發：不能開 shell、不能執行指令，也不能連進 Mac 的其他服務。

### 只用 SSH 遠端設定（人不在 Mac 旁邊）

前提：能用 `ssh` 登入這台 Mac（能登入就代表「遠端登入」已經開了，兩者是同一件事）。設定畫面第 3 步選「我用 SSH 登入 Mac」，會產生填好的指令。手動做的話：

```powershell
ssh amy@<Mac>                      # 登入後貼上 A2 那段（公鑰換成自己的）
```
```bash
ssh-keyscan -t ed25519 localhost 2>/dev/null | ssh-keygen -lf -   # 在 Mac 上印出指紋，抄回 A 端核對
sudo pmset -c sleep 0              # 選用：插電時不睡眠
```
直連模式到這裡就完成。要走 WSS，在解壓後的 darwin 發布包資料夾（已放入兩個 `.pem`）執行：
```powershell
ssh amy@<Mac> "mkdir -m 700 -p wisp-setup"
scp lrssh setup-macos.sh domain.cert.pem private.key.pem amy@<Mac>:wisp-setup/
ssh -t amy@<Mac> "cd wisp-setup && sudo bash setup-macos.sh && rm private.key.pem"
```

> 登入時若出現 `Are you sure you want to continue connecting`，代表這台電腦還沒確認過對方，
> 從這條連線抄回的指紋不能當證明；請在同一個區網內做，或請 Mac 旁的人核對。

### A3. A 端設定（Windows）指向 Mac

`lrssh.json`：
```jsonc
{
  "server": {
    "host": "<Mac 的 IP 或主機名>",
    "port": 22,
    "user": "<Mac 上的使用者>",
    "wss_url": "",                       // 階段 A 先不走 WSS
    "identity_dpapi": "./keys/id_ed25519.dpapi",
    "known_hosts_file": "./keys/known_hosts"
  },
  "forwards": [ { "remote": 7022, "local": 22 } ],
  "idle": { "window_seconds": 0 }
}
```
A 端依序：
```powershell
lrssh --pin-host -config lrssh.json      # 記錄 Mac 的 host key（核對指紋）
lrssh --daemon  -config lrssh.json       # 應出現 state -> CONNECTED
```

### A4. 從 Mac 連回 A（驗證備份同步用途）

通道建立後，Mac 本機：
```bash
ssh -p 7022 <A上的Windows使用者>@localhost      # 連回 A 端的 sshd
# 備份同步範例（Mac 拉 A 的資料）：
rsync -avz -e 'ssh -p 7022' <winuser>@localhost:/來源 /本機/目的
```

> 預設轉發綁 `localhost`（只有 Mac 本機能用 7022，較安全）。若要別台機器也能用，
> A 端設 `gateway_ports: true` 且 Mac `sshd_config` 設 `GatewayPorts clientspecified`。

---

## 階段 B：加 WSS 偽裝成 HTTPS（需網域 + 443）

需要一個指向 Mac 的網域與對外 443。

### B1. 安裝 Caddy 與 wsserver

```bash
brew install caddy
```

`Caddyfile`（見 server/Caddyfile，改成你的網域）：
```
b.example.com {
    handle /tunnel { reverse_proxy 127.0.0.1:8022 }
    handle { respond "It works." 200 }
}
```

### B2. 以 launchd 常駐 wsserver（WebSocket → sshd）

`/Library/LaunchDaemons/com.lrssh.wsserver.plist`：
```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.lrssh.wsserver</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/lrssh</string>
    <string>--wsserver</string>
    <string>--listen</string><string>127.0.0.1:8022</string>
    <string>--target</string><string>127.0.0.1:22</string>
    <string>--path</string><string>/tunnel</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
```
```bash
sudo launchctl load /Library/LaunchDaemons/com.lrssh.wsserver.plist
caddy run --config ./Caddyfile      # 或 brew services 管理
```

### B3. A 端改走 WSS

`lrssh.json` 的 `server.wss_url` 設 `"wss://b.example.com/tunnel"`，重跑 `--pin-host`、`--daemon`。
對外只看到一條到 :443 的 HTTPS/WebSocket 連線。

---

## 疑難

- ssh 拒絕金鑰且提示權限過寬：`chmod 600 ~/.ssh/authorized_keys`、`chmod 700 ~/.ssh`。
- `--pin-host` 記不到 host key：確認 Mac IP/port 可從 A 連到（防火牆、NAT 轉埠）。
- Gatekeeper 擋執行：`xattr -d com.apple.quarantine /usr/local/bin/lrssh`。
