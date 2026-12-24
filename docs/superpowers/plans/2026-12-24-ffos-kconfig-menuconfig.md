# ffos Kconfig 与 make menuconfig 构建配置 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用 `make menuconfig` 的全屏菜单选择要编入 ffos 的内置应用，选择保存到本地 `.config`，`make build` 据此裁剪；新增内置应用时测试与验证脚本不再需要跟着改。

**Architecture:** kconfiglib 14.1.0 随仓库自带（`tools/kconfig/`），仓库根的 `Kconfig` 为每个内置应用登记一个布尔符号。项目自己的脚本 `ffos_config.py` 读取 `.config` 输出启用的应用 ID，并检查 Kconfig 与清单 `apps.json` 一致。Makefile 只在 `.config` 存在时调用脚本，把结果并入现有的 `APPS` 通路；前端与后端的裁剪代码不改。

**Tech Stack:** Python 3 标准库（含 kconfiglib 14.1.0 的 `kconfiglib.py`、`menuconfig.py`）；GNU Make 4.x；bash；Python `unittest` 与 `pty`（测试）。

**Spec:** `docs/superpowers/specs/2026-12-24-ffos-kconfig-menuconfig-design.md`

**任务：** TASK-007（`docs/开发文档/任务列表/index.md`，档位 full）。设计已于 2026-12-24 获用户批准。

## Global Constraints

- kconfiglib 14.1.0 的两个文件与许可文本原样放入 `tools/kconfig/`，不修改。三个文件的 SHA-256 固定为：
  - `kconfiglib.py`：`d81c16ca77a451e52e93c99d39ad9451d645506450766c9a6b7193d55c439103`
  - `menuconfig.py`：`dd5773ad8aabb348201f60ade19059586f4d550129604552b845968214861fe9`
  - `LICENSE.txt`（放入仓库后改名 `LICENSE.kconfiglib`）：`4a5f66f112ae14d59e106d55186ec0ea873f694d6b70e218ca5c8a6bc608058a`
- 许可是 ISC，许可文本必须随代码分发；来源、版本、哈希与更新方法记在 `tools/kconfig/README.md`。
- `ffos_config.py` 只依赖标准库与同目录的 `kconfiglib.py`，兼容 Python 3.8 及以上；类型注解不使用 `X | Y` 写法。
- 选择来源的优先级：命令行 `APPS` > `.config` > 默认全部。`APPS` 仍然不读环境变量。
- `.config` 默认在仓库根；环境变量 `KCONFIG_CONFIG` 可覆盖。
- Kconfig 约定：每个内置应用一个 `bool` 符号 `APP_<ID 的大写形式，- 换成 _>`，`default y`，提示文字等于 `apps.json` 的 `title`，顺序一致。
- 一个应用都没启用时 `ffos_config.py apps` 以非 0 退出，`make build` 失败。
- 解析 Kconfig 或加载 `.config` 时产生的任何警告都当作错误。
- 没有 `.config` 时不调用任何脚本；`make -n build` 展开中的 `FFOS_APPS` 与 `-ldflags` 两处与改造前相同。
- 仓库里会触发 `make build` 的四个脚本忽略本地 `.config`。
- `.config`、`.config.old`、`*.config`、`defconfig` 不入库。
- 项目规则：代码写中文注释（函数、类型、关键语句；函数注释含 用途/参数/返回/错误/注意）。**git 提交必须用户允许，各任务的提交步骤默认跳过。** `web/dist` 是入库文件，每个任务结束时必须是全量产物。每完成一个任务同步 `docs/开发文档/记忆/进度记忆.md`。

## Review Focus

设计文档隐含、但最容易坑人的几种情况，以及钉住它们的测试：

1. 开发者本地留有一份裁剪的 `.config`，运行集成冒烟、QEMU、资源测量或裁剪验证脚本 → 这些脚本必须仍然按全量构建。【Task 4：`tests/kconfig_test.sh` 第 8 步】
2. 命令行 `APPS=all` 与一份裁剪的 `.config` 同时存在 → 命令行胜出。【Task 4：第 3 步】
3. 在别的目录执行 `make -C <仓库> build`，仓库根有 `.config` → 读取的是仓库根的 `.config`。【Task 4：第 2 步】
4. `.config` 是用旧版本保存的，缺少新增应用的条目 → 新应用按默认值编入。【Task 2 单测；Task 4：第 4 步】
5. `menuconfig` 的「另存为」「保存最小配置」在仓库根产生 `*.config`、`defconfig`、`.config.old` → 都不入库。【Task 4：第 9 步】
6. 构建机没有 curses → `make menuconfig` 给出安装提示，而不是一屏 traceback。【Task 4：`make -n menuconfig` 的展开含检查命令；实际效果需人工验收】
7. 有人误改了 `tools/kconfig/` 下的第三方文件 → 测试失败。【Task 2：`test_vendored_files_unchanged`】
8. 文档或脚本注释里残留「执行 `make web-build` 恢复全量」的旧说法。【Task 7：搜索断言】

## 任务依赖

Task 1 → Task 2 → Task 3 → Task 4 → Task 5 → Task 6 → Task 7，按编号顺序执行。Task 4 与 Task 6 都会修改 `tests/build_selection_test.sh`，不能并行。

---

### Task 1: 文档基线

**Files:**
- Create: `docs/开发文档/需求分析/REQ-007-kconfig-menuconfig.md`
- Modify: `docs/开发文档/详细设计/app-build/README.md`（新增「Kconfig 与 menuconfig」一节）
- Modify: `docs/开发文档/详细设计/测试设计/用例/app-build.md`（追加用例）
- Create: `docs/开发文档/任务列表/plans/TASK-007.md`
- Modify: `docs/开发文档/需求分析/index.md`、`docs/开发文档/任务列表/index.md`、`docs/开发文档/详细设计/测试设计/README.md`

**Interfaces:**
- Produces: 验收标准编号 `AC-1`～`AC-9`、用例编号 `TC-APPBUILD-020`～`TC-APPBUILD-033`。后续任务的测试名必须与用例表「自动化」列一致。

- [ ] **Step 1: 按 `_模板_需求卡.md` 写 REQ-007，验收标准固定为下表**

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | `make menuconfig` 打开全屏菜单，列出全部内置应用，可勾选并保存到仓库根的 `.config` | 测试（伪终端冒烟）+ 人工验收 |
| AC-2 | 不带 `APPS` 的 `make build` 读取 `.config` 裁剪；构建开始时打印本次携带的应用与来源 | 测试 + 命令 |
| AC-3 | 选择来源优先级为命令行 `APPS` > `.config` > 默认全部；没有 `.config` 时行为与改造前一致 | 测试 + 命令 |
| AC-4 | Kconfig 与 `apps.json` 的 ID 集合、顺序、标题一致，由 `ffos_config.py check` 保证 | 测试 |
| AC-5 | 全部取消、`.config` 半损坏、Kconfig 与清单不一致时报错，不构建 | 测试 + 命令 |
| AC-6 | 新增内置应用时，测试与验证脚本里写死的应用列表不需要修改 | 手工检查 |
| AC-7 | 仓库里会触发 `make build` 的脚本不受本地 `.config` 影响 | 测试 + 命令 |
| AC-8 | 第三方库原样引入，许可文本随附，来源与哈希有记录，有测试防止被改动 | 测试 |
| AC-9 | 文档同步（`README.md`、`docs/deploy.md`、`详细设计/app-build/README.md`、`CLAUDE.md` 构建速查），全量回归通过 | 命令 |

状态填「进行中」，涉及模块 `app-build`，关联任务 `TASK-007`；「范围」照设计文档的目标与非目标。

- [ ] **Step 2: 在 `app-build/README.md` 补一节「Kconfig 与 menuconfig」**

内容取自设计文档：`Kconfig` 的符号约定；`tools/kconfig/` 各文件的职责；`ffos_config.py` 五个子命令（签名、参数、返回、错误码四部分）；`.config` 的位置与 `KCONFIG_CONFIG`；选择来源的优先级；把设计文档第 3 节的 Makefile 片段与第 6 节的验证步骤作为「流程」。「修改日志」加一行。

- [ ] **Step 3: 在 `用例/app-build.md` 追加用例**

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-APPBUILD-020 | REQ-007 AC-3 | 临时目录中没有 `.config` | 运行 `apps` 与 `source` | `apps` 输出空串；`source` 输出 `default` | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-021 | REQ-007 AC-2 | 临时 `.config` 关闭其中一项 | 运行 `apps` | 输出其余 ID，顺序同 Kconfig | 同上 |
| TC-APPBUILD-022 | REQ-007 AC-5 | 临时 `.config` 全部关闭 | 运行 `apps`；`make build` | 非 0 退出，提示至少选择一个；`make build` 失败 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-023 | REQ-007 AC-3 | `.config` 缺少一个条目 | 运行 `apps` | 缺少的条目按默认值编入 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-024 | REQ-007 AC-4 | 复制一份 Kconfig 并删掉一个条目、改标题或调换顺序 | 运行 `check` | 非 0 退出，指出不一致 | 单测 |
| TC-APPBUILD-025 | REQ-007 AC-5 | `.config` 含无法识别的行或不存在的符号 | 运行 `apps` 与 `check` | 非 0 退出 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-026 | REQ-007 AC-3 | `.config` 缺少条目 | 运行 `olddefconfig` | `.config` 被补全，取值不变 | 单测 |
| TC-APPBUILD-027 | REQ-007 AC-8 | — | 计算 `tools/kconfig/` 下三个第三方文件的哈希 | 与记录的值一致 | 单测 |
| TC-APPBUILD-028 | REQ-007 AC-2、AC-3 | 临时 `.config` | 运行 `make -n build`（不带与带 `APPS`，在别的目录用 `-C`） | 展开的选择与来源符合优先级 | `tests/kconfig_test.sh` |
| TC-APPBUILD-029 | REQ-007 AC-2 | 临时 `.config` | 运行 `make build` | 产物的选择标记与 `.config` 一致 | `tests/kconfig_test.sh` |
| TC-APPBUILD-030 | REQ-007 AC-1 | 伪终端 | 运行菜单冒烟 | 菜单列出全部应用；取消一项并保存后 `.config` 正确 | `tests/kconfig_menu_smoke.py` |
| TC-APPBUILD-031 | REQ-007 AC-7 | 本地有裁剪的 `.config` | 运行 `tests/integration/run.sh` | 输出 `FFOS_SMOKE_OK`，产物为全量 | `tests/kconfig_test.sh` |
| TC-APPBUILD-032 | REQ-007 AC-6 | — | 在 `apps.json` 临时追加一条 | 除逐条元数据期望与守护表外，测试通过 | 手工检查 |
| TC-APPBUILD-033 | REQ-007 AC-9 | 全部单测通过 | 运行全量回归与文档检查 | 全部通过 | 各验证命令 |

- [ ] **Step 4: 写 `plans/TASK-007.md` 并登记索引**

`plans/TASK-007.md` 沿用 `plans/TASK-006.md` 的结构（关联需求/设计/用例、档位、状态「进行中」、目标、范围、用户已确认决策、里程碑、实施顺序、验收）；「实施计划」一行写 `docs/superpowers/plans/2026-12-24-ffos-kconfig-menuconfig.md`。

索引：`需求分析/index.md` 需求总表加 REQ-007 一行、变更记录加一行；`任务列表/index.md` 的 TASK-007 状态改「进行中」，总表与「按实施顺序」表的文档列改为计划链接；`测试设计/README.md` 的 app-build 行状态改「编写中」。

- [ ] **Step 5: 运行文档检查**

Run: `python3 tools/doc_kit/doc_lint.py`
Expected: 0 error

- [ ] **Step 6: 同步进度记忆；提交步骤默认跳过**

---

### Task 2: 引入 kconfiglib、Kconfig 与读取选择的脚本

**Files:**
- Create: `tools/kconfig/kconfiglib.py`、`tools/kconfig/menuconfig.py`、`tools/kconfig/LICENSE.kconfiglib`、`tools/kconfig/README.md`
- Create: `Kconfig`（仓库根）
- Create: `tools/kconfig/ffos_config.py`
- Test: `tools/kconfig/test_ffos_config.py`

**Interfaces:**
- Produces:

```python
# tools/kconfig/ffos_config.py
APP_PREFIX = "APP_"                                   # Kconfig 符号名前缀

class ConfigError(Exception): ...                     # 配置或清单有误；信息直接给使用者看

def symbol_to_id(name: str) -> str                    # APP_RESOURCE_MANAGER -> resource-manager
def id_to_symbol(app_id: str) -> str                  # resource-manager -> APP_RESOURCE_MANAGER
def load_kconfig(kconfig_file: str, config_file: str = None) -> "kconfiglib.Kconfig"
    # 解析 Kconfig；config_file 为 None 或文件不存在时不加载；加载前清空 kconf.warnings，
    # 解析与加载期间产生的任何警告都转为 ConfigError
def enabled_apps(kconf: "kconfiglib.Kconfig") -> list  # APP_ 前缀且取值为 y 的符号，按定义顺序转为 ID；
    # 一个都没有时抛 ConfigError("至少选择一个内置应用（make menuconfig）")
def main(argv: list = None) -> int                    # 命令行入口；返回退出码
```

- 命令行（本任务实现前两个）：
  - `python3 tools/kconfig/ffos_config.py apps`：没有 `.config` 时输出空串；否则输出 `enabled_apps`，逗号分隔。出错时把原因打到标准错误并返回 1。
  - `python3 tools/kconfig/ffos_config.py source`：输出 `config`（`.config` 存在）或 `default`。
- `.config` 路径：环境变量 `KCONFIG_CONFIG`，未设置时为 `<仓库根>/.config`；仓库根按脚本自身位置推算。

- [ ] **Step 1: 写失败的测试 `tools/kconfig/test_ffos_config.py`**

用 `unittest`。辅助函数 `make_tree(tmpdir, symbols, config_body=None)` 在临时目录生成一份小 Kconfig（`menu "内置应用"` 下每个符号一个 `bool "标题"` + `default y`）和一个 `apps.json`，返回两个路径。用例：

```python
class SymbolMappingTest(unittest.TestCase):
    def test_symbol_to_id(self):
        self.assertEqual(ffos_config.symbol_to_id("APP_RESOURCE_MANAGER"), "resource-manager")
        self.assertEqual(ffos_config.id_to_symbol("resource-manager"), "APP_RESOURCE_MANAGER")

class EnabledAppsTest(unittest.TestCase):
    def test_no_config_outputs_nothing(self):        # 没有 .config：apps 输出空串，source 输出 default
    def test_enabled_apps_follow_kconfig_order(self):  # 三个符号全开：输出 ["alpha", "beta", "gamma"]
    def test_disabled_symbol_is_omitted(self):       # 关闭 beta：输出 ["alpha", "gamma"]
    def test_missing_entry_uses_default(self):       # .config 只写 alpha：输出仍为三个
    def test_all_disabled_is_an_error(self):         # 全关：ConfigError，信息含「至少选择一个」
    def test_malformed_config_is_an_error(self):     # .config 含 "this is not kconfig" 一行：ConfigError
    def test_unknown_symbol_in_config_is_an_error(self):  # .config 含 CONFIG_APP_NOPE=y：ConfigError

class RepositoryTest(unittest.TestCase):
    def test_repository_kconfig_enables_all_by_default(self):
        # 对仓库真实的 Kconfig：enabled_apps 等于 apps.json 的 ID 顺序
    def test_vendored_files_unchanged(self):
        # tools/kconfig/ 下三个文件的 SHA-256 等于 Global Constraints 里的值
```

- [ ] **Step 2: 运行测试确认失败**

Run: `python3 -m unittest discover -s tools/kconfig -p 'test_*.py'`
Expected: FAIL（`ModuleNotFoundError: No module named 'ffos_config'`）

- [ ] **Step 3: 放入 kconfiglib 的文件并写 `README.md`**

```bash
mkdir -p build/kconfiglib-dl tools/kconfig
python3 -m pip download --no-deps --no-binary :all: kconfiglib==14.1.0 -d build/kconfiglib-dl
echo "bed2cc2216f538eca4255a83a4588d8823563cdd50114f86cf1a2674e602c93c  build/kconfiglib-dl/kconfiglib-14.1.0.tar.gz" | sha256sum -c -
tar -xzf build/kconfiglib-dl/kconfiglib-14.1.0.tar.gz -C build/kconfiglib-dl
cp build/kconfiglib-dl/kconfiglib-14.1.0/kconfiglib.py build/kconfiglib-dl/kconfiglib-14.1.0/menuconfig.py tools/kconfig/
cp build/kconfiglib-dl/kconfiglib-14.1.0/LICENSE.txt tools/kconfig/LICENSE.kconfiglib
```

Expected: `sha256sum -c` 输出 `OK`。`README.md` 写明：来源（PyPI 源码包）、版本 14.1.0、源码包与三个文件的 SHA-256、ISC 许可、这两个文件不修改、更新方法（重新下载、核对、替换并更新本文件与 `test_vendored_files_unchanged`）。下载内容只复制，不执行。

- [ ] **Step 4: 写 `Kconfig`（仓库根，缩进用 tab）**

```text
mainmenu "ffos 构建配置"

menu "内置应用"

config APP_FILES
	bool "文件管理"
	default y
	help
	  浏览、上传、下载、搜索与管理 <data_root>/files 下的文件。

	  不选入时：没有文件管理入口与文件接口；启动时不再创建
	  <data_root>/files；系统设置里的「文件空间」「用户授权」页签随之隐藏。

config APP_DEVICES
	bool "设备管理"
	default y
	help
	  查看系统信息、磁盘与挂载点、网络接口、传感器与外设；管理员可以
	  挂载/卸载磁盘、修改网络配置。

	  不选入时：没有设备管理入口；磁盘挂载、网络配置等接口不再提供。

config APP_METRICS
	bool "状态监控"
	default y
	help
	  CPU、内存、负载、运行时间与温度概览，以及 CPU、内存、网络、磁盘的
	  历史曲线。

	  不选入时：没有状态监控入口；不启动采样与历史清理；系统设置里的
	  「监控设置」页签随之隐藏。

config APP_RESOURCE_MANAGER
	bool "资源管理器"
	default y
	help
	  实时查看 CPU、内存、网络、磁盘的使用情况与每块磁盘的繁忙程度，
	  以及每个进程的 CPU、内存、磁盘读写速率；数据每 3 秒刷新。

	  不选入时：没有资源管理器入口，两条资源管理器接口不再提供；
	  「状态监控」不受影响。

config APP_APPS
	bool "应用中心"
	default y
	help
	  上传安装 .opkg 应用，启停、重启、卸载服务应用，查看应用日志。

	  不选入时：没有应用中心与 /apps/ 网关，不能安装和管理应用。已安装的
	  服务应用按 systemd 自身的状态继续运行或自启，ffos 不会停止或禁用它们。

config APP_SETTINGS
	bool "系统设置"
	default y
	help
	  用户管理、文件空间授权、监控采样设置；普通用户在这里修改密码。

	  不选入时：没有系统设置入口（界面上无法修改密码，但改密接口仍可用）；
	  没有用户管理与审计查询接口。

endmenu
```

- [ ] **Step 5: 实现 `ffos_config.py`**

- `load_kconfig`：`kconfiglib.Kconfig(kconfig_file, warn_to_stderr=False)`；构造后与 `kconf.load_config(config_file)` 后各检查一次 `kconf.warnings`，非空即抛 `ConfigError`（信息为换行拼接的警告）。`kconf.warnings` 是列表，构造后先清空再调用 `load_config`，以免重复报告解析阶段的警告。
- `enabled_apps`：遍历 `kconf.unique_defined_syms`，取名字以 `APP_` 开头且 `str_value == "y"` 的符号，用 `symbol_to_id` 转成 ID。
- `main`：子命令 `apps`、`source`；`ConfigError`、`OSError`、`kconfiglib.KconfigError` 都打印到标准错误并返回 1；参数不认识时打印用法并返回 2。
- 仓库根：`os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))`。

- [ ] **Step 6: 运行测试确认通过**

Run: `python3 -m unittest discover -s tools/kconfig -p 'test_*.py' && python3 tools/kconfig/ffos_config.py apps && python3 tools/kconfig/ffos_config.py source`
Expected: 全部 `OK`；`apps` 输出空行；`source` 输出 `default`

- [ ] **Step 7: 同步进度记忆；提交步骤默认跳过**

```bash
git add Kconfig tools/kconfig
git commit -m "build(kconfig): 引入 kconfiglib 并按 .config 读取内置应用选择"
```

---

### Task 3: 一致性检查、查看与补全

**Files:**
- Modify: `tools/kconfig/ffos_config.py`
- Test: `tools/kconfig/test_ffos_config.py`

**Interfaces:**
- Consumes: Task 2 的 `load_kconfig`、`ConfigError`、`APP_PREFIX`。
- Produces:

```python
def check_manifest(kconfig_file: str, manifest_file: str) -> None
    # 自行解析 Kconfig（不加载 .config）并读取 apps.json；比较 ID 集合、顺序、标题；
    # 要求每个符号为 bool 且未加载 .config 时取值为 y；不一致抛 ConfigError，信息指明是哪一项

python3 tools/kconfig/ffos_config.py show            # 人读：每个应用「已启用/未启用」及选择来源；出错返回 1
python3 tools/kconfig/ffos_config.py check           # 校验 Kconfig 与 apps.json 一致；.config 存在时一并校验；出错返回 1
python3 tools/kconfig/ffos_config.py olddefconfig    # 加载 .config（不存在时报错）并用 Kconfig 默认值补全后写回
```

- [ ] **Step 1: 写失败的测试（追加到 `test_ffos_config.py`）**

```python
class CheckManifestTest(unittest.TestCase):
    def test_matching_manifest_passes(self)                 # 一致的 Kconfig 与 apps.json：不抛异常
    def test_missing_symbol_is_reported(self)               # Kconfig 少一个符号：ConfigError，信息含缺失的 ID
    def test_extra_symbol_is_reported(self)                 # Kconfig 多一个符号：ConfigError
    def test_order_mismatch_is_reported(self)               # 顺序不同：ConfigError，信息含「顺序」
    def test_title_mismatch_is_reported(self)               # 标题不同：ConfigError，信息含两边的标题
    def test_default_n_is_reported(self)                   # 某符号 default n：ConfigError

class RepositoryCheckTest(unittest.TestCase):
    def test_repository_check_passes(self)                  # 对仓库真实的 Kconfig 与 apps.json 的路径调用 check_manifest：不抛异常

class OlddefconfigTest(unittest.TestCase):
    def test_missing_entries_are_filled(self)               # .config 只写 alpha：执行后三个符号都在，alpha 之外的取值为 y
    def test_values_are_kept(self)                          # .config 中关闭的 beta 补全后仍为关闭
```

- [ ] **Step 2: 运行测试确认失败**

Run: `python3 -m unittest discover -s tools/kconfig -p 'test_*.py'`
Expected: FAIL（`AttributeError: module 'ffos_config' has no attribute 'check_manifest'`）

- [ ] **Step 3: 实现**

- `check_manifest`：`load_kconfig(kconfig_file)` 得到一个没有加载 `.config` 的对象；从 `kconf.unique_defined_syms` 取 `APP_` 符号的 `(ID, prompt)` 列表，prompt 取 `sym.nodes[0].prompt[0]`；`apps.json` 取 `(id, title)` 列表。两边 ID 集合不同、顺序不同、标题不同分别报错；`sym.orig_type` 不是 `kconfiglib.BOOL`，或在这个对象上 `sym.str_value` 不是 `"y"`（即默认值不是 y）时报错。
- `olddefconfig`：`load_kconfig` 后调用 `kconf.write_config()`，再打印补全后的条目数。
- `check`：先 `check_manifest(仓库的 Kconfig, apps.json)`；`.config` 存在时再 `load_kconfig(仓库的 Kconfig, .config)`，由它检查加载时的警告。
- `show`：逐行输出 `<ID>  已启用/未启用  <标题>`，最后一行输出选择来源；没有 `.config` 时注明「没有 .config，按默认全部」。

- [ ] **Step 4: 运行测试确认通过**

Run: `python3 -m unittest discover -s tools/kconfig -p 'test_*.py' && python3 tools/kconfig/ffos_config.py check && python3 tools/kconfig/ffos_config.py show`
Expected: 全部 `OK`；`check` 无输出、退出码 0；`show` 列出 6 个应用，均为「已启用」，来源为默认全部

- [ ] **Step 5: 同步进度记忆；提交步骤默认跳过**

---

### Task 4: Makefile 接入、脚本隔离与端到端验证

**Files:**
- Modify: `Makefile`、`.gitignore`
- Modify: `tests/integration/run.sh`、`tests/qemu/run.sh`、`scripts/measure-resources.sh`、`tests/build_selection_test.sh`（各自在 `ROOT=` 之后加一行导出）
- Create: `tests/kconfig_test.sh`

**Interfaces:**
- Consumes: Task 2、Task 3 的 `ffos_config.py` 子命令。
- Produces:
  - Makefile 变量 `KCONFIG_CONFIG_FILE`、`APPS_FROM_CONFIG`、`APPS_SOURCE`；Makefile 目标 `menuconfig`、`olddefconfig`、`config-show`、`test-kconfig`。
  - `tests/kconfig_test.sh`：全部通过时最后一行输出 `FFOS_KCONFIG_OK`；监听地址可用 `FFOS_KCONFIG_TEST_ADDR` 覆盖，默认 `127.0.0.1:18089`。

- [ ] **Step 1: 写 `tests/kconfig_test.sh`，先确认它失败**

结构照 `tests/build_selection_test.sh`（`set -euo pipefail`、`log`/`fail`、`trap cleanup EXIT`、`req`/`expect`/`json_path`、初始化管理员的流程）。变量：`ROOT`、`TMP="$(mktemp -d)"`、`CFG="$TMP/config"`（测试用的 `.config`）、`OFF="$TMP/ignore-config"`（不存在的路径）。

前置检查：若 `$ROOT/.config` 已经存在，直接失败并提示「仓库根已有 .config，请先移走再运行本脚本」（不能破坏使用者本地的配置）。

生成 `.config` 的方式统一为一个 Python 辅助函数 `mkcfg`：`sys.path` 加入 `tools/kconfig` 后加载仓库的 `Kconfig`，按参数把指定符号设为 n，其余保持默认，`write_config()` 到指定路径。

步骤：

  1. 没有 `.config`：`KCONFIG_CONFIG=$OFF make -C "$ROOT" -n build` 的输出含 `FFOS_APPS=""`、含「本次构建的内置应用: 全部（来源: 默认全部）」，不含 `compileSelection`。
  2. 生成裁剪配置：`mkcfg "$CFG" APP_DEVICES APP_METRICS`（关闭这两个）。之后：
     - `KCONFIG_CONFIG=$CFG python3 tools/kconfig/ffos_config.py source` 输出 `config`；`apps` 输出 `files,resource-manager,apps,settings`。
     - 在 `/tmp` 下执行 `KCONFIG_CONFIG=$CFG make -C "$ROOT" -n build`：输出含 `FFOS_APPS="files,resource-manager,apps,settings"`、`-X ffos/internal/internalapps.compileSelection=files,resource-manager,apps,settings`、`来源: .config`。
  3. 命令行覆盖：`KCONFIG_CONFIG=$CFG make -C "$ROOT" -n build APPS=all` 含 `compileSelection=all` 与「来源: 命令行 APPS」；`APPS=files` 含 `compileSelection=files`。
  4. 旧配置缺条目：手工写一份只有两行的 `.config`（`CONFIG_APP_FILES=y` 与 `# CONFIG_APP_METRICS is not set`）；`apps` 输出 `files,devices,resource-manager,apps,settings`。
  5. 全部关闭：`mkcfg "$CFG"` 并把全部 6 个符号都设为 n；`KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/should-not-exist"` 失败，输出含「至少选择一个」，`$TMP/should-not-exist` 不存在。
  6. 损坏的配置：`printf 'this is not kconfig\n' > "$CFG"`；`KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/should-not-exist"` 失败，输出含「warning」。
  7. 真实构建：`mkcfg "$CFG" APP_DEVICES APP_METRICS`；`KCONFIG_CONFIG=$CFG make -C "$ROOT" build OUTPUT="$TMP/ffos-kconfig"` 成功；`web/dist/ffos-internal-apps.json` 的 `apps` 为 `files,resource-manager,apps,settings`；用这个二进制启动实例（`listen_addr` 指向测试地址）并初始化管理员后，`GET /api/v1/device/info` 返回 404，`GET /api/v1/files/roots` 返回 200；停止实例。
  8. 触发构建的脚本忽略本地 `.config`：`cp "$CFG" "$ROOT/.config"`（模拟开发者本地留下的裁剪配置），把 `build/ffos` 移到 `$TMP/ffos.bak`（不存在则跳过移动），运行 `bash tests/integration/run.sh`，期望输出 `FFOS_SMOKE_OK`，且此时 `web/dist/ffos-internal-apps.json` 的 `apps` 为全部 6 个；删除 `$ROOT/.config`。
  9. 忽略规则：对 `.config`、`.config.old`、`x.config`、`defconfig` 四个路径执行 `git -C "$ROOT" check-ignore -q`，都成功。
  10. `make -C "$ROOT" -n menuconfig` 的输出含 `import curses` 与 `menuconfig.py Kconfig`。
  11. 收尾：`KCONFIG_CONFIG=$OFF make -C "$ROOT" web-build`，确认 `web/dist/ffos-internal-apps.json` 的 `apps` 为全部 6 个；输出 `FFOS_KCONFIG_OK`。

Run: `bash tests/kconfig_test.sh`
Expected: FAIL（第 1 步：输出不含「本次构建的内置应用」）

- [ ] **Step 2: 改 Makefile**

把第 8～20 行（`APPS =` 到 `LDFLAGS = …`）替换为：

```make
APPS =
# ffos 主程序的输出路径（交叉编译目标使用各自的固定输出名）。同样不继承 shell 环境变量。
OUTPUT = build/ffos

# .config（make menuconfig 保存）的路径。环境变量 KCONFIG_CONFIG 可覆盖，这是 kconfiglib 的标准约定。
KCONFIG_CONFIG_FILE := $(if $(KCONFIG_CONFIG),$(KCONFIG_CONFIG),$(CURDIR)/.config)
# 选择来源的优先级：命令行 APPS > .config > 默认全部。
# 只在 .config 存在时才调用脚本：没有 .config 时不执行 python，展开与引入 .config 之前一致。
APPS_FROM_CONFIG := $(if $(wildcard $(KCONFIG_CONFIG_FILE)),$(shell python3 tools/kconfig/ffos_config.py apps 2>/dev/null || echo __error__),)
APPS_SOURCE := $(if $(APPS),命令行 APPS,$(if $(wildcard $(KCONFIG_CONFIG_FILE)),.config,默认全部))

empty :=
space := $(empty) $(empty)
# 实际生效的选择：命令行优先，其次 .config。去掉全部空格：前端通过环境变量 FFOS_APPS、
# 后端通过 -ldflags -X 拿到同一条选择串，不去空格的话 "files, settings" 在 -ldflags 处会被拆开。
APPS_ARG := $(subst $(space),,$(if $(APPS),$(APPS),$(APPS_FROM_CONFIG)))
# 只有显式给出选择时才注入后端；未注入等同全量，保证 go test 等不经 Makefile 的路径行为不变。
SELECTION_LDFLAG := $(if $(APPS_ARG),-X ffos/internal/internalapps.compileSelection=$(APPS_ARG))
VERSION_LDFLAGS = -s -w -X main.version=$(VERSION)
LDFLAGS = $(VERSION_LDFLAGS)$(if $(APPS_ARG), $(SELECTION_LDFLAG))

# 所有构建类目标共用的检查与提示：.config 有错误时打印原因并退出；否则说明本次带了哪些应用。
define report_selection
@test "$(APPS_FROM_CONFIG)" != "__error__" || { echo "错误：读取 .config 失败："; python3 tools/kconfig/ffos_config.py apps; exit 1; }
@if [ -n "$(APPS_ARG)" ]; then echo "本次构建的内置应用: $(APPS_ARG)（来源: $(APPS_SOURCE)）"; else echo "本次构建的内置应用: 全部（来源: $(APPS_SOURCE)）"; fi
endef
```

- `web-build` 的 recipe 第一行加 `$(report_selection)`（`build` 与两个交叉编译目标都依赖它，所以都经过这里）。
- `.PHONY` 增加 `menuconfig olddefconfig config-show test-kconfig`，并添加目标：

```make
# 打开全屏菜单选择内置应用；结果保存到 .config（不入库）。
menuconfig:
	@python3 -c "import curses" 2>/dev/null || { echo "menuconfig 需要 python3 带 curses 模块和 ncurses 运行库（Ubuntu 上 python3 默认自带）"; exit 1; }
	KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/menuconfig.py Kconfig

# 用 Kconfig 的默认值补全 .config 中缺失的条目（新增应用或修改 Kconfig 之后使用）。
olddefconfig:
	python3 tools/kconfig/ffos_config.py olddefconfig

# 打印当前的内置应用选择与来源。
config-show:
	@python3 tools/kconfig/ffos_config.py show

# Kconfig 相关的单元测试、端到端验证与菜单冒烟。
test-kconfig:
	python3 -m unittest discover -s tools/kconfig -p 'test_*.py'
	bash tests/kconfig_test.sh
```

- [ ] **Step 3: 改 `.gitignore` 与四个脚本**

`.gitignore` 末尾追加：

```gitignore
# make menuconfig 保存的本地构建配置（不入库；菜单的另存为、最小配置与备份也在内）
/.config
/.config.old
/*.config
/defconfig
```

四个脚本在 `ROOT=…` 之后加（`tests/build_selection_test.sh` 第 7 行的注释把「可手动执行 make web-build 恢复」改为「可手动执行 make web-build APPS=all 恢复」）：

```bash
# 忽略开发者本地的 .config（make menuconfig 保存的裁剪选择）：本脚本始终按默认全量构建。
export KCONFIG_CONFIG="$ROOT/build/ignore-local-config"
```

`$ROOT/build/ignore-local-config` 不需要存在。

- [ ] **Step 4: 运行端到端验证**

Run: `bash tests/kconfig_test.sh`
Expected: 最后一行 `FFOS_KCONFIG_OK`

- [ ] **Step 5: 确认既有验证不受影响**

Run: `bash tests/build_selection_test.sh && make -n build`
Expected: `FFOS_BUILD_SELECTION_OK`；`make -n build` 的输出含「本次构建的内置应用: 全部（来源: 默认全部）」，其中 `FFOS_APPS=""` 与 `-ldflags="-s -w -X main.version=dev"` 两处与改造前相同

- [ ] **Step 6: 同步进度记忆；提交步骤默认跳过**

```bash
git add Makefile .gitignore tests/kconfig_test.sh tests/integration/run.sh tests/qemu/run.sh scripts/measure-resources.sh tests/build_selection_test.sh
git commit -m "build(make): 用 make menuconfig 配置内置应用并按 .config 裁剪"
```

---

### Task 5: 菜单的伪终端冒烟

**Files:**
- Create: `tests/kconfig_menu_smoke.py`
- Modify: `Makefile`（`test-kconfig` 增加一步）、`tests/kconfig_test.sh`（收尾之前调用冒烟脚本）

**Interfaces:**
- Consumes: Task 2 的 `tools/kconfig/menuconfig.py` 与仓库根 `Kconfig`；Task 4 的 Makefile 目标。
- Produces: `python3 tests/kconfig_menu_smoke.py`：退出码 0 表示通过；非 0 时把原因与界面的可见文本打到标准错误。

- [ ] **Step 1: 写冒烟脚本**

只依赖标准库（`pty`、`select`、`termios`、`fcntl`、`struct`）。流程：

  1. 用 `pty.fork()` 启动子进程：先 `fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 110, 0, 0))`，设置 `TERM=xterm-256color`、`LANG=C.UTF-8`、`KCONFIG_CONFIG=<临时目录>/.config`，切换到临时目录后执行 `python3 <仓库根>/tools/kconfig/menuconfig.py <仓库根>/Kconfig`。
  2. `read_until(needles, timeout)`：循环 `select` + `os.read`，直到输出（去掉转义序列后的可见文本）包含全部 `needles` 或超时；超时即失败。
  3. 依次执行并断言：
     - 启动：可见文本含「ffos 构建配置」「内置应用」。
     - 发送 `\r`（进入子菜单）：含「内置应用」与 `apps.json` 里全部 6 个 `title`。
     - 发送 `\x1bOB`（下箭头，这个终端类型下的方向键序列）：无断言，只等待 0.5 秒。
     - 发送 ` `（空格，取消第二项）：无断言，只等待 0.5 秒。
     - 发送 `q`：含「Save configuration」。
     - 发送 `y`：含「Configuration saved」。
  4. 等待子进程退出，退出状态必须是 0；读取 `.config`，断言：第二个符号（按 `apps.json` 顺序）对应 `# CONFIG_<符号> is not set`，其余 5 个为 `CONFIG_<符号>=y`。
  5. `trap`：任何失败或超时都 `os.kill(pid, SIGKILL)` 并 `waitpid`，不留孤儿进程；总超时 40 秒。

- [ ] **Step 2: 运行冒烟脚本**

Run: `python3 tests/kconfig_menu_smoke.py`
Expected: 输出一行「menuconfig 冒烟通过：取消 <第二个应用的标题> 并保存」，退出码 0

- [ ] **Step 3: 接入验证入口**

`tests/kconfig_test.sh` 在收尾步骤之前加 `python3 tests/kconfig_menu_smoke.py`；`Makefile` 的 `test-kconfig` 在 `bash tests/kconfig_test.sh` 之前加同一行。

Run: `make test-kconfig`
Expected: 单元测试 `OK`；冒烟通过；最后一行 `FFOS_KCONFIG_OK`

- [ ] **Step 4: 同步进度记忆；提交步骤默认跳过**

---

### Task 6: 测试与验证脚本不再写死应用列表

**Files:**
- Modify: `internal/internalapps/internalapps_test.go`、`internal/internalapps/selection_ldflags_test.go`
- Modify: `web/build/internal-apps.test.ts`
- Modify: `tests/build_selection_test.sh`

**Interfaces:**
- Consumes: Task 4 之后的 `tests/build_selection_test.sh`。

- [ ] **Step 1: 做一次改造前的变异检查（记录基线）**

在 `apps.json` 末尾临时追加一条（`view` 指向一个临时创建的空 `.vue` 文件），运行 `go test ./internal/internalapps/` 与 `npm --prefix web test -- build/internal-apps src/apps/registry`，记录哪些测试因此失败；还原 `apps.json` 并删除临时文件。

Expected: 多个测试失败——它们把 6 个 ID 写在了期望里。把实际失败的测试名记下来，Step 5 要用到。

- [ ] **Step 2: 改造 Go 测试**

- `internalapps_test.go`：把 `var manifestOrder = []string{…}` 改为函数 `manifestIDs(t *testing.T) []string`，返回 `internalapps.Apps()` 的 ID 列表；第 62、117、140、168 行改用它。`TestManifest` 中「清单包含未预期的应用」的判断与 `want` 表保留。
- `selection_ldflags_test.go` 第 20 行的全量期望改为 `internalapps.All().IDs()`；`files,settings` 的两元素期望保留。

Run: `go test ./internal/internalapps/ -count=1 && gofmt -l internal/internalapps`
Expected: `ok`；`gofmt` 无输出

- [ ] **Step 3: 改造前端测试**

`web/build/internal-apps.test.ts`：

```ts
import manifestJson from '../../internal/internalapps/apps.json'
const MANIFEST_ORDER = manifestJson.map((entry) => entry.id)
// 错误信息里合法 ID 的列表：逗号加空格分隔，与清单顺序一致。
const VALID_LIST = MANIFEST_ORDER.join(', ')
```

第 83、84、151 行的三处正则改为 `new RegExp(\`unknown app "bogus".*${VALID_LIST}\`)`、`new RegExp(\`duplicate app "files".*${VALID_LIST}\`)`。

Run: `npm --prefix web test -- build/internal-apps && (cd web && npx vue-tsc --noEmit)`
Expected: 全部 PASS；类型检查无输出

- [ ] **Step 4: 改造验证脚本**

`tests/build_selection_test.sh`：

```bash
# 全部内部应用，按清单顺序（新增应用时不需要改这里）。
ALL_APPS="$(python3 -c 'import json,sys; print(",".join(a["id"] for a in json.load(open(sys.argv[1], encoding="utf-8"))))' "$ROOT/internal/internalapps/apps.json")"
# 错误信息里合法 ID 的列表（逗号加空格分隔）。
ALL_APPS_TEXT="$(printf '%s' "$ALL_APPS" | sed 's/,/, /g')"
```

第 155、248 行的 `"valid: files, devices, metrics, resource-manager, apps, settings"` 改为 `"valid: $ALL_APPS_TEXT"`。

Run: `bash tests/build_selection_test.sh`
Expected: `FFOS_BUILD_SELECTION_OK`

- [ ] **Step 5: 重做 Step 1 的变异检查**

同样临时追加一条到 `apps.json`。Expected: Go 侧只有 `TestManifest` 因「清单包含未预期的应用」失败；前端测试只有断言桌面图标数的 `DesktopShell.test.ts` 失败；其余测试通过。还原。

- [ ] **Step 6: 同步进度记忆；提交步骤默认跳过**

```bash
git add internal/internalapps web/build/internal-apps.test.ts tests/build_selection_test.sh
git commit -m "test: 应用列表的期望值改为取自清单，新增应用时不再逐处修改"
```

---

### Task 7: 文档收尾与全量验证

**Files:**
- Modify: `README.md`、`docs/deploy.md`、`docs/开发文档/详细设计/app-build/README.md`、`CLAUDE.md`
- Modify: REQ-007 状态、`需求分析/index.md`、`用例/app-build.md`（核对自动化列）、`测试设计/README.md`、`plans/TASK-007.md`、`任务列表/index.md`
- Modify: `docs/开发文档/测试记录/{测试日志,用例执行记录,测试报告}.md`；Create: `测试记录/证据/task-007-*.log`
- Modify: `docs/开发文档/记忆/{进度记忆,经验记忆}.md`

- [ ] **Step 1: 改使用文档**

- `README.md`：「按需裁剪内置应用」一节把 `make menuconfig` 作为推荐做法放在最前，`APPS=` 作为临时覆盖；`make` 目标表增加 `make menuconfig`、`make config-show`；第 136 行改为「提交代码前用 `make web-build APPS=all` 恢复为全量产物（或删除 `.config`）」。
- `docs/deploy.md`：同步同样的内容；第 73 行同样改写。
- `CLAUDE.md` 的「构建与测试速查」加一行：`make menuconfig` 选择内置应用（保存到不入库的 `.config`）；`make build` 不带参数时按它裁剪。
- `tests/build_selection_test.sh`、`README.md`、`docs/deploy.md`、`详细设计/app-build/README.md` 中搜索 `make web-build`，凡不是目标表里的条目、又不是 `APPS=all` 的「恢复全量」说法都改掉。

Run: `rg -n "make web-build" README.md docs/deploy.md docs/开发文档/详细设计/app-build/README.md tests/build_selection_test.sh`
Expected: 剩下的每一处要么是 `make web-build APPS=all`，要么只是列出目标、没有「恢复」的含义

- [ ] **Step 2: 回填状态与记录**

REQ-007 状态「已完成（真实终端的人工验收待用户）」；`需求分析/index.md`、`任务列表/index.md`（四处）、`plans/TASK-007.md`、`测试设计/README.md` 同步；用例表核对「自动化」列；测试日志、用例执行记录（TC-APPBUILD-020～033）与测试报告各加 TASK-007 一节。

- [ ] **Step 3: 全量验证并保存证据**

| 命令 | 期望 | 证据文件 |
| --- | --- | --- |
| `python3 -m unittest discover -s tools/kconfig -p 'test_*.py'` | `OK` | `task-007-unit.log` |
| `gofmt -l internal cmd`、`go vet ./...` | 无输出 | `task-007-unit.log` |
| `make test` | 15 个包 `ok` | `task-007-full-validation.log` |
| `npm --prefix web test` | 全部 PASS | `task-007-full-validation.log` |
| `(cd web && npx vue-tsc --noEmit)` | 无输出 | `task-007-full-validation.log` |
| `bash tests/kconfig_test.sh` | `FFOS_KCONFIG_OK` | `task-007-kconfig.log` |
| `bash tests/build_selection_test.sh` | `FFOS_BUILD_SELECTION_OK` | `task-007-build-selection.log` |
| `bash tests/integration/run.sh` | `FFOS_SMOKE_OK` | `task-007-integration.log` |
| `python3 tools/doc_kit/doc_lint.py` | 0 error | `task-007-full-validation.log` |

每个任务结束时 `git status --short .config '*.config' defconfig` 没有输出，`web/dist/ffos-internal-apps.json` 的 `apps` 为全部 6 个。

- [ ] **Step 4: 整分支独立审查，修复严重与重要问题**

- [ ] **Step 5: 同步进度记忆与经验记忆，向用户汇报**

列出替用户做的决定、未处理的次要项，以及需要在真实终端里人工验收的一项：`make menuconfig` 的实际操作效果。
