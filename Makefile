VERSION ?= dev
GO ?= go
LDFLAGS = -s -w -X main.version=$(VERSION)

.PHONY: build osdir-app build-linux-amd64 build-linux-arm64 test vet web-install web-build web-test examples test-integration measure

# 安装前端依赖（Node 18 兼容）。
web-install:
	npm --prefix web install

# 构建前端静态资源到 web/dist。
web-build:
	npm --prefix web run build

# 运行前端单元测试。
web-test:
	npm --prefix web test

# 本机构建（先构建前端再内嵌进二进制）。
build: web-build
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/osdir ./cmd/osdir

# 构建独立应用开发 CLI（静态二进制，可脱离 osdir 源码树分发）。

osdir-app:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/osdir-app ./cmd/osdir-app

# 交叉编译 Linux amd64 静态二进制。
build-linux-amd64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/osdir-linux-amd64 ./cmd/osdir

# 交叉编译 Linux arm64 静态二进制。
build-linux-arm64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o build/osdir-linux-arm64 ./cmd/osdir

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

# 测量二进制大小与进程 RSS 并校验资源预算。
measure:
	bash scripts/measure-resources.sh
