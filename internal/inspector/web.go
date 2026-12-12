package inspector

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web
var webFS embed.FS

// registerWeb serves the single-page UI: index.html, app.js and style.css.
func registerWeb(mux *http.ServeMux) {
	files, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	page := func(name, contentType string) http.HandlerFunc {
		body, err := fs.ReadFile(files, name)
		if err != nil {
			panic(err)
		}
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-store")
			w.Write(body)
		}
	}
	mux.HandleFunc("GET /{$}", page("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /app.js", page("app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /style.css", page("style.css", "text/css; charset=utf-8"))
}
