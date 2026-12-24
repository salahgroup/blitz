<div align="center">

<img src="src/cmd/blitz-app/winres/icon.png" width="88" alt="">

# Blitz

**Fast file transfer between Windows and your Linux server.**

Its own protocol, a Windows app and a one-script server. No SFTP or FTP underneath.

[Download](../../releases/latest) · [Get started](#get-started) · [Security](#security)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/app-dark.png">
  <img src="docs/app-light.png" alt="The Blitz app: files of this PC on the left, files of the server on the right, transfers below">
</picture>

</div>

## Why

SFTP sends everything through a single SSH channel, and many clients wait for the server's reply between files. The farther the server, the more time is lost waiting.

Blitz cuts files into chunks, spreads them over 8 TLS connections, and sends the next request without waiting for the previous reply.

| 65 ms round trip | SFTP (OpenSSH) | Blitz | |
|---|--:|--:|--:|
| Upload 300 small files | 78 s | **1.4 s** | 56× |
| Upload one 60 MB file | 8.3 s | **2.1 s** | 4× |
| Download one 60 MB file | 6.9 s | **1.9 s** | 3.6× |

Measured against a Debian 12 virtual machine over a simulated link. The gain comes from distance and from the number of files: if SFTP already fills your connection, a large file will not go faster.

## Features

- **Two panes**, your PC and the server, with drag and drop between them and from Explorer.
- **Transfer queue** with progress, speed and cancel. Start an interrupted transfer again and files already sent are skipped.
- **Remote editing**: double-click a file, and every save goes back to the server. If someone else changed it meanwhile, it is not overwritten.
- **Deploy**: send only what changed in a folder, then run a command such as `npm install && pm2 restart app`.
- **Console** to run commands on the server. It is not an interactive terminal, so `vim` or `htop` will not work.
- **Command line** for scripts and CI.

The app's interface is in French only for now. Translations are welcome.

## Get started

You need Windows 10 or 11 (64-bit), and a Linux server with systemd, on x86-64 or ARM64.

**1. Install the app.** Run `Blitz-Setup-x.y.z.exe` from the [latest release](../../releases/latest). It is not code-signed, so Windows may show a warning.

**2. Install the server.** The app comes with the server files. From PowerShell, with your server's address:

```powershell
scp -r "$env:LOCALAPPDATA\Programs\Blitz\server" root@SERVER:blitz-server
ssh -t root@SERVER "BLITZ_EXEC=1 sh blitz-server/install.sh"
```

**3. Connect.** The script prints a `blitz://` link. Paste it in the app.

> [!WARNING]
> By default Blitz works like SFTP as root: the app opens in `/root` and sees the whole machine. **The link is then as powerful as the root password.** See below to limit it.

If the app cannot connect, open TCP port 7777 in your provider's firewall. The script already opens it in `ufw` and `firewalld`.

## Server options

Set them as environment variables before `sh install.sh`:

| Variable | Default | |
|---|---|---|
| `BLITZ_ROOT` | `/` | Folder that clients can see and change |
| `BLITZ_USER` | `root` | System user the server runs as, created if needed |
| `BLITZ_EXEC` | `0` | `1` allows commands, needed by the console and by deploy commands |
| `BLITZ_PORT` | `7777` | TCP port |
| `BLITZ_PUBLIC` | this machine's IP | Address written in the link |
| `BLITZ_URL` | | Download the server program from this `https://` URL instead of using the file next to the script |

To give access to one website only, without commands:

```sh
sudo BLITZ_ROOT=/var/www BLITZ_USER=www-data BLITZ_EXEC=0 sh install.sh
```

**Update:** install the new app, delete the `blitz-server` folder on the server, then repeat step 2. The root, user, port, command setting and token are kept.

**Change the token:** `sudo rm /etc/blitz/env`, then run `install.sh` again. Old links stop working.

**Uninstall:**

```sh
sudo systemctl disable --now blitz
sudo rm -rf /etc/systemd/system/blitz.service /usr/local/bin/blitz /etc/blitz /var/lib/blitz
```

## Command line

The same program is the server and the command line client: `blitz-cli.exe` on Windows, `blitz-linux-*` on Linux.

```sh
export BLITZ_TOKEN=...

blitz push -addr example.com -fp FINGERPRINT ./dist /var/www/site
blitz pull -addr example.com -fp FINGERPRINT /var/log/nginx ./logs
blitz exec -addr example.com -fp FINGERPRINT -dir /var/www/site "npm install"
```

The token and the fingerprint are both in the link: `blitz://TOKEN@HOST:PORT/?fp=FINGERPRINT`.

| Option | Default | |
|---|---|---|
| `-n` | `8` | Parallel connections. Raise it for a distant server |
| `-chunk` | `1` | Chunk size in MiB |
| `-force` | off | Send files again even if size and date match |

Run `blitz` alone for the full list, including `serve` and `link`.

## Reliability

- A file is written under a temporary name and renamed once complete. An interrupted transfer never damages the file being replaced.
- Replacing a file keeps its owner and permissions, and does not break a symbolic link.
- A broken connection is reopened, and only the missing chunks are sent again.
- One unreadable file does not stop the others.
- System folders such as `/etc` or `/usr` cannot be deleted or renamed themselves. **What they contain can be**, and there is no trash.
- Symbolic links inside a folder are skipped when the folder is transferred.

## Security

- **Encryption:** TLS 1.3 only.
- **Server identity:** the certificate is self-signed and pinned by its fingerprint. The app never sends the token to a server it has not verified. The command line accepts any certificate the first time unless `-fp` is given, so always pass it in scripts.
- **Access:** one token per server, with no separate user accounts. Whoever has it can do everything the server's user can do in the served folder, or on the whole machine if commands are enabled.
- **Strangers:** without the token, a connection costs the server a few kilobytes and is closed after 15 seconds. The number of waiting connections is limited, also per address: when there are too many, the oldest is dropped, so a flood from elsewhere does not lock you out. One coming from your own address, such as a shared VPN, still can. Wrong tokens are slowed down and logged: `journalctl -u blitz | grep refused`.
- **Commands** run as the server's user, without the token in their environment. They can still read what that user can read, including the server's TLS key.
- **Shared servers:** if other users or websites can write to the folder, run Blitz as the folder's owner with `BLITZ_USER`, not as root. When it does run as root, Blitz refuses to change anything through a symbolic link that another user placed and that leads to files that are not theirs. Links created by root are followed.
- **On your PC:** tokens are encrypted for your Windows account (DPAPI). The interface is served on the local machine only, behind a key generated at each start.
- **Served folder:** paths cannot leave it, but symbolic links already inside it are followed, with the exception above.

Blitz has not been audited by a third party. To report a vulnerability, please use the repository's **Security** tab rather than a public issue.

## Build from source

You need [Go](https://go.dev/dl/) 1.26 or later, and [Inno Setup 6](https://jrsoftware.org/isinfo.php) for the installer. This puts everything in `dist/`:

```powershell
powershell -ExecutionPolicy Bypass -File src\packaging\build.ps1 -Version 1.0.1
```

For the server and command line only, on any system:

```sh
cd src
go build ./cmd/blitz
```

```
src/
  cmd/blitz-app/      Windows app: window and icon
  cmd/blitz/          server and command line
  internal/app/       app backend, with its interface in web/
  internal/client/    transfers and connection pool
  internal/server/    server
  internal/proto/     wire format
  internal/tlsutil/   certificates
  packaging/          build script, installer, install.sh
```

Pushing a `v*` tag builds a release on GitHub.

## Contributing

Issues and pull requests are welcome. Please run `go vet ./...` in `src/` first.

## License

[MIT](LICENSE)
