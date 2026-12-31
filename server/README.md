# B 端（固定 IP）部署

B 端負責：① 用 Caddy 在 :443 終結 TLS 並偽裝成普通網站；② 用 `lrssh --wsserver`
把 `/tunnel` 的 WebSocket 橋接到本機 sshd；③ 收斂 sshd 的隧道帳號權限。

```
A 端 ssh --(ProxyCommand: lrssh --wstunnel)--> wss://b/tunnel
   └─ Caddy:443 (TLS) ──/tunnel──> lrssh --wsserver:8022 ──> sshd:22
```

這份文件是搭配 Caddy、和現有網站共用 443 的進階做法。沒有網站的話，用發布包裡的 `setup-linux.sh` 就好：把 `domain.cert.pem`、`private.key.pem` 放在同一個資料夾，執行 `sudo bash setup-linux.sh`。

## 1. 隧道帳號（最小權限）

建立一個只能做 port-forward、不能登入 shell 的帳號 `tunnel`：

```bash
sudo useradd -m -s /usr/sbin/nologin tunnel
sudo -u tunnel mkdir -p /home/tunnel/.ssh
# 把 A 端公鑰放入，並加上限制前綴：
echo 'restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false" ssh-ed25519 AAAA...A端公鑰... lrssh' \
  | sudo tee /home/tunnel/.ssh/authorized_keys
sudo chown -R tunnel:tunnel /home/tunnel/.ssh
sudo chmod 700 /home/tunnel/.ssh && sudo chmod 600 /home/tunnel/.ssh/authorized_keys
```

`/etc/ssh/sshd_config` 追加：

```
Match User tunnel
    PasswordAuthentication no
    AllowTcpForwarding remote
    PermitTTY no
    X11Forwarding no
    AllowAgentForwarding no
    # 預設反向轉發綁 localhost（較安全）。若要讓 B 以外的機器也能連，才設：
    # GatewayPorts clientspecified
```

> 備份/同步用途下，B 從本機 `ssh -p <remote_port> user@localhost` 連回 A 即可，
> 無需 GatewayPorts。

## 2. wsserver（WebSocket -> sshd 橋接）

置於 Caddy 後面，走本機明文即可（TLS 由 Caddy 負責）：

```bash
lrssh --wsserver --listen 127.0.0.1:8022 --target 127.0.0.1:22 --path /tunnel
```

systemd unit（`/etc/systemd/system/lrssh-wsserver.service`）：

```ini
[Unit]
Description=lrssh WebSocket->sshd bridge
After=network.target

[Service]
ExecStart=/usr/local/bin/lrssh --wsserver --listen 127.0.0.1:8022 --target 127.0.0.1:22 --path /tunnel
Restart=always
RestartSec=2
User=nobody
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl enable --now lrssh-wsserver
```

## 3. Caddy

見同目錄 `Caddyfile`。安裝 Caddy 後：

```bash
sudo caddy run --config ./Caddyfile      # 前景測試
# 或交給 caddy 的 systemd 服務管理
```

Caddy 會自動為 `b.example.com` 申請/續約 Let's Encrypt 憑證。

## 4. 不用 Caddy 的獨立模式（測試/簡易）

`wsserver` 也能自己走 TLS（偽裝性較弱、憑證要自己管）：

```bash
lrssh --wsserver --listen :443 --target 127.0.0.1:22 \
      --tls-cert fullchain.pem --tls-key privkey.pem
```

A 端設定對應 `wss_url: "wss://b.example.com:443/tunnel"`。
自簽憑證測試時，A 端可暫時設 `"wss_insecure": true`（正式環境務必關閉）。

## 5. 端到端手動驗證 recipe

1. B：啟動 sshd、`lrssh --wsserver ...`、Caddy。
2. A：`lrssh.json` 設 `wss_url`、金鑰、known_hosts、forwards（如 `{remote:7022, local:22}`）。
3. A：`lrssh --daemon`，觀察日誌出現 `state -> CONNECTED`。
4. B：`ssh -p 7022 <A上的使用者>@localhost` → 應連入 A。
5. 停止所有 ssh session，把 `idle.window_seconds` 設為大於 0，等過這段時間 → A 日誌應出現「閒置關閉」。
