# QEMU 集成冒烟说明

`tests/qemu/run.sh` 在 Ubuntu Cloud Image 虚拟机中运行 `tests/integration/run.sh`，用于在干净系统（root + systemd）上验证安装、文件、设备、监控、示例应用（含服务应用 systemd 生命周期）、统一网关与 loop 挂载。

## 依赖

- QEMU：`qemu-system-x86_64` / `qemu-system-aarch64`、`qemu-img`
- cloud-init 工具：`cloud-localds`
- arm64 额外需要 UEFI 固件（`qemu-efi-aarch64`，或用 `QEMU_EFI` 指定固件路径）
- Ubuntu Cloud Image（22.04 或 24.04，amd64/arm64）

Ubuntu 安装命令：

```bash
sudo apt-get install -y qemu-system-x86 qemu-utils cloud-image-utils
# arm64 追加：
sudo apt-get install -y qemu-system-arm qemu-efi-aarch64
```

Ubuntu Cloud Image 可从 `https://cloud-images.ubuntu.com/jammy/current/`（22.04）与 `https://cloud-images.ubuntu.com/noble/current/`（24.04）下载，例如 `noble-server-cloudimg-amd64.img`、`noble-server-cloudimg-arm64.img`。

## 用法

```bash
# x86_64 / Ubuntu 24.04
tests/qemu/run.sh --arch x86_64 --image /path/to/noble-server-cloudimg-amd64.img --distro 24.04

# aarch64 / Ubuntu 22.04
tests/qemu/run.sh --arch aarch64 --image /path/to/jammy-server-cloudimg-arm64.img --distro 22.04
```

可选环境变量：

- `QEMU_EFI`：arm64 UEFI 固件路径（缺省自动查找 `/usr/share/AAVMF/AAVMF_CODE.fd` 等常见路径）。
- `QEMU_TIMEOUT`：等待虚拟机完成冒烟的超时秒数（默认 1200）。

## 脚本行为

1. 检查依赖与镜像；缺少工具时输出明确错误并以退出码 2 结束。
2. 准备与目标架构匹配的 `build/osdir`（x86_64）或 `build/osdir-linux-arm64`（aarch64），并交叉编译 `service-demo` 示例服务。
3. 生成 cloud-init NoCloud seed（`cloud-localds`）与只读 9p 共享目录；虚拟机启动后挂载共享目录，把二进制复制到 `/usr/bin/osdir`，以 root 运行 `tests/integration/run.sh`。
4. 使用 `-nographic` 收集串口输出；脚本检测到 `OSDIR_SMOKE_OK` 时退出 0，否则打印串口日志尾部并以非 0 退出。
5. 通过 `qemu-img` 覆盖层启动，不修改原始 cloud image。

## 说明

- 若本机未安装 QEMU/cloud-localds，脚本会以退出码 2 提示安装方式，而不是静默跳过。
- aarch64 使用 `-machine virt -cpu max` 与 UEFI 固件启动；缺少固件同样退出码 2。
- 冒烟输出可能较长，串口日志保存在脚本临时目录，失败时打印末尾 200 行用于定位。
