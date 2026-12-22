// Package web 内嵌前端构建产物（web/dist）。
package web

import "embed"

// Assets 包含 web/dist 下全部前端静态资源。
//
//go:embed all:dist
var Assets embed.FS
