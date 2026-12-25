package httpapi

import (
	"embed"
	"net/http"
)

//go:embed web/*
var dashboard embed.FS

func registerDashboard(mux *http.ServeMux) {
	assets := map[string]string{"/": "index.html", "/assets/app.js": "app.js", "/assets/style.css": "style.css"}
	for path, name := range assets {
		route := "GET " + path
		if path == "/" {
			route = "GET /{$}"
		}
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			content, err := dashboard.ReadFile("web/" + name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			switch name {
			case "app.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case "style.css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			default:
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			}
			_, _ = w.Write(content)
		})
	}
}
