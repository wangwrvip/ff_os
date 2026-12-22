package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

// defaultPort 是本地直接运行且未设置 OSDIR_APP_SOCKET/OSDIR_APP_PORT 时的默认端口。
const defaultPort = "18090"

// newHandler 构建服务应用的 HTTP 处理器：
// /api/hello 返回收到的 osdir 模拟身份头与路径；其余路径从 uiDir 提供静态资源。
// 参数 uiDir 为前端目录（相对应用工作目录）；返回 http.Handler。
func newHandler(uiDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"message": "hello from osdir app",
			"path":    r.URL.Path,
			"query":   r.URL.RawQuery,
			"userId":  r.Header.Get("X-Osdir-User-Id"),
			"user":    r.Header.Get("X-Osdir-User"),
			"role":    r.Header.Get("X-Osdir-Role"),
			"appId":   r.Header.Get("X-Osdir-App-Id"),
			"prefix":  r.Header.Get("X-Forwarded-Prefix"),
		})
	})
	mux.Handle("/", http.FileServer(http.Dir(uiDir)))
	return mux
}

// main 根据 osdir 注入的环境变量监听 Unix socket 或 127.0.0.1 端口并启动 HTTP 服务。
func main() {
	handler := newHandler(filepath.Join(".", "ui"))
	var (
		ln  net.Listener
		err error
	)
	if socket := os.Getenv("OSDIR_APP_SOCKET"); socket != "" {
		_ = os.MkdirAll(filepath.Dir(socket), 0o755)
		_ = os.Remove(socket)
		ln, err = net.Listen("unix", socket)
	} else {
		port := os.Getenv("OSDIR_APP_PORT")
		if port == "" {
			port = defaultPort
		}
		ln, err = net.Listen("tcp", "127.0.0.1:"+port)
	}
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("osdir app listening on %s", ln.Addr())
	if err := http.Serve(ln, handler); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}
