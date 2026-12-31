#!/bin/bash
# B 端（macOS）一次性安裝：wsserver 自帶 TLS 聽 443，橋接到本機 sshd。
# 用法：解壓 Mac 版發布包，把 domain.cert.pem、private.key.pem 放進同一資料夾，
#       然後在該資料夾執行：  sudo bash setup-macos.sh
set -euo pipefail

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
    echo "!! 找不到 $f，請把它放到這個資料夾（$(pwd)）後再執行一次。" >&2
    exit 1
  fi
done

echo ">> 安裝 binary 到 $PREFIX/lrssh"
mkdir -p "$PREFIX"
install -m 0755 "$BIN" "$PREFIX/lrssh"
xattr -d com.apple.quarantine "$PREFIX/lrssh" 2>/dev/null || true

echo ">> 安裝憑證到 $ETC"
mkdir -p "$ETC"
install -m 0644 ./domain.cert.pem "$ETC/domain.cert.pem"
install -m 0600 ./private.key.pem "$ETC/private.key.pem"

echo ">> 開啟 Remote Login (sshd)"
systemsetup -setremotelogin on || echo "（若失敗，請到 系統設定 > 一般 > 共享 > 遠端登入 手動開啟）"

echo ">> 安裝 launchd 服務（wsserver, TLS :443 -> 127.0.0.1:22）"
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
echo ">> 完成。日誌：/var/log/lrssh-wsserver.log"
echo ">> 驗證：curl -I https://<你的網域>/   （應回 200 It works.）"
echo ">> 別忘了把 A 端公鑰那行加入本帳號 ~/.ssh/authorized_keys"
