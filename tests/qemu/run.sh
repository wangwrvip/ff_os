#!/usr/bin/env bash
# 在 QEMU 中启动 Ubuntu Cloud Image 并执行 tests/integration/run.sh 端到端冒烟。
# 用法：tests/qemu/run.sh --arch x86_64|aarch64 --image <ubuntu-cloud-image> [--distro 22.04|24.04]
# 依赖：qemu-system-<arch>、qemu-img、cloud-localds；arm64 还需要 UEFI 固件（QEMU_EFI 可指定）。
# 缺少依赖退出 2；串口日志出现 FFOS_SMOKE_OK 退出 0，否则打印日志尾部并退出 1。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# 忽略开发者本地的 .config（make menuconfig 保存的裁剪选择）：本脚本始终按默认全量构建。
export KCONFIG_CONFIG="$ROOT/build/ignore-local-config"
ARCH=""
IMAGE=""
DISTRO="24.04"

usage() {
  cat <<'USAGE'
用法：tests/qemu/run.sh --arch x86_64|aarch64 --image <ubuntu-cloud-image> [--distro 22.04|24.04]
  --arch    目标架构（x86_64 或 aarch64）
  --image   Ubuntu cloud image（.img / .qcow2，脚本使用 qcow2 覆盖层，不修改原镜像）
  --distro  镜像对应发行版（22.04 或 24.04，仅用于日志/校验提示）
环境变量：
  QEMU_EFI  aarch64 UEFI 固件路径（缺省自动查找常见路径）
  QEMU_TIMEOUT 超时秒数（默认 1200）
USAGE
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --arch)
      [ "$#" -ge 2 ] || { echo "缺少 --arch 参数值" >&2; exit 2; }
      ARCH="$2"; shift 2 ;;
    --image)
      [ "$#" -ge 2 ] || { echo "缺少 --image 参数值" >&2; exit 2; }
      IMAGE="$2"; shift 2 ;;
    --distro)
      [ "$#" -ge 2 ] || { echo "缺少 --distro 参数值" >&2; exit 2; }
      DISTRO="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ "$ARCH" != "x86_64" ] && [ "$ARCH" != "aarch64" ]; then
  echo "错误：--arch 必须为 x86_64 或 aarch64" >&2
  exit 2
fi
if [ -z "$IMAGE" ]; then
  echo "错误：必须提供 --image <ubuntu-cloud-image>" >&2
  exit 2
fi
if [ ! -f "$IMAGE" ]; then
  echo "错误：镜像文件不存在：$IMAGE" >&2
  exit 2
fi
if [ "$DISTRO" != "22.04" ] && [ "$DISTRO" != "24.04" ]; then
  echo "错误：--distro 仅支持 22.04 或 24.04" >&2
  exit 2
fi

QEMU_BIN="qemu-system-$ARCH"
missing=0
if ! command -v "$QEMU_BIN" >/dev/null 2>&1; then
  echo "错误：缺少 $QEMU_BIN（安装 qemu-system-x86 或 qemu-system-arm）" >&2
  missing=1
fi
if ! command -v qemu-img >/dev/null 2>&1; then
  echo "错误：缺少 qemu-img（安装 qemu-utils）" >&2
  missing=1
fi
if ! command -v cloud-localds >/dev/null 2>&1; then
  echo "错误：缺少 cloud-localds（安装 cloud-image-utils）" >&2
  missing=1
fi
if [ "$missing" -ne 0 ]; then
  echo "安装提示：apt-get install -y qemu-system-x86 qemu-utils cloud-image-utils；arm64 另需 qemu-system-arm qemu-efi-aarch64" >&2
  exit 2
fi

# arm64 查找 UEFI 固件。
EFI=""
if [ "$ARCH" = "aarch64" ]; then
  EFI="${QEMU_EFI:-}"
  if [ -z "$EFI" ]; then
    for candidate in \
      /usr/share/AAVMF/AAVMF_CODE.fd \
      /usr/share/AAVMF/AAVMF_CODE.ms.fd \
      /usr/share/qemu-efi-aarch64/QEMU_EFI.fd \
      /usr/share/edk2/aarch64/QEMU_EFI.fd; do
      if [ -f "$candidate" ]; then EFI="$candidate"; break; fi
    done
  fi
  if [ -z "$EFI" ] || [ ! -f "$EFI" ]; then
    echo "错误：未找到 aarch64 UEFI 固件，请设置 QEMU_EFI=/path/to/QEMU_EFI.fd（安装 qemu-efi-aarch64）" >&2
    exit 2
  fi
fi

# 准备与目标架构匹配的 ffos 二进制和示例服务二进制。
if [ "$ARCH" = "x86_64" ]; then
  BIN="$ROOT/build/ffos"
  if [ ! -x "$BIN" ] || ! file "$BIN" 2>/dev/null | grep -q 'x86-64'; then
    echo "[qemu] 构建 x86_64 ffos 二进制"
    make -C "$ROOT" build
  fi
  GOARCH=amd64
else
  BIN="$ROOT/build/ffos-linux-arm64"
  if [ ! -x "$BIN" ] || ! file "$BIN" 2>/dev/null | grep -q 'ARM aarch64'; then
    echo "[qemu] 构建 arm64 ffos 二进制"
    make -C "$ROOT" build-linux-arm64
  fi
  GOARCH=arm64
fi

SERVER_BIN="$ROOT/build/service-demo-server-$ARCH"
echo "[qemu] 构建 service-demo 服务（$GOARCH）"
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -o "$SERVER_BIN" ./examples/apps/service-demo/server)

TMP="$(mktemp -d)"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

# 准备 9p 共享目录（只读共享给 guest）：integration 脚本、打包脚本、示例与二进制。
SHARE="$TMP/share"
mkdir -p "$SHARE/build" "$SHARE/tests" "$SHARE/scripts" "$SHARE/examples/apps" "$SHARE/deploy"
cp "$BIN" "$SHARE/build/ffos"
cp "$SERVER_BIN" "$SHARE/build/service-demo-server"
cp -R "$ROOT/tests/integration" "$SHARE/tests/"
cp "$ROOT/scripts/pack-app.sh" "$SHARE/scripts/"
cp -R "$ROOT/examples/apps/static-hello" "$ROOT/examples/apps/service-demo" "$SHARE/examples/apps/"
cp "$ROOT/deploy/ffos.service.example" "$SHARE/deploy/"

# cloud-init NoCloud seed：guest 启动后挂载 9p、运行 integration 脚本并输出到串口。
SEED="$TMP/seed"
mkdir -p "$SEED"
cat > "$SEED/meta-data" <<EOF
instance-id: ffos-smoke-${ARCH}-$(date +%s)
local-hostname: ffos-smoke
EOF

# 用占位符写 user-data 中的 guest 脚本，避免与外部 heredoc 冲突。
cat > "$SEED/user-data" <<'CLOUDEOF'
#cloud-config
hostname: ffos-smoke
write_files:
  - path: /usr/local/bin/ffos-smoke.sh
    permissions: '0755'
    content: |
      #!/bin/bash
      exec > /dev/console 2>&1
      mkdir -p /mnt/ffos
      if ! mount -t 9p -o trans=virtio,version=9p2000.L ffos-share /mnt/ffos; then
        echo "FFOS_9P_MOUNT_FAILED"
        poweroff -f
        exit 1
      fi
      cp /mnt/ffos/build/ffos /usr/bin/ffos
      chmod 0755 /usr/bin/ffos
      export FFOS_BIN=/usr/bin/ffos
      export FFOS_SERVICE_SERVER_BIN=/mnt/ffos/build/service-demo-server
      bash /mnt/ffos/tests/integration/run.sh
      rc=$?
      if [ "$rc" -eq 0 ]; then
        echo "FFOS_SMOKE_OK"
      else
        echo "FFOS_SMOKE_FAILED rc=$rc"
      fi
      poweroff -f
runcmd:
  - [ bash, /usr/local/bin/ffos-smoke.sh ]
CLOUDEOF

cloud-localds "$TMP/seed.iso" "$SEED/user-data" "$SEED/meta-data"

# 基于原镜像创建 qcow2 覆盖层，避免修改 cloud image。
qemu-img create -f qcow2 -F qcow2 -b "$(cd "$(dirname "$IMAGE")" && pwd)/$(basename "$IMAGE")" "$TMP/disk.qcow2" >/dev/null

LOG="$TMP/console.log"
TIMEOUT="${QEMU_TIMEOUT:-1200}"
QEMU_ARGS=(-m 1024 -smp 2 -nographic -monitor none -no-reboot
  -drive "file=$TMP/disk.qcow2,format=qcow2,if=virtio"
  -drive "file=$TMP/seed.iso,format=raw,if=virtio,readonly=on")

if [ "$ARCH" = "x86_64" ]; then
  QEMU_ARGS+=(-machine q35 -netdev user,id=net0 -device virtio-net-pci,netdev=net0
    -virtfs "local,path=$SHARE,mount_tag=ffos-share,security_model=none,readonly=on")
else
  QEMU_ARGS+=(-machine virt -cpu max -bios "$EFI" -netdev user,id=net0 -device virtio-net-device,netdev=net0
    -fsdev "local,id=fsdev0,path=$SHARE,security_model=none,readonly=on"
    -device virtio-9p-device,fsdev=fsdev0,mount_tag=ffos-share)
fi

echo "[qemu] 启动 Ubuntu $DISTRO $ARCH 冒烟（日志：$LOG，超时 ${TIMEOUT}s）"
set +e
if command -v timeout >/dev/null 2>&1; then
  timeout "$TIMEOUT" "$QEMU_BIN" "${QEMU_ARGS[@]}" > "$LOG" 2>&1
  QEMU_RC=$?
else
  "$QEMU_BIN" "${QEMU_ARGS[@]}" > "$LOG" 2>&1
  QEMU_RC=$?
fi
set -e

if grep -q 'FFOS_SMOKE_OK' "$LOG" && ! grep -q 'FFOS_SMOKE_FAILED' "$LOG"; then
  echo "[qemu] FFOS_SMOKE_OK（$ARCH / Ubuntu $DISTRO）"
  exit 0
fi

echo "[qemu] 冒烟失败（qemu 退出码 $QEMU_RC），串口日志尾部：" >&2
tail -200 "$LOG" >&2 || true
exit 1
