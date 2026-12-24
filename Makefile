VERSION ?= dev
GO ?= go
# 内部应用裁剪：留空或 all 表示携带全部内置应用（默认）；否则为逗号分隔的应用 ID，
# 如 APPS=files,settings。合法 ID 见 internal/internalapps/apps.json，非法 ID 会让构建失败。
# 其中的空格会被去掉，保证前端与后端拿到完全相同的选择串。
# 用 = 而不是 ?=：不继承 shell 里残留的环境变量，只在命令行显式传入时生效。
# 否则一次 export APPS=… 会让之后的每次构建都静默裁剪、改写入库的 web/dist，而且前后端一致，启动自检也发现不了。
# 命令行留空时依次看仓库根的 .config（make menuconfig 保存）与默认全部，见下面的 KCONFIG_CONFIG_FILE。
APPS =
# ffos 主程序的输出路径（交叉编译目标使用各自的固定输出名）。同样不继承 shell 环境变量。
OUTPUT = build/ffos

# .config（make menuconfig 保存）的路径。环境变量 KCONFIG_CONFIG 可覆盖，这是 kconfiglib 的标准约定。
KCONFIG_CONFIG_FILE := $(if $(KCONFIG_CONFIG),$(KCONFIG_CONFIG),$(CURDIR)/.config)
# 选择来源的优先级：命令行 APPS > .config > 默认全部。
# 只在 .config 存在时才调用脚本：没有 .config 时不执行 python，展开与引入 .config 之前一致。
# 显式传 KCONFIG_CONFIG：make 命令行变量（make KCONFIG_CONFIG=x build）会导出给 recipe，
# 但不会导出给 $(shell …)，不传的话脚本会去读仓库根的默认路径，悄悄按全量构建。
APPS_FROM_CONFIG := $(if $(wildcard $(KCONFIG_CONFIG_FILE)),$(shell KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/ffos_config.py apps 2>/dev/null || echo __error__),)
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

# 所有构建类目标共用的检查与提示（build 与两个交叉编译目标都经过 web-build）：
# .config 有错误时打印原因并退出；否则说明本次带了哪些应用、选择来自哪里。
define report_selection
@test "$(APPS_FROM_CONFIG)" != "__error__" || { echo "错误：读取 .config 失败：" >&2; KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/ffos_config.py apps; exit 1; }
@if [ -n "$(APPS_ARG)" ]; then echo "本次构建的内置应用: $(APPS_ARG)（来源: $(APPS_SOURCE)）"; else echo "本次构建的内置应用: 全部（来源: $(APPS_SOURCE)）"; fi
endef

.PHONY: build ffos-app build-linux-amd64 build-linux-arm64 menuconfig olddefconfig config-show test vet web-install web-build web-test examples test-integration test-build-selection test-kconfig measure

# 安装前端依赖（Node 18 兼容）。
web-install:
	npm --prefix web install

# 构建前端静态资源到 web/dist；FFOS_APPS 决定本次构建携带哪些内置应用。
# 所有构建类目标都经过这里，所以选择来源的检查与提示放在这一步。
web-build:
	$(report_selection)
	FFOS_APPS="$(APPS_ARG)" npm --prefix web run build

# 运行前端单元测试。
web-test:
	npm --prefix web test

# 本机构建（先构建前端再内嵌进二进制）。
build: web-build
	mkdir -p $(dir $(OUTPUT))
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(OUTPUT) ./cmd/ffos

# 构建独立应用开发 CLI（静态二进制，可脱离 ffos 源码树分发）。
# CLI 不涉及内部应用选择，只带版本信息。
ffos-app:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(VERSION_LDFLAGS)" -o build/ffos-app ./cmd/ffos-app

# 交叉编译 Linux amd64 静态二进制。
build-linux-amd64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/ffos-linux-amd64 ./cmd/ffos

# 交叉编译 Linux arm64 静态二进制。
build-linux-arm64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/ffos-linux-arm64 ./cmd/ffos

# 打开全屏菜单选择内置应用；结果保存到 .config（不入库）。
menuconfig:
	@python3 -c "import curses" 2>/dev/null || { echo "menuconfig 需要 python3 带 curses 模块和 ncurses 运行库（Ubuntu 上 python3 默认自带）" >&2; exit 1; }
	KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/menuconfig.py Kconfig

# 用 Kconfig 的默认值补全 .config 中缺失的条目（新增应用或修改 Kconfig 之后使用）。
olddefconfig:
	KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/ffos_config.py olddefconfig

# 打印当前的内置应用选择与来源。
config-show:
	@KCONFIG_CONFIG="$(KCONFIG_CONFIG_FILE)" python3 tools/kconfig/ffos_config.py show

test:
	CGO_ENABLED=0 $(GO) test ./...

vet:
	$(GO) vet ./...

# 编译示例服务应用后端到 examples/apps/service-demo/bin/server。
examples:
	mkdir -p examples/apps/service-demo/bin
	CGO_ENABLED=0 $(GO) build -trimpath -o examples/apps/service-demo/bin/server ./examples/apps/service-demo/server

# 运行端到端集成冒烟（非 root 自动跳过需要 root/systemd 的部分）。
test-integration:
	bash tests/integration/run.sh

# 端到端验证内部应用裁剪构建（会多次重建 web/dist，结束时恢复为全量）。
test-build-selection:
	bash tests/build_selection_test.sh

# 构建配置（Kconfig 与 .config）的单元测试与端到端验证。
test-kconfig:
	python3 -m unittest discover -s tools/kconfig -p 'test_*.py'
	bash tests/kconfig_test.sh

# 测量二进制大小与进程 RSS 并校验资源预算。
measure:
	bash scripts/measure-resources.sh
