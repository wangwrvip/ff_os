# ffos Kconfig 与 make menuconfig 构建配置设计

更新日期：2026-12-24
关联任务：待登记（建议 TASK-007）

## 背景与目标

TASK-006 让 ffos 可以按构建参数裁剪内置应用：`make build APPS=files,settings` 只携带所选应用，不传 `APPS` 时包含全部。目前的选择方式是在命令行手写应用 ID，应用列表登记在 `internal/internalapps/apps.json`。

用户希望改成类似 Linux 内核的做法：

- 用 `make menuconfig` 这种交互式菜单选择要编入的功能。
- 新功能通过类似 Kconfig 的方式加入列表：登记一次，菜单里就能看到。

已确认的决策（2026-12-24，选择菜单）：

1. 用真正的 Kconfig：把 kconfiglib 放进仓库，`make menuconfig` 提供与 Linux 相同的全屏菜单。
2. 选择结果保存到仓库根目录的本地 `.config`（不入库）。`make build` 不带参数时读取它；`make build APPS=…` 可临时覆盖；没有 `.config` 时默认全部。
3. Kconfig 放菜单项（名称、标题、说明、默认值）；`apps.json` 继续放图标、视图路径、窗口尺寸；由测试检查两边一一对应、顺序一致。

目标：

- `make menuconfig` 打开全屏菜单，勾选要编入 ffos 的内置应用，保存后 `make build` 即按选择裁剪。
- 选择来源的优先级明确：命令行 `APPS` > `.config` > 默认全部；构建时打印本次携带的应用及其来源。
- 新增一个内置应用时，功能登记只改两处（`Kconfig` 一段、`apps.json` 一条）；测试与验证脚本里写死的应用列表改为从清单读取，只需补一条固定元数据的期望和两张记录代码事实的守护表。
- 现有行为不变：没有 `.config`、不带 `APPS` 时构建结果与现在完全一致。

## 需要更正的两处事实

讨论方案时我说 kconfiglib 是「单个文件、约 6000 行、MIT 许可」，实际核实（PyPI 源码包 kconfiglib 14.1.0）后有两处不同：

- **许可证是 ISC**，不是 MIT。同样是宽松许可：可以随仓库分发和修改，条件是保留版权声明与许可文本。
- **不止一个文件**：核心库 `kconfiglib.py` 约 7200 行，全屏菜单程序 `menuconfig.py` 约 3300 行，合计约 1.05 万行第三方代码。

这两点不改变方案可行性，但与做选择时看到的信息不同，请在审阅时确认是否仍然采用该方案。替代方案见「方案比较」。

## 非目标

- 不做图形界面配置（kconfiglib 自带的 `guiconfig.py` 不引入）。
- 不做按板卡命名的 defconfig 目标（`make <板卡>_defconfig`）。Kconfig 天然支持以后追加：把一份 `.config` 存成文件再复制回来即可，本期不实现。
- 不把图标、视图路径、窗口尺寸等元数据放进 Kconfig（已确认由 `apps.json` 保存）。
- 不修改 kconfiglib 的源码。
- 不自动化后端路由注册和前端视图的编写：这些是功能本身的代码，不属于配置。

## 现状与约束

- 选择串在两端各有一条通路：前端经环境变量 `FFOS_APPS`，后端经 `-ldflags -X ffos/internal/internalapps.compileSelection=…`，由 Makefile 从同一个 `APPS` 变量派生。`.config` 只需要在这条通路之前换掉 `APPS` 的取值，两端代码不用改。
- `APPS` 目前只认命令行、不读环境变量（TASK-006 审查后的修复）。`.config` 是显式保存的文件，不属于被排除的环境变量。
- `web/dist` 是入库文件，裁剪构建会改写它；`serve` 启动时会自检前后端选择是否一致。这套保护不变。
- 本机已验证：Python 3.12 的 `kconfiglib` 14.1.0 能解析带中文标题与说明的 Kconfig，按默认值取值，写出并重新加载标准格式的 `.config`；python3 的 curses 模块与 ncurses 头文件可用；`make` 4.3。
- 这台机器访问不了 GitHub，但能访问 PyPI；kconfiglib 从 PyPI 取源码包。
- 项目里写死了应用列表的位置（新增应用时目前都要改）：
  - `internal/internalapps/internalapps_test.go` 的 `manifestOrder`；
  - `internal/internalapps/selection_ldflags_test.go` 的全量期望；
  - `web/build/internal-apps.test.ts` 的 `MANIFEST_ORDER` 与 3 处错误文案正则；
  - `tests/build_selection_test.sh` 的 `ALL_APPS` 与 2 处错误文案断言。
- 文档里列出应用的表有 4 处：`README.md`、`docs/deploy.md`、`详细设计/app-build/README.md`、`详细设计/ffos/README.md`。

## 方案比较

### 方案 A：真 Kconfig，kconfiglib 随仓库自带（采用）

- 仓库新增 `Kconfig` 文件与 `tools/kconfig/` 目录（kconfiglib 的两个文件、许可文本、项目自己的配置脚本）。
- `make menuconfig` 是与 Linux、Buildroot、OpenWrt 相同的 ncurses 全屏菜单。
- 得到：方向键与空格操作、保存与加载、依赖关系（`depends on`）、默认值、`olddefconfig` 等标准流程；配置文件是通用的 `.config` 格式。
- 代价：仓库多约 1.05 万行第三方代码；构建机需要 python3 与 ncurses 运行库（Ubuntu 默认都有）。

### 方案 B：用系统自带的 whiptail 自制轻量菜单（未采用）

- 约 150 行脚本，零第三方代码；菜单直接读 `apps.json`，新增功能只改清单一处。
- 未采用原因：不是标准 Kconfig，没有依赖关系与默认值语义，配置项变多后要自己扩展；与用户明确要的「类似 Linux 的 make menuconfig、类似 Kconfig」有差距。

### 方案 C：不做菜单，只收敛登记点（未采用）

- 保留 `APPS=` 写法，只把测试与脚本里写死的列表改为从清单派生。
- 未采用原因：没有交互式菜单。其中「收敛登记点」的部分已被方案 A 吸收。

## 详细设计

### 1. Kconfig 文件

位置：仓库根 `Kconfig`（Linux 惯例；`menuconfig.py` 的默认文件名）。

```text
mainmenu "ffos 构建配置"

menu "内置应用"

config APP_FILES
	bool "文件管理"
	default y
	help
	  浏览、上传、下载、搜索与管理 <data_root>/files 下的文件。

	  不选入时：没有文件管理入口与文件接口；启动时不再创建 <data_root>/files；
	  系统设置里的「文件空间」「用户授权」页签随之隐藏。

config APP_DEVICES
	bool "设备管理"
	default y
	help
	  ...

（APP_METRICS、APP_RESOURCE_MANAGER、APP_APPS、APP_SETTINGS 同样写法）

endmenu
```

约定：

- 每个内置应用一个 `bool` 符号，名字为 `APP_<ID 的大写形式>`（ID 中的 `-` 换成 `_`，例如 `resource-manager` → `APP_RESOURCE_MANAGER`）。ID 不含下划线，所以这个映射是双向唯一的。
- `bool` 后面的提示文字就是菜单里显示的名称，必须与 `apps.json` 的 `title` 一致。
- 条目顺序必须与 `apps.json` 的顺序一致（菜单顺序即桌面顺序）。
- 默认值全部为 `y`，因此没有 `.config` 时等于全部启用。
- `help` 写功能说明与「不选入时的影响」，内容取自 `docs/deploy.md` 的应用表。
- 菜单只有「内置应用」一项，结构上为以后增加别的编译期开关留出位置。

### 2. 第三方库与项目脚本

位置：`tools/kconfig/`。

| 文件 | 来源 | 说明 |
| --- | --- | --- |
| `kconfiglib.py` | PyPI 源码包 kconfiglib 14.1.0 | 原样存放，不修改 |
| `menuconfig.py` | 同上 | 原样存放，不修改 |
| `LICENSE.kconfiglib` | 同上 | ISC 许可文本，必须随代码一起分发 |
| `README.md` | 项目编写 | 来源、版本、源码包的 SHA-256、许可、更新方法 |
| `ffos_config.py` | 项目编写 | 项目自己的配置脚本（见下） |

引入时把源码包的 SHA-256 与 PyPI 官方公布的哈希核对，并记入 `README.md`。本次核实到的源码包哈希为 `bed2cc2216f538eca4255a83a4588d8823563cdd50114f86cf1a2674e602c93c`。

`ffos_config.py` 只依赖标准库与同目录的 `kconfiglib.py`。

路径约定：`.config` 默认在仓库根目录；环境变量 `KCONFIG_CONFIG` 可以指定别的路径（kconfiglib 的标准约定，`menuconfig.py` 同样遵循）。`ffos_config.py` 在该环境变量未设置时，先把它设为 `<仓库根>/.config` 再交给 kconfiglib（kconfiglib 自己的默认值是当前目录下的 `.config`）；Makefile 的 `menuconfig` 目标同样在未设置时传入 `<仓库根>/.config`。因此在别的目录用 `make -C` 调用，配置文件也落在仓库根。

```text
python3 tools/kconfig/ffos_config.py apps
  用途：输出启用的内置应用 ID，逗号分隔，顺序同 Kconfig；供 Makefile 使用
  注意：没有 .config 时输出空串（即不注入选择，等同默认全部）；.config 中缺少的条目取 Kconfig 的默认值；
        一个应用都没启用时报错（退出码 1）

python3 tools/kconfig/ffos_config.py source
  用途：输出 "config"（仓库根存在 .config）或 "default"

python3 tools/kconfig/ffos_config.py show
  用途：打印每个人读的列表（已启用 / 未启用）及选择来源

python3 tools/kconfig/ffos_config.py olddefconfig
  用途：用 Kconfig 的默认值补全 .config 中缺失的条目（新增应用或修改 Kconfig 之后使用）

python3 tools/kconfig/ffos_config.py check
  用途：校验 Kconfig 与 apps.json 一致，以及 .config（若存在）可解析；任何不一致退出码 1
```

`check` 检查的内容：

- Kconfig 中每个 `APP_` 符号都能映射到 `apps.json` 里的一个 ID，`apps.json` 里的每个 ID 都有对应的符号。
- 两边的顺序一致。
- 符号的提示文字与 `title` 一致。
- 每个符号都是 `bool` 且默认值为 `y`。

符号名到 ID 的映射只在这一个脚本里实现，Go 与 TypeScript 不需要解析 Kconfig。

对配置文件的态度：kconfiglib 加载 `.config` 时，遇到无法识别的行或引用了 Kconfig 里不存在的符号，只发出警告而不报错。`ffos_config.py` 把加载配置时产生的每一条警告都当作错误（非 0 退出，并原样打印警告），避免半损坏的配置被静默接受。

### 3. Makefile

新增变量与目标：

```make
# 选择来源的优先级：命令行 APPS > .config（make menuconfig 保存）> 默认全部。
# 只在 .config 存在时才调用脚本：没有 .config 时不执行 python，展开与改造前一致。
KCONFIG_CONFIG_FILE := $(if $(KCONFIG_CONFIG),$(KCONFIG_CONFIG),$(CURDIR)/.config)
APPS_FROM_CONFIG := $(if $(wildcard $(KCONFIG_CONFIG_FILE)),$(shell python3 tools/kconfig/ffos_config.py apps 2>/dev/null || echo __error__),)

.PHONY: menuconfig olddefconfig config-show
menuconfig:
	@python3 -c "import curses" 2>/dev/null || { echo "menuconfig 需要 python3 带 curses 模块和 ncurses 运行库（Ubuntu 上 python3 默认自带）"; exit 1; }
	KCONFIG_CONFIG="$(if $(KCONFIG_CONFIG),$(KCONFIG_CONFIG),$(CURDIR)/.config)" python3 tools/kconfig/menuconfig.py Kconfig
olddefconfig:
	python3 tools/kconfig/ffos_config.py olddefconfig
config-show:
	@python3 tools/kconfig/ffos_config.py show
```

生效规则：

- `APPS`（命令行）非空：使用 `APPS`，忽略 `.config`。
- `APPS` 为空且 `.config` 存在：使用 `APPS_FROM_CONFIG`。
- 两者都没有：不注入选择（默认全部），与现状一致。
- `APPS_FROM_CONFIG` 为 `__error__`（`.config` 损坏、Kconfig 与清单不一致、一个应用都没启用）：`build`、`web-build` 及交叉编译目标在开始时打印脚本的错误输出并以非 0 退出，不能静默退回全量。构建类目标发现错误时重新运行一次脚本（不隐藏错误输出），把原因打印出来后再退出；读取 Makefile 时那一次调用隐藏错误输出，是为了不让与构建无关的目标（如 `make test`）被它干扰。
- 没有命令行 `APPS` 时，`APPS_ARG` 由 `APPS_FROM_CONFIG` 去掉空格得到；其余派生（`FFOS_APPS`、`-ldflags -X`）不变。

构建开始时打印一行，例如：

```text
本次构建的内置应用: files, settings（来源: .config；命令行 APPS 可覆盖）
```

`menuconfig` 只需要 python3 与 ncurses 运行库。`make build` 读取 `.config` 时只需要 python3（不涉及界面）。

### 4. 本地配置文件

- 位置：仓库根 `.config`，是 `menuconfig.py` 的默认路径。
- `.gitignore` 增加 `/.config`、`/.config.old`、`/*.config`、`/defconfig`。后三项是 `menuconfig` 保存时生成的备份、用「另存为」产生的命名配置，以及菜单里「保存最小配置」固定写到仓库根的 `defconfig`。
- 恢复默认全部：删除 `.config`，或执行 `make menuconfig` 全部勾选。
- 仓库里会触发 `make build` 的脚本（`tests/integration/run.sh`、`tests/qemu/run.sh`、`scripts/measure-resources.sh`、`tests/build_selection_test.sh`）都把 `KCONFIG_CONFIG` 指向一个不存在的临时路径，保证始终按默认全量构建，不受开发者本地 `.config` 的影响。
- 升级或新增应用后，旧的 `.config` 里没有新条目：kconfiglib 对缺失的条目使用 Kconfig 默认值（`y`），所以新应用默认被编入；`make olddefconfig` 可以把 `.config` 补全。

### 5. 测试与验证脚本的改造

原则：期望值来自数据文件（`apps.json`），不写死应用列表。

| 位置 | 现在 | 改为 |
| --- | --- | --- |
| `internalapps_test.go` 的 `manifestOrder` | 写死 6 个 ID | 从 `internalapps.Apps()` 取顺序；对每个条目的字段校验保留 |
| `selection_ldflags_test.go` 的全量期望 | 写死 6 个 ID | 与 `Apps()` 的 ID 顺序比较 |
| `internal-apps.test.ts` 的 `MANIFEST_ORDER` | 写死 6 个 ID | 直接读取 `apps.json` 得到 |
| `internal-apps.test.ts` 的 3 处错误文案正则 | 写死 `files, devices, …` | 用清单里的 ID 动态拼接 |
| `tests/build_selection_test.sh` 的 `ALL_APPS` | 写死 | 从 `apps.json` 读取 |
| `tests/build_selection_test.sh` 的 2 处错误文案断言 | 写死 | 用 `ALL_APPS` 动态拼接 |

不改为派生的位置（它们记录的是代码事实，新增应用时仍须更新）：

- `internal/httpapi/internal_apps_test.go` 的路由归属表；
- `internal/httpapi/internal_apps_probe_test.go` 与 `cmd/ffos/serve_selection_test.go` 的探针表。

### 6. 端到端验证

新增 `tests/kconfig_test.sh`（Makefile 目标 `test-kconfig`），全部通过时最后一行输出 `FFOS_KCONFIG_OK`：

1. `ffos_config.py check` 通过；没有 `.config` 时 `source` 为 `default`、`make -n build` 的展开不带选择。
2. `ffos_config.py check` 能发现不一致：临时复制一份 Kconfig 并删掉一个条目，检查以非 0 退出。
3. 用 kconfiglib 非交互地生成一份 `.config`（关闭部分应用）：`source` 为 `config`；`make -n build` 的展开带对应的选择串，前后端一致。
4. 命令行覆盖：同一份 `.config` 下 `make -n build APPS=files` 使用命令行的选择。
5. 旧 `.config` 缺少新增条目时按默认值编入。
6. 全部关闭：`apps` 子命令以非 0 退出；`make build` 失败并给出提示，不产生二进制。
7. 损坏的 `.config`：`make build` 失败并给出提示。
8. 真实构建一次：按 `.config` 裁剪构建，产物标记与 `.config` 的选择一致。
9. `menuconfig` 冒烟：用伪终端启动菜单，确认界面出现并列出全部应用，退出后 `.config` 可解析。若伪终端下的自动化不稳定，这一步降级为人工验收项并在脚本输出中说明。
10. 收尾：删除临时 `.config`，确认 `web/dist` 回到全量。

`tests/build_selection_test.sh` 现有的断言保持不变（它覆盖的是不带 `.config` 的路径）。

### 7. 新增一个内置应用的步骤（改造后）

1. `Kconfig` 加一个 `config APP_<…>` 段。
2. `apps.json` 加一条元数据。
3. 编写功能：后端处理器与服务、`server.go` 里的路由注册、前端视图。
4. 更新三张记录事实的表：路由归属表、探针表，以及 `internalapps_test.go` 里 `TestManifest` 的逐条元数据期望（标题、视图、窗口尺寸）。
5. 更新文档里的应用表。

测试与验证脚本里其余写死的应用列表都已改为从清单读取，不需要修改。`TestManifest` 的逐条期望是有意保留的：它固定每个应用的元数据，新增应用时必须补一条。

## 验收方式

- `make test`、`make web-test`、`vue-tsc --noEmit`、`go vet ./...`、`gofmt -l internal cmd` 通过。
- `bash tests/kconfig_test.sh` 输出 `FFOS_KCONFIG_OK`。
- `bash tests/build_selection_test.sh` 仍输出 `FFOS_BUILD_SELECTION_OK`；`bash tests/integration/run.sh` 仍输出 `FFOS_SMOKE_OK`。
- 没有 `.config` 时，`make -n build` 展开中的 `FFOS_APPS` 与 `-ldflags` 两处与改造前相同（展开里会多出「打印选择来源」与「检查配置错误」两行）。
- 人工验收（需要真实终端）：`make menuconfig` 打开菜单，取消一个应用并保存，`make build` 的产物不含该应用；删除 `.config` 后恢复全量。
- `python3 tools/doc_kit/doc_lint.py` 0 error。

## 风险与应对

- **忘了菜单里选过什么，编出非预期的版本**：构建开始时打印本次携带的应用与来源；`make config-show` 随时可查；`web/dist` 的启动自检防止前后端不一致的二进制运行。
- **仓库里的第三方代码较多**：集中放在 `tools/kconfig/`，不修改，许可与来源记录在同目录；它不进入 ffos 二进制。
- **`.config` 全部取消会被当成「默认全部」**：空选择串在现有实现中等于全量，所以脚本在一个应用都没启用时直接报错。
- **构建机缺少 ncurses**：`make menuconfig` 会失败并给出安装提示；`make build` 读取 `.config` 不需要 ncurses。
- **构建机没有 python3**：只在存在 `.config` 或运行 `make menuconfig` 时需要 python3（Ubuntu 默认自带，项目的文档检查也依赖它）。没有 `.config` 时不调用脚本，行为与改造前一致。
- **存在 `.config` 时每次 make 都会执行一次 python 脚本**（约 0.1 秒）：脚本只读，不写任何文件。
- **「恢复全量」的写法变了**：有了本地 `.config` 之后，`make web-build`、`make build` 会按它裁剪，全部取消时还会报错。文档里原来写的「提交前执行 `make web-build` 恢复全量」要改为 `make web-build APPS=all`，或先删除 `.config`。

## 文档改动

- `README.md`：裁剪构建一节改为推荐 `make menuconfig`，保留 `APPS=` 写法作为临时覆盖。
- `docs/deploy.md`：「按内部应用裁剪构建」同步。
- `详细设计/app-build/README.md`：补充 Kconfig、`.config` 与优先级规则；更新「新增内置应用的步骤」。
- 所有写着「执行 `make web-build` 恢复全量」的地方（`README.md`、`docs/deploy.md`、`详细设计/app-build/README.md`、`tests/build_selection_test.sh` 的注释）：改为 `make web-build APPS=all`。
- `tools/kconfig/README.md`：第三方库说明。
- `CLAUDE.md` 的构建速查：加 `make menuconfig`。
- 需求卡、用例、任务计划与测试记录按项目流程补充。

## 独立检查后补充的决定

设计文档经一位无法与作者对话的独立构建者检查（并在 kconfiglib 14.1.0 源码中逐条核对了上面依赖的行为），结论是没有需要用户回答的问题。以下是检查指出、由设计者直接定下的内容：

- 没有 `.config` 时不调用 python 脚本，构建的展开与改造前一致。
- `menuconfig` 目标不覆盖用户已导出的 `KCONFIG_CONFIG`。
- 加载 `.config` 时的任何警告都当作错误，半损坏的配置不会被静默接受。
- `.gitignore` 同时忽略 `defconfig`（菜单里「保存最小配置」的固定文件名）。
- 「恢复全量」的命令改为 `make web-build APPS=all`。
- `TestManifest` 的逐条元数据期望保留，作为新增应用时必须更新的一处。

## 待用户确认

1. 第三方库的两处事实更正（ISC 许可、约 1.05 万行）之后，是否仍采用方案 A。
2. 一个应用都不选视为配置错误（而不是编出一个没有内置应用的版本）。
3. 符号命名 `CONFIG_APP_<ID>`、`.config` 放在仓库根、菜单只有「内置应用」一项——这些是我的默认取法。
4. 档位建议 `full`（引入第三方库并改动构建入口，需要完整的需求、设计、用例与验证记录）。
5. `make menuconfig` 的实际操作效果需要在真实终端里人工验收一次。
