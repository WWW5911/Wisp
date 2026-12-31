#!/usr/bin/env bash
# 交叉編譯 Wisp 的全平台發布產物到 dist/。
#
#   VERSION=v1.2.3 scripts/build-release.sh
#
# 全部為純 Go（CGO 關閉），可在單一 Linux 機器上建出 Windows/Linux/macOS。
# Windows 產出主控台版 lrssh.exe 與無視窗版 Wisp.exe；
# Linux/macOS 只需 lrssh（B 端 wsserver）。
set -euo pipefail

VERSION="${VERSION:-dev}"
PRODUCT="wisp"
OUT="dist"
LDFLAGS="-s -w -X main.version=${VERSION}"

rm -rf "$OUT"
mkdir -p "$OUT"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

# 目標：GOOS GOARCH
targets=(
  "windows amd64"
  "windows arm64"
  "linux amd64"
  "linux arm64"
  "darwin amd64"
  "darwin arm64"
)

build() { # goos goarch outfile extra-ldflags
  GOOS="$1" GOARCH="$2" CGO_ENABLED=0 \
    go build -trimpath -ldflags "$LDFLAGS ${4:-}" -o "$3" ./cmd/lrssh
}

licenses() { # goos；列出編進執行檔的套件與它們的授權全文
  echo "Wisp includes the following third-party software."
  printf '\n==== Go standard library\n\n'
  cat "$(go env GOROOT)/LICENSE"
  GOOS="$1" go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}' ./cmd/lrssh |
    sort -u | while IFS='|' read -r name dir; do
      printf '\n==== %s\n\n' "$name"
      cat "$dir"/LICENSE*
    done
}

for t in "${targets[@]}"; do
  read -r goos goarch <<<"$t"
  stage="$(mktemp -d)"
  name="${PRODUCT}_${VERSION}_${goos}_${goarch}"

  if [ "$goos" = "windows" ]; then
    build "$goos" "$goarch" "$stage/lrssh.exe"
    build "$goos" "$goarch" "$stage/Wisp.exe" "-H windowsgui"
  else
    build "$goos" "$goarch" "$stage/lrssh"
  fi
  cp README.md README.zh-TW.md LICENSE "$stage/"
  licenses "$goos" > "$stage/THIRD_PARTY_LICENSES.txt"
  case "$goos" in # 對方那台要用的安裝腳本
    darwin)  cp server/setup-macos.sh "$stage/" ;;
    linux)   cp server/setup-linux.sh "$stage/" ;;
    windows) cp server/setup-windows.ps1 "$stage/" ;;
  esac

  if [ "$goos" = "windows" ]; then
    (cd "$stage" && zip -q -r "$root/$OUT/${name}.zip" .)
  else
    tar -C "$stage" -czf "$OUT/${name}.tar.gz" .
  fi
  rm -rf "$stage"
  echo "built $name"
done

( cd "$OUT" && sha256sum ./* > "SHA256SUMS" )
echo "---"
ls -l "$OUT"
