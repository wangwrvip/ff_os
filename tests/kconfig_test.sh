#!/usr/bin/env bash
# ffos 构建配置（Kconfig 与 .config）的端到端验证脚本。
# 验证：没有 .config 时构建与引入 .config 之前一致；有 .config 时 Makefile 按它裁剪并说明来源；
# 命令行 APPS 覆盖 .config；缺失条目取默认值；全部取消与损坏配置使构建失败；
# 真实构建的选择标记；会触发构建的脚本忽略本地 .config；忽略规则；menuconfig 目标的命令。
# 全部通过时最后一行输出 FFOS_KCONFIG_OK。
#
# 注意：步骤 8 会在仓库根临时放一份 .config（开始前必须不存在），步骤 7 与收尾会重建入库的 web/dist；
#       中途失败时保留现场以便排查，可手动执行 `make web-build APPS=all` 恢复全量并删除仓库根的 .config。
#       第 10.5 步由 tests/kconfig_menu_smoke.py 在伪终端里驱动菜单，不需要人工操作。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ADDR="${FFOS_KCONFIG_TEST_ADDR:-127.0.0.1:18089}"
BASE="http://$ADDR"
TMP="$(mktemp -d)"
CFG="$TMP/config"         # 测试用的 .config（不在仓库根）
OFF="$TMP/ignore-config"  # 不存在的路径：让 make 认为没有 .config
LOCAL_CONFIG="$ROOT/.config"
BIN_BAK="$TMP/ffos.bak"
PID=""
COOKIE=""
CSRF=""
HTTP_CODE=""
# 测试用管理员密码（仅存在于临时实例中）。
ADMIN_PW="Kconfig-test-passw0rd"

log() { printf '[kconfig] %s\n' "$*"; }
fail() { printf '[kconfig] FAIL: %s\n' "$*" >&2; exit 1; }

cleanup() {
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  # 本脚本在仓库根创建的测试配置；开始前已确认它不存在。
  rm -f "$LOCAL_CONFIG"
  # 集成冒烟失败且没有重建出二进制时，把移走的二进制放回去。
  if [ -e "$BIN_BAK" ] && [ ! -e "$ROOT/build/ffos" ]; then
    mv "$BIN_BAK" "$ROOT/build/ffos"
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

# 从 stdin 读取 JSON，按点分路径取值并打印（不存在打印空串）。
json_path() {
  python3 -c '
import json, sys
d = json.load(sys.stdin)
for key in sys.argv[1].split("."):
    if isinstance(d, list):
        d = d[int(key)]
    else:
        d = d.get(key)
    if d is None:
        break
print("" if d is None else d)
' "$1"
}

# req <METHOD> <PATH> <JSON_BODY|"">；结果写入 $TMP/body，状态码写入 HTTP_CODE。
req() {
  local method="$1" path="$2" body="${3-}"
  local args=(-sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X "$method" "$BASE$path")
  if [ -n "$body" ]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi
  if [ "$method" != "GET" ] && [ -n "$CSRF" ]; then
    args+=(-H "X-CSRF-Token: $CSRF" -H "Origin: $BASE")
  fi
  HTTP_CODE="$(curl "${args[@]}")"
}

expect() {
  local want="$1" what="$2"
  if [ "$HTTP_CODE" != "$want" ]; then
    fail "$what: HTTP $HTTP_CODE (want $want) body=$(cat "$TMP/body" 2>/dev/null || true)"
  fi
}

# 全部内部应用，按清单顺序。
ALL_APPS="$(python3 -c 'import json,sys; print(",".join(a["id"] for a in json.load(open(sys.argv[1], encoding="utf-8"))))' "$ROOT/internal/internalapps/apps.json")"
# 全部内部应用对应的 Kconfig 符号名，空格分隔。
ALL_SYMS="$(python3 -c 'import json,sys; print(" ".join("APP_" + a["id"].upper().replace("-", "_") for a in json.load(open(sys.argv[1], encoding="utf-8"))))' "$ROOT/internal/internalapps/apps.json")"

# without <逗号分隔的应用列表> <要去掉的 ID...>：从列表里去掉指定的应用，保持顺序。
without() {
  local list="$1"
  shift
  local id
  for id in "$@"; do
    list="$(tr ',' '\n' <<< "$list" | grep -v -x -e "$id" | paste -sd, -)"
  done
  printf '%s' "$list"
}

# dist_apps 打印当前 web/dist 选择标记中的应用（逗号分隔）。
dist_apps() {
  python3 -c 'import json,sys; print(",".join(json.load(open(sys.argv[1]))["apps"]))' "$ROOT/web/dist/ffos-internal-apps.json"
}

# mkcfg <输出文件> [要关闭的符号名...]：用 kconfiglib 加载仓库的 Kconfig，关闭指定符号，写出 .config。
mkcfg() {
  local out="$1"
  shift
  python3 - "$ROOT" "$out" "$@" <<'PY'
import sys
root, out, off = sys.argv[1], sys.argv[2], sys.argv[3:]
sys.path.insert(0, root + "/tools/kconfig")
import kconfiglib
kconf = kconfiglib.Kconfig(root + "/Kconfig", warn_to_stderr=False)
for name in off:
    kconf.syms[name].set_value(0)
kconf.write_config(out)
PY
}

# stop_ffos 停止本脚本启动的 ffos 实例。
stop_ffos() {
  kill "$PID" 2>/dev/null || true
  wait "$PID" 2>/dev/null || true
  PID=""
}

# ---- 前置检查 ----
command -v python3 >/dev/null 2>&1 || fail "需要 python3"
if [ -e "$LOCAL_CONFIG" ]; then
  fail "仓库根已有 .config，请先移走再运行本脚本（本脚本要临时在那里放一份测试配置）"
fi

# 1) 没有 .config：构建与引入 .config 之前一致。
log "1) 没有 .config"
EXPAND="$(KCONFIG_CONFIG=$OFF make -C "$ROOT" -n build)"
grep -q -F 'FFOS_APPS=""' <<< "$EXPAND" || fail "没有 .config 时前端应收到空选择"
grep -q -F '本次构建的内置应用: 全部（来源: 默认全部）' <<< "$EXPAND" || fail "没有 .config 时应说明来源为默认全部"
if grep -q -F 'compileSelection' <<< "$EXPAND"; then
  fail "没有 .config 时不应注入编译期选择"
fi

# 2) 有 .config 时按它裁剪；在别的目录用 -C 调用，读取的仍是仓库根规则下的配置。
log "2) 有 .config 时按它裁剪"
mkcfg "$CFG" APP_DEVICES APP_METRICS
# 关闭这两个之后应剩下的应用（从全部应用里去掉它们，新增应用时不需要改这里）。
ON="$(without "$ALL_APPS" devices metrics)"
[ "$(KCONFIG_CONFIG=$CFG python3 "$ROOT/tools/kconfig/ffos_config.py" source)" = "config" ] || fail "source 应为 config"
[ "$(KCONFIG_CONFIG=$CFG python3 "$ROOT/tools/kconfig/ffos_config.py" apps)" = "$ON" ] || fail "apps 的输出不符合 .config"
EXPAND="$(cd /tmp && KCONFIG_CONFIG=$CFG make -C "$ROOT" -n build)"
grep -q -F "FFOS_APPS=\"$ON\"" <<< "$EXPAND" || fail "前端应收到 .config 中的选择：$(head -5 "$EXPAND")"
grep -q -F -- "-X ffos/internal/internalapps.compileSelection=$ON" <<< "$EXPAND" || fail "后端应收到与前端相同的选择"
grep -q -F '来源: .config' <<< "$EXPAND" || fail "应说明来源为 .config"
# make 的命令行变量形式（而非环境变量）同样要读到那份配置：$(shell …) 不会继承命令行变量，Makefile 需显式传。
EXPAND_CLI="$(make -C "$ROOT" -n build KCONFIG_CONFIG="$CFG")"
grep -q -F "FFOS_APPS=\"$ON\"" <<< "$EXPAND_CLI" || fail "命令行变量的 KCONFIG_CONFIG 应被读取：$(head -3 "$EXPAND_CLI")"

# 3) 命令行 APPS 覆盖 .config。
log "3) 命令行 APPS 覆盖 .config"
EXPAND="$(KCONFIG_CONFIG=$CFG make -C "$ROOT" -n build APPS=all)"
grep -q -F -- 'compileSelection=all' <<< "$EXPAND" || fail "APPS=all 应覆盖 .config"
grep -q -F '来源: 命令行 APPS' <<< "$EXPAND" || fail "应说明来源为命令行 APPS"
EXPAND="$(KCONFIG_CONFIG=$CFG make -C "$ROOT" -n build APPS=files)"
grep -q -F -- 'compileSelection=files' <<< "$EXPAND" || fail "APPS=files 应覆盖 .config"

# 4) 旧的 .config 缺少条目：缺失的按默认值编入。
log "4) 旧的 .config 缺少条目"
printf 'CONFIG_APP_FILES=y\n# CONFIG_APP_METRICS is not set\n' > "$CFG"
[ "$(KCONFIG_CONFIG=$CFG python3 "$ROOT/tools/kconfig/ffos_config.py" apps)" = "$(without "$ALL_APPS" metrics)" ] || fail "缺失的条目应按默认值编入"

# 5) 全部取消：构建失败，不产生二进制。
log "5) 全部取消"
# shellcheck disable=SC2086
mkcfg "$CFG" $ALL_SYMS
if KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/should-not-exist" > "$TMP/all-off.log" 2>&1; then
  fail "全部取消时构建应失败"
fi
grep -q '至少选择一个' "$TMP/all-off.log" || fail "构建日志应提示至少选择一个：$(tail -5 "$TMP/all-off.log")"
[ ! -e "$TMP/should-not-exist" ] || fail "构建失败时不应产生二进制"

# 6) 损坏的 .config：构建失败。
log "6) 损坏的 .config"
printf 'this is not kconfig\n' > "$CFG"
if KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/should-not-exist" > "$TMP/broken.log" 2>&1; then
  fail "损坏的 .config 应使构建失败"
fi
grep -q 'warning' "$TMP/broken.log" || fail "构建日志应包含 kconfiglib 的警告：$(tail -5 "$TMP/broken.log")"
[ ! -e "$TMP/should-not-exist" ] || fail "构建失败时不应产生二进制"

# 7) 真实构建：产物的选择标记与 .config 一致，被关闭的应用的接口不存在。
log "7) 真实构建"
mkcfg "$CFG" APP_DEVICES APP_METRICS
if ! KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/ffos-kconfig" > "$TMP/build.log" 2>&1; then
  tail -20 "$TMP/build.log" >&2 || true
  fail "按 .config 裁剪构建失败"
fi
[ -x "$TMP/ffos-kconfig" ] || fail "缺少裁剪产物"
[ "$(dist_apps)" = "$ON" ] || fail "前端选择标记应为 $ON，实际 $(dist_apps)"
# 会话 Cookie 保存在临时文件里：初始化管理员时写入，之后的请求带上。
COOKIE="$TMP/cookies.txt"
mkdir -p "$TMP/root"
printf 'listen_addr = "%s"\ndata_root = "%s"\nlog_level = "info"\n' "$ADDR" "$TMP/root" > "$TMP/config.toml"
"$TMP/ffos-kconfig" serve --config "$TMP/config.toml" > "$TMP/server.log" 2>&1 &
PID=$!
READY=0
for _ in $(seq 1 100); do
  code="$(curl -sS -o /dev/null -w '%{http_code}' "$BASE/api/v1/setup/status" 2>/dev/null || true)"
  if [ "$code" = "200" ]; then READY=1; break; fi
  if ! kill -0 "$PID" 2>/dev/null; then
    cat "$TMP/server.log" >&2 || true
    fail "裁剪产物进程提前退出"
  fi
  sleep 0.1
done
[ "$READY" -eq 1 ] || { cat "$TMP/server.log" >&2 || true; fail "裁剪产物未在预期时间内就绪"; }
TOKEN="$(cat "$TMP/root/data/setup-token")"
BODY="$(python3 -c 'import json,sys; print(json.dumps({"token":sys.argv[1],"username":"admin","password":sys.argv[2]}))' "$TOKEN" "$ADMIN_PW")"
req POST /api/v1/setup "$BODY"
expect 200 "setup admin"
CSRF="$(json_path csrfToken < "$TMP/body")"
[ -n "$CSRF" ] || fail "setup 响应缺少 csrfToken"
req GET /api/v1/device/info ""
expect 404 "被关闭的应用（设备管理）的接口"
req GET /api/v1/metrics/current ""
expect 404 "被关闭的应用（状态监控）的接口"
req GET /api/v1/files/roots ""
expect 200 "仍然启用的应用（文件管理）的接口"
req GET /api/v1/resmon/summary ""
expect 200 "仍然启用的应用（资源管理器）的接口"
stop_ffos

# 8) 会触发构建的脚本忽略本地 .config：在仓库根放一份裁剪配置后运行集成冒烟，应按全量构建并通过。
log "8) 触发构建的脚本忽略本地 .config"
cp "$CFG" "$LOCAL_CONFIG"
if [ -e "$ROOT/build/ffos" ]; then
  mv "$ROOT/build/ffos" "$BIN_BAK"
fi
if ! bash "$ROOT/tests/integration/run.sh" > "$TMP/run.log" 2>&1; then
  tail -20 "$TMP/run.log" >&2 || true
  fail "本地有裁剪 .config 时集成冒烟应仍按全量构建并通过"
fi
grep -q 'FFOS_SMOKE_OK' "$TMP/run.log" || fail "集成冒烟应输出 FFOS_SMOKE_OK"
grep -q '未找到 .*ffos，执行 make build' "$TMP/run.log" || fail "本步应真的触发了 make build（二进制已移走）"
[ -x "$ROOT/build/ffos" ] || fail "集成冒烟应重新构建出 build/ffos"
[ "$(dist_apps)" = "$ALL_APPS" ] || fail "集成冒烟触发构建后 web/dist 应为全量，实际 $(dist_apps)"
rm -f "$LOCAL_CONFIG"

# 9) menuconfig 产生的各类文件都不入库。
log "9) 忽略规则"
for f in .config .config.old x.config defconfig; do
  git -C "$ROOT" check-ignore -q "$f" || fail "$f 应被 git 忽略"
done

# 10) make menuconfig 的命令：先检查 curses，再启动菜单。
log "10) make menuconfig 的命令"
EXPAND="$(make -C "$ROOT" -n menuconfig)"
grep -q -F 'import curses' <<< "$EXPAND" || fail "menuconfig 应先检查 curses"
grep -q -F 'menuconfig.py Kconfig' <<< "$EXPAND" || fail "menuconfig 应启动 menuconfig.py Kconfig"

# 10.5) 菜单冒烟：在伪终端里驱动 menuconfig.py，取消一个应用并保存，核对保存出的 .config。
#       只使用临时目录里的 .config，不触碰仓库根。
log "10.5) 菜单冒烟"
python3 "$ROOT/tests/kconfig_menu_smoke.py" || fail "menuconfig 冒烟应通过"

# 11) 收尾：入库的 web/dist 必须回到全量产物。
log "11) 收尾检查"
KCONFIG_CONFIG=$OFF make -C "$ROOT" web-build > "$TMP/web-build.log" 2>&1 || { tail -20 "$TMP/web-build.log" >&2 || true; fail "恢复全量前端失败"; }
[ "$(dist_apps)" = "$ALL_APPS" ] || fail "脚本结束时 web/dist 应为全量产物，实际 $(dist_apps)"
[ ! -e "$LOCAL_CONFIG" ] || fail "脚本结束时仓库根不应留下 .config"

log "全部构建配置检查通过"
echo "FFOS_KCONFIG_OK"
