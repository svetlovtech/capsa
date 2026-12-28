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
	// The two directives of depth stand beside the rest: a form posts to the
	// page's own origin alone, and no plugin runs.
	csp := rec.Header().Get("Content-Security-Policy")
	assert.Contains(t, csp, "form-action 'self'", "Content-Security-Policy")
	assert.Contains(t, csp, "object-src 'none'", "Content-Security-Policy")
}

// assetName is the one file under static/assets/ with the extension. Of the
// scripts it is the entry — the one index.html links — since the graph's
// chunk and its worker's stand beside it under their own hashes.
func assetName(t *testing.T, ext string) string {
	t.Helper()
	names, err := fs.Glob(assets, "assets/*"+ext)
	require.NoError(t, err)
	if ext == ".js" {
		return entryScript(t, readAsset(t, "index.html"), names)
	}
	require.Len(t, names, 1, "one "+ext+" file: every style and the application are one file each")
	return names[0]
}

// entryScript names the script the built page links, among the scripts built.
func entryScript(t *testing.T, page string, names []string) string {
	t.Helper()
	const mark = `src="/admin/`
	at := strings.Index(page, mark)
	require.NotEqual(t, -1, at, "the page links its script")
	rest := page[at+len(mark):]
	end := strings.Index(rest, `"`)
	require.NotEqual(t, -1, end, "the script's address ends with a quote")
	name := rest[:end]
	require.True(t, strings.HasPrefix(name, "assets/"), name)
	require.Contains(t, names, name, "the page's script is built under assets/")
	return name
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
		{http.MethodGet, "/" + assetName(t, ".woff2"), http.StatusOK, "font/woff2", immutable},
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

// TestTheUsersScreenAsksItsRoutesAlone: the Users screen asks the installation's
// users and the list of the bundles, and no other route; a password is typed
// unseen and never travels in an address.
func TestTheUsersScreenAsksItsRoutesAlone(t *testing.T) {
	text := sources(t, ".jsx")["ui/src/users.jsx"]
	require.NotEmpty(t, text)
	for _, part := range strings.Split(text, "/api/admin")[1:] {
		call := part
		if i := strings.IndexAny(call, "'`$\" \n"); i >= 0 {
			call = call[:i]
		}
		switch {
		case call == "/users", call == "/bundles", strings.HasPrefix(call, "/users/"):
		default:
			t.Errorf("the Users screen asks %q", "/api/admin"+call)
		}
	}
	assert.Equal(t, 2, strings.Count(text, `type="password"`))
	assert.Equal(t, 2, strings.Count(text, `autoComplete="new-password"`))
	assert.NotContains(t, text, "/password?")
	assert.NotContains(t, text, "?password")
	// A grant is shown and sent with the tool groups it names — the command
	// line's string — and `memory`, never refused at the door, is not untied.
	assert.Contains(t, text, "{grantString(grant)}")
	assert.Equal(t, 1, strings.Count(text, "disabled={group === 'memory'}"))
}

// TestTheBaseScreenAsksItsRoutesAlone: the screen of a base asks an owner's lines — the members, the record,
// the deletion under the slug typed again, the tokens of the base — and the token route for a member of it,
// and nothing else. The forms do what the bounds do: each reads the rule of base-data.js before its request,
// a base not given is never asked, and no token is revoked there (docs/roles.md, «Giving a level»).
func TestTheBaseScreenAsksItsRoutesAlone(t *testing.T) {
	text := sources(t, ".jsx")["ui/src/base.jsx"]
	require.NotEmpty(t, text)
	for _, part := range strings.Split(text, "/api/admin")[1:] {
		call := part
		if i := strings.IndexAny(call, "'`$\" \n"); i >= 0 {
			call = call[:i]
		}
		switch call {
		case "/bundles", "/bundles/", "/tokens":
		default:
			t.Errorf("the screen of a base asks %q", "/api/admin"+call)
		}
	}
	for _, needle := range []string{
		"addProblem(me, form.login, form.level)",
		"grantProblem(me, known, form.level)",
		"grantProblem(me, member, level)",
		"removeProblem(me, member) === null",
		"tokenProblem(member, form)",
		"deletion(me, slug, typed)",
		"ownedBases(me, q.data)",
		"levelOn(me, name) === null",
		"refused(me, name, 'owner'",
	} {
		assert.Contains(t, text, needle)
	}
	// An owner's hand reaches no grant at owner, and no token is made for one.
	assert.Equal(t, 1, strings.Count(text, "isAdmin(me) || member.level !== 'owner'"))
	assert.Contains(t, text, "membersToToken(list)")
	// No token is revoked on this screen, none is made with a scope of its own, and the slug typed again
	// travels in the address alone.
	assert.NotContains(t, text, "/tokens/${")
	assert.NotContains(t, text, "'admin'")
	assert.NotContains(t, text, "type=\"password\"")
	assert.NotContains(t, text, "?confirm=")
}

// TestTheReadsScreenAsksItsRoutesAlone: the Reads screen asks an administrator's line alone — the listing of the
// bases and a base's reads, under the slug and the filter — and nothing else: the journal's and the queries'
// routes are never asked by name, no absolute address is in its sources and no door but the admin API's. The page
// reads the administrator's rule before its request — a member is told so and nothing is asked — and asks every
// read inspected while the switch is on (DESIGN.md, «Memory — Reads»). The addresses are the pure module's, so
// the page writes none itself.
func TestTheReadsScreenAsksItsRoutesAlone(t *testing.T) {
	all := sources(t, ".jsx")
	text := all["ui/src/reads.jsx"]
	require.NotEmpty(t, text)
	data := sources(t, ".js")["ui/src/reads-data.js"]
	require.NotEmpty(t, data)
	// The comments are prose and may name a route; the code alone is read.
	stripped := regexp.MustCompile(`(?m)//.*$`)
	for name, source := range map[string]string{"ui/src/reads.jsx": text, "ui/src/reads-data.js": data} {
		for _, part := range strings.Split(stripped.ReplaceAllString(source, ""), "/api/admin")[1:] {
			call := part
			if i := strings.IndexAny(call, "'`$\" \n"); i >= 0 {
				call = call[:i]
			}
			switch call {
			case "/bundles", "/bundles/":
			default:
				t.Errorf("%s asks %q", name, "/api/admin"+call)
			}
		}
		// No other door, no other screen's route and no other origin: a figure of a document's use is never read
		// from the query log, and no caller's name from the journal's own listing.
		for _, forbidden := range []string{"/journal", "/queries", "/api/v1", "/mcp", "http://", "https://", "fetch("} {
			assert.NotContains(t, source, forbidden)
		}
	}
	// A token's prefix and hash never reach the page: the route answers neither, and the page's code names neither.
	code := stripped.ReplaceAllString(data, "")
	assert.NotRegexp(t, regexp.MustCompile(`prefix|hash`), code)
	for _, needle := range []string{
		"const admin = isAdmin(me)",
		"if (!admin) return",
		"useInspect()",
		"api.get(url)",
		"api.get(readsURL(slug, filter, { cursor: next, inspect }))",
		"levelOn(me, slug) === null",
	} {
		assert.Contains(t, text, needle)
	}
	assert.Contains(t, data, "withInspect(")
	assert.Contains(t, data, "`/api/admin/bundles/${enc(slug)}/reads?")
	// The screen is Memory's, and the shell knows it by the switcher's line alone.
	assert.Contains(t, all["ui/src/switcher.jsx"], "{ path: '/reads', label: 'Reads' }")
	assert.Contains(t, all["ui/src/shell.jsx"], "'/reads': ReadsScreen")
}

// TestTheEvalScreenAsksItsRoutesAlone: the Eval screen asks an administrator's line alone — the listing of the
// bases and a base's eval, under the slug and the filter — and nothing else: the reviewed set's own route, which
// answers a question's text, is never asked by name, no absolute address is in its sources and no door but the
// admin API's. The page reads the administrator's rule before its request — a member is told so and nothing is
// asked —, asks every read inspected while the switch is on (DESIGN.md, «Memory — Eval»), sends no write and
// starts no run, and its code names no field of a question. The addresses are the pure module's, so the page
// writes none itself.
func TestTheEvalScreenAsksItsRoutesAlone(t *testing.T) {
	all := sources(t, ".jsx")
	text := all["ui/src/eval.jsx"]
	require.NotEmpty(t, text)
	data := sources(t, ".js")["ui/src/eval-data.js"]
	require.NotEmpty(t, data)
	// The comments are prose and may name a route; the code alone is read.
	stripped := regexp.MustCompile(`(?m)//.*$`)
	for name, source := range map[string]string{"ui/src/eval.jsx": text, "ui/src/eval-data.js": data} {
		for _, part := range strings.Split(stripped.ReplaceAllString(source, ""), "/api/admin")[1:] {
			call := part
			if i := strings.IndexAny(call, "'`$\" \n"); i >= 0 {
				call = call[:i]
			}
			switch call {
			case "/bundles", "/bundles/":
			default:
				t.Errorf("%s asks %q", name, "/api/admin"+call)
			}
		}
		// No other door, no other screen's route and no other origin: the reviewed set's own listing carries a
		// question's text, and no run's figures come from anywhere but the base's eval.
		for _, forbidden := range []string{"/eval/cases", "/queries", "/journal", "/api/v1", "/mcp", "http://", "https://", "fetch("} {
			assert.NotContains(t, source, forbidden)
		}
		// The screen reads what stands: no write is sent and no run is started from the console.
		for _, write := range []string{"api.post(", "api.put(", "api.patch(", "api.delete("} {
			assert.NotContains(t, source, write)
		}
		// A question's text is neither on the page nor in its answer: the sources name no such field, comments
		// included.
		assert.NotContains(t, source, ".query")
	}
	for _, needle := range []string{
		"const admin = isAdmin(me)",
		"if (!admin) return",
		"useInspect()",
		"api.get(url)",
		"api.get(evalURL(slug, filter, { cursor: next, inspect }))",
		"levelOn(me, slug) === null",
	} {
		assert.Contains(t, text, needle)
	}
	assert.Contains(t, data, "withInspect(")
	assert.Contains(t, data, "`/api/admin/bundles/${enc(slug)}/eval?")
	// The screen is Memory's, and the shell knows it by the switcher's line alone.
	assert.Contains(t, all["ui/src/switcher.jsx"], "{ path: '/eval', label: 'Eval' }")
	assert.Contains(t, all["ui/src/shell.jsx"], "'/eval': EvalScreen")
}

// TestTheDuplicatesPageAsksItsRoutesAlone: Hygiene's page of duplicates asks one line alone — a base's pairs of near
// documents, under the slug — and nothing else: no other door, no other origin, no screen's write. The one write is
// the standing DELETE route of a concept, made by the curator's one spelling (requestOf of curator-data.js,
// imported and not copied): `superseded_by` is always on it and `expected_version` beside — the trash is never taken
// from the page, and no merge, no verify and no fix is asked. The addressed path is the shown document's, each
// segment encoded on its own — unencoded, a `#` in a key asked for another document with no parameter on it, which is
// the trash's request — and the deprecation carries the shown document's version. A page asked for by «More» under a
// read that a reload has left is taken by nobody: the page keeps the generation of its read, and a late answer would
// put back the pairs of the document just deprecated. The page reads the `lint` group at read before its
// request — another is told so and nothing is asked —, asks every read inspected while the switch is on
// (DESIGN.md, «Memory — Hygiene, the duplicates»), and its two sources name no title, no body and no content: identifiers and
// figures alone are on the page. Hygiene draws the page where the rest's second segment names it, and the
// switcher's count stands as it was. The addresses are the pure module's, so the page writes none itself.
func TestTheDuplicatesPageAsksItsRoutesAlone(t *testing.T) {
	all := sources(t, ".jsx")
	text := all["ui/src/hygiene-duplicates.jsx"]
	require.NotEmpty(t, text)
	data := sources(t, ".js")["ui/src/duplicates-data.js"]
	require.NotEmpty(t, data)
	curator := sources(t, ".js")["ui/src/curator-data.js"]
	require.NotEmpty(t, curator)
	// The comments are prose and may name a route; the code alone is read.
	stripped := regexp.MustCompile(`(?m)//.*$`)
	for name, source := range map[string]string{"ui/src/hygiene-duplicates.jsx": text, "ui/src/duplicates-data.js": data} {
		for _, part := range strings.Split(stripped.ReplaceAllString(source, ""), "/api/admin")[1:] {
			call := part
			if i := strings.IndexAny(call, "'`$\" \n"); i >= 0 {
				call = call[:i]
			}
			switch call {
			case "/bundles", "/bundles/":
			default:
				t.Errorf("%s asks %q", name, "/api/admin"+call)
			}
		}
		// No other door, no other origin, and no other screen's write: a merge, a verify and the safe fixes are not
		// the page's.
		for _, forbidden := range []string{"/merge/", "/verify/", "/lint/fix", "/api/v1", "/mcp", "http://", "https://", "fetch("} {
			assert.NotContains(t, source, forbidden)
		}
		// One write, the standing route's — a DELETE of a concept (api.del); no other method is sent from the page.
		for _, write := range []string{"api.post(", "api.put(", "api.patch(", "api.delete("} {
			assert.NotContains(t, source, write)
		}
		// Identifiers and figures alone are on the page: the sources name no field of a text, comments included.
		for _, field := range []string{".title", ".body", ".content"} {
			assert.NotContains(t, source, field)
		}
	}
	// The write is the curator's spelling, imported and not copied: requestOf of curator-data.js, whose deprecation
	// carries `superseded_by` — always present — and `expected_version`, and never a body.
	assert.Contains(t, data, "import { DUPLICATE, requestOf } from './curator-data.js'")
	assert.Contains(t, data, "requestOf(DUPLICATE, slug, doc.path, { keyOf, version: doc.version, keep: fileOf(doc.other) })")
	// The key is encoded as requestOf's own default encodes it — each segment on its own, over the file's address.
	assert.Contains(t, data, "const keyOf = (key) => encPath(fileOf(key))")
	assert.Contains(t, data, "const encPath = (p) => String(p).split('/').map(enc).join('/')")
	assert.Contains(t, curator, "q.set('superseded_by', String(replacement || '').trim())")
	assert.Contains(t, curator, "q.set('expected_version', String(version))")
	assert.Contains(t, text, "api.del(req.url)")
	for _, needle := range []string{
		"useInspect()",
		"api.get(url)",
		"readMore(api.get, duplicatesURL(slug, { cursor: next, inspect }), {",
		"current: () => read.current === mine",
		"read.current += 1",
		"mayUse(me, slug, 'write', 'memory')",
		"refused(me, slug, 'read', 'lint', 'the page of duplicates')",
		"browseTo(slug, doc.path)",
		"<Dialog",
		"autoFocus",
	} {
		assert.Contains(t, text, needle)
	}
	assert.Contains(t, data, "withInspect(")
	assert.Contains(t, data, "`/api/admin/bundles/${enc(slug)}/hygiene/duplicates?")
	// Hygiene draws the page where the rest's second segment names it, with one way in from the base's summary; the
	// page is no screen of its own.
	hygiene := all["ui/src/hygiene.jsx"]
	assert.Contains(t, hygiene, "if (rest.split('/')[1] === 'duplicates') return <HygieneDuplicates slug={name} me={me} />")
	assert.Contains(t, hygiene, "<Link to={`/hygiene/${enc(slug)}/duplicates`}>Duplicates</Link>")
	assert.NotContains(t, all["ui/src/switcher.jsx"], "duplicates")
}

// TestAWriteOfABaseIsAWriters: the Board and the reader write into a base by a
// writer's hand alone — the session's level and the grant's tool group are read
// before a request is made (access.js: mayUse at write), a card the session may
// not write is not draggable and has no menu, a reader's editor is not opened,
// and a base the session is not given is never asked (docs/roles.md).
func TestAWriteOfABaseIsAWriters(t *testing.T) {
	all := sources(t, ".jsx")
	board := all["ui/src/board.jsx"]
	for _, needle := range []string{
		"mayUse(me, slug, 'write', 'tasks')",
		"mayUse(me, card.bundle, 'write', 'tasks')",
		"draggable={writable}",
		"{writable && (",
		"{writers.length > 0 && (",
	} {
		assert.Contains(t, board, needle)
	}
	// No card of the board is dragged by a session that may not write in its
	// bundle: the attribute is bound to the rule, never named bare.
	assert.NotRegexp(t, regexp.MustCompile(`\sdraggable[\s>]`), board)
	reader := all["ui/src/browse.jsx"]
	for _, needle := range []string{
		"mayUse(me, slug, 'write', 'memory')",
		"levelOn(me, slug) !== null",
		"{may && (",
		"{may && one.data.version !== view.version && (",
		"{given && <Catalogue",
	} {
		assert.Contains(t, reader, needle)
	}
	// A base the session is not given is 404 at the server: no screen naming a
	// base asks it — each answers the line — and the console reads the session
	// again on a 404 as on a 403, so the rail follows a grant taken.
	assert.Contains(t, sources(t, ".js")["ui/src/api.js"], "(res.status === 403 || res.status === 404) && session")
	for _, name := range []string{"map.jsx", "replay.jsx", "browse.jsx", "board.jsx", "hygiene.jsx", "review.jsx", "files.jsx"} {
		assert.Contains(t, all["ui/src/"+name], "notGiven(")
	}
	// The screens that name a base in their address ask nothing of one the
	// session is not given; the Board's line stands on its read's answer.
	// The Review's route is of the group `lint`: a grant that names no such
	// group is not asked either (review-data.js: readableOf in the list, refused in
	// the bundle's screen) — and an administrator is read by the role, not by
	// the grant /me still carries: the list is every base.
	assert.Contains(t, all["ui/src/review.jsx"], "refused(me, name, 'read', 'lint', 'the review')")
	data := sources(t, ".js")["ui/src/review-data.js"]
	assert.Contains(t, data, "hasGroup(me, b.slug, 'lint')")
	// The list's read is keyed by a string: an array is new at every render, and
	// the list was read again without end — a lint of every bundle, each time.
	assert.Contains(t, data, ".map((b) => b.slug).join('\\n')")
	assert.NotContains(t, data, "readable.includes(")
	assert.Contains(t, data, "if (isAdmin(me) || mine.length === 0) return null")
	// The screen draws what the pure module answers and decodes no address of
	// its own: a slug that does not decode threw in a render and took the
	// console down.
	assert.Contains(t, all["ui/src/review.jsx"], "const name = slugOf(rest.split('/')[0])")
	assert.NotContains(t, all["ui/src/review.jsx"], "decodeURIComponent(")
	// The controls stay in the tree while a page is read: the figures of the
	// reasons and the two ways stand on the page answered last.
	assert.Contains(t, all["ui/src/review.jsx"], "<Reasons by={known.by_reason || {}}")
	assert.Contains(t, all["ui/src/review.jsx"], "(mine.at > 0 || (data || last)?.next_cursor) && (")
	for _, name := range []string{"map.jsx", "replay.jsx", "browse.jsx", "hygiene.jsx", "review.jsx", "files.jsx"} {
		assert.Contains(t, all["ui/src/"+name], "levelOn(me, ")
	}
}

// TestTheFilesScreenAsksItsRoutesAlone: the Files screen asks a base's files and its connections — the
// listing, the connections' listing, a connection's own line and its sync — and the list of the bases, and
// no other route; never a byte of a file, never the MCP door. The addresses stand in files-data.js: the
// screen writes none of its own. A secret is typed unseen in the one field, sent in a body and dropped
// with the answer: no address carries it, and a base the session is not given is never asked.
func TestTheFilesScreenAsksItsRoutesAlone(t *testing.T) {
	text := sources(t, ".jsx")["ui/src/files.jsx"]
	require.NotEmpty(t, text)
	data := sources(t, ".js")["ui/src/files-data.js"]
	require.NotEmpty(t, data)
	assert.Contains(t, text, "api.get(withInspect('/api/admin/bundles', inspect))")
	// Every address the screen names is the list of the bases — a comment may quote the two listings.
	for _, part := range strings.Split(text, "/api/admin")[1:] {
		call := part
		if i := strings.IndexAny(call, "'`$\" {\n"); i >= 0 {
			call = call[:i]
		}
		assert.True(t, call == "/bundles" || strings.HasPrefix(call, "/bundles/"), "the Files screen asks %q", "/api/admin"+call)
	}
	plain := regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(data, "")
	for _, needle := range []string{"assetsURL(", "connectionsURL(slug", "connectionURL(slug, row.id)", "syncURL(slug, row.id)"} {
		assert.Contains(t, text, needle)
	}
	assert.Contains(t, data, "`/api/admin/bundles/${enc(slug)}`")
	for _, suffix := range []string{"}/assets?${q}`", "}/connections`", "}/connections/${enc(id)}`", "}/sync`"} {
		assert.Contains(t, data, suffix)
	}
	// The page's own address under /admin (`filesTo`) is no address the page asks: files-data.test.mjs
	// holds the module free of the files door.
	for _, forbidden := range []string{"content=1", "/mcp", "?secret=", "secret=", "/api/v1/"} {
		assert.NotContains(t, plain, forbidden)
	}
	for _, forbidden := range []string{"content=1", "/mcp", "secret=", "localStorage", "sessionStorage"} {
		assert.NotContains(t, text, forbidden)
	}
	assert.Equal(t, 1, strings.Count(text, `type="password"`), "the one field a secret is typed into")
	assert.Equal(t, 1, strings.Count(text, `autoComplete="new-password"`))
	assert.Equal(t, 2, strings.Count(text, "setSecret('')"), "a secret is dropped with the answer, in the dialog that sent it")
	// A refused row's new secret goes by the module's body — the secret and the state active: without the
	// state the store keeps the row refused.
	assert.Contains(t, text, "newSecretBody(s.value)")
	assert.Contains(t, data, "({ secret: value, state: 'active' })")
	assert.Contains(t, text, "if (!isAdmin(me))")
	assert.Contains(t, text, "notGiven(")
	assert.Contains(t, text, "levelOn(me, name) === null")
}

// TestTheFilesScreenKeepsItsListCurrent: what a review found on the page, each held by its line — the
// document's link names the concept's key to browseTo alone, which makes the address of it once (twice, a key
// ending in `.md` reached another concept); a new secret's dialog closes on the row and stays on a refusal; a
// sync's row is read again, for the counts do not say where the pass left it; a read that was in flight while
// a write landed is dropped for a read again, never shown over the write; and the bases' read is asked
// inspected while the switch is on, as every read of the console — through inspect.js, the module of it.
func TestTheFilesScreenKeepsItsListCurrent(t *testing.T) {
	text := sources(t, ".jsx")["ui/src/files.jsx"]
	require.NotEmpty(t, text)
	code := regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(text, "")
	assert.Contains(t, code, "browseTo(slug, row.concept_path)")
	assert.NotContains(t, code, "browseTo(slug, addressOf(")
	assert.Regexp(t, `onChanged\(await api\.patch\(connectionURL\(slug, row\.id\), newSecretBody\(s\.value\)\)\)\s*onClose\(\)`, code)
	assert.Regexp(t, `if \(counts\) setSynced\(syncWords\(counts\)\)\s*onSynced\(row\.id\)`, code)
	assert.Contains(t, code, "onSynced={reread}")
	assert.Regexp(t, `const fresh = connectionsOf\(a\)\.find\(\(c\) => c\.id === id\)\s*if \(!fresh\) return`, code)
	assert.Contains(t, code, "if (writes.current !== asked) {")
	assert.Regexp(t, `const upsert = \(row\) => \{\s*writes\.current \+= 1`, code)
	assert.Regexp(t, `const remove = \(row\) => \{\s*writes\.current \+= 1`, code)
	assert.Contains(t, code, "api.get(withInspect('/api/admin/bundles', inspect))")
	assert.Regexp(t, `const inspect = useInspect\(\)`, code)
	assert.Regexp(t, `\}, \[revision, inspect\]\)`, code)
	assert.Contains(t, text, "import { withInspect } from './inspect.js'")
}

// TestEveryNameOfAccessIsImported: a source that uses a name of access.js imports it — or declares its own
// of that name. The build refuses nothing here: an undeclared name stays a global in the bundle, and the
// render that reaches it throws — the catalogue of a bundle read mayUse without importing it, an
// administrator's with it, and no test saw it until every screen was rendered by four sessions.
func TestEveryNameOfAccessIsImported(t *testing.T) {
	all := sources(t, ".jsx")
	exported := regexp.MustCompile(`(?m)^export (?:function|const) ([A-Za-z]+)\b`).FindAllStringSubmatch(sources(t, ".js")["ui/src/access.js"], -1)
	require.NotEmpty(t, exported)
	clause := regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*'./access.js'`)
	comment := regexp.MustCompile(`(?m)//.*$`)
	for name, text := range all {
		code := comment.ReplaceAllString(text, "")
		bound := map[string]bool{}
		for _, m := range clause.FindAllStringSubmatch(text, -1) {
			for part := range strings.SplitSeq(m[1], ",") {
				bound[strings.TrimSpace(part)] = true
			}
		}
		for _, m := range exported {
			own := regexp.MustCompile(`(?m)^(?:export )?(?:function|const|let)\s+` + m[1] + `\b`).MatchString(text)
			if own {
				continue
			}
			// A function is a call; a constant is its upper-case word alone — a lower-case
			// name of the prose (`given`, `holds`) is no use of it.
			use := `\b` + m[1] + `\b`
			if m[1] != strings.ToUpper(m[1]) {
				use = `\b` + m[1] + `\(`
			}
			if regexp.MustCompile(use).MatchString(code) {
				assert.True(t, bound[m[1]], name+" uses "+m[1]+" without importing it from access.js")
			}
		}
	}
}

// TestNoSourceShadowsAGlobal: a top-level function is its module's own name,
// so under a `function Map` every `new Map(…)` of the file builds the screen,
// not the collection — the map crashed on its first render until its screen
// took another name.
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
// of the playground named `Link` without importing it, and no test saw it
// until a screen linked to one.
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
// RUNTIME's, there; the entry, the graph's chunk and its worker's each begin
// with the whole notice.
func TestBundleCarriesItsLicences(t *testing.T) {
	names, err := fs.Glob(assets, "assets/*.js")
	require.NoError(t, err)
	require.NotEmpty(t, names)
	require.Contains(t, names, assetName(t, ".js"))
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			script := readAsset(t, name)
			end := strings.Index(script, "*/")
			require.Greater(t, end, 0, "the notice is a comment the script begins with")
			notice := script[:end]
			assert.True(t, strings.HasPrefix(script, "/*! @license "), "the notice stands at the top")
			for _, pkg := range []string{"gifenc", "react", "react-dom", "scheduler", "three"} {
				assert.Contains(t, notice, "@license "+pkg+" ")
			}
			assert.Contains(t, notice, "Permission is hereby granted, free of charge")
		})
	}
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

// TestEveryMemberCalledOnApiExists: a call `api.name(` in the sources names a
// member of the api object of api.js. The build refuses nothing here: the
// screen of a base called api.sessionChanged — a named export, and no member
// — inside a dialog's try, so the throw was caught after the dialog closed,
// the session was not read again and the news of the deletion never came; no
// gate saw it until every dialog of Bases was sent to a server.
func TestEveryMemberCalledOnApiExists(t *testing.T) {
	api := sources(t, ".js")["ui/src/api.js"]
	object := regexp.MustCompile(`(?s)export const api = \{(.*?)\n\}`).FindStringSubmatch(api)
	require.NotNil(t, object, "the api object of api.js")
	key := regexp.MustCompile(`^\s*([A-Za-z]+)\s*:`)
	members := map[string]bool{}
	for line := range strings.SplitSeq(object[1], "\n") {
		if m := key.FindStringSubmatch(line); m != nil {
			members[m[1]] = true
		}
	}
	require.NotEmpty(t, members)
	call := regexp.MustCompile(`\bapi\.([A-Za-z]+)\(`)
	comment := regexp.MustCompile(`(?m)//.*$`)
	for _, ext := range []string{".jsx", ".js"} {
		for name, text := range sources(t, ext) {
			if strings.HasSuffix(name, "/api.js") {
				continue
			}
			for _, m := range call.FindAllStringSubmatch(comment.ReplaceAllString(text, ""), -1) {
				assert.True(t, members[m[1]], name+" calls api."+m[1]+", which is no member of the api object of api.js")
			}
		}
	}
}
