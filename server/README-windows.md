# B 端部署（Windows）

B 是從外面連得到的那台 Windows。一般情況照 Wisp 的設定畫面做就好，這份文件列出畫面背後做了哪些事，方便手動設定或移除。

以下指令都用**系統管理員**開啟的 PowerShell 執行。

## 直接用 SSH 連線

1. 打開內建的 OpenSSH 伺服器：

   ```powershell
   Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
   Set-Service sshd -StartupType Automatic
   Start-Service sshd
   ```

2. 防火牆要放行 22 埠，而且網路類型要包含你實際使用的那種（公用或私人）。
3. 把 A 端 `lrssh --keygen` 印出的那一行加進授權檔：

   | B 上的帳號 | 授權檔 |
   | --- | --- |
   | 一般使用者 | `C:\Users\<帳號>\.ssh\authorized_keys` |
   | 系統管理員 | `C:\ProgramData\ssh\administrators_authorized_keys` |

   系統管理員那份只能讓 Administrators 和 SYSTEM 存取，否則 sshd 會忽略它：

   ```powershell
   icacls C:\ProgramData\ssh\administrators_authorized_keys /inheritance:r /grant '*S-1-5-32-544:F' '*S-1-5-18:F'
   ```

4. 看 B 的指紋，等一下在 A 核對：

   ```powershell
   ssh-keyscan -t ed25519 localhost | ssh-keygen -lf -
   ```

## 改走加密網頁（WSS）

A 所在的網路擋 SSH 時才需要，要有網域和憑證。

解壓 Windows 版發布包，把 `domain.cert.pem`、`private.key.pem` 放進同一個資料夾，在那裡執行：

```powershell
powershell -ExecutionPolicy Bypass -File .\setup-windows.ps1
```

它會：

- 把程式和憑證複製到 `C:\Program Files\Wisp Server`，私鑰只給系統管理員、SYSTEM 和執行服務的帳號讀。
- 建立開機自動啟動的排程工作 `wisp-wsserver`，以權限較低的 LOCAL SERVICE 執行，聽 443 埠並轉到本機的 SSH。
- 在防火牆放行 443 埠。

更新憑證時換掉那兩個檔案，再執行一次。

移除：

```powershell
Stop-ScheduledTask wisp-wsserver
Unregister-ScheduledTask wisp-wsserver -Confirm:$false
Remove-NetFirewallRule -Name wisp-wsserver
Remove-Item -Recurse 'C:\Program Files\Wisp Server'
```
