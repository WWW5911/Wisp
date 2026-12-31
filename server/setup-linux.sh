#!/bin/bash
# B 端（Linux，systemd）一次性安裝：wsserver 自帶 TLS 聽 443，橋接到本機 sshd。
# 用法：解壓 Linux 版發布包，把 domain.cert.pem、private.key.pem 放進同一資料夾，
#       然後在該資料夾執行：  sudo bash setup-linux.sh
set -euo pipefail

say() { case "${LC_ALL:-${LANG:-}}" in zh*) echo "$1" ;; *) echo "$2" ;; esac; }

PREFIX=/usr/local/bin
ETC=/etc/wisp
UNIT=/etc/systemd/system/wisp-wsserver.service

if [ "$(id -u)" -ne 0 ]; then
  say "!! 請用 sudo 執行。" "!! Please run this with sudo." >&2
  exit 1
fi
for f in ./lrssh ./domain.cert.pem ./private.key.pem; do
  if [ ! -f "$f" ]; then
    say "!! 找不到 $f，請把它放到這個資料夾（$(pwd)）後再執行一次。" \
        "!! $f is missing. Put it in this folder ($(pwd)) and run this again." >&2
    exit 1
  fi
done

say ">> 安裝程式與憑證" ">> Installing the program and certificate"
id wisp >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin wisp
install -m 0755 ./lrssh "$PREFIX/lrssh"
install -d -m 0750 -o root -g wisp "$ETC"
install -m 0640 -o root -g wisp ./domain.cert.pem "$ETC/domain.cert.pem"
install -m 0640 -o root -g wisp ./private.key.pem "$ETC/private.key.pem"

say ">> 安裝服務（:443 -> 127.0.0.1:22）" ">> Installing the service (:443 -> 127.0.0.1:22)"
cat > "$UNIT" <<UNITEOF
[Unit]
Description=Wisp WebSocket to sshd bridge
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=$PREFIX/lrssh --wsserver --listen :443 --target 127.0.0.1:22 --path /tunnel --tls-cert $ETC/domain.cert.pem --tls-key $ETC/private.key.pem
User=wisp
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
UNITEOF
systemctl daemon-reload
systemctl enable wisp-wsserver
systemctl restart wisp-wsserver

# 列出正在聽 443、但不是 lrssh 的程式。systemd 每 2 秒會重試，所以先等一下再判定失敗。
others() {
  ss -Hltnp 'sport = :443' 2>/dev/null | grep -v '"lrssh"' |
    sed -E 's/.*users:\(\("([^"]+)",pid=([0-9]+).*/\1 (pid \2)/' | sort -u | paste -sd ';' - || true
}
listening() {
  if command -v ss >/dev/null; then
    ss -Hltnp 'sport = :443' | grep '"lrssh"' >/dev/null
  else
    systemctl is-active --quiet wisp-wsserver
  fi
}
up='' busy=''
for _ in $(seq 20); do
  sleep 0.5
  if listening; then up=1; break; fi
  now="$(others)"
  if [ -n "$now" ] && [ "$now" != "$busy" ]; then
    busy="$now"
    say ">> 443 埠正被別的程式使用：${busy}，等它釋放…" ">> Port 443 is in use by: ${busy}. Waiting for it to be freed..."
  fi
done
if [ -z "$up" ]; then
  say "!! 服務沒有啟動。" "!! The service did not start." >&2
  now="$(others)"
  if [ -n "$now" ]; then
    say "!! 443 埠被這個程式占用：${now}。請先停掉它，再執行一次。" \
        "!! Port 443 is in use by: ${now}. Stop it, then run this again." >&2
  fi
  journalctl -u wisp-wsserver -n 20 --no-pager >&2
  exit 1
fi
say ">> 完成。紀錄：journalctl -u wisp-wsserver" ">> Done. Log: journalctl -u wisp-wsserver"
say ">> 有防火牆的話要放行 443，例如：sudo ufw allow 443/tcp" ">> If you use a firewall, allow 443, for example: sudo ufw allow 443/tcp"
