package adminui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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

// getLegacy asks the mount /admin/legacy/ as the server strips it of its
// prefix: the old page at "/" and its assets under "/static/".
func getLegacy(method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	LegacyHandler().ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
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

// assetName is the one file under static/assets/ with the extension.
func assetName(t *testing.T, ext string) string {
	t.Helper()
	names, err := fs.Glob(assets, "assets/*"+ext)
	require.NoError(t, err)
	require.Len(t, names, 1, "one "+ext+" file: every style and the application are one file each")
	return names[0]
}

func readAsset(t *testing.T, name string) string {
	t.Helper()
	data, err := fs.ReadFile(assets, name)
	require.NoError(t, err, name)
	return string(data)
}

func TestHandlerServesConsole(t *testing.T) {
	script, style := assetName(t, ".js"), assetName(t, ".css")
	immutable := "public, max-age=31536000, immutable"
	cases := []struct {
		method, path string
		status       int
		media        string
		cache        string
	}{
		{"GET", "/", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/index.html", http.StatusOK, "text/html", "no-cache"},
		{"HEAD", "/", http.StatusOK, "text/html", "no-cache"},
		// The application's routes: a path without a dot answers the page.
		{"GET", "/search", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/board", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/bundles/", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/" + script, http.StatusOK, "application/javascript", immutable},
		{"GET", "/" + style, http.StatusOK, "text/css", immutable},
		{"GET", "/favicon.svg", http.StatusOK, "image/svg+xml", "max-age=3600"},
		{"GET", "/nope.txt", http.StatusNotFound, "text/plain", ""},
		{"GET", "/assets", http.StatusNotFound, "text/plain", ""},
		{"GET", "/assets/", http.StatusNotFound, "text/plain", ""},
		{"GET", "/assets/missing.js", http.StatusNotFound, "text/plain", ""},
		{"GET", "/assets/../ui.go", http.StatusNotFound, "text/plain", ""},
		{"GET", "/assets/%2e%2e/ui.go", http.StatusNotFound, "text/plain", ""},
		// The sources' hash stays out of the binary, and the old page's files
		// are the legacy mount's alone.
		{"GET", "/.build-hash", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/app.js", http.StatusNotFound, "text/plain", ""},
		{"GET", "/ui.go", http.StatusNotFound, "text/plain", ""},
		{"POST", "/", http.StatusMethodNotAllowed, "text/plain", ""},
		{"POST", "/search", http.StatusMethodNotAllowed, "text/plain", ""},
		{"POST", "/" + script, http.StatusMethodNotAllowed, "text/plain", ""},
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
	rec := get(http.MethodGet, "/search")
	require.Equal(t, http.StatusOK, rec.Code)
	page := rec.Body.String()
	assert.Contains(t, page, "<title>capsa admin</title>")
	assert.Contains(t, page, `lang="en"`)
	assert.Contains(t, page, `id="root"`)
	assert.Contains(t, rec.Header().Get("Content-Type"), "charset=utf-8")

	// Without JavaScript the page is one notice: it is in the markup, and
	// nothing else renders.
	assert.Contains(t, page, "<noscript>")
	assert.Contains(t, page, "The capsa admin console needs JavaScript.")

	// One script, the application, and one stylesheet — files under the
	// mount, which exist in the bundle.
	scripts := regexp.MustCompile(`<script\b[^>]*>`).FindAllString(page, -1)
	require.Len(t, scripts, 1, "one script, the application")
	assert.Contains(t, scripts[0], `type="module"`)
	assert.Contains(t, scripts[0], `src="/admin/`+assetName(t, ".js")+`"`)
	assert.Contains(t, page, `<link rel="stylesheet" crossorigin href="/admin/`+assetName(t, ".css")+`">`)
	assert.Contains(t, page, `<link rel="icon" href="/admin/favicon.svg"`)
	for _, ref := range regexp.MustCompile(`"/admin/([^"]+)"`).FindAllStringSubmatch(page, -1) {
		_, err := fs.ReadFile(assets, ref[1])
		assert.NoError(t, err, "the page names a file of the bundle: "+ref[1])
	}
}

// inlineNeedles are what the policy refuses in markup: an injected style, a
// style attribute, an event handler attribute, a script URL.
var (
	styleAttribute = regexp.MustCompile(`style\s*=`)
	// A property assignment (node.onclick = f) is code, not markup.
	handlerAttribute = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])on[a-z]+\s*=`)
)

// assertAbsent fails with the needle's neighbourhood, never the whole file:
// the bundle is one long line.
func assertAbsent(t *testing.T, text, needle, what string) {
	t.Helper()
	if at := strings.Index(text, needle); at >= 0 {
		t.Errorf("%s: %q", what, text[max(0, at-40):at+len(needle)+40])
	}
}

// assertNoMatch is assertAbsent for a pattern.
func assertNoMatch(t *testing.T, re *regexp.Regexp, text, what string) {
	t.Helper()
	if m := re.FindStringIndex(text); m != nil {
		t.Errorf("%s: %q", what, text[max(0, m[0]-40):m[1]+40])
	}
}

// TestBuiltPageKeepsThePolicy reads the built page, the stylesheet and the
// bundle: no inline script, no inline style, no event handler in the markup,
// no script URL, nothing from another origin, no source map. The page is a
// built file on purpose — a dependency's injected style is what this guards
// against, and a development server shows none of it.
func TestBuiltPageKeepsThePolicy(t *testing.T) {
	for name, text := range map[string]string{
		"index.html": readAsset(t, "index.html"),
		"the style":  readAsset(t, assetName(t, ".css")),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotContains(t, text, "<style")
			assert.NotRegexp(t, styleAttribute, text, "no style attribute")
			assert.NotRegexp(t, handlerAttribute, text, "no inline event handler")
			assert.NotContains(t, strings.ToLower(text), "javascript:")
			assert.NotContains(t, text, "http://")
			assert.NotContains(t, text, "https://", "no CDN: every file is this origin's")
			assert.NotContains(t, text, "sourceMappingURL", "no source map in the binary")
		})
	}
	t.Run("the bundle", func(t *testing.T) {
		bundle := readAsset(t, assetName(t, ".js"))
		assertAbsent(t, bundle, "<style", "a style tag in a string")
		assertNoMatch(t, styleAttribute, bundle, "a style attribute in a string of markup")
		assertNoMatch(t, handlerAttribute, bundle, "an event handler in a string of markup")
		// React can hoist a stylesheet through a style tag when a page asks
		// for one (<style precedence>); the policy would refuse it. The sources
		// never ask — TestReactSourcesRenderTextOnly pins it — so the bundle
		// is checked for the tag in a string, and for the attribute.
		assertAbsent(t, bundle, "insertAdjacentHTML", "insertAdjacentHTML")
		assertAbsent(t, bundle, "document.write", "document.write")
		assertAbsent(t, bundle, "sourceMappingURL", "a source map in the binary")
		// React carries the literal in one place of its own: the guard that
		// answers a script URL with one that throws, and its message. Every
		// occurrence is one of the two.
		for _, at := range offsetsOf(bundle, "javascript:") {
			rest := bundle[at:]
			assert.True(t, strings.HasPrefix(rest, "javascript:throw new Error(") || strings.HasPrefix(rest, "javascript: URL as a security precaution."),
				"the only script URL is React's guard, which throws: "+rest[:min(len(rest), 60)])
		}
	})
	var maps []string
	require.NoError(t, fs.WalkDir(assets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".map") {
			maps = append(maps, p)
		}
		return nil
	}))
	assert.Empty(t, maps, "no source map is committed")
}

func offsetsOf(text, needle string) []int {
	var at []int
	for i := 0; ; {
		j := strings.Index(text[i:], needle)
		if j < 0 {
			return at
		}
		i += j
		at = append(at, i)
		i += len(needle)
	}
}

// sources reads the files of ui/src with the extension.
func sources(t *testing.T, ext string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(filepath.Join("ui", "src"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ext {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(p)] = string(data)
		return nil
	}))
	require.NotEmpty(t, out, "the React sources are committed beside the bundle")
	return out
}

// TestReactSourcesRenderTextOnly guards the one rule the page must keep: API
// strings reach the DOM as text nodes — never through an HTML parser — and
// nothing sensitive (a token, a session, a query) is kept in a storage.
func TestReactSourcesRenderTextOnly(t *testing.T) {
	for name, text := range sources(t, ".jsx") {
		for _, forbidden := range []string{
			"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "javascript:",
			"dangerouslySetInnerHTML", "sessionStorage", "localStorage", "indexedDB",
			// A style tag — the one React would hoist — is never written.
			"<style",
		} {
			assert.NotContains(t, text, forbidden, name)
		}
	}
}

// TestReactSourcesTalkToTheAdminRoutes guards the contract between the page
// and the admin API: the login's three routes, and no absolute URL is ever
// fetched.
func TestReactSourcesTalkToTheAdminRoutes(t *testing.T) {
	var all strings.Builder
	for _, text := range sources(t, ".js") {
		all.WriteString(text)
	}
	for _, text := range sources(t, ".jsx") {
		all.WriteString(text)
	}
	for _, call := range []string{"'/api/admin/me'", "'/api/admin/login'", "'/api/admin/logout'"} {
		assert.Contains(t, all.String(), call)
	}
	apiSource := sources(t, ".js")["ui/src/api.js"]
	require.NotEmpty(t, apiSource)
	assert.Contains(t, apiSource, "credentials: 'same-origin'")
	assert.NotContains(t, apiSource, "fetch('http")
	assert.NotContains(t, apiSource, `fetch("http`)
}

// TestEveryIconIsDefined: the pages name icons by name, and icons.jsx defines
// each of them.
func TestEveryIconIsDefined(t *testing.T) {
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*([a-z]+):\s*\[`).FindAllStringSubmatch(sources(t, ".jsx")["ui/src/icons.jsx"], -1) {
		defined[m[1]] = true
	}
	require.NotEmpty(t, defined)
	used := 0
	for name, text := range sources(t, ".jsx") {
		for _, m := range regexp.MustCompile(`icon\('([a-z]+)'`).FindAllStringSubmatch(text, -1) {
			used++
			assert.True(t, defined[m[1]], name+" names an icon that is not defined: "+m[1])
		}
	}
	assert.Positive(t, used)
}

// TestEveryJsxComponentIsBound: a component a page uses is imported or
// declared in its file. The build refuses nothing here — an undeclared name
// stays a global in the bundle, and the render that reaches it throws: a hit
// of the playground named `Link` without importing it (2026-12-06), and no
// test saw it until a screen linked to one.
func TestEveryJsxComponentIsBound(t *testing.T) {
	tag := regexp.MustCompile(`<([A-Z][A-Za-z0-9_]*)`)
	clause := regexp.MustCompile(`(?s)\bimport\s+(.+?)\s+from\s+['"]`)
	declared := regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)`)
	used := 0
	for name, text := range sources(t, ".jsx") {
		bound := map[string]bool{"React": true}
		for _, m := range clause.FindAllStringSubmatch(text, -1) {
			spec := m[1]
			if i := strings.Index(spec, "{"); i >= 0 {
				for part := range strings.SplitSeq(spec[i+1:strings.LastIndexByte(spec, '}')], ",") {
					if j := strings.LastIndex(part, " as "); j >= 0 {
						part = part[j+4:]
					}
					part = strings.TrimSpace(part)
					if named, ok := strings.CutPrefix(part, "type "); ok {
						part = named
					}
					bound[part] = true
				}
				spec = strings.TrimSpace(spec[:i])
				spec, _ = strings.CutSuffix(spec, ",")
			}
			if named, ok := strings.CutPrefix(strings.TrimSpace(spec), "type "); ok {
				spec = named
			}
			if ns, ok := strings.CutPrefix(strings.TrimSpace(spec), "* as "); ok {
				bound[strings.TrimSpace(ns)] = true
			} else if spec = strings.TrimSpace(spec); spec != "" {
				bound[spec] = true
			}
		}
		for _, m := range declared.FindAllStringSubmatch(text, -1) {
			bound[m[1]] = true
		}
		for _, m := range tag.FindAllStringSubmatch(text, -1) {
			used++
			assert.True(t, bound[m[1]], name+" uses a component it neither imports nor declares: "+m[1])
		}
	}
	assert.Positive(t, used)
}

// TestBundleMatchesItsSources fails when the committed bundle was not built
// from the sources beside it: scripts/finish.mjs writes the hash of ui/ — every
// file, node_modules aside — into static/.build-hash after `npm run build`,
// and this computes it the same way. CI needs no Node; a forgotten build
// cannot pass.
func TestBundleMatchesItsSources(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("static", ".build-hash"))
	require.NoError(t, err, "static/.build-hash is committed beside the bundle (npm run build in internal/adminui/ui writes it)")
	assert.Equal(t, strings.TrimSpace(string(want)), sourcesHash(t, "ui"),
		"the bundle is stale: run `npm run build` in internal/adminui/ui and commit static/")
}

// TestBundleCarriesItsLicences: the minifier drops a package's @license
// comment, so ui/scripts/finish.mjs writes the notice of every package in
// the bundle at its top — the licence travels with the binary. The names are
// RUNTIME's, there.
func TestBundleCarriesItsLicences(t *testing.T) {
	bundle := readAsset(t, assetName(t, ".js"))
	require.Less(t, 4096, len(bundle))
	for _, pkg := range []string{"react", "react-dom", "scheduler"} {
		assert.Contains(t, bundle[:4096], "@license "+pkg+" ")
	}
	assert.Contains(t, bundle, "Permission is hereby granted, free of charge")
}

// sourcesHash is the hash of a directory's files, node_modules aside, sorted
// by path: each file's path, its size and its content.
func sourcesHash(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		files = append(files, filepath.ToSlash(p))
		return nil
	}))
	require.NotEmpty(t, files)
	sort.Strings(files)
	sum := sha256.New()
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		fmt.Fprintf(sum, "%s\n%d\n", strings.TrimPrefix(file, dir+"/"), len(data))
		sum.Write(data)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// TestEveryAssetIsServed: every file of the bundle and of the old page is
// embedded, reachable, and typed.
func TestEveryAssetIsServed(t *testing.T) {
	cases := []struct {
		name  string
		files fs.FS
		get   func(method, path string) *httptest.ResponseRecorder
		url   func(file string) string
	}{
		{"the bundle", assets, get, func(file string) string {
			if file == "index.html" {
				return "/"
			}
			return "/" + file
		}},
		{"the old page", legacyAssets, getLegacy, func(file string) string {
			if file == "index.html" {
				return "/"
			}
			return "/static/" + file
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.NoError(t, fs.WalkDir(c.files, ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				t.Run(p, func(t *testing.T) {
					rec := c.get(http.MethodGet, c.url(p))
					require.Equal(t, http.StatusOK, rec.Code)
					assertSecure(t, rec)
					assert.NotEqual(t, "application/octet-stream", mediaType(t, rec), "every embedded extension has a type")
					want, err := fs.ReadFile(c.files, p)
					require.NoError(t, err)
					assert.True(t, bytes.Equal(want, rec.Body.Bytes()), p)
				})
				return nil
			}))
		})
	}
	require.Contains(t, filesOf(t, assets), "index.html", "the page is embedded")
	assert.NotContains(t, filesOf(t, assets), ".build-hash", "the sources' hash stays out of the binary")
}

func filesOf(t *testing.T, fsys fs.FS) []string {
	t.Helper()
	var files []string
	require.NoError(t, fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	}))
	return files
}

// ---- the old page, served unchanged at /admin/legacy/ ----

func TestLegacyMountServesTheOldPage(t *testing.T) {
	cases := []struct {
		method, path string
		status       int
		media        string
		cache        string
	}{
		{"GET", "/", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/index.html", http.StatusOK, "text/html", "no-cache"},
		{"GET", "/static/app.js", http.StatusOK, "application/javascript", "max-age=3600"},
		{"GET", "/static/style.css", http.StatusOK, "text/css", "max-age=3600"},
		{"GET", "/static/favicon.svg", http.StatusOK, "image/svg+xml", "max-age=3600"},
		{"GET", "/static/missing.js", http.StatusNotFound, "text/plain", ""},
		{"GET", "/static/../ui.go", http.StatusNotFound, "text/plain", ""},
		{"GET", "/ui.go", http.StatusNotFound, "text/plain", ""},
		{"POST", "/", http.StatusMethodNotAllowed, "text/plain", ""},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			rec := getLegacy(c.method, c.path)
			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.media, mediaType(t, rec))
			assert.Equal(t, c.cache, rec.Header().Get("Cache-Control"))
			assertSecure(t, rec)
		})
	}
	page := getLegacy(http.MethodGet, "/").Body.String()
	assert.Contains(t, page, "<title>capsa admin</title>")
	assert.Contains(t, page, `<script src="static/app.js" defer></script>`)
	assert.Contains(t, page, `<link rel="stylesheet" href="static/style.css">`)
	assert.Contains(t, page, "The capsa admin console needs JavaScript.")
	// The policy has no unsafe-inline: the old page carries none either.
	assert.NotContains(t, page, "<style")
	assert.NotRegexp(t, styleAttribute, page)
	assert.NotRegexp(t, handlerAttribute, page)
	scripts := regexp.MustCompile(`<script\b[^>]*>`).FindAllString(page, -1)
	require.Len(t, scripts, 1, "one script, the application")
}

// TestOldPageTalksToTheAdminRoutes guards the contract between the old page
// and the admin API: the routes it calls, with the methods the API answers.
func TestOldPageTalksToTheAdminRoutes(t *testing.T) {
	app, err := fs.ReadFile(legacyAssets, "app.js")
	require.NoError(t, err)
	for _, call := range []string{
		"api('/status')", "api('/stats')", "api('/bundles'", "api('/search?' + query.toString())",
		`method: 'PUT'`, "expected_version", "api('/tokens'", "api('/queries?limit='", "api('/audit?limit='", "/concepts/' + encPath(",
		"/episodes?limit='", "/episodes/consolidate'", `method: 'POST'`, "episodes_waiting",
	} {
		assert.Contains(t, string(app), call)
	}
	assert.NotContains(t, string(app), "fetch('http")
	assert.NotContains(t, string(app), `fetch("http`)
}

// TestOldPageRendersTextOnly guards the one rule the old page keeps: API
// strings reach the DOM through textContent, never through an HTML parser.
func TestOldPageRendersTextOnly(t *testing.T) {
	app, err := fs.ReadFile(legacyAssets, "app.js")
	require.NoError(t, err)
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "javascript:"} {
		assert.NotContains(t, string(app), forbidden)
	}
	assert.Contains(t, string(app), "textContent")
	assert.Contains(t, string(app), "sessionStorage")
}
