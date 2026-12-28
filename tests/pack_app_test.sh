#!/usr/bin/env bash
# 验证 scripts/pack-app.sh、app-template 与 apps/ssh-terminal 的独立打包与授权 key 临时签发流程。
# 所有密钥与 app-key.json 只在临时目录生成，不写入仓库。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

CLI="${FFOS_APP_BIN:-$ROOT/build/ffos-app}"
if [ ! -x "$CLI" ]; then
  if command -v go >/dev/null 2>&1; then
    (cd "$ROOT" && CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -ldflags="-s -w" -o "$TMP/ffos-app" ./cmd/ffos-app)
    CLI="$TMP/ffos-app"
  else
    echo "需要 go 或已构建的 build/ffos-app 才能测试授权 key 签发流程" >&2
    exit 1
  fi
fi
"$CLI" keygen --private "$TMP/platform.key" --public "$TMP/platform.pub" > "$TMP/keygen.out"
grep -q '^app_public_key = "' "$TMP/keygen.out" || { echo "keygen missing app_public_key output"; exit 1; }

# 正常打包 static-hello：退出码 0，包内只含运行时白名单（manifest/icon/ui），不含源码文档脚本。
"$ROOT/scripts/pack-app.sh" "$ROOT/examples/apps/static-hello" "$TMP/static.opkg"
LIST="$(tar -tzf "$TMP/static.opkg")"
echo "$LIST" | grep -qx 'manifest.json' || { echo "missing manifest.json"; exit 1; }
echo "$LIST" | grep -qx 'ui/index.html' || { echo "missing ui/index.html"; exit 1; }
echo "$LIST" | grep -qx 'icon.svg' || { echo "missing icon.svg"; exit 1; }
if echo "$LIST" | grep -Eq '^(server|docs|scripts|tools)/|^(Makefile|go\.mod|README\.md)$'; then
  echo "static package contains non-runtime entries"
  exit 1
fi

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

# 校验 .opkg 根含 app-key.json 且 appId/appName 与 manifest 一致。
check_app_key_in_opkg() {
  python3 - "$1" "$2" "$3" <<'PY'
import base64, json, sys, tarfile
with tarfile.open(sys.argv[1], 'r:gz') as tf:
    manifest = json.load(tf.extractfile('manifest.json'))
    key = json.load(tf.extractfile('app-key.json'))
assert manifest['id'] == sys.argv[2], manifest
assert manifest['name'] == sys.argv[3], manifest
assert key['schemaVersion'] == 2 and key['alg'] == 'ed25519', key
assert key['appId'] == manifest['id'], key
assert key['appName'] == manifest['name'], key
assert key.get('permissions', []) == manifest.get('permissions', []), (key, manifest)
assert len(base64.b64decode(key['signature'])) == 64, key
PY
}

# 模板工程：无 key 可 validate/pack；用临时平台私钥签发后 make pack 包根必须携带 app-key.json。
TPL_SRC="$TMP/template-src"
cp -R "$ROOT/app-template" "$TPL_SRC"
rm -rf "$TPL_SRC/dist"
"$CLI" validate "$TPL_SRC" >/dev/null
"$CLI" sign --key "$TMP/platform.key" --id "com.example.app" --name "Example App" \
  --out "$TPL_SRC/app-key.json" --list "$TMP/app-key-list.json" >/dev/null
"$CLI" validate "$TPL_SRC" >/dev/null
make -C "$TPL_SRC" pack >/dev/null
TPL_OPKG="$TPL_SRC/dist/com.example.app.opkg"
TPL_LIST="$(tar -tzf "$TPL_OPKG")"
for f in manifest.json app-key.json bin/server icon.svg ui/index.html; do
  echo "$TPL_LIST" | grep -qxF "$f" || { echo "app-template package missing $f"; exit 1; }
done
if echo "$TPL_LIST" | grep -Eq '^(server|docs|scripts|tools)/|^(go\.mod|go\.sum|Makefile|README\.md|\.gitignore)$'; then
  echo "app-template package contains non-runtime entries"
  exit 1
fi
check_app_key_in_opkg "$TPL_OPKG" "com.example.app" "Example App"

# SSH 独立应用（apps/ssh-terminal）：独立工程构建、签发 key、打包、包内容与 manifest 校验。
SSH_SRC="$TMP/ssh-terminal-src"
cp -R "$ROOT/apps/ssh-terminal" "$SSH_SRC"
rm -rf "$SSH_SRC/bin" "$SSH_SRC/dist"
mkdir -p "$SSH_SRC/bin"
if [ -x "$ROOT/apps/ssh-terminal/bin/ssh-terminal" ]; then
  cp "$ROOT/apps/ssh-terminal/bin/ssh-terminal" "$SSH_SRC/bin/ssh-terminal"
elif command -v go >/dev/null 2>&1; then
  (cd "$SSH_SRC" && CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -ldflags="-s -w" -o bin/ssh-terminal ./server)
else
  echo "ssh-terminal build requires go or prebuilt bin/ssh-terminal" >&2
  exit 1
fi
"$CLI" sign --key "$TMP/platform.key" --id "com.example.ssh-terminal" --name "SSH 终端" \
  --out "$SSH_SRC/app-key.json" --list "$TMP/app-key-list.json" >/dev/null
"$CLI" validate "$SSH_SRC" >/dev/null
"$SSH_SRC/scripts/pack-app.sh" "$SSH_SRC" "$TMP/ssh-terminal.opkg" >/dev/null
SSH_LIST="$(tar -tzf "$TMP/ssh-terminal.opkg")"
for f in manifest.json app-key.json icon.svg ui/index.html ui/app.js ui/vendor/xterm.js ui/vendor/xterm.css ui/vendor/addon-fit.js bin/ssh-terminal; do
  echo "$SSH_LIST" | grep -qxF "$f" || { echo "ssh-terminal package missing $f"; exit 1; }
done
if echo "$SSH_LIST" | grep -Eq '(^|/)(\.git|node_modules|dist)/|\.opkg$'; then
  echo "ssh-terminal package contains excluded entries"
  exit 1
fi
if echo "$SSH_LIST" | grep -Eq '^(server|docs|scripts|tools)/|^(go\.mod|go\.sum|Makefile|README\.md|\.gitignore)$|^ui/app_test\.mjs$'; then
  echo "ssh-terminal package contains non-runtime entries"
  exit 1
fi
check_app_key_in_opkg "$TMP/ssh-terminal.opkg" "com.example.ssh-terminal" "SSH 终端"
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

# 授权列表应记录两次签发（含 appId/appName/算法/输出路径/公开签名），不含私钥材料。
python3 - "$TMP/app-key-list.json" <<'LIST_CHECK'
import base64, json, sys
with open(sys.argv[1], 'r', encoding='utf-8') as f:
    data = json.load(f)
assert data['schemaVersion'] == 1, data
apps = {a['appId']: a for a in data['apps']}
assert set(apps) == {'com.example.app', 'com.example.ssh-terminal'}, apps
for app_id, app_name in [('com.example.app', 'Example App'), ('com.example.ssh-terminal', 'SSH 终端')]:
    a = apps[app_id]
    assert a['appName'] == app_name and a['alg'] == 'ed25519', a
    assert a.get('permissions', [ ]) == [], a
    assert a['keyFile'].endswith('app-key.json'), a
    assert a['authorizedAt'], a
    assert len(base64.b64decode(a['signature'])) == 64, a
LIST_CHECK

# 仓库跟踪文件不得包含 app-key.json 或私钥材料（本地临时签发物不入库）。
if git -C "$ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  if git -C "$ROOT" ls-files -- app-template apps/ssh-terminal examples | grep -qE '(^|/)app-key\.json$'; then
    echo "tracked source tree must not contain app-key.json" >&2
    exit 1
  fi
  if git -C "$ROOT" grep -I -l -E -- '-----BEGIN PRIVATE KEY-----' -- app-template apps/ssh-terminal examples 2>/dev/null | grep -q .; then
    echo "tracked source tree must not contain private key material" >&2
    exit 1
  fi
else
  if find "$ROOT/app-template" "$ROOT/apps/ssh-terminal" "$ROOT/examples" -name 'app-key.json' -print -quit | grep -q .; then
    echo "source tree must not contain app-key.json" >&2
    exit 1
  fi
  KEY_PATTERN='-----BEGIN PRIVATE ''KEY-----'
  if grep -R -l --exclude-dir=.git --exclude-dir=bin --exclude-dir=dist "$KEY_PATTERN" "$ROOT/app-template" "$ROOT/apps/ssh-terminal" "$ROOT/examples" 2>/dev/null | grep -q .; then
    echo "source tree must not contain private key material" >&2
    exit 1
  fi
fi
echo "pack_app_test: PASS"
