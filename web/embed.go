// Package web 内嵌前端构建产物（web/dist），随服务二进制分发。
// 前端源码在本目录（Vue 3 + Vite），修改后执行 npm run build 重新生成 dist。
package web

import "embed"

// DistFS 前端静态资源。使用 all: 前缀包含 .txt 等隐藏语义文件。
//
//go:embed all:dist
var DistFS embed.FS
