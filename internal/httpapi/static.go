package httpapi

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"osdir/web"
)

// serveWithStatic 在最外层处理 SPA 静态资源回退，API 与网关路径交给 mux。
func (s *Server) serveWithStatic(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/") || p == "/api" ||
		strings.HasPrefix(p, "/apps/") || p == "/apps" {
		s.mux.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.serveSPA(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// serveSPA 优先返回嵌入的前端静态文件，否则返回 index.html（前端路由回退）。
func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.URL.Path, "..") {
		writeError(w, http.StatusBadRequest, "INVALID_PATH", "invalid path")
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if rel != "" && rel != "." {
		if data, err := fs.ReadFile(web.Assets, "dist/"+rel); err == nil {
			http.ServeContent(w, r, path.Base(rel), time.Time{}, bytes.NewReader(data))
			return
		}
	}
	data, err := fs.ReadFile(web.Assets, "dist/index.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "frontend assets missing")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(data))
}
