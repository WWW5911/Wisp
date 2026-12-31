#!/bin/bash
# B 端（macOS）一次性安裝：wsserver 自帶 TLS 聽 443，橋接到本機 sshd。
# 用法：解壓 Mac 版發布包，把 domain.cert.pem、private.key.pem 放進同一資料夾，
#       然後在該資料夾執行：  sudo bash setup-macos.sh
set -euo pipefail

say() { case "${LC_ALL:-${LANG:-}}" in zh*) echo "$1" ;; *) echo "$2" ;; esac; }

PREFIX=/usr/local/bin
ETC=/usr/local/etc/lrssh
PLIST=/Library/LaunchDaemons/com.lrssh.wsserver.plist

# 執行檔：發布包內名為 lrssh；自行編譯則依晶片取 lrssh-darwin-*。
case "$(uname -m)" in
  arm64) ARCH=arm64 ;;
  *)     ARCH=amd64 ;;
esac
BIN=./lrssh
[ -f "$BIN" ] || BIN="./lrssh-darwin-$ARCH"

for f in "$BIN" ./domain.cert.pem ./private.key.pem; do
  if [ ! -f "$f" ]; then
    say "!! 找不到 $f，請把它放到這個資料夾（$(pwd)）後再執行一次。" \
        "!! $f is missing. Put it in this folder ($(pwd)) and run this again." >&2
    exit 1
  fi
done

say ">> 安裝程式到 $PREFIX/lrssh" ">> Installing the program to $PREFIX/lrssh"
mkdir -p "$PREFIX"
install -m 0755 "$BIN" "$PREFIX/lrssh"
xattr -d com.apple.quarantine "$PREFIX/lrssh" 2>/dev/null || true

say ">> 安裝憑證到 $ETC" ">> Installing the certificate to $ETC"
mkdir -p "$ETC"
install -m 0644 ./domain.cert.pem "$ETC/domain.cert.pem"
install -m 0600 ./private.key.pem "$ETC/private.key.pem"

say ">> 開啟遠端登入（SSH）" ">> Turning on Remote Login (SSH)"
systemsetup -setremotelogin on || say "（請到 系統設定 > 一般 > 共享 > 遠端登入 手動開啟）" "(Turn it on by hand: System Settings > General > Sharing > Remote Login)"

say ">> 安裝服務（:443 -> 127.0.0.1:22）" ">> Installing the service (:443 -> 127.0.0.1:22)"
cat > "$PLIST" <<PLISTEOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.lrssh.wsserver</string>
  <key>ProgramArguments</key>
  <array>
    <string>$PREFIX/lrssh</string>
    <string>--wsserver</string>
    <string>--listen</string><string>:443</string>
    <string>--target</string><string>127.0.0.1:22</string>
    <string>--path</string><string>/tunnel</string>
    <string>--tls-cert</string><string>$ETC/domain.cert.pem</string>
    <string>--tls-key</string><string>$ETC/private.key.pem</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/var/log/lrssh-wsserver.log</string>
  <key>StandardOutPath</key><string>/var/log/lrssh-wsserver.log</string>
</dict></plist>
PLISTEOF

launchctl unload "$PLIST" 2>/dev/null || true
launchctl load "$PLIST"
say ">> 完成。紀錄：/var/log/lrssh-wsserver.log" ">> Done. Log: /var/log/lrssh-wsserver.log"
say ">> 驗證：curl -I https://<你的網域>/   （應回 200）" ">> To verify: curl -I https://<your domain>/   (should return 200)"
