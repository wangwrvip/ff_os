APP_ID := com.example.ssh-terminal

.PHONY: build test pack clean

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssh-terminal ./server

test:
	CGO_ENABLED=0 go test ./...
	@if command -v node >/dev/null 2>&1; then node --test ui/app_test.mjs; else echo "node 不可用，跳过前端脚本测试"; fi

pack: build
	mkdir -p dist
	./scripts/pack-app.sh . dist/$(APP_ID).opkg

clean:
	rm -rf bin dist
