# Wisp

[繁體中文](README.zh-TW.md) | English

> Let your computer at home reach a Windows PC that is away and pull files from it, without touching the router on the away side.

When a Windows PC sits behind an office, dorm or someone else's router, your computer at home has no way to reach it. Wisp stays running on the PC and opens an SSH line home, and backup software on the home computer connects back along that line. If the line drops, Wisp reconnects on its own.

The home computer can be a **Mac, a Linux machine or another Windows PC**. The setup screens change their steps and commands to match. The app is in English and Traditional Chinese.

**Wisp is not for you if:**

- You want backup software. Wisp only provides the line. It doesn't move files, and it can't tell whether a backup succeeded.
- Both ends are behind routers and neither can open a port. The home computer, at least, must be reachable from outside.
- The computer that is away doesn't run Windows. Wisp's window and tray icon are Windows only.
- You don't have permission to use the machine or network you want to connect.

## Status

**Beta.** Both modes, direct SSH and SSH over encrypted web traffic (WSS), have been run end to end with the real `ssh.exe` against a simulated home computer. Direct SSH has also been used with a physical Mac. **WSS mode, and a Linux machine or second Windows PC as the home computer, have not been verified on physical machines.** Any version may bring incompatible changes, so stay on a release you have tried.

## Requirements

| Where | What you need |
| --- | --- |
| Windows PC that is away | Windows 10 or 11 (tested on 11 only), and administrator rights once, to turn on the built-in OpenSSH server |
| Computer at home | A Mac, a Linux machine with systemd, or Windows 10 or 11. It needs SSH access (setup shows you how to turn it on), an IP address or domain reachable from outside, and backup software that supports SFTP, such as FreeFileSync |
| Router at home | Nothing if the home computer has its own static IP. If it is behind a router without one, add a rule that forwards an external port to it |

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

1. Double-click `Wisp.exe`. The setup screen opens. First choose what kind of computer you have at home. The language switch is at the top right.
2. Follow the six steps, which take about 20 minutes. Each one says which machine to use and why it is needed. If you are not at the home computer, step 3 lets you do everything over SSH.
3. Once connected, check it from a terminal on the home computer (PowerShell on Windows). Replace `amy` with your Windows account name, and enter your Windows password:

   ```bash
   sftp -P 7022 amy@localhost
   ```

   Expected output:

   ```text
   Connected to localhost.
   sftp>
   ```

You can then tuck Wisp into the system tray, and the line stays open. A red dot on the icon means something needs your attention.

![Wisp home screen: the line is connected, and a 14-day strip shows the days the Mac connected (sample data)](docs/images/home.en.png)

## Troubleshooting

| Problem | Cause |
| --- | --- |
| The router is set up, but the home computer still can't be reached | Your provider may share one IP address among many homes. This is the case if the external IP shown by the router differs from the one a "what is my IP" site shows |
| It fails when both computers are on the same network | Most routers can't reach their own external IP from inside. Try again from a phone hotspot |
| No backup ran overnight | If either computer sleeps, the line drops, and it only reconnects after waking |
| Nothing can connect after the PC restarts | Wisp starts only after you sign in to Windows, and only if automatic connection is turned on in Settings |

For anything else, see the Help page in the app or run the [diagnostic command](docs/cli.md#診斷).

## Security

- Wisp's key can only open the line on the home computer. It can't run commands there. The private key is stored encrypted with Windows DPAPI.
- You check the home computer's fingerprint before the first connection. If it ever changes, Wisp stops connecting.
- The app's screen is served only on your own PC (`127.0.0.1`, protected by a token).
- The home computer connects back with your Windows account, so it can read, change and delete that account's files. Only connect a computer you trust.

For the design, see the [security model](ARCHITECTURE.md#6-安全模型n2).

## Documentation

These documents are in Traditional Chinese only:

- [Command line and settings file](docs/cli.md)
- Setting up the home computer: [Mac](server/README-macos.md), [Linux](server/README.md), [Windows](server/README-windows.md)
- [Development, testing and releases](docs/development.md)
- [Architecture](ARCHITECTURE.md) and [original requirements](REQUIREMENTS.md)

## Help and contributing

Open an [issue](https://github.com/WWW5911/Wisp/issues) for problems and suggestions, in English or Chinese, and attach the diagnostic report from the Help page. The report contains your home computer's address and login name, so remove them before posting. For a security vulnerability, only say in the issue that you have one. Don't post details until the maintainer gives you a private contact.

Pull requests are welcome. Run the [checks](docs/development.md#檢查) before you submit one.

## License

Copyright (C) 2026 Astria

Wisp is free software, licensed under the [GNU General Public License](LICENSE), version 3 or, at your option, any later version (`GPL-3.0-or-later`). It comes with no warranty.

You may use, change and share it. If you distribute Wisp or a modified version, you must provide the source code under the same license.
