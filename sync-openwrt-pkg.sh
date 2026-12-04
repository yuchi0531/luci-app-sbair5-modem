#!/bin/sh
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 soralis0912
# sync-openwrt-pkg.sh - Stage built binary and assets into OpenWrt package files/.
#
# 出力先の解決順（第1引数で明示指定も可）:
#   1. <repo>/openwrt-ckb01/package/luci-app-sbair5-modem/files      (monorepo 配置)
#   2. <repo>/src/openwrt-ckb01/package/luci-app-sbair5-modem/files  (旧ローカル配置)
set -eu

SELF=$(cd "$(dirname "$0")" && pwd)

if [ "$#" -ge 1 ] && [ -n "${1:-}" ]; then
	PKG_FILES=$1
else
	PKG_FILES=""
	for cand in \
		"$SELF/../openwrt-ckb01/package/luci-app-sbair5-modem/files" \
		"$SELF/../src/openwrt-ckb01/package/luci-app-sbair5-modem/files" \
		"$SELF/../sbair5-openwrt/package/luci-app-sbair5-modem/files"
	do
		if [ -d "$(dirname "$cand")" ]; then
			PKG_FILES=$cand
			break
		fi
	done
	if [ -z "$PKG_FILES" ]; then
		echo "!! openwrt-ckb01/package/luci-app-sbair5-modem が見つかりません（第1引数で出力先を指定できます）" >&2
		exit 1
	fi
fi

[ -f "$SELF/out/sbair5-modem" ] || { echo "!! out/sbair5-modem not found; run ./build.sh first" >&2; exit 1; }

mkdir -p \
	"$PKG_FILES/usr/sbin" \
	"$PKG_FILES/usr/libexec/rpcd" \
	"$PKG_FILES/usr/share/rpcd/acl.d" \
	"$PKG_FILES/usr/share/luci/menu.d" \
	"$PKG_FILES/www/luci-static/resources/tools" \
	"$PKG_FILES/www/luci-static/resources/view/sbair5" \
	"$PKG_FILES/lib/upgrade/keep.d" \
	"$PKG_FILES/usr/share/doc/luci-app-sbair5-modem"

cp "$SELF/out/sbair5-modem" "$PKG_FILES/usr/sbin/sbair5-modem"
chmod 0755 "$PKG_FILES/usr/sbin/sbair5-modem"

cp "$SELF/root/usr/libexec/rpcd/sbair5" "$PKG_FILES/usr/libexec/rpcd/sbair5"
chmod 0755 "$PKG_FILES/usr/libexec/rpcd/sbair5"

cp "$SELF/root/usr/share/rpcd/acl.d/luci-app-sbair5-modem.json" \
	"$PKG_FILES/usr/share/rpcd/acl.d/luci-app-sbair5-modem.json"
chmod 0644 "$PKG_FILES/usr/share/rpcd/acl.d/luci-app-sbair5-modem.json"

cp "$SELF/root/usr/share/luci/menu.d/luci-app-sbair5-modem.json" \
	"$PKG_FILES/usr/share/luci/menu.d/luci-app-sbair5-modem.json"
chmod 0644 "$PKG_FILES/usr/share/luci/menu.d/luci-app-sbair5-modem.json"

cp "$SELF/htdocs/luci-static/resources/tools/sbair5.js" \
	"$PKG_FILES/www/luci-static/resources/tools/sbair5.js"
chmod 0644 "$PKG_FILES/www/luci-static/resources/tools/sbair5.js"

for v in signal sim sms device; do
	cp "$SELF/htdocs/luci-static/resources/view/sbair5/$v.js" \
		"$PKG_FILES/www/luci-static/resources/view/sbair5/$v.js"
	chmod 0644 "$PKG_FILES/www/luci-static/resources/view/sbair5/$v.js"
done

cat > "$PKG_FILES/lib/upgrade/keep.d/luci-app-sbair5-modem" <<'EOF'
/etc/sbair5/
/etc/config/sbair5
EOF
chmod 0644 "$PKG_FILES/lib/upgrade/keep.d/luci-app-sbair5-modem"

cp "$SELF/LICENSE" "$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/LICENSE"
cp "$SELF/NOTICE.md" "$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/NOTICE.md"
cp "$SELF/licenses/euicc-go.LICENSE" "$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/euicc-go.LICENSE"
chmod 0644 \
	"$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/LICENSE" \
	"$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/NOTICE.md" \
	"$PKG_FILES/usr/share/doc/luci-app-sbair5-modem/euicc-go.LICENSE"

echo "synced package files to: $PKG_FILES"
