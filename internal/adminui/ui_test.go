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
	// dotted is a route with the file's extension: the name an export's
	// directory and an OKF link carry.
	dotted := "/browse/guide/print-run.md"
	// mediaPlain is the media type of every error body the handler writes,
	// mediaHTML the page's; cacheNoCache is the Cache-Control of every
	// answer that is not an asset.
	const (
		mediaPlain   = "text/plain"
		mediaHTML    = "text/html"
		cacheNoCache = "no-cache"
	)
	cases := []struct {
		method, path string
		status       int
		media        string
		cache        string
	}{
		{http.MethodGet, "/", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/index.html", http.StatusOK, mediaHTML, cacheNoCache},
		{"HEAD", "/", http.StatusOK, mediaHTML, cacheNoCache},
		// The application's routes: a path without a dot answers the page, and
		// so does one with it — /browse/<slug>/<path>.md, the name an export's
		// directory and an OKF link carry — since the router strips the
		// extension. A dot in an earlier segment (a bundle's slug) is a route too.
		{http.MethodGet, "/search", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/board", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/map", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/map/ops", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/bundles/", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/browse/guide/print-run", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, dotted, http.StatusOK, mediaHTML, cacheNoCache},
		{"HEAD", dotted, http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/board/guide.v2", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/nope.txt", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/" + script, http.StatusOK, "application/javascript", immutable},
		{http.MethodGet, "/" + style, http.StatusOK, "text/css", immutable},
		{http.MethodGet, "/favicon.svg", http.StatusOK, "image/svg+xml", "max-age=3600"},
		// An asset that is not there is 404: a missing hashed asset answered
		// with HTML would be parsed as a script or a style.
		{http.MethodGet, "/assets", http.StatusNotFound, mediaPlain, ""},
		{http.MethodGet, "/assets/", http.StatusNotFound, mediaPlain, ""},
		{http.MethodGet, "/assets/missing.js", http.StatusNotFound, mediaPlain, ""},
		{http.MethodGet, "/assets/.hidden.js", http.StatusNotFound, mediaPlain, ""},
		// ".." in a path reaches nothing outside static/: the mux cleans it
		// (TestTheMuxCleansTheDots), and here the answer is the page, never a file.
		{http.MethodGet, "/assets/../ui.go", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/assets/%2e%2e/ui.go", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/..", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/a/../..", http.StatusOK, mediaHTML, cacheNoCache},
		// A name beginning with a dot is never served: the sources' hash (it
		// stays out of the binary), a file of a dot-prefixed directory.
		{http.MethodGet, "/.build-hash", http.StatusNotFound, mediaPlain, ""},
		{http.MethodGet, "/.env", http.StatusNotFound, mediaPlain, ""},
		{http.MethodGet, "/a/.hidden", http.StatusNotFound, mediaPlain, ""},
		// The old page's files went with it: a bookmark of its script answers
		// the application, as does a name that looks like a source's.
		{http.MethodGet, "/static/app.js", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodGet, "/ui.go", http.StatusOK, mediaHTML, cacheNoCache},
		{http.MethodPost, "/", http.StatusMethodNotAllowed, mediaPlain, ""},
		{http.MethodPost, "/search", http.StatusMethodNotAllowed, mediaPlain, ""},
		{http.MethodPost, dotted, http.StatusMethodNotAllowed, mediaPlain, ""},
		{http.MethodPost, "/" + script, http.StatusMethodNotAllowed, mediaPlain, ""},
	}
	// page is the application's own file: every route answers it, whatever
	// the path names.
	page := readAsset(t, indexHTML)
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			rec := get(c.method, c.path)
			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.media, mediaType(t, rec))
			assert.Equal(t, c.cache, rec.Header().Get("Cache-Control"))
			assertSecure(t, rec)
			if c.method == http.MethodHead {
				assert.Empty(t, rec.Body.String(), "HEAD carries the headers, not the body")
			} else if c.status == http.StatusOK && c.media == mediaHTML {
				// The application's page — never a file, whatever the path names.
				assert.Equal(t, page, rec.Body.String())
			}
		})
	}
}

// TestTheMuxCleansTheDots pins what a ".." in a path makes on the server,
// where the handler sits under /admin/ behind http.StripPrefix (server.go): a
// literal one never reaches it — the mux answers a redirect (307, its own:
// none of the console's headers) to the cleaned path, which then answers as
// itself — and one written with escapes reaches the handler, which answers
// the page or 404 and reads no file outside static/.
func TestTheMuxCleansTheDots(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /admin/", http.StripPrefix("/admin", Handler()))
	for path, want := range map[string]string{
		"/admin/..":                 "/",
		"/admin/a/../..":            "/",
		"/admin/assets/..":          "/admin/",
		"/admin/assets/../ui.go":    "/admin/ui.go",
		"/admin/legacy/../nope.txt": "/admin/nope.txt",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		require.Equal(t, http.StatusTemporaryRedirect, rec.Code, path)
		assert.Equal(t, want, rec.Header().Get("Location"), path)
	}
	// Written with escapes, ".." is not the mux's to clean: the handler sees
	// it, and the answer is the page.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/assets/%2e%2e/ui.go", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, readAsset(t, indexHTML), rec.Body.String())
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

// TestStateDrawsItsLinesFromTheStatus: the line of the tool groups and the
// words of the Search screen's Default are the functions of status-lines.js
// over the answer of /status — never words a page writes itself.
func TestStateDrawsItsLinesFromTheStatus(t *testing.T) {
	jsx := sources(t, ".jsx")
	assert.Contains(t, jsx["ui/src/state.jsx"], "toolGroups(s)", "the line of the tool groups")
	assert.Contains(t, jsx["ui/src/state.jsx"], "switches(s.rerank)", "the reranker's switches")
	search := jsx["ui/src/search.jsx"]
	assert.Contains(t, search, "defaultChoice(server)", "the Default choice's words")
	assert.NotContains(t, search, "rerank: withRerank", "Default sends no rerank")
}

// TestTheReplaySetsTheRerankerControl: a search run again from the query log
// sets the Search screen's reranker control to the reranker the row ran
// with, before the search runs — the control says what ran. The select's own
// change and the replay are the only writers of the choice: a hit's «more
// like this» runs with the control's and sets none.
func TestTheReplaySetsTheRerankerControl(t *testing.T) {
	search := sources(t, ".jsx")["ui/src/search.jsx"]
	assert.Contains(t, search, "String(row.mode).includes('rerank') ? 'on' : 'off'", "a row the reranker ordered is On, any other is Off")
	set := strings.Index(search, "setRerank(withRerank)")
	run := strings.Index(search, "again(row.query, chosen, withRerank)")
	assert.True(t, 0 <= set && set < run, "the control is set before the replayed search runs")
	assert.Equal(t, 2, strings.Count(search, "setRerank("), "the select's change and the replay alone set the choice")
	assert.Contains(t, search, "onMore(hit.text)", "«more like this» hands again the text alone")
	assert.Contains(t, search, "onMore={again}", "the leg's hits run again through again")
}

// TestTheSearchScreenTakesACreatedRange: the Search screen sends the two days
// of its created range through search-range.js — each as the first instant of
// the browser's own day, a «to» day as the next day's, so the day is whole —
// and refuses on the screen, before anything is
// asked, a «from» later than its «to», whichever way the search is reached.
// Each leg's answer carries the range it ran with, for its caption, and the
// last state keeps the days. The query log's row names no range: a search run
// again from the log leaves the two days as they stand when its row is read,
// and a request refused while the row is read ends the replay.
func TestTheSearchScreenTakesACreatedRange(t *testing.T) {
	search := sources(t, ".jsx")["ui/src/search.jsx"]
	rng := sources(t, ".js")["ui/src/search-range.js"]
	assert.Contains(t, search, "from './search-range.js'", "the range's functions are the module's, which the node tests hold")
	assert.Contains(t, rng, "out.created_after = dayStamp(from)", "a «from» day goes as its first instant")
	assert.Contains(t, rng, "out.created_before = dayStamp(nextDay(to))", "a «to» day goes as the next day's first instant")
	assert.Contains(t, rng, "at.setFullYear(", "the day's instant is the browser's zone's, the year as written")
	assert.Equal(t, 2, strings.Count(search, "The days are those of the When column."), "each day's tooltip says whose days they are")
	assert.NotContains(t, search, "UTC", "the screen says nothing of UTC")
	assert.Contains(t, rng, "if (from && to && from > to) return null", "a «from» later than its «to» names no parameters")

	// The refusal stands before the request, and one place asks the route.
	refused := strings.Index(search, "if (!range) {")
	asked := strings.Index(search, "api.get(`/api/admin/search?")
	assert.Equal(t, 1, strings.Count(search, "api.get(`/api/admin/search?"), "one place asks the search route")
	assert.True(t, 0 <= refused && refused < asked, "a refused range returns before the request is built")
	assert.Contains(t, search, "Nothing was sent", "the refusal says that nothing was asked for")

	// The days a search runs with are the ones on the screen as it runs: a
	// replay's row is read into the first render's run, which takes them
	// through the ref, once. A request refused is the user's own as well — it
	// ends a replay in flight before it returns.
	assert.Contains(t, search, "const { from, to } = days.current", "the days are read as they stand when the search runs")
	assert.Equal(t, 1, strings.Count(search, "rangeParams("), "one place makes the parameters, of those days")
	assert.Equal(t, 1, strings.Count(search, "rangeWords("), "and one names them for the caption")
	ended := strings.Index(search, "replay.current += 1")
	assert.True(t, 0 <= ended && ended < refused, "a request refused ends a replay in flight")

	// The caption names the range of the answer, kept with it.
	assert.Contains(t, search, "{ status: 'done', result, words }", "a leg's answer carries the range it ran with")
	assert.Contains(t, search, "{state.words && ` · ${state.words}`}", "the caption names the range beside the mode")
	assert.Contains(t, search, "bundle, written, bundles, server, answers } : null", "the last state keeps the days")

	// The change of a day alone sets the range: the replay is below the one
	// setter and holds none.
	set := strings.Index(search, "setWritten(")
	lookup := strings.Index(search, "function lookup(id)")
	assert.True(t, 0 <= set && set < lookup, "the one setter is the change of a day, above the replay")
	assert.Equal(t, 1, strings.Count(search, "setWritten("), "the replay leaves the two days as they stand")
}

// TestStateDrawsTheUseOfTheModelsFromTheRoute: the block's rows and figures
// are the functions of usage-rows.js over the answer of /api/admin/usage —
// never a number a page writes itself, and no setting written from here.
func TestStateDrawsTheUseOfTheModelsFromTheRoute(t *testing.T) {
	jsx := sources(t, ".jsx")
	state := jsx["ui/src/state.jsx"]
	assert.Contains(t, state, "/api/admin/usage?days=", "the route the block asks, with its window")
	assert.Contains(t, state, "<UseOfModels", "the block is its component's")
	assert.NotContains(t, state, "api.put('/api/admin/usage", "the console writes no setting")
	assert.NotContains(t, state, "api.post('/api/admin/usage", "the console writes no setting")
	usage := jsx["ui/src/usage.jsx"]
	assert.Contains(t, usage, "table(view, status)", "the rows are the module's")
	for _, name := range []string{"calls(", "texts(", "tokens(", "usd("} {
		assert.Contains(t, usage, name, "a figure is the module's")
	}
	assert.Contains(t, usage, `scope="colgroup"`, "the two windows name their columns to a screen reader")
	assert.Contains(t, usage, `scope="row"`, "a row is named to a screen reader")
	assert.NotContains(t, usage, "toFixed", "no number is made in the page")
	assert.Contains(t, usage, "the console writes no setting", "the note says the way is the configuration")
}

var (
	// A colour written as a value: a colour function with a number in it,
	// or a hex triplet. A function whose every part is a var() is not one.
	colourLiteral = regexp.MustCompile(`(?i)(?:oklch|rgba?|hsla?)\([^)]*\d|#[0-9a-f]{3,8}\b`)
	cssComment    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssVar        = regexp.MustCompile(`(?i)var\([^)]*\)`)
	cssToken      = regexp.MustCompile(`^\s*--[\w-]+\s*:`)
)

// TestEveryColourIsAToken: a stylesheet names a colour through a custom
// property alone — a literal stands only in the declaration of one, so a
// theme changes the tokens and no component keeps a value of its own. A
// colour built of tokens alone (a lightness, a chroma and a hue, each one)
// is a token's too.
func TestEveryColourIsAToken(t *testing.T) {
	for name, text := range sources(t, ".css") {
		for i, line := range strings.Split(cssComment.ReplaceAllString(text, ""), "\n") {
			if colourLiteral.MatchString(cssVar.ReplaceAllString(line, "")) {
				assert.Regexp(t, cssToken, line, fmt.Sprintf("%s: a colour literal outside a token, line %d", name, i+1))
			}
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

// TestNoSourceShadowsAGlobal: a top-level function is its module's own name,
// so under a `function Map` every `new Map(…)` of the file builds the screen,
// not the collection — the map crashed on its first render (2026-12-06, the
// first drive in a browser) until its screen took another name.
func TestNoSourceShadowsAGlobal(t *testing.T) {
	globals := map[string]bool{
		"Map": true, "Set": true, "WeakMap": true, "WeakSet": true, "Array": true, "Object": true,
		"Promise": true, "Date": true, "RegExp": true, "Error": true, "Function": true, "Number": true,
		"String": true, "Boolean": true, "Symbol": true,
	}
	decl := regexp.MustCompile(`(?m)^(?:export default )?function ([A-Z][A-Za-z0-9]*)\(`)
	for _, ext := range []string{".jsx", ".js"} {
		for name, text := range sources(t, ext) {
			for _, m := range decl.FindAllStringSubmatch(text, -1) {
				if globals[m[1]] {
					assert.Fail(t, name+" names a screen "+m[1], "a top-level function is its module's "+m[1]+": every `new "+m[1]+"(…)` of the file builds it")
				}
			}
		}
	}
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

// TestEveryAssetIsServed: every file of the bundle is embedded, reachable,
// and typed — and nothing else is in the binary (the old page's files went
// with the page).
func TestEveryAssetIsServed(t *testing.T) {
	const name = "the bundle"
	cases := []struct {
		name  string
		files fs.FS
		get   func(method, path string) *httptest.ResponseRecorder
		url   func(file string) string
	}{
		{name, assets, get, func(file string) string {
			if file == "index.html" {
				return "/"
			}
			return "/" + file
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
	// The binary carries the application alone: the old page's files (its
	// script, its stylesheet) are gone with its mount, /admin/legacy/.
	files := filesOf(t, assets)
	assert.NotContains(t, files, "app.js")
	assert.NotContains(t, files, "style.css")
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

// TestTheReleaseLinkIsGuarded pins the console's one way to a release: the
// link's address is what the guard answers — an https address under the
// project's releases and nothing else — and the anchor opens a new tab with
// noopener noreferrer. The page calls GitHub nowhere.
func TestTheReleaseLinkIsGuarded(t *testing.T) {
	guard := sources(t, ".js")["ui/src/release.js"]
	require.NotEmpty(t, guard)
	assert.Contains(t, guard, "'https://github.com/svetlovtech/capsa/releases/'")
	assert.Contains(t, guard, "at.href.startsWith(RELEASES)")

	line := sources(t, ".jsx")["ui/src/release.jsx"]
	require.NotEmpty(t, line)
	assert.Contains(t, line, "releaseURL(update.url)")
	assert.Regexp(t, `<a href=\{url\} target="_blank" rel="noopener noreferrer">`, line)
	assert.Contains(t, line, "'/api/admin/update'")
	assert.Contains(t, line, "'/api/admin/update/check'")
	for name, text := range sources(t, ".jsx") {
		assert.NotContains(t, text, "api.github.com", name)
	}
}
