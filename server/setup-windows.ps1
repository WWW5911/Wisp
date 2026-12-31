# B 端（Windows）一次性安裝：wsserver 自帶 TLS 聽 443，橋接到本機 sshd。
# 用法：解壓 Windows 版發布包，把 domain.cert.pem、private.key.pem 放進同一資料夾，
#       用系統管理員開啟 PowerShell，在該資料夾執行：
#       powershell -ExecutionPolicy Bypass -File .\setup-windows.ps1
$ErrorActionPreference = 'Stop'
$zh = (Get-UICulture).Name -like 'zh*'
function Say($a, $b) { if ($zh) { Write-Host $a } else { Write-Host $b } }

$task = 'wisp-wsserver'
$dir = Join-Path $env:ProgramFiles 'Wisp Server'

$me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  Say '!! 請用「系統管理員」開啟 PowerShell 再執行。' '!! Open PowerShell as administrator, then run this again.'
  exit 1
}
foreach ($f in 'lrssh.exe', 'domain.cert.pem', 'private.key.pem') {
  if (-not (Test-Path (Join-Path $PSScriptRoot $f))) {
    Say "!! 找不到 $f，請把它放到 $PSScriptRoot 後再執行一次。" "!! $f is missing. Put it in $PSScriptRoot and run this again."
    exit 1
  }
}

Say '>> 安裝程式與憑證' '>> Installing the program and certificate'
Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
Get-Process lrssh -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $dir 'lrssh.exe') } | Stop-Process -Force
New-Item -ItemType Directory -Force $dir | Out-Null
Start-Sleep -Milliseconds 500
foreach ($f in 'lrssh.exe', 'domain.cert.pem', 'private.key.pem') { Copy-Item (Join-Path $PSScriptRoot $f) $dir -Force }
# 私鑰只給系統管理員、SYSTEM 與執行服務的帳號讀。以 SID 指定，名稱會隨系統語言改變。
icacls (Join-Path $dir 'private.key.pem') /inheritance:r /grant '*S-1-5-32-544:F' '*S-1-5-18:F' '*S-1-5-19:R' | Out-Null
if ($LASTEXITCODE) { throw 'icacls' }

Say '>> 安裝服務（:443 -> 127.0.0.1:22），開機自動啟動' '>> Installing the service (:443 -> 127.0.0.1:22), started at boot'
$arg = '--wsserver --listen :443 --target 127.0.0.1:22 --path /tunnel --tls-cert domain.cert.pem --tls-key private.key.pem'
$action = New-ScheduledTaskAction -Execute (Join-Path $dir 'lrssh.exe') -Argument $arg -WorkingDirectory $dir
$who = New-ScheduledTaskPrincipal -UserId 'S-1-5-19' -LogonType ServiceAccount
$set = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $task -Action $action -Principal $who -Settings $set -Trigger (New-ScheduledTaskTrigger -AtStartup) -Force | Out-Null

if (-not (Get-NetFirewallRule -Name $task -ErrorAction SilentlyContinue)) {
  New-NetFirewallRule -Name $task -DisplayName 'Wisp Server (443)' -Direction Inbound -Protocol TCP -LocalPort 443 -Action Allow -Program (Join-Path $dir 'lrssh.exe') | Out-Null
}
Start-ScheduledTask -TaskName $task
$up = $false
foreach ($i in 1..20) {
  Start-Sleep -Milliseconds 500
  $p = Get-Process lrssh -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $dir 'lrssh.exe') }
  if ($p -and (Get-NetTCPConnection -LocalPort 443 -State Listen -ErrorAction SilentlyContinue | Where-Object { $_.OwningProcess -in $p.Id })) { $up = $true; break }
}
if (-not $up) {
  Say '!! 服務沒有啟動。443 埠可能被別的程式用掉了，或憑證檔有問題。' '!! The service did not start. Port 443 may be in use, or the certificate files may be wrong.'
  exit 1
}
Say '>> 完成。' '>> Done.'
