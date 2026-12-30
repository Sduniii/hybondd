#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <root@opnsense-host> [ssh-key]"
  exit 1
fi

TARGET="$1"
SSH_KEY="${2:-}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BIN="$REPO_DIR/dist/hybondd-freebsd-amd64"
TARBALL="$REPO_DIR/dist/hybondd-opnsense-plugin.tar.gz"

SSH_OPTS=(-o BatchMode=yes)
if [[ -n "$SSH_KEY" ]]; then
  SSH_OPTS+=(-i "$SSH_KEY")
fi

if [[ ! -f "$BIN" || ! -f "$TARBALL" ]]; then
  echo "Building binary and plugin tarball..."
  make -C "$REPO_DIR" dist-plugin
fi

echo "Uploading binary and plugin package to $TARGET..."
scp "${SSH_OPTS[@]}" "$BIN" "$TARGET:/usr/local/sbin/hybondd.new"
scp "${SSH_OPTS[@]}" "$TARBALL" "$TARGET:/tmp/hybondd-opnsense-plugin.tar.gz"

ssh "${SSH_OPTS[@]}" "$TARGET" /bin/sh <<'EOF'
set -eu
if service hybondd onestatus >/dev/null 2>&1; then
  service hybondd onestop || true
fi
mv /usr/local/sbin/hybondd.new /usr/local/sbin/hybondd
chmod 0755 /usr/local/sbin/hybondd

tar -xzf /tmp/hybondd-opnsense-plugin.tar.gz -C /usr/local
rm -f /tmp/hybondd-opnsense-plugin.tar.gz
chmod 0755 /usr/local/etc/rc.d/hybondd

echo "Validating PHP files..."
find /usr/local/etc/inc/plugins.inc.d/hybondd.inc \
     /usr/local/opnsense/mvc/app/models/OPNsense/Hybondd \
     /usr/local/opnsense/mvc/app/controllers/OPNsense/Hybondd \
     -name '*.php' -exec php -l {} +

rm -f /tmp/opnsense_menu_cache.xml
service configd restart
configctl template reload OPNsense/Hybondd
echo "Plugin installed cleanly."
EOF
