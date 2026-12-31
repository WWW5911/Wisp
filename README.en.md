# Wisp

[繁體中文](README.md) | English

> Let your Mac reach a Windows PC that is away from home and pull files from it, without touching the router on the Windows side.

When a Windows PC sits behind an office, dorm or someone else's router, a Mac at home has no way to reach it. Wisp stays running on the PC and opens an SSH line out to the Mac, and backup software on the Mac connects back along that line. If the line drops, Wisp reconnects on its own.

**Wisp is not for you if:**

- You want backup software. Wisp only provides the line. It doesn't move files, and it can't tell whether a backup succeeded.
- Both ends are behind routers and neither can open a port. The Mac, at least, must be reachable from outside.
- You don't have permission to use the machine or network you want to connect.

## Status

**Beta.** Both modes, direct SSH and SSH over encrypted web traffic (WSS), have been run end to end with the real `ssh.exe` against a simulated Mac. **Wisp has not been fully verified on a physical Mac.** Any version may bring incompatible changes, so stay on a release you have tried.

**The app and the linked documents are in Traditional Chinese only.** The labels you need are [translated below](#labels-in-the-app).

## Requirements

| Where | What you need |
| --- | --- |
| Windows | Windows 10 or 11 (tested on 11 only), and administrator rights once, to turn on the built-in OpenSSH server |
| Mac | SSH access (macOS calls it "Remote Login"), an IP address or domain reachable from outside, and backup software that supports SFTP, such as FreeFileSync |
| Router on the Mac's side | Nothing if the Mac has its own static IP. If it is behind a router without one, add a rule that forwards an external port to the Mac |

A Linux machine can take the Mac's place, but the setup screens are written for a Mac. See [server deployment](server/README.md) instead.

## Install

1. Download the zip for your PC from [Releases](https://github.com/WWW5911/Wisp/releases/latest): `windows_amd64` for most PCs, `windows_arm64` for ARM.
2. Extract it to a folder you will keep. Wisp stores its settings and key next to the program.

The program is not code-signed, so Windows may warn you the first time you open it. `SHA256SUMS` on the same page lets you check the download.

To build it yourself, install [Go](https://go.dev/dl/) 1.27 or later and run this in PowerShell:

```powershell
git clone https://github.com/WWW5911/Wisp.git
cd Wisp
go build -ldflags "-s -w -H windowsgui" -o bin\Wisp.exe ./cmd/lrssh
```

## Getting started

1. Double-click `Wisp.exe`. The setup screen opens.
2. Follow the six steps, which take about 20 minutes. Each one says which machine to use and why it is needed. If you are not at the Mac, choose 「我用 SSH 登入 Mac」 (I log in to the Mac over SSH) in step 3.
3. Once connected, check it from Terminal on the Mac. Replace `amy` with your Windows account name, and enter your Windows password:

   ```bash
   sftp -P 7022 amy@localhost
   ```

   Expected output:

   ```text
   Connected to localhost.
   sftp>
   ```

You can then tuck Wisp into the system tray, and the line stays open. A red dot on the icon means something needs your attention.

![Wisp home screen, in Chinese: the line is connected, and a 14-day strip shows the days the Mac connected (sample data)](docs/images/home.png)

### Labels in the app

| Label | Meaning |
| --- | --- |
| 首頁 / 設定 / 說明 | Home / Settings / Help |
| 上一步 / 下一步 | Back / Next |
| 複製 | Copy |
| 已接通 | Connected |
| 暫停 | Pause |
| 縮到右下角 | Minimize to the system tray |
| 登入 Windows 後自動接通 | Connect automatically after signing in to Windows |

## Troubleshooting

| Problem | Cause |
| --- | --- |
| The router is set up, but the Mac still can't be reached | Your provider may share one IP address among many homes. This is the case if the external IP shown by the router differs from the one a "what is my IP" site shows |
| It fails when the PC is on the same network as the Mac | Most routers can't reach their own external IP from inside. Try again from a phone hotspot |
| No backup ran overnight | If either computer sleeps, the line drops, and it only reconnects after waking |
| The Mac can't connect after the PC restarts | Wisp starts only after you sign in to Windows, and only if automatic connection is turned on in Settings |

For anything else, see the Help page in the app or run the [diagnostic command](docs/cli.md#診斷).

## Security

- Wisp's key can only open the line on the Mac. It can't run commands there. The private key is stored encrypted with Windows DPAPI.
- You check the Mac's fingerprint before the first connection. If it ever changes, Wisp stops connecting.
- The app's screen is served only on your own PC (`127.0.0.1`, protected by a token).
- The Mac connects back with your Windows account, so it can read, change and delete that account's files. Only connect a Mac you trust.

For the design, see the [security model](ARCHITECTURE.md#6-安全模型n2).

## Documentation

All in Traditional Chinese:

- [Command line and settings file](docs/cli.md)
- [Mac setup](server/README-macos.md) and [Linux setup](server/README.md)
- [Development, testing and releases](docs/development.md)
- [Architecture](ARCHITECTURE.md) and [original requirements](REQUIREMENTS.md)

## Help and contributing

Open an [issue](https://github.com/WWW5911/Wisp/issues) for problems and suggestions, in English or Chinese, and attach the diagnostic report from the Help page. The report contains your Mac's address and login name, so remove them before posting. For a security vulnerability, only say in the issue that you have one. Don't post details until the maintainer gives you a private contact.

Pull requests are welcome. Run the [checks](docs/development.md#檢查) before you submit one.

## License

No license has been chosen yet. Until a `LICENSE` file is added, the author keeps all rights, and publishing the source does not grant permission to use or redistribute it.
