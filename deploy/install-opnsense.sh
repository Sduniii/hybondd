#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "Usage: $0 <user@opnsense-host> [ssh-port]" >&2
  exit 1
fi

TARGET="$1"
SSH_PORT="${2:-22}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
BIN="${ROOT_DIR}/dist/hybondd-freebsd-amd64"

if [ ! -f "${BIN}" ]; then
  echo "Building FreeBSD binary first..."
  make -C "${ROOT_DIR}" build-freebsd
fi

echo "Deploying hybondd Stage 1 to ${TARGET} (port ${SSH_PORT})..."
scp -P "${SSH_PORT}" "${BIN}" "${TARGET}:/usr/local/sbin/hybondd.new"
scp -P "${SSH_PORT}" "${SCRIPT_DIR}/rc.d/hybondd" "${TARGET}:/usr/local/etc/rc.d/hybondd"
scp -P "${SSH_PORT}" "${SCRIPT_DIR}/actions_hybondd.conf" "${TARGET}:/usr/local/opnsense/service/conf/actions.d/actions_hybondd.conf"
scp -P "${SSH_PORT}" "${SCRIPT_DIR}/hybondd.json.example" "${TARGET}:/usr/local/etc/hybondd.json.example"

ssh -p "${SSH_PORT}" "${TARGET}" 'sh -eu' <<'EOF'
mv /usr/local/sbin/hybondd.new /usr/local/sbin/hybondd
chmod 0755 /usr/local/sbin/hybondd
chmod 0555 /usr/local/etc/rc.d/hybondd
chmod 0644 /usr/local/opnsense/service/conf/actions.d/actions_hybondd.conf
if [ ! -f /usr/local/etc/hybondd.json ]; then
  cp /usr/local/etc/hybondd.json.example /usr/local/etc/hybondd.json
  chmod 0640 /usr/local/etc/hybondd.json
  echo "Created /usr/local/etc/hybondd.json from example (please verify lte.interface)."
else
  echo "Existing /usr/local/etc/hybondd.json preserved."
fi
service configd restart >/dev/null 2>&1 || true
/usr/local/sbin/hybondd -dry-run -config /usr/local/etc/hybondd.json
EOF

echo "Done. Start manually on OPNsense when ready: service hybondd onestart"
