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

# SSH 独立应用（apps/ssh-terminal）：独立工程构建、打包、包内容与 manifest 校验。
SSH_SRC="$TMP/ssh-terminal-src"
cp -R "$ROOT/apps/ssh-terminal" "$SSH_SRC"
rm -rf "$SSH_SRC/bin" "$SSH_SRC/dist"
mkdir -p "$SSH_SRC/bin"
if [ -x "$ROOT/apps/ssh-terminal/bin/ssh-terminal" ]; then
  cp "$ROOT/apps/ssh-terminal/bin/ssh-terminal" "$SSH_SRC/bin/ssh-terminal"
elif command -v go >/dev/null 2>&1; then
  (cd "$SSH_SRC" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssh-terminal ./server)
else
  echo "ssh-terminal build requires go or prebuilt bin/ssh-terminal" >&2
  exit 1
fi
"$ROOT/scripts/pack-app.sh" "$SSH_SRC" "$TMP/ssh-terminal.opkg" >/dev/null
SSH_LIST="$(tar -tzf "$TMP/ssh-terminal.opkg")"
for f in manifest.json icon.svg ui/index.html ui/app.js ui/vendor/xterm.js ui/vendor/xterm.css ui/vendor/addon-fit.js bin/ssh-terminal; do
  echo "$SSH_LIST" | grep -qxF "$f" || { echo "ssh-terminal package missing $f"; exit 1; }
done
if echo "$SSH_LIST" | grep -Eq '(^|/)(\.git|node_modules|dist)/|\.opkg$'; then
  echo "ssh-terminal package contains excluded entries"
  exit 1
fi
python3 - "$TMP/ssh-terminal.opkg" <<'MANIFEST_CHECK'
import json, sys, tarfile
with tarfile.open(sys.argv[1], 'r:gz') as tf:
    m = json.load(tf.extractfile('manifest.json'))
assert m['schemaVersion'] == 1, m
assert m['id'] == 'com.example.ssh-terminal', m
assert m['entry'] == {'type': 'iframe', 'path': '/'}, m
assert m['service']['command'] == ['bin/ssh-terminal'], m
assert m['service']['upstream']['kind'] == 'unix', m
assert m['trust'] == 'trusted', m
MANIFEST_CHECK
echo "pack_app_test: PASS"
