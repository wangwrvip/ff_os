#!/usr/bin/env bash
# 将应用运行所需文件打包为 .opkg（tar.gz），manifest.json 位于包根。
# 只打包运行时白名单：manifest.json、manifest.icon 指向的图标、可选 app-key.json、
# ui/（存在时）与服务应用 manifest.service.command[0]；源码、文档、工具、测试、
# 构建脚本与本地文件不会进入安装包。依赖 python3 解析 manifest.json。
# 用法：scripts/pack-app.sh <app-dir> <output.opkg>
# 退出码：0 成功；1 参数错误、清单/必需文件缺失、路径非法或打包失败。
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
if ! command -v python3 >/dev/null 2>&1; then
  echo "错误：打包需要 python3 解析 manifest.json" >&2
  exit 1
fi

# 读取 manifest 中决定打包白名单的字段：图标路径、服务可执行文件与是否静态应用。
# 输出三行：icon 路径、service.command[0]（静态应用为空行）、1/0（是否静态应用）。
manifest_info="$(
  python3 - "$APP_DIR/manifest.json" <<'PY'
import json
import sys


def fail(message):
    """输出可读错误并以非 0 退出（manifest 不合法时阻止打包）。"""
    print(f"错误：{message}", file=sys.stderr)
    sys.exit(1)


path = sys.argv[1]
try:
    with open(path, "r", encoding="utf-8") as handle:
        manifest = json.load(handle)
except Exception as exc:  # noqa: BLE001 - 任何解析错误都转为可读提示
    fail(f"manifest.json 解析失败：{exc}")
if not isinstance(manifest, dict):
    fail("manifest.json 必须是对象")


def checked_rel(value, field):
    """校验 manifest 字段是应用根内的相对路径，并去掉 ./ 等冗余段。"""
    if not isinstance(value, str) or not value:
        fail(f"manifest.{field} 不能为空")
    if value.startswith("/") or "\\" in value or any(ch in value for ch in ("\x00", "\n", "\r")):
        fail(f"manifest.{field} 路径非法：{value!r}")
    parts = [part for part in value.split("/") if part not in ("", ".")]
    if not parts or ".." in parts:
        fail(f"manifest.{field} 路径非法：{value!r}")
    return "/".join(parts)


icon = checked_rel(manifest.get("icon"), "icon")
service = manifest.get("service")
service_exec = ""
if service is not None:
    if not isinstance(service, dict):
        fail("manifest.service 必须是对象")
    command = service.get("command")
    if not isinstance(command, list) or not command:
        fail("manifest.service.command 必须是非空数组")
    service_exec = checked_rel(command[0], "service.command[0]")
print(icon)
print(service_exec)
print("1" if service is None else "0")
PY
)" || exit 1

# 从 python 输出提取三个字段（字段值已禁止换行，按行读取安全）。
ICON="$(printf '%s\n' "$manifest_info" | sed -n '1p')"
SERVICE_EXEC="$(printf '%s\n' "$manifest_info" | sed -n '2p')"
IS_STATIC="$(printf '%s\n' "$manifest_info" | sed -n '3p')"

# 校验白名单中的必需文件；缺失或仍为占位脚本时拒绝打包。
if [ ! -f "$APP_DIR/$ICON" ]; then
  echo "错误：缺少图标文件 $ICON（manifest.icon 指向的路径）" >&2
  exit 1
fi
if [ "$IS_STATIC" = "1" ] && [ ! -f "$APP_DIR/ui/index.html" ]; then
  echo "错误：静态应用缺少 ui/index.html" >&2
  exit 1
fi
if [ -n "$SERVICE_EXEC" ]; then
  if [ ! -f "$APP_DIR/$SERVICE_EXEC" ]; then
    echo "错误：缺少服务可执行文件 $SERVICE_EXEC，请先执行 make build" >&2
    exit 1
  fi
  if grep -q "ffos-app-unbuilt-placeholder" "$APP_DIR/$SERVICE_EXEC" 2>/dev/null; then
    echo "错误：$SERVICE_EXEC 尚未构建，请先执行 make build" >&2
    exit 1
  fi
fi

OUT_DIR="$(dirname "$OUTPUT")"
mkdir -p "$OUT_DIR"
OUT_ABS="$(cd "$OUT_DIR" && pwd)/$(basename "$OUTPUT")"

(
  cd "$APP_DIR"
  # 运行时白名单；app-key.json 与 ui/ 存在时才打入；ui/ 已整体包含的路径不重复添加。
  entries=()
  ui_included=0
  add_entry() {
    local item="$1" existing
    # ui/ 已作为目录整体加入时，其内部路径无需再重复添加。
    if [ "$ui_included" = "1" ] && { [ "$item" = "ui" ] || [ "${item#ui/}" != "$item" ]; }; then
      return 0
    fi
    for existing in "${entries[@]}"; do
      if [ "$existing" = "$item" ]; then
        return 0
      fi
    done
    entries+=("$item")
  }
  add_entry manifest.json
  if [ -f app-key.json ]; then
    add_entry app-key.json
  fi
  if [ -d ui ]; then
    add_entry ui
    # 标记 ui/ 已整体加入，后续白名单路径若位于 ui/ 内不再重复添加。
    ui_included=1
  fi
  add_entry "$ICON"
  if [ -n "$SERVICE_EXEC" ]; then
    add_entry "$SERVICE_EXEC"
  fi
  # 白名单内再排除开发/测试残留：依赖目录、构建输出、旧包、测试脚本与系统垃圾文件。
  tar -czf "$OUT_ABS" \
    --exclude='.git' --exclude='node_modules' --exclude='dist' --exclude='.ffos-dev' \
    --exclude='*.opkg' --exclude='*_test.*' --exclude='*.test.*' --exclude='*.spec.*' \
    --exclude='.DS_Store' -- "${entries[@]}"
)

echo "已生成应用包：$OUTPUT"
