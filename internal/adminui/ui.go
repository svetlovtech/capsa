// Package adminui serves the admin console: a React application whose bundle is embedded in the binary, under static/.
// `npm run build` in ui/ writes static/ and the hash of ui/ beside it, which a test recomputes, so go build and CI
// need no Node. The page signs in through the login and keeps a session cookie, never a token.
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

//go:embed static
var content embed.FS

// CSP is the Content-Security-Policy of every response: same-origin scripts, styles and requests only, so the
// page carries no inline script and no inline style (React's styles go through the CSSOM); the two directives
// of depth: a form posts to the page's own origin alone — form-action has no fallback to default-src — and no
// plugin runs.
const CSP = "default-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"

// assets is static/ as a file system; fs.Sub on a directory embedded at build time cannot fail.
var assets = sub(content, "static")

const indexHTML = "index.html"

func sub(fsys fs.FS, dir string) fs.FS {
	s, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("adminui: " + dir + "/ is not embedded: " + err.Error())
	}
	return s
}

// contentTypes maps the page's files' extensions to media types itself, so the answer does not depend on the host's mime.types.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "application/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json; charset=utf-8",
	".map":   "application/json; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
	".ico":   "image/x-icon",
	".webp":  "image/webp",
	".woff2": "font/woff2",
}

// Handler returns the console, mounted under /admin/ with the prefix stripped. "/" and "/index.html" answer the page;
// "/assets/<file>" an asset cached as immutable, and 404 when unknown: HTML there would be parsed as a script or a
// style. Any other path whose last segment is not a hidden name is a route of the application and answers the page.
// A name beginning with a dot is never served. Only GET and HEAD are served.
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
		case name == "assets", strings.HasPrefix(path.Base(name), "."):
			// Never an asset's directory and never a hidden name: the sources' hash, a file of a dot-prefixed directory.
			http.Error(w, "not found", http.StatusNotFound)
			return
		default:
			file, cache = indexHTML, "no-cache"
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

// cleanPath is the request's path under the mount: path.Clean resolves every ".." and drops the trailing slash.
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
