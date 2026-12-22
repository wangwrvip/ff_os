// Command server 是 service-demo 示例应用的后端服务。
// 它监听 OSDIR_APP_SOCKET 指定的 Unix socket（或 OSDIR_APP_PORT 指定的 127.0.0.1 端口），
// 提供 "/" 页面与 "/api/hello" JSON 接口，并读取网关注入的 X-Osdir-User 身份头。
package main

import (
	"encoding/json"
	"html"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// helloResponse 是 /api/hello 的响应体。
type helloResponse struct {
	// App 为应用 manifest id。
	App string `json:"app"`
	// User 为网关注入的当前用户名（未注入时为空串）。
	User string `json:"user"`
}

// currentUser 读取网关注入的 X-Osdir-User 请求头；该头由 osdir 网关清洗并写入，应用不可信任客户端直连伪造。
func currentUser(r *http.Request) string {
	return r.Header.Get("X-Osdir-User")
}

// indexHTML 读取 ui/index.html 并在占位位置展示当前用户；读取失败时返回最小页面。
func indexHTML(r *http.Request) string {
	user := html.EscapeString(currentUser(r))
	data, err := os.ReadFile(filepath.Join("ui", "index.html"))
	if err != nil {
		return "<!doctype html><html><body><h1>service-demo</h1><p>用户：" + user + "</p></body></html>"
	}
	// 在页面顶部插入用户信息，保留原有静态资源与脚本。
	page := string(data)
	info := "<p data-testid=\"server-user\">服务端识别用户：" + user + "</p>"
	if idx := strings.Index(page, "<body>"); idx >= 0 {
		insert := idx + len("<body>")
		return page[:insert] + info + page[insert:]
	}
	return page + info
}

// newHandler 构造应用 HTTP 处理器，便于测试与 main 复用。
func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		// 只允许 GET，其他方法返回 405。
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(helloResponse{App: "service-demo", User: currentUser(r)})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexHTML(r)))
	})
	return mux
}

func main() {
	// 优先使用 osdir 注入的 Unix socket 路径；否则监听本地 TCP 端口（便于本地开发）。
	if sock := os.Getenv("OSDIR_APP_SOCKET"); sock != "" {
		if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
			log.Fatalf("create socket dir: %v", err)
		}
		_ = os.Remove(sock)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			log.Fatalf("listen unix %s: %v", sock, err)
		}
		log.Printf("service-demo listening on unix %s", sock)
		log.Fatal(http.Serve(ln, newHandler()))
	}
	addr := "127.0.0.1:8080"
	if port := os.Getenv("OSDIR_APP_PORT"); port != "" {
		addr = "127.0.0.1:" + port
	}
	log.Printf("service-demo listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, newHandler()))
}
