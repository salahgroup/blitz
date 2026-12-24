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

| 65 ms round trip | rsync over SSH | Blitz | |
|---|--:|--:|--:|
| Upload 300 small files | 1.11 s | **0.35 s** | 3.2× |
| Nothing changed | 1.02 s | **0.30 s** | 3.4× |
| Upload one 60 MB file | 3.11 s | **0.45 s** | 6.9× |
| Upload a 32 MB log, compressed | 1.25 s | **0.44 s** | 2.8× |
| 3 small changes in a 60 MB file | 1.24 s | **0.60 s** | 2.1× |
| Download 300 small files | 1.17 s | **0.31 s** | 3.8× |

For the same 300 files, WinSCP took 41 s with SFTP and 63 s with SCP.

Measured with rsync 3.5.0 in a Debian 13 virtual machine, over a simulated link without a speed limit. The gain comes from distance: at 100 Mbit/s, a new 60 MB file takes 5.2 s instead of 5.9 s, because the link itself is full. On a local network, an rsync that reuses an open SSH connection is as fast, or slightly faster for small changes in a large file.

## Features

- **Two panes**, your PC and the server, with drag and drop between them and from Explorer.
- **Resume**: an interrupted file continues where it stopped, even after a crash of the PC or the server. What is already there is checked block by block first.
- **Only the differences** of a large file that changed are sent, as rsync does.
- **Transfer queue** with progress, speed and cancel. Files already up to date are skipped.
- **Remote editing**: double-click a file, and every save goes back to the server. If someone else changed it meanwhile, it is not overwritten.
- **Deploy**: send only what changed in a folder, leave out `node_modules` or logs, optionally delete what no longer exists (the list is shown first), then run a command such as `npm install && pm2 restart app`.
- **One-click updates** of the app, and of the server when it serves the whole machine.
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
| `-z` | auto | Always compress. By default, only when the server is far away. `-no-compress` turns it off |
| `-c` | off | Compare contents instead of size and date |
| `-delete` | off | Also delete what the source does not have. Try it with `-dry-run` first |
| `-exclude` | | Skip matching files, repeatable: `-exclude node_modules -exclude '*.log'`. They are not deleted either |
| `-dry-run` | off | Only show what would be done |
| `-verify` | off | Compare the copies with the originals at the end |
| `-bwlimit` | | Speed limit in MiB per second |
| `-whole` | off | Send changed files entirely, not only their differences |
| `-no-partial` | off | Do not keep interrupted files, nor resume them |
| `-force` | off | Send files again even if size and date match |

Run the same command again to resume an interrupted transfer. Resuming needs Blitz 1.1 on both sides.

Run `blitz` alone for the full list, including `serve` and `link`.

## Updating

- **App:** when a new version is out, **Installer Blitz x.y.z** appears above the settings. Blitz downloads it from this repository, checks its checksum, installs it and reopens.
- **Server:** when it is older than the app, **Mettre à jour le serveur** appears next to its name. The new program is tried before it replaces the old one. This works when Blitz serves the whole machine, the default. Otherwise the app shows the two commands to run, because the token of a limited server must not be able to replace its program.
- **From 1.0:** update the server by hand one last time, by copying the `server` folder under a new name and running its `install.sh`. Your options, token and link are kept.

## Reliability

- A file is written under a temporary name and renamed once complete. An interrupted transfer never damages the file being replaced.
- Replacing a file keeps its owner and permissions, and does not break a symbolic link.
- A broken connection is reopened, and only the missing chunks are sent again.
- An interrupted file larger than one chunk is kept as `.name.….blitz-part` next to its destination, and removed once the transfer is resumed and complete.
- If a large file changes while it is being copied, the copy is refused instead of mixing two versions. Copy a live database with its own tool first, such as `sqlite3 db ".backup copy.sqlite"`.
- If the disk of the server is full, the previous file is kept. **Version 1.0 could replace it with a damaged one**: update.
- Differences are found by content, so data that moved inside a file is recognised. The server checks the SHA-256 of everything it reuses.
- One unreadable file does not stop the others.
- System folders such as `/etc` or `/usr` cannot be deleted or renamed themselves. **What they contain can be**, and there is no trash.
- Symbolic links inside a folder are skipped when the folder is transferred. When sending with `-delete`, what the server has under the same name is kept.

## Security

- **Encryption:** TLS 1.3 only.
- **Server identity:** the certificate is self-signed and pinned by its fingerprint. The app never sends the token to a server it has not verified. The command line accepts any certificate the first time unless `-fp` is given, so always pass it in scripts.
- **Access:** one token per server, with no separate user accounts. Whoever has it can do everything the server's user can do in the served folder, or on the whole machine if commands are enabled.
- **Strangers:** without the token, a connection costs the server a few kilobytes and is closed after 15 seconds. The number of waiting connections is limited, also per address: when there are too many, the oldest is dropped, so a flood from elsewhere does not lock you out. One coming from your own address, such as a shared VPN, still can. Wrong tokens are slowed down and logged: `journalctl -u blitz | grep refused`.
- **Commands** run as the server's user, without the token in their environment. They can still read what that user can read, including the server's TLS key.
- **Shared servers:** if other users or websites can write to the folder, run Blitz as the folder's owner with `BLITZ_USER`, not as root. When it does run as root, Blitz refuses to change anything through a symbolic link that another user placed and that leads to files that are not theirs. Links created by root are followed. The server also remembers which temporary files it created and never writes to another one: after a restart, an interrupted upload to a folder owned by another user starts again from zero.
- **On your PC:** tokens are encrypted for your Windows account (DPAPI). The interface is served on the local machine only, behind a key generated at each start.
- **Updates:** the app asks GitHub for the latest version when it starts, then every 6 hours. You can turn this off in the settings. Nothing is installed without your click.
- **Served folder:** paths cannot leave it, but symbolic links already inside it are followed, with the exception above.

Blitz has not been audited by a third party. To report a vulnerability, please use the repository's **Security** tab rather than a public issue.

## Build from source

You need [Go](https://go.dev/dl/) 1.26 or later, and [Inno Setup 6](https://jrsoftware.org/isinfo.php) for the installer. This puts everything in `dist/`:

```powershell
powershell -ExecutionPolicy Bypass -File src\packaging\build.ps1 -Version 1.1.0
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
  internal/version/   version number
  packaging/          build script, installer, install.sh
```

Pushing a `v*` tag builds a release on GitHub.

## Contributing

Issues and pull requests are welcome. Please run `go vet ./...` in `src/` first.

## License

[MIT](LICENSE)
