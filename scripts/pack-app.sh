#!/usr/bin/env bash
# 将应用目录打包为 .opkg（tar.gz），manifest.json 位于包根。
# 用法：scripts/pack-app.sh <app-dir> <output.opkg>
# 退出码：0 成功；1 参数错误、目录/清单缺失或打包失败。
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "用法：$0 <app-dir> <output.opkg>" >&2
  exit 1
fi

APP_DIR="$1"
OUTPUT="$2"

if [ ! -d "$APP_DIR" ]; then
  echo "错误：应用目录不存在：$APP_DIR" >&2
  exit 1
fi
if [ ! -f "$APP_DIR/manifest.json" ]; then
  echo "错误：应用目录缺少 manifest.json：$APP_DIR" >&2
  exit 1
fi

# 解析输出文件的绝对路径，避免后续 cd 到应用目录后相对路径失效。
OUT_DIR="$(dirname "$OUTPUT")"
mkdir -p "$OUT_DIR"
OUT_ABS="$(cd "$OUT_DIR" && pwd)/$(basename "$OUTPUT")"

# 在应用目录内打包，确保成员名为 manifest.json、ui/... 而非带目录前缀。
(
  cd "$APP_DIR"
  shopt -s dotglob nullglob
  entries=(*)
  if [ "${#entries[@]}" -eq 0 ]; then
    echo "错误：应用目录为空：$APP_DIR" >&2
    exit 1
  fi
  tar -czf "$OUT_ABS" -- "${entries[@]}"
)

echo "已生成应用包：$OUTPUT"
