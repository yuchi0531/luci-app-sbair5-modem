#!/bin/sh
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 soralis0912
# install.sh - Install sbair5-modem and LuCI assets to <rootfs> or /.
set -eu

SELF=$(cd "$(dirname "$0")" && pwd)
ROOT="${1:-}"

[ -n "$ROOT" ] || { echo "usage: $0 <rootfs_dir | />" >&2; exit 2; }
[ -d "$ROOT" ] || { echo "!! $ROOT does not exist" >&2; exit 1; }
[ -f "$SELF/out/sbair5-modem" ] || { echo "!! out/sbair5-modem not found; run ./build.sh first" >&2; exit 1; }

mkdir -p "$ROOT/usr/sbin" \
         "$ROOT/usr/libexec/rpcd" \
         "$ROOT/usr/share/rpcd/acl.d" \
         "$ROOT/usr/share/luci/menu.d" \
         "$ROOT/www/luci-static/resources/tools" \
         "$ROOT/www/luci-static/resources/view/sbair5" \
         "$ROOT/etc/sbair5" \
         "$ROOT/lib/upgrade/keep.d"

put() {
	cp "$1" "$2"
	chmod "$3" "$2"
}

put "$SELF/out/sbair5-modem" "$ROOT/usr/sbin/sbair5-modem" 0755
put "$SELF/root/usr/libexec/rpcd/sbair5" "$ROOT/usr/libexec/rpcd/sbair5" 0755
put "$SELF/root/usr/share/rpcd/acl.d/luci-app-sbair5-modem.json" \
    "$ROOT/usr/share/rpcd/acl.d/luci-app-sbair5-modem.json" 0644
put "$SELF/root/usr/share/luci/menu.d/luci-app-sbair5-modem.json" \
    "$ROOT/usr/share/luci/menu.d/luci-app-sbair5-modem.json" 0644
put "$SELF/htdocs/luci-static/resources/tools/sbair5.js" \
    "$ROOT/www/luci-static/resources/tools/sbair5.js" 0644

for v in signal sim sms device; do
	put "$SELF/htdocs/luci-static/resources/view/sbair5/$v.js" \
	    "$ROOT/www/luci-static/resources/view/sbair5/$v.js" 0644
done

cat > "$ROOT/lib/upgrade/keep.d/luci-app-sbair5-modem" <<'EOF'
/etc/sbair5/
/etc/config/sbair5
EOF
chmod 0644 "$ROOT/lib/upgrade/keep.d/luci-app-sbair5-modem"

echo "installed to: $ROOT"

if [ "$ROOT" = "/" ]; then
	rm -f /tmp/luci-indexcache 2>/dev/null || true
	rm -rf /tmp/luci-modulecache 2>/dev/null || true
	/etc/init.d/rpcd restart 2>/dev/null || true
	echo "restarted rpcd and cleared LuCI cache"
	echo "verify: ubus call sbair5 overview"
fi
