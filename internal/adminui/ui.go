// Package adminui serves the self-hosted admin console: a React application
// whose bundle is embedded in the binary, under static/. The sources are in
// ui/; `npm run build` there writes static/ and the hash of ui/ beside it
// (static/.build-hash), which a test recomputes — so go build and CI need no
// Node, and a committed bundle that is not what its sources build cannot
// pass. The page talks to the admin API under /api/admin on the same origin
// and signs in through its login: the session is a cookie; no token is kept
// in the browser.
//
// legacy/ is the console as it was before: one page without a framework, its
// script, stylesheet and icon, served unchanged at /admin/legacy/ until each
// of its sections has a screen of the new console. It keeps the admin token
// in the browser's session storage and sends it only as a bearer header.
//
// The server mounts the two under prefixes it strips, since the old page
// references its assets relative to itself and the new one under /admin/:
//
//	mux.Handle("GET /admin/", http.StripPrefix("/admin", adminui.Handler()))
//	mux.Handle("GET /admin/legacy/", http.StripPrefix("/admin/legacy", adminui.LegacyHandler()))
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

// legacyContent is the old page's files.
//
//go:embed legacy
var legacyContent embed.FS

// CSP is the Content-Security-Policy of every response: only same-origin
// scripts, styles and requests. The page therefore carries no inline script
// and no inline style — React's styles go through the CSSOM, the stylesheet
// is a file the page links — and nothing is fetched from another origin.
const CSP = "default-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"

// assets is static/ as a file system (the dot-prefixed hash file is not
// embedded) and legacyAssets is legacy/. fs.Sub on an embedded directory
// that exists at build time cannot fail.
var assets = sub(content, "static")

var legacyAssets = sub(legacyContent, "legacy")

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
// the prefix. Extensionless routes and /browse/<slug>/<concept path> answer
// index.html, so a document link survives a reload even with dots in its path.
// "/assets/<file>" is an asset, named with a hash of its content and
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
		case name == "" || name == "index.html":
			file, cache = "index.html", "no-cache"
		case strings.HasPrefix(name, "assets/"):
			file, cache = name, "public, max-age=31536000, immutable"
		case name == "favicon.svg":
			file, cache = name, "max-age=3600"
		case name == "assets":
			http.Error(w, "not found", http.StatusNotFound)
			return
		case !strings.Contains(name, ".") || (strings.HasPrefix(name, "browse/") && strings.Count(name, "/") >= 2):
			// A concept path belongs to the router. Its data comes from the admin API.
			file, cache = "index.html", "no-cache"
		default:
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		serveFile(w, r, assets, file, cache)
	})
}

// LegacyHandler returns the old page for the mount /admin/legacy/: "/"
// answers index.html, "/static/<file>" an asset, anything else 404. Only
// GET and HEAD are served. index.html is revalidated on every load; the
// assets, which never change content under the same name, cache for an hour.
func LegacyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		security(w)
		if !readable(w, r) {
			return
		}
		name := cleanPath(r.URL.Path)
		var file, cache string
		switch {
		case name == "" || name == "index.html":
			file, cache = "index.html", "no-cache"
		case strings.HasPrefix(name, "static/"):
			// legacyAssets is the page's directory itself: the lookup drops the prefix.
			file, cache = strings.TrimPrefix(name, "static/"), "max-age=3600"
		default:
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		serveFile(w, r, legacyAssets, file, cache)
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
