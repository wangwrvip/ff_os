#!/usr/bin/env bash
# 验证 scripts/pack-app.sh 的打包行为与错误处理。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# 正常打包 static-hello：退出码 0，包内含 manifest.json 与 ui/index.html。
"$ROOT/scripts/pack-app.sh" "$ROOT/examples/apps/static-hello" "$TMP/static.opkg"
LIST="$(tar -tzf "$TMP/static.opkg")"
echo "$LIST" | grep -qx 'manifest.json' || { echo "missing manifest.json"; exit 1; }
echo "$LIST" | grep -qx 'ui/index.html' || { echo "missing ui/index.html"; exit 1; }

# 目录不存在：必须失败（非 0）。
if "$ROOT/scripts/pack-app.sh" "$TMP/does-not-exist" "$TMP/x.opkg" >/dev/null 2>&1; then
  echo "expected failure for missing dir"
  exit 1
fi

# 缺少 manifest.json：必须失败（非 0）。
mkdir -p "$TMP/empty-app"
if "$ROOT/scripts/pack-app.sh" "$TMP/empty-app" "$TMP/y.opkg" >/dev/null 2>&1; then
  echo "expected failure for missing manifest"
  exit 1
fi

echo "pack_app_test: PASS"
