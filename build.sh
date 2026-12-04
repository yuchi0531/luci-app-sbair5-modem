#!/bin/sh
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 soralis0912
# build.sh - Build static arm64 sbair5-modem binary (CGO_ENABLED=0).
set -eu

SELF=$(cd "$(dirname "$0")" && pwd)
OUT="$SELF/out"
mkdir -p "$OUT"

# go は PATH → プロジェクト同梱 (../work/tools/go) → モノレポ同梱 (../tools/go) の順で探す
if ! command -v go >/dev/null 2>&1; then
	for cand in "$SELF/../work/tools/go/bin" "$SELF/../tools/go/bin"; do
		if [ -x "$cand/go" ]; then
			PATH="$cand:$PATH"
			export PATH
			break
		fi
	done
	if ! command -v go >/dev/null 2>&1; then
		echo "!! go が見つかりません (Go 1.25+ が必要です)" >&2
		exit 1
	fi
fi

(
	cd "$SELF/src/sbair5-modem"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
		go build -trimpath -ldflags="-s -w" -o "$OUT/sbair5-modem" .
)
echo "built: out/sbair5-modem ($(wc -c < "$OUT/sbair5-modem") bytes)"
