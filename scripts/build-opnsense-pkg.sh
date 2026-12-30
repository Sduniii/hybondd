#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-2026.12.1}"
BUILDER_HOST="${2:-}"
SSH_KEY="${3:-}"

if [[ -z "$BUILDER_HOST" ]]; then
  echo "Usage: $0 <version> <root@freebsd14-or-opnsense-builder> [ssh-key]"
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
OUT_DIR="$REPO_DIR/pkg-repo-out"
BIN="$REPO_DIR/dist/hybondd-freebsd-amd64"
ABI="FreeBSD:14:amd64"

SSH_OPTS=(-o BatchMode=yes)
if [[ -n "$SSH_KEY" ]]; then
  SSH_OPTS+=(-i "$SSH_KEY")
fi

echo "Building hybondd $VERSION for $ABI..."
make -C "$REPO_DIR" build-freebsd dist-plugin

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR/repo/$ABI"

TMP_STAGE="$(mktemp -d)"
trap 'rm -rf "$TMP_STAGE"' EXIT

mkdir -p "$TMP_STAGE/usr/local/sbin"
cp "$BIN" "$TMP_STAGE/usr/local/sbin/hybondd"
chmod 0755 "$TMP_STAGE/usr/local/sbin/hybondd"
cp -r "$REPO_DIR/opnsense-plugin/src/"* "$TMP_STAGE/usr/local/"
chmod 0755 "$TMP_STAGE/usr/local/etc/rc.d/hybondd"

# Ensure version file matches requested release version.
cat > "$TMP_STAGE/usr/local/opnsense/version/hybondd" <<EOF
{
  "product_id": "os-hybondd",
  "product_name": "hybondd",
  "product_version": "$VERSION"
}
EOF

# Generate plist relative to prefix /usr/local.
(cd "$TMP_STAGE/usr/local" && find . -type f -o -type l | sed 's|^\./||' | sort) > "$TMP_STAGE/plist"

FLATSIZE=$(du -sk "$TMP_STAGE/usr/local" | awk '{print $1 * 1024}')

cat > "$TMP_STAGE/+MANIFEST" <<EOF
name: "os-hybondd"
origin: "opnsense/os-hybondd"
version: "$VERSION"
comment: "Telekom 5G Hybrid bonding daemon (hybondd) and OPNsense WebGUI plugin"
maintainer: "Sduniii <Sduniii@users.noreply.github.com>"
www: "https://github.com/Sduniii/hybondd"
abi: "$ABI"
arch: "freebsd:14:x86:64"
prefix: "/usr/local"
flatsize: $FLATSIZE
licenselogic: "single"
licenses: [
    "BSD2CLAUSE"
]
desc: "hybondd is a native Go daemon implementing Telekom 5G Hybrid (RFC 8157 / 1TR117) GRE tunnel bonding directly on OPNsense 26.1+ without needing an external Speedport router in bonding mode.\n\nIncludes the os-hybondd OPNsense MVC WebGUI plugin, live mode switching (bonding / 5g-only / dsl-first / 5g-first), dynamic IPv6 NPTv6 hook, 5G alignment view, and dashboard widget."
categories: [
    "net"
]
annotations: {
    FreeBSD_version: "1403000",
    product_abi: "26.1",
    product_arch: "amd64",
    product_id: "os-hybondd",
    product_name: "hybondd",
    product_tier: "3",
    product_version: "$VERSION",
    product_website: "https://github.com/Sduniii/hybondd",
    repo_type: "binary",
    repository: "hybondd"
}
scripts: {
    post-install: "rm -f /tmp/opnsense_menu_cache.xml\nif [ -f /usr/local/etc/rc.d/configd ]; then /usr/local/etc/rc.d/configd restart; fi\nif [ -f /usr/local/opnsense/mvc/script/run_migrations.php ]; then /usr/local/opnsense/mvc/script/run_migrations.php OPNsense/Hybondd || true; fi\nif [ -f /usr/local/etc/rc.configure_plugins ]; then /usr/local/etc/rc.configure_plugins POST_INSTALL; fi\nif [ -f /usr/local/sbin/configctl ]; then /usr/local/sbin/configctl template reload OPNsense/Hybondd || true; fi",
    pre-deinstall: "if [ -f /usr/local/etc/rc.d/hybondd ]; then /usr/sbin/service hybondd onestop >/dev/null 2>&1 || true; fi",
    post-deinstall: "rm -f /tmp/opnsense_menu_cache.xml\nif [ -f /usr/local/etc/rc.d/configd ]; then /usr/local/etc/rc.d/configd restart; fi\nif [ -f /usr/local/etc/rc.configure_plugins ]; then /usr/local/etc/rc.configure_plugins POST_DEINSTALL; fi\nif [ -f /usr/local/sbin/configctl ]; then /usr/local/sbin/configctl filter reload || true; fi"
}
EOF

STAGE_TAR="$TMP_STAGE/pkg-input.tar.gz"
tar -czf "$STAGE_TAR" -C "$TMP_STAGE" usr +MANIFEST plist

echo "Creating FreeBSD .pkg and repo metadata on $BUILDER_HOST..."
scp "${SSH_OPTS[@]}" "$STAGE_TAR" "$BUILDER_HOST:/tmp/hybondd-pkg-input.tar.gz"

ssh "${SSH_OPTS[@]}" "$BUILDER_HOST" /bin/sh <<EOF
set -eu
WORK="/tmp/hybondd-pkg-work"
rm -rf "\$WORK"
mkdir -p "\$WORK/stage" "\$WORK/repo/$ABI"
tar -xzf /tmp/hybondd-pkg-input.tar.gz -C "\$WORK/stage"
rm -f /tmp/hybondd-pkg-input.tar.gz

pkg create -m "\$WORK/stage" -r "\$WORK/stage" -p "\$WORK/stage/plist" -o "\$WORK/repo/$ABI"
pkg repo "\$WORK/repo/$ABI"
tar -czf /tmp/hybondd-pkg-repo-out.tar.gz -C "\$WORK/repo" .
rm -rf "\$WORK"
EOF

scp "${SSH_OPTS[@]}" "$BUILDER_HOST:/tmp/hybondd-pkg-repo-out.tar.gz" "$TMP_STAGE/repo-out.tar.gz"
ssh "${SSH_OPTS[@]}" "$BUILDER_HOST" rm -f /tmp/hybondd-pkg-repo-out.tar.gz
tar -xzf "$TMP_STAGE/repo-out.tar.gz" -C "$OUT_DIR/repo"
# Dereference FreeBSD pkg repo symlinks (e.g. packagesite.tzst -> packagesite.pkg) for GitHub Pages compatibility.
for lnk in "$OUT_DIR/repo/$ABI/"*; do
  if [[ -L "$lnk" ]]; then
    target="$(readlink -f "$lnk")"
    rm -f "$lnk"
    cp "$target" "$lnk"
  fi
done
: > "$OUT_DIR/.nojekyll"

cat > "$OUT_DIR/hybondd.conf" <<'EOF'
hybondd: {
  url: "https://sduniii.github.io/hybondd/repo/${ABI}",
  priority: 5,
  enabled: yes
}
EOF

cat > "$OUT_DIR/index.html" <<EOF
<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><title>hybondd OPNsense Package Repository</title></head>
<body>
<h1>hybondd OPNsense Repository (v$VERSION)</h1>
<p>Install on OPNsense 26.1+ (<code>$ABI</code>):</p>
<pre>fetch -o /usr/local/etc/pkg/repos/hybondd.conf https://sduniii.github.io/hybondd/hybondd.conf &amp;&amp; pkg update &amp;&amp; pkg install -y os-hybondd</pre>
<p>Project &amp; Documentation: <a href="https://github.com/Sduniii/hybondd">https://github.com/Sduniii/hybondd</a></p>
</body>
</html>
EOF

echo "Built OPNsense pkg repository in $OUT_DIR:"
ls -lh "$OUT_DIR" "$OUT_DIR/repo/$ABI"
