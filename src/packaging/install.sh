#!/bin/sh
set -eu

[ "$(id -u)" = 0 ] || { echo "Run as root: sudo sh $0"; exit 1; }
CONF=/etc/blitz/install.conf
if [ -f "$CONF" ]; then . "$CONF"; fi
ROOT="${BLITZ_ROOT:-${SAVED_ROOT:-/}}"
PORT="${BLITZ_PORT:-${SAVED_PORT:-7777}}"
RUNAS="${BLITZ_USER:-${SAVED_USER:-root}}"
EXEC="${BLITZ_EXEC:-${SAVED_EXEC:-0}}"
BIN=/usr/local/bin/blitz
STATE=/var/lib/blitz
HERE="$(cd "$(dirname "$0")" && pwd)"

case "$EXEC" in 0 | 1) ;; *) echo "BLITZ_EXEC must be 0 or 1"; exit 1 ;; esac
case "${BLITZ_URL:-https://}" in https://*) ;; *) echo "BLITZ_URL must start with https://"; exit 1 ;; esac
command -v systemctl >/dev/null || { echo "This script needs systemd"; exit 1; }
case "$ROOT$RUNAS$PORT" in *[\'\"\\\$\`%]*) echo "Quotes, \\, \$ and % are not allowed in the options"; exit 1 ;; esac
case "$PORT" in "" | *[!0-9]* | ??????*) echo "BLITZ_PORT must be a number"; exit 1 ;; esac
if [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then echo "BLITZ_PORT must be between 1 and 65535"; exit 1; fi
case "$RUNAS" in "" | -* | *[!A-Za-z0-9._-]*) echo "BLITZ_USER is not a valid user name"; exit 1 ;; esac
case "$ROOT" in *[[:cntrl:]]*) echo "Control characters are not allowed in the options"; exit 1 ;; esac
case "$ROOT" in /*) ;; *) echo "BLITZ_ROOT must be an absolute path"; exit 1 ;; esac
case "$ROOT/" in *//*/ | *//?* | */./* | */../*) echo "BLITZ_ROOT must not contain //, . or .."; exit 1 ;; esac
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) echo "Unsupported CPU: $(uname -m)"; exit 1 ;;
esac

if [ -n "${BLITZ_URL:-}" ]; then
  if command -v curl >/dev/null; then curl --proto =https -fsSL "$BLITZ_URL" -o "$BIN.new"; else wget -qO "$BIN.new" "$BLITZ_URL"; fi
elif [ -f "$HERE/blitz-linux-$ARCH" ]; then
  cp "$HERE/blitz-linux-$ARCH" "$BIN.new"
else
  echo "Put blitz-linux-$ARCH next to this script, or set BLITZ_URL"; exit 1
fi
chmod 755 "$BIN.new"
mv -f "$BIN.new" "$BIN"

id "$RUNAS" >/dev/null 2>&1 || useradd --system --home-dir "$STATE" --shell /usr/sbin/nologin "$RUNAS"
mkdir -p "$STATE" /etc/blitz
chown -R "$RUNAS" "$STATE"
chmod 700 "$STATE" /etc/blitz
if [ ! -d "$ROOT" ]; then
  mkdir -p "$ROOT"
  chown "$RUNAS" "$ROOT"
fi

if [ ! -s /etc/blitz/env ]; then
  (umask 077; echo "BLITZ_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')" > /etc/blitz/env)
fi

cat > "$CONF" <<SAVE
SAVED_ROOT='$ROOT'
SAVED_PORT='$PORT'
SAVED_USER='$RUNAS'
SAVED_EXEC='$EXEC'
SAVE

EXEC_FLAG=""
if [ "$EXEC" = 1 ]; then EXEC_FLAG=" -allow-exec"; fi
if [ "$EXEC" = 1 ] || [ "$ROOT" = / ]; then
  HARDEN="PrivateTmp=false"
else
  HARDEN="NoNewPrivileges=true
ProtectSystem=strict
PrivateTmp=true
ReadWritePaths=\"$ROOT\" $STATE"
fi

cat > /etc/systemd/system/blitz.service <<UNIT
[Unit]
Description=Blitz file transfer server
After=network-online.target
Wants=network-online.target

[Service]
User=$RUNAS
EnvironmentFile=/etc/blitz/env
ExecStart=$BIN serve -listen :$PORT -root "$ROOT" -state $STATE$EXEC_FLAG
Restart=always
RestartSec=2
LimitNOFILE=65536
$HARDEN

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable blitz >/dev/null 2>&1
systemctl restart blitz
sleep 1
if ! systemctl is-active --quiet blitz; then
  echo "The service did not start:"; journalctl -u blitz -n 20 --no-pager; exit 1
fi

if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
  ufw allow "$PORT/tcp" >/dev/null && echo "Firewall: opened $PORT/tcp (ufw)"
elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
  firewall-cmd --quiet --permanent --add-port="$PORT/tcp" && firewall-cmd --quiet --reload && echo "Firewall: opened $PORT/tcp (firewalld)"
fi

HOST="${BLITZ_PUBLIC:-$(hostname -I 2>/dev/null | awk '{print $1}')}"
. /etc/blitz/env
export BLITZ_TOKEN
echo
echo "Blitz is running. Folder: $ROOT   User: $RUNAS   Port: $PORT   Commands: $([ "$EXEC" = 1 ] && echo on || echo off)"
if ! su -s /bin/sh "$RUNAS" -c "test -w '$ROOT'"; then
  echo "WARNING: user $RUNAS cannot write to $ROOT. Give it access, or set BLITZ_USER to the folder's owner."
fi
echo
echo "Paste this link in the Blitz app. It contains the password: keep it private."
if [ "$ROOT" = / ] && [ "$RUNAS" = root ]; then
  echo "Whoever has it controls this whole machine."
fi
echo
"$BIN" link -public "${HOST:-SERVER_ADDRESS}:$PORT" -state "$STATE"
echo
echo "If $HOST is a private address, replace it with the public one. If your provider"
echo "has its own firewall, open TCP port $PORT there too."
