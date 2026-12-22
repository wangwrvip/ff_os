package appdev

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ffos/internal/apps"
)

// InitOptions 是 ffos-app init 的输入参数。
// Dir 为目标目录；ID 为 manifest 应用 id；Name 为显示名；
// Kind 为 service（默认）或 static；DefaultPort 大于 0 时服务应用默认使用 tcp 上游。
type InitOptions struct {
	Dir         string
	ID          string
	Name        string
	Kind        string
	DefaultPort int
}

// iconSVG 是初始工程与 app-template 共用的默认图标（简单应用方块图形）。
const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" role="img" aria-label="ffos app">
  <rect x="6" y="6" width="52" height="52" rx="12" fill="#2563eb"/>
  <rect x="18" y="18" width="28" height="20" rx="4" fill="#ffffff"/>
  <circle cx="24" cy="46" r="4" fill="#93c5fd"/>
  <circle cx="40" cy="46" r="4" fill="#93c5fd"/>
</svg>
`

// templateIndexHTML 是初始工程 UI 页面：使用相对路径加载资源，演示 Host Bridge 消息。
const templateIndexHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>ffos App</title>
  <style>
    body { margin: 0; font-family: system-ui, sans-serif; background: #0f172a; color: #e2e8f0; }
    main { max-width: 720px; margin: 48px auto; padding: 0 20px; }
    h1 { font-size: 24px; }
    .card { background: #1e293b; border-radius: 12px; padding: 16px 20px; margin: 16px 0; }
    button { margin: 4px 8px 4px 0; padding: 8px 14px; border-radius: 8px; border: 0; cursor: pointer; background: #3b82f6; color: #fff; }
    pre { white-space: pre-wrap; word-break: break-all; margin: 0; }
  </style>
</head>
<body>
  <main>
    <h1>ffos 独立应用示例</h1>
    <div class="card">
      <p>页面通过子路径加载，API 使用相对地址 <code>api/hello</code>。</p>
      <button id="btn-title" type="button">设置窗口标题</button>
      <button id="btn-notify" type="button">发送通知</button>
    </div>
    <div class="card">
      <pre id="output">等待上下文…</pre>
    </div>
  </main>
  <script src="./app.js"></script>
</body>
</html>
`

// templateAppJS 是初始工程前端脚本：请求 ffos 上下文并订阅 Host Bridge 消息。
// __APP_ID__ 在 init 时替换为 manifest id；消息字段均为顶层字段（与 docs/app-dev/guide.md 一致）。
const templateAppJS = `(function () {
  'use strict';

  var APP_ID = '__APP_ID__';
  var output = document.getElementById('output');

  // Host Bridge：所有消息使用顶层字段（type/v/appId + 消息专有字段）。
  function send(type, fields) {
    if (!window.parent || window.parent === window) {
      return;
    }
    var msg = { type: type, v: 1, appId: APP_ID };
    if (fields) {
      Object.keys(fields).forEach(function (key) {
        msg[key] = fields[key];
      });
    }
    window.parent.postMessage(msg, '*');
  }

  function show(value) {
    if (output) {
      output.textContent = typeof value === 'string' ? value : JSON.stringify(value, null, 2);
    }
  }

  window.addEventListener('message', function (event) {
    var data = event.data;
    if (!data || data.v !== 1) {
      return;
    }
    if (data.type === 'ffos:context') {
      var user = data.user || {};
      show('用户: ' + (user.name || '') + '（角色: ' + (user.role || '') + '）');
    }
  });

  document.getElementById('btn-title').addEventListener('click', function () {
    send('ffos:window.setTitle', { title: 'My App' });
  });
  document.getElementById('btn-notify').addEventListener('click', function () {
    send('ffos:notify', { text: '来自独立应用示例的通知' });
  });

  send('ffos:context', {});
  fetch('api/hello', { credentials: 'same-origin' })
    .then(function (resp) { return resp.json(); })
    .then(function (data) { show(data); })
    .catch(function (err) { show('API 请求失败: ' + err); });
})();
`

// serverMainTemplate 是服务应用 Go 入口模板（仅标准库）。
// defaultPort 为未注入 FFOS_APP_SOCKET/FFOS_APP_PORT 时的本机默认端口。
const serverMainTemplate = `package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

// defaultPort 是本地直接运行且未设置 FFOS_APP_SOCKET/FFOS_APP_PORT 时的默认端口。
const defaultPort = "__DEFAULT_PORT__"

// newHandler 构建服务应用的 HTTP 处理器：
// /api/hello 返回收到的 ffos 模拟身份头与路径；其余路径从 uiDir 提供静态资源。
// 参数 uiDir 为前端目录（相对应用工作目录）；返回 http.Handler。
func newHandler(uiDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"message": "hello from ffos app",
			"path":    r.URL.Path,
			"query":   r.URL.RawQuery,
			"userId":  r.Header.Get("X-Ffos-User-Id"),
			"user":    r.Header.Get("X-Ffos-User"),
			"role":    r.Header.Get("X-Ffos-Role"),
			"appId":   r.Header.Get("X-Ffos-App-Id"),
			"prefix":  r.Header.Get("X-Forwarded-Prefix"),
		})
	})
	mux.Handle("/", http.FileServer(http.Dir(uiDir)))
	return mux
}

// main 根据 ffos 注入的环境变量监听 Unix socket 或 127.0.0.1 端口并启动 HTTP 服务。
func main() {
	handler := newHandler(filepath.Join(".", "ui"))
	var (
		ln  net.Listener
		err error
	)
	if socket := os.Getenv("FFOS_APP_SOCKET"); socket != "" {
		_ = os.MkdirAll(filepath.Dir(socket), 0o755)
		_ = os.Remove(socket)
		ln, err = net.Listen("unix", socket)
	} else {
		port := os.Getenv("FFOS_APP_PORT")
		if port == "" {
			port = defaultPort
		}
		ln, err = net.Listen("tcp", "127.0.0.1:"+port)
	}
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("ffos app listening on %s", ln.Addr())
	if err := http.Serve(ln, handler); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}
`

// serverMainTestTemplate 是服务应用 Go 入口的单元测试模板（仅标准库）。
const serverMainTestTemplate = `package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHelloHandler 验证 /api/hello 返回状态码 200 与接入的 ffos 身份头。
func TestHelloHandler(t *testing.T) {
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/hello?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Ffos-User", "alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["user"] != "alice" || body["path"] != "/api/hello" {
		t.Fatalf("body = %+v", body)
	}
}
`

// standalonePackScript 是模板自带的独立打包脚本（不依赖 ffos 仓库）。
const standalonePackScript = `#!/usr/bin/env bash
# 将应用目录打包为 .opkg（tar.gz），manifest.json 位于包根。
# 用法：scripts/pack-app.sh <app-dir> <output.opkg>
# 排除 .git、node_modules、dist、.ffos-dev 与 *.opkg；拒绝未构建的服务占位符。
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
if [ -f "$APP_DIR/bin/server" ] && grep -q "ffos-app-unbuilt-placeholder" "$APP_DIR/bin/server" 2>/dev/null; then
  echo "错误：bin/server 尚未构建，请先执行 make build" >&2
  exit 1
fi

OUT_DIR="$(dirname "$OUTPUT")"
mkdir -p "$OUT_DIR"
OUT_ABS="$(cd "$OUT_DIR" && pwd)/$(basename "$OUTPUT")"

(
  cd "$APP_DIR"
  shopt -s dotglob nullglob
  entries=(*)
  if [ "${#entries[@]}" -eq 0 ]; then
    echo "错误：应用目录为空：$APP_DIR" >&2
    exit 1
  fi
  tar -czf "$OUT_ABS" \
    --exclude='.git' --exclude='node_modules' --exclude='dist' --exclude='.ffos-dev' \
    --exclude='*.opkg' -- "${entries[@]}"
)

echo "已生成应用包：$OUTPUT"
`

// unbuiltServerPlaceholder 是 init 服务应用生成的 bin/server 占位脚本。
// 它在 make build 后被真实二进制覆盖；pack 会拒绝打包仍是占位符的工程。
const unbuiltServerPlaceholder = `#!/bin/sh
# ffos-app-unbuilt-placeholder: 请先执行 make build，构建后会覆盖本占位脚本
echo "bin/server 尚未构建，请先执行 make build" >&2
exit 1
`

// InitProject 在 opts.Dir 初始化一个独立应用工程骨架。
// 规则：
//   - Dir 必须不存在或为空目录；非空目录返回错误，不覆盖已有文件；
//   - Kind 为空按 service 处理，只允许 service 或 static；
//   - ID/Name 通过 apps.ValidateManifest 相同规则校验；
//   - service 工程生成 go.mod、manifest.json、icon.svg、ui/、server/、Makefile、
//     scripts/pack-app.sh、README.md 与可执行占位 bin/server；static 工程不生成 Go 文件与 go.mod。
//
// 返回错误或 nil；创建过程中失败会尽量保留已创建目录，调用方可自行清理。
func InitProject(opts InitOptions) error {
	kind := opts.Kind
	if kind == "" {
		kind = "service"
	}
	if kind != "service" && kind != "static" {
		return fmt.Errorf("kind must be service or static, got %q", kind)
	}
	if strings.TrimSpace(opts.Dir) == "" {
		return errors.New("target directory is required")
	}
	if strings.TrimSpace(opts.ID) == "" || strings.TrimSpace(opts.Name) == "" {
		return errors.New("--id and --name are required")
	}
	portText := "18090"
	upstreamKind := "unix"
	if opts.DefaultPort > 0 {
		portText = fmt.Sprintf("%d", opts.DefaultPort)
		upstreamKind = "tcp"
	}
	m := apps.Manifest{
		SchemaVersion: 1,
		ID:            opts.ID,
		Name:          opts.Name,
		Version:       "0.1.0",
		Description:   opts.Name + " ffos app",
		Icon:          "icon.svg",
		Trust:         "trusted",
		Entry:         apps.Entry{Type: "iframe", Path: "/"},
	}
	if kind == "service" {
		m.Service = &apps.Service{
			Command:  []string{"bin/server"},
			Upstream: apps.Upstream{Kind: upstreamKind},
		}
	}
	if err := apps.ValidateManifest(m); err != nil {
		return fmt.Errorf("invalid project options: %w", err)
	}

	// 仅允许新目录或空目录，避免覆盖用户已有工程。
	if info, err := os.Stat(opts.Dir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("target exists and is not a directory: %s", opts.Dir)
		}
		entries, err := os.ReadDir(opts.Dir)
		if err != nil {
			return fmt.Errorf("read target dir: %w", err)
		}
		if len(entries) > 0 {
			return fmt.Errorf("target directory is not empty: %s", opts.Dir)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat target dir: %w", err)
	}

	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')

	files := map[string]templateFile{
		"manifest.json":       {data: manifestBytes, mode: 0o644},
		"icon.svg":            {data: []byte(iconSVG), mode: 0o644},
		"ui/index.html":       {data: []byte(templateIndexHTML), mode: 0o644},
		"ui/app.js":           {data: []byte(strings.ReplaceAll(templateAppJS, "__APP_ID__", opts.ID)), mode: 0o644},
		"scripts/pack-app.sh": {data: []byte(standalonePackScript), mode: 0o755},
		"README.md":           {data: []byte(initReadme(opts.ID, opts.Name, kind)), mode: 0o644},
	}
	if kind == "service" {
		files["go.mod"] = templateFile{data: []byte("module example.com/" + moduleSafeName(opts.ID) + "\n\ngo 1.22\n"), mode: 0o644}
		files["server/main.go"] = templateFile{data: []byte(strings.Replace(serverMainTemplate, "__DEFAULT_PORT__", portText, 1)), mode: 0o644}
		files["server/main_test.go"] = templateFile{data: []byte(serverMainTestTemplate), mode: 0o644}
		files["bin/server"] = templateFile{data: []byte(unbuiltServerPlaceholder), mode: 0o755}
		files["Makefile"] = templateFile{data: []byte(serviceMakefileTemplate(opts.ID)), mode: 0o644}
		files[".gitignore"] = templateFile{data: []byte("bin/*\n!bin/server\ndist/\n.ffos-dev/\n*.opkg\n"), mode: 0o644}
	} else {
		files["Makefile"] = templateFile{data: []byte(staticMakefileTemplate(opts.ID)), mode: 0o644}
		files[".gitignore"] = templateFile{data: []byte("dist/\n.ffos-dev/\n*.opkg\n"), mode: 0o644}
	}

	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return fmt.Errorf("create target dir: %w", err)
	}
	for rel, f := range files {
		target := filepath.Join(opts.Dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", rel, err)
		}
		if err := os.WriteFile(target, f.data, f.mode); err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	return nil
}

// templateFile 描述初始化生成的一个文件内容与权限。
type templateFile struct {
	data []byte
	mode os.FileMode
}

// moduleSafeName 把应用 id 转换为可用作 Go module 路径末段的名称（保留字母数字与连字符）。
func moduleSafeName(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "app"
	}
	return out
}

// serviceMakefileTemplate 返回服务应用 Makefile 内容。
func serviceMakefileTemplate(appID string) string {
	// 使用 bytes.Buffer 仅为了清晰拼接，避免复杂转义；内容与 app-template/Makefile 一致。
	var b bytes.Buffer
	fmt.Fprintf(&b, `APP_ID := %s

.PHONY: build test pack clean

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/server ./server

test:
	CGO_ENABLED=0 go test ./...

pack: build
	mkdir -p dist
	./scripts/pack-app.sh . dist/$(APP_ID).opkg

clean:
	rm -rf bin dist
`, appID)
	return b.String()
}

// staticMakefileTemplate 返回静态应用 Makefile 内容。
func staticMakefileTemplate(appID string) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, `APP_ID := %s

.PHONY: build test pack pack-only clean

build:
	@echo "静态应用无需构建"

test:
	@echo "静态应用暂无单元测试"

pack: pack-only

pack-only:
	mkdir -p dist
	./scripts/pack-app.sh . dist/$(APP_ID).opkg

clean:
	rm -rf dist
`, appID)
	return b.String()
}

// initReadme 返回初始化工程 README 内容（含本地开发、构建、打包与安装说明）。
func initReadme(id, name, kind string) string {
	kindLabel := "服务应用（iframe + service）"
	if kind == "static" {
		kindLabel = "静态应用（iframe）"
	}
	buildHint := "make build"
	if kind == "static" {
		buildHint = "无需构建（静态应用直接打包）"
	}
	return fmt.Sprintf(`# %s

应用 ID：%s
类型：%s

本工程由 ffos-app init 生成，是一个独立的 ffos 应用工程，不依赖 ffos 仓库源码。

## 目录

- manifest.json：应用清单（schemaVersion 1）
- ui/：前端页面（使用相对路径，部署在 /apps/%s/ 下）
- server/：服务后端（仅服务应用，仅使用 Go 标准库）
- scripts/pack-app.sh：独立打包脚本
- Makefile：build / test / pack

## 本地开发

1. 构建：%s
2. 启动本地开发代理（模拟 ffos 统一网关与身份头）：

   ffos-app dev . --listen 127.0.0.1:18090

3. 浏览器访问 http://127.0.0.1:18090/apps/%s/

服务应用会收到环境变量 FFOS_APP_SOCKET 或 FFOS_APP_PORT，以及
FFOS_APP_ID、FFOS_APP_DATA_DIR、FFOS_APP_CONFIG_DIR；网关向上游注入
X-Ffos-User-Id、X-Ffos-User、X-Ffos-Role、X-Ffos-App-Id 与 X-Forwarded-Prefix。

开发代理仅用于本机调试，不做登录/CSRF 校验，不能用于生产。

## 校验与打包

- 校验：ffos-app validate .
- 打包：make pack（等价于 ffos-app pack . dist/%s.opkg）
- 上传 .opkg 到 ffos 应用中心安装。

## 常见错误

- validate 报 ui/index.html 缺失：静态应用必须提供该文件。
- validate 报 service.command[0] 不存在/不可执行：先执行 make build。
- pack 报占位脚本未构建：先执行 make build 再打包。
- 页面资源 404：前端资源请使用相对路径，不要写死根路径 /。
`, name, id, kindLabel, id, buildHint, id, id)
}
