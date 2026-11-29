package server

import (
	"io/fs"
	"net/http"
	"strings"
)

// pages maps pretty URLs to files, matching how Cloudflare Pages serves
// host.html at /host.
var pages = map[string]string{
	"/":           "index.html",
	"/host":       "host.html",
	"/play":       "play.html",
	"/join":       "play.html",
	"/display":    "display.html",
	"/scoreboard": "scoreboard.html",
}

func frontend(files fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if name, ok := pages[req.URL.Path]; ok {
			b, err := fs.ReadFile(files, name)
			if err != nil {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(b)
			return
		}
		if strings.HasSuffix(req.URL.Path, "/") {
			http.NotFound(w, req) // no directory listings
			return
		}
		fileServer.ServeHTTP(w, req)
	})
}
