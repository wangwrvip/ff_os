// Package web 内嵌前端构建产物（web/dist）。
package web

import "embed"

// Assets 包含 web/dist 下全部前端静态资源。
//
//go:embed all:dist
var Assets embed.FS

// InternalAppsSelectionFile 是前端构建写入的内部应用选择标记，路径相对 Assets 根目录。
// 内容形如 {"apps":["files","settings"]}，由 web/build/internal-apps.ts 生成；ffos serve 启动时读取它，
// 自检嵌入前端与编译期选择是否一致。本功能上线之前构建的产物没有这个文件。
const InternalAppsSelectionFile = "dist/ffos-internal-apps.json"
