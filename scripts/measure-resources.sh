#!/usr/bin/env bash
# 测量 ffos 资源占用：二进制大小、空闲 RSS 与轻载峰值 RSS，并对照设计预算。
# 用法：scripts/measure-resources.sh [--json] [--check-binary]
#   --check-binary  仅测量 build/ffos 大小并校验 ≤ 40 MB
#   --json          以 JSON 输出结果
# 退出码：0 全部在预算内；1 存在超限或测量失败；2 参数错误。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 忽略开发者本地的 .config（make menuconfig 保存的裁剪选择）：本脚本始终按默认全量构建。
export KCONFIG_CONFIG="$ROOT/build/ignore-local-config"
BIN="$ROOT/build/ffos"
JSON=0
CHECK_BINARY_ONLY=0
for arg in "$@"; do
  case "$arg" in
    --json) JSON=1 ;;
    --check-binary) CHECK_BINARY_ONLY=1 ;;
    -h|--help)
      echo "用法：$0 [--json] [--check-binary]"
      exit 0
      ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

# 预算（与设计文档第 10 节一致）。
BIN_LIMIT_BYTES=$((40 * 1024 * 1024))
IDLE_LIMIT_KB=$((30 * 1024))
PEAK_LIMIT_KB=$((128 * 1024))

if [ ! -x "$BIN" ]; then
  echo "[measure] 未找到 $BIN，执行 make build" >&2
  make -C "$ROOT" build >&2
fi

BIN_BYTES="$(stat -c%s "$BIN")"

# 仅检查二进制大小时直接输出并退出。
if [ "$CHECK_BINARY_ONLY" -eq 1 ]; then
  bin_mb="$(awk -v b="$BIN_BYTES" 'BEGIN { printf "%.2f", b / 1048576 }')"
  ok=1
  if [ "$BIN_BYTES" -gt "$BIN_LIMIT_BYTES" ]; then ok=0; fi
  if [ "$JSON" -eq 1 ]; then
    printf '{"binaryBytes":%s,"binaryMB":%s,"binaryLimitBytes":%s,"pass":%s}\n' \
      "$BIN_BYTES" "$bin_mb" "$BIN_LIMIT_BYTES" "$([ "$ok" -eq 1 ] && echo true || echo false)"
  else
    printf '%-14s %-22s %-16s %s\n' "项目" "实测" "预算" "结论"
    printf '%-14s %-22s %-16s %s\n' "二进制大小" "${bin_mb} MB (${BIN_BYTES} B)" "<= 40 MB" "$([ "$ok" -eq 1 ] && echo PASS || echo FAIL)"
  fi
  [ "$ok" -eq 1 ]
  exit $?
fi

TMP="$(mktemp -d)"
PID=""
SAMPLER=""
cleanup() {
  if [ -n "$SAMPLER" ]; then kill "$SAMPLER" 2>/dev/null || true; fi
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

ADDR="${FFOS_MEASURE_ADDR:-127.0.0.1:18081}"
BASE="http://$ADDR"
cat > "$TMP/config.toml" <<CONF
listen_addr = "$ADDR"
data_root = "$TMP/root"
log_level = "warn"
CONF
mkdir -p "$TMP/root"

"$BIN" serve --config "$TMP/config.toml" > "$TMP/server.log" 2>&1 &
PID=$!

READY=0
for _ in $(seq 1 100); do
  code="$(curl -sS -o /dev/null -w '%{http_code}' "$BASE/api/v1/setup/status" 2>/dev/null || true)"
  if [ "$code" = "200" ]; then READY=1; break; fi
  if ! kill -0 "$PID" 2>/dev/null; then
    cat "$TMP/server.log" >&2 || true
    echo "[measure] ffos 提前退出" >&2
    exit 1
  fi
  sleep 0.1
done
if [ "$READY" -ne 1 ]; then
  cat "$TMP/server.log" >&2 || true
  echo "[measure] ffos 未就绪" >&2
  exit 1
fi

read_rss_kb() {
  awk '/^VmRSS:/ { print $2 }' "/proc/$PID/status" 2>/dev/null || echo 0
}

# 等待采样器完成一个周期后读取空闲 RSS。
sleep 1
IDLE_KB="$(read_rss_kb)"
if [ -z "$IDLE_KB" ]; then IDLE_KB=0; fi

# 后台采样峰值 RSS（每 50ms 记录一次）。
: > "$TMP/rss.samples"
(
  while kill -0 "$PID" 2>/dev/null; do
    awk '/^VmRSS:/ { print $2 }' "/proc/$PID/status" 2>/dev/null >> "$TMP/rss.samples" || true
    sleep 0.05
  done
) &
SAMPLER=$!

# 轻载：并发访问首页与只读接口。
seq 1 200 | xargs -P 16 -I{} curl -sS -o /dev/null "$BASE/" >/dev/null 2>&1 || true
seq 1 100 | xargs -P 16 -I{} curl -sS -o /dev/null "$BASE/api/v1/setup/status" >/dev/null 2>&1 || true

kill "$SAMPLER" 2>/dev/null || true
wait "$SAMPLER" 2>/dev/null || true
SAMPLER=""

PEAK_KB="$(sort -n "$TMP/rss.samples" 2>/dev/null | tail -1 || true)"
if [ -z "$PEAK_KB" ]; then PEAK_KB="$IDLE_KB"; fi

bin_mb="$(awk -v b="$BIN_BYTES" 'BEGIN { printf "%.2f", b / 1048576 }')"
idle_mb="$(awk -v k="$IDLE_KB" 'BEGIN { printf "%.2f", k / 1024 }')"
peak_mb="$(awk -v k="$PEAK_KB" 'BEGIN { printf "%.2f", k / 1024 }')"
pass=1
[ "$BIN_BYTES" -le "$BIN_LIMIT_BYTES" ] || pass=0
[ "$IDLE_KB" -le "$IDLE_LIMIT_KB" ] || pass=0
[ "$PEAK_KB" -le "$PEAK_LIMIT_KB" ] || pass=0

if [ "$JSON" -eq 1 ]; then
  printf '{"binaryBytes":%s,"binaryMB":%s,"binaryLimitBytes":%s,"idleRssKB":%s,"idleRssMB":%s,"idleLimitKB":%s,"peakRssKB":%s,"peakRssMB":%s,"peakLimitKB":%s,"pass":%s}\n' \
    "$BIN_BYTES" "$bin_mb" "$BIN_LIMIT_BYTES" "$IDLE_KB" "$idle_mb" "$IDLE_LIMIT_KB" "$PEAK_KB" "$peak_mb" "$PEAK_LIMIT_KB" \
    "$([ "$pass" -eq 1 ] && echo true || echo false)"
else
  printf '%-14s %-24s %-16s %s\n' "项目" "实测" "预算" "结论"
  printf '%-14s %-24s %-16s %s\n' "二进制大小" "${bin_mb} MB (${BIN_BYTES} B)" "<= 40 MB" "$([ "$BIN_BYTES" -le "$BIN_LIMIT_BYTES" ] && echo PASS || echo FAIL)"
  printf '%-14s %-24s %-16s %s\n' "空闲 RSS" "${idle_mb} MB (${IDLE_KB} KB)" "<= 30 MB" "$([ "$IDLE_KB" -le "$IDLE_LIMIT_KB" ] && echo PASS || echo FAIL)"
  printf '%-14s %-24s %-16s %s\n' "峰值 RSS" "${peak_mb} MB (${PEAK_KB} KB)" "<= 128 MB" "$([ "$PEAK_KB" -le "$PEAK_LIMIT_KB" ] && echo PASS || echo FAIL)"
fi

[ "$pass" -eq 1 ]
