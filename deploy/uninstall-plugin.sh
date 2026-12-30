#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <root@opnsense-host> [ssh-key]"
  exit 1
fi

TARGET="$1"
SSH_KEY="${2:-}"
SSH_OPTS=(-o BatchMode=yes)
if [[ -n "$SSH_KEY" ]]; then
  SSH_OPTS+=(-i "$SSH_KEY")
fi

ssh "${SSH_OPTS[@]}" "$TARGET" /bin/sh <<'EOF'
set -eu
service hybondd onestop 2>/dev/null || true
rm -f /usr/local/etc/inc/plugins.inc.d/hybondd.inc
rm -rf /usr/local/opnsense/mvc/app/models/OPNsense/Hybondd \
       /usr/local/opnsense/mvc/app/controllers/OPNsense/Hybondd \
       /usr/local/opnsense/mvc/app/views/OPNsense/Hybondd \
       /usr/local/opnsense/service/templates/OPNsense/Hybondd
rm -f /usr/local/opnsense/service/conf/actions.d/actions_hybondd.conf \
      /usr/local/opnsense/version/hybondd
rm -f /usr/local/opnsense/www/js/widgets/Hybondd.js \
      /usr/local/opnsense/www/js/widgets/Metadata/Hybondd.xml
rm -f /etc/rc.conf.d/hybondd /usr/local/etc/rc.d/hybondd /usr/local/sbin/hybondd
rm -f /tmp/opnsense_menu_cache.xml
service configd restart
configctl filter reload
echo "os-hybondd plugin uninstalled."
EOF
