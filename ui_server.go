// 内嵌 UI 的本地 HTTP 服务。
//
// 为什么不用 data: URL：页面里要 <iframe> 嵌入 QSICK 的 WebUI（http://127.0.0.1:5754/），
// data: 页面的源是不透明的，iframe 与 fetch 都会被当成跨源异常；用 127.0.0.1 上的真实
// http 页面就没有这个问题，顺带把地址栏里的 data:... 换成了正常 URL。
package main

import (
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
)

// startUIServer 在随机端口上提供内嵌页面，返回基地址（如 http://127.0.0.1:51234）。
func startUIServer(assets fs.FS) (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	serve := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			data, err := fs.ReadFile(assets, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			switch {
			case strings.HasSuffix(name, ".html"):
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			case strings.HasSuffix(name, ".css"):
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			case strings.HasSuffix(name, ".js"):
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case strings.HasSuffix(name, ".png"):
				w.Header().Set("Content-Type", "image/png")
			case strings.HasSuffix(name, ".ico"):
				w.Header().Set("Content-Type", "image/x-icon")
			}
			// 每次都要最新：这是启动器自己的页面，缓存没有价值。
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
		}
	}
	mux.HandleFunc("/", serve("ui/index.html"))
	mux.HandleFunc("/setup", serve("ui/setup.html"))
	mux.HandleFunc("/setup.html", serve("ui/setup.html"))
	mux.HandleFunc("/style.css", serve("ui/style.css"))
	mux.HandleFunc("/app.js", serve("ui/app.js"))
	mux.HandleFunc("/setup.js", serve("ui/setup.js"))
	mux.HandleFunc("/ui-kit.js", serve("ui/ui-kit.js"))
	mux.HandleFunc("/icon.png", serve("assets/qsick.png"))
	go func() { _ = http.Serve(listener, mux) }()
	return fmt.Sprintf("http://%s", listener.Addr().String()), nil
}
