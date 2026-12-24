# tools/kconfig 说明

本目录存放 ffos 构建配置（`make menuconfig`）用到的文件：

| 文件 | 来源 | 说明 |
| --- | --- | --- |
| `kconfiglib.py` | PyPI 源码包 kconfiglib 14.1.0 | Kconfig 的解析库，原样存放，不修改 |
| `menuconfig.py` | 同上 | 全屏菜单程序，原样存放，不修改 |
| `LICENSE.kconfiglib` | 同上（源码包中的 `LICENSE.txt`） | kconfiglib 的许可文本（ISC），必须随代码一起分发 |
| `ffos_config.py` | 本项目 | 读取 `.config`、检查 Kconfig 与清单一致；只依赖标准库与同目录的 `kconfiglib.py` |
| `test_ffos_config.py` | 本项目 | `ffos_config.py` 的单元测试 |

## 来源与完整性

- 来源：PyPI 源码包 `kconfiglib-14.1.0.tar.gz`，用 `python3 -m pip download --no-deps --no-binary :all: kconfiglib==14.1.0` 取得。
- 许可：ISC。允许使用、复制、修改与分发，条件是保留版权声明与许可文本。
- SHA-256：

| 文件 | SHA-256 |
| --- | --- |
| 源码包 `kconfiglib-14.1.0.tar.gz` | `bed2cc2216f538eca4255a83a4588d8823563cdd50114f86cf1a2674e602c93c` |
| `kconfiglib.py` | `d81c16ca77a451e52e93c99d39ad9451d645506450766c9a6b7193d55c439103` |
| `menuconfig.py` | `dd5773ad8aabb348201f60ade19059586f4d550129604552b845968214861fe9` |
| `LICENSE.kconfiglib` | `4a5f66f112ae14d59e106d55186ec0ea873f694d6b70e218ca5c8a6bc608058a` |

`test_ffos_config.py` 中的 `test_vendored_files_unchanged` 会核对后三个哈希；有人改动这两个文件时测试会失败。

## 运行要求

- 读取 `.config`（`make build` 时自动进行）：python3。
- `make menuconfig`：python3 带 curses 模块，以及 ncurses 运行库。Ubuntu 上 python3 默认自带。
- 不需要 `pip install`：`kconfiglib.py` 就在本目录，`ffos_config.py` 与 `menuconfig.py` 直接从同目录加载。

## 更新 kconfiglib

1. 下载新版本的源码包（放在被忽略的 `build/` 下），与 PyPI 公布的哈希核对。
2. 解压后把 `kconfiglib.py`、`menuconfig.py`、`LICENSE.txt` 复制到本目录（`LICENSE.txt` 改名为 `LICENSE.kconfiglib`），只复制，不执行其中的任何脚本。
3. 更新本文件的版本号与哈希，以及 `test_ffos_config.py` 中 `VENDORED` 的哈希。
4. 运行 `python3 -m unittest discover -s tools/kconfig -p 'test_*.py'` 与 `make test-kconfig`。
