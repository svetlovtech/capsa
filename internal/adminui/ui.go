// Package adminui serves the self-hosted admin console: a React application
// whose bundle is embedded in the binary, under static/. The sources are in
// ui/; `npm run build` there writes static/ and the hash of ui/ beside it
// (static/.build-hash), which a test recomputes — so go build and CI need no
// Node, and a committed bundle that is not what its sources build cannot
// pass. The page talks to the admin API under /api/admin on the same origin
// and signs in through its login: the session is a cookie; no token is kept
// in the browser.
//
// It is the application alone: the page as it was before — one page without
// a framework, at /admin/legacy/ — is removed with its mount, its files and
// its tests; a bookmark of it now answers the application's own page.
//
// The server mounts it under a prefix it strips:
//
//	mux.Handle("GET /admin/", http.StripPrefix("/admin", adminui.Handler()))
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

// content is the console's bundle: index.html, its assets and the icon.
//
//go:embed static
var content embed.FS

// CSP is the Content-Security-Policy of every response: only same-origin
// scripts, styles and requests. The page therefore carries no inline script
// and no inline style — React's styles go through the CSSOM, the stylesheet
// is a file the page links — and nothing is fetched from another origin.
const CSP = "default-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"

// assets is static/ as a file system (the dot-prefixed hash file is not
// embedded). fs.Sub on an embedded directory that exists at build time
// cannot fail.
var assets = sub(content, "static")

// indexHTML is the console's page: what the root answers, what a path with no
// extension answers, and what is revalidated on every load.
const indexHTML = "index.html"

func sub(fsys fs.FS, dir string) fs.FS {
	s, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("adminui: " + dir + "/ is not embedded: " + err.Error())
	}
	return s
}

// contentTypes maps the extensions a page's files carry to their media types.
// The map decides, not mime.TypeByExtension, so the answer does not depend on
// the host's mime.types.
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

// Handler returns the console. The server mounts it under /admin/ and strips
// the prefix: "/" and any path without a dot — the application's routes,
// /search, /board/<slug>… — answer index.html, so a link to a screen survives
// a reload; "/assets/<file>" is an asset, named with a hash of its content and
// cached as immutable; "/favicon.svg" the icon; anything else 404. Only GET
// and HEAD are served. index.html is revalidated on every load.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		security(w)
		if !readable(w, r) {
			return
		}
		name := cleanPath(r.URL.Path)
		var file, cache string
		switch {
		case name == "" || name == indexHTML:
			file, cache = indexHTML, "no-cache"
		case strings.HasPrefix(name, "assets/"):
			file, cache = name, "public, max-age=31536000, immutable"
		case name == "favicon.svg":
			file, cache = name, "max-age=3600"
		case name == "assets":
			http.Error(w, "not found", http.StatusNotFound)
			return
		case !strings.Contains(name, "."):
			// A route of the application: the page, and the History API does the rest.
			file, cache = indexHTML, "no-cache"
		default:
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		serveFile(w, r, assets, file, cache)
	})
}

// readable answers the method's refusal: only GET and HEAD are served.
func readable(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

// cleanPath is the request's path under the mount: path.Clean of an absolute
// path resolves every ".." and drops a trailing slash, so "/" becomes "" (the
// page) and "/assets/x" stays.
func cleanPath(p string) string {
	return strings.TrimPrefix(path.Clean("/"+p), "/")
}

func serveFile(w http.ResponseWriter, r *http.Request, files fs.FS, file, cache string) {
	data, err := fs.ReadFile(files, file)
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
