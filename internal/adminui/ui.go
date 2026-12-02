// Package adminui serves the self-hosted admin console: one page with its
// script, stylesheet and icon, embedded in the binary. The page talks to the
// admin API under /api/admin on the same origin; the admin token is kept in
// the browser's session storage and sent only as a bearer header.
//
// Mount the handler under a prefix and strip the prefix, since the page
// references its assets relative to itself:
//
//	mux.Handle("/admin/", http.StripPrefix("/admin", adminui.Handler()))
//
// "/" then answers index.html and "/static/<file>" an asset.
package adminui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// content is the console's files.
//
//go:embed static
var content embed.FS

// CSP is the Content-Security-Policy of every response: only same-origin
// scripts, styles and requests. The page therefore carries no inline script
// and no inline style; everything lives under static/.
const CSP = "default-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"

// assets is static/ as a file system. fs.Sub on an embedded directory that
// exists at build time cannot fail.
var assets = func() fs.FS {
	sub, err := fs.Sub(content, "static")
	if err != nil {
		panic("adminui: static/ is not embedded: " + err.Error())
	}
	return sub
}()

// contentTypes maps the extensions under static/ to their media types. The
// map decides, not mime.TypeByExtension, so the answer does not depend on the
// host's mime.types.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "application/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json; charset=utf-8",
	".map":   "application/json; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
}

// Handler returns the console. The server mounts it under a prefix it strips:
// "/" answers index.html, "/static/<file>" an asset, anything else 404. Only
// GET and HEAD are served. index.html is revalidated on every load; the
// assets, which never change content under the same name, cache for an hour.
func Handler() http.Handler {
	return http.HandlerFunc(serve)
}

func serve(w http.ResponseWriter, r *http.Request) {
	security(w)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// path.Clean of an absolute path resolves every ".." and drops a
	// trailing slash: "/" becomes "", the page; "/static/x" stays.
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	var file, cache string
	switch {
	case name == "" || name == "index.html":
		file, cache = "index.html", "no-cache"
	case strings.HasPrefix(name, "static/"):
		// assets is static/ itself: the lookup drops the prefix.
		file, cache = strings.TrimPrefix(name, "static/"), "max-age=3600"
	default:
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	data, err := fs.ReadFile(assets, file)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType(file))
	w.Header().Set("Cache-Control", cache)
	http.ServeContent(w, r, file, time.Time{}, bytes.NewReader(data))
}

// contentType is the media type of a file, octet-stream when unknown.
func contentType(name string) string {
	if ct, ok := contentTypes[path.Ext(name)]; ok {
		return ct
	}
	return "application/octet-stream"
}

// security sets the headers of every response, errors included.
func security(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", CSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}
