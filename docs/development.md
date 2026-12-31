# 開發、測試與發布

需要 Go（版本見 [`go.mod`](../go.mod)）。全部是純 Go，不需要 CGO。

## 建置

```powershell
# 日常使用：沒有主控台視窗
go build -ldflags "-s -w -H windowsgui" -o bin\Wisp.exe ./cmd/lrssh

# 命令列與除錯
go build -ldflags "-s -w" -o bin\lrssh.exe ./cmd/lrssh
```

Mac 端的執行檔可以在 Windows 上交叉編譯，Intel 的 Mac 把 `arm64` 換成 `amd64`：

```powershell
$env:GOOS='darwin'; $env:GOARCH='arm64'; $env:CGO_ENABLED='0'
go build -ldflags "-s -w" -o bin\lrssh-darwin-arm64 ./cmd/lrssh
Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
```

## 檢查

```bash
go vet ./...
go test ./...
```

CI 會在 Linux 和 Windows 上跑同樣的檢查，並確認六個平台都能編譯。

## 從哪裡開始讀

進入點是 `cmd/lrssh/main.go`，畫面全部在 `internal/webui/index.html` 一個檔案裡。各套件的分工見 [ARCHITECTURE.md](../ARCHITECTURE.md#2-模組)。

產品叫 Wisp，Go 模組、命令列和設定檔沿用舊名 `lrssh`。

## 發布

推送 `v` 開頭的標籤，GitHub Actions 就會建置全部平台並建立 Release：

```bash
git tag v1.0.0
git push origin v1.0.0
```

本機預演需要 bash 和 `zip`，產物在 `dist/`：

```bash
VERSION=v1.0.0 scripts/build-release.sh
```
