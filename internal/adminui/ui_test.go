package adminui

import (
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// securityHeaders are the headers every response of the console carries,
// the page, the assets and the errors alike.
var securityHeaders = map[string]string{
	"Content-Security-Policy": CSP,
	"X-Content-Type-Options":  "nosniff",
	"Referrer-Policy":         "no-referrer",
	"X-Frame-Options":         "DENY",
}

func get(method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
	return rec
}

func mediaType(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	ct := rec.Header().Get("Content-Type")
	mt, _, err := mime.ParseMediaType(ct)
	require.NoError(t, err, ct)
	return mt
}

func assertSecure(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for name, value := range securityHeaders {
		assert.Equal(t, value, rec.Header().Get(name), name)
	}
}

func TestHandlerServesConsole(t *testing.T) {
	cases := []struct {
		method, path string
		status       int
		media        string
		cache        string
	}{
		{"GET", "/", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/index.html", http.StatusOK, "text/html", "no-cache"},
		{"HEAD", "/", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/static/app.js", http.StatusOK, "application/javascript", "max-age=3600"},
		{"GET", "/static/style.css", http.StatusOK, "text/css", "max-age=3600"},
		{"GET", "/static/favicon.svg", http.StatusOK, "image/svg+xml", "max-age=3600"},
		{"GET", "/nope", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/missing.js", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/../ui.go", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/%2e%2e/ui.go", http.StatusNotFound, "text/plain", ""},
		{"GET", "/ui.go", http.StatusNotFound, "text/plain", ""},
		{"POST", "/", http.StatusMethodNotAllowed, "text/plain", ""},
		{"POST", "/static/app.js", http.StatusMethodNotAllowed, "text/plain", ""},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			rec := get(c.method, c.path)
			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.media, mediaType(t, rec))
			assert.Equal(t, c.cache, rec.Header().Get("Cache-Control"))
			assertSecure(t, rec)
			if c.method == http.MethodHead {
				assert.Empty(t, rec.Body.String(), "HEAD carries the headers, not the body")
			}
		})
	}
}

func TestMethodNotAllowedNamesTheAllowedOnes(t *testing.T) {
	rec := get(http.MethodPost, "/")
	assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
}

func TestIndexPage(t *testing.T) {
	rec := get(http.MethodGet, "/")
	require.Equal(t, http.StatusOK, rec.Code)
	page := rec.Body.String()
	assert.Contains(t, page, "<title>capsa admin</title>")
	assert.Contains(t, page, `lang="en"`)
	assert.Contains(t, rec.Header().Get("Content-Type"), "charset=utf-8")

	// The policy has no unsafe-inline: nothing may run or style inline, and
	// the scripts and stylesheets are files relative to the mount.
	assert.NotContains(t, page, "<style")
	assert.NotContains(t, strings.ToLower(page), " style=")
	for _, handler := range []string{"onload=", "onerror=", "onclick=", "onsubmit="} {
		assert.NotContains(t, page, handler, "no inline event handlers")
	}
	scripts := regexp.MustCompile(`<script\b[^>]*>`).FindAllString(page, -1)
	require.Len(t, scripts, 1, "one script, the application")
	assert.Contains(t, scripts[0], `src="static/app.js"`)
	assert.Contains(t, page, `<link rel="stylesheet" href="static/style.css">`)
	// The icons the console builds with: one symbol per name app.js uses.
	app, err := fs.ReadFile(assets, "app.js")
	require.NoError(t, err)
	used := regexp.MustCompile(`icon\('i-([a-z]+)'`).FindAllStringSubmatch(string(app), -1)
	require.NotEmpty(t, used)
	for _, u := range used {
		assert.Contains(t, page, `<symbol id="i-`+u[1]+`"`, "the sprite defines i-"+u[1])
	}
}

// TestAppTalksToTheAdminRoutes guards the contract between the page and the
// admin API: the routes the console calls, with the methods the API answers.
func TestAppTalksToTheAdminRoutes(t *testing.T) {
	app, err := fs.ReadFile(assets, "app.js")
	require.NoError(t, err)
	for _, call := range []string{
		"api('/status')", "api('/stats')", "api('/bundles'", "api('/search?' + query.toString())",
		`method: 'PUT'`, "expected_version", "api('/tokens'", "api('/queries?limit='", "api('/audit?limit='", "/concepts/' + encPath(",
		"/episodes?limit='", "/episodes/consolidate'", `method: 'POST'`, "episodes_waiting",
	} {
		assert.Contains(t, string(app), call)
	}
	// Every request stays on this origin: no absolute URL is ever fetched.
	assert.NotContains(t, string(app), "fetch('http")
	assert.NotContains(t, string(app), `fetch("http`)
}

func TestEveryAssetIsServed(t *testing.T) {
	// assets is static/ itself: its paths are relative to it, and the page is
	// served at "/" where every other file sits under "/static/".
	var files []string
	require.NoError(t, fs.WalkDir(assets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	}))
	require.Contains(t, files, "index.html", "the page is embedded")
	require.Contains(t, files, "app.js")
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			url := "/static/" + file
			if file == "index.html" {
				url = "/"
			}
			rec := get(http.MethodGet, url)
			require.Equal(t, http.StatusOK, rec.Code)
			assertSecure(t, rec)
			assert.NotEqual(t, "application/octet-stream", mediaType(t, rec), "every embedded extension has a type")
			want, err := fs.ReadFile(assets, file)
			require.NoError(t, err)
			assert.Equal(t, want, rec.Body.Bytes())
		})
	}
}

// TestAppRendersTextOnly guards the one rule the page must keep: API strings
// reach the DOM through textContent, never through an HTML parser.
func TestAppRendersTextOnly(t *testing.T) {
	app, err := fs.ReadFile(assets, "app.js")
	require.NoError(t, err)
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "javascript:"} {
		assert.NotContains(t, string(app), forbidden)
	}
	assert.Contains(t, string(app), "textContent")
	assert.Contains(t, string(app), "sessionStorage")
}
