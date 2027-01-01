package api

import (
	"bytes"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/store"
)

// updateOpenAPI rewrites docs/api/openapi.yaml from the table and the
// handlers' types: `go test ./internal/api/ -run TestOpenAPIDocument
// -update-openapi`. A change to a body, an answer or a route without it is
// a red test.
var updateOpenAPI = flag.Bool("update-openapi", false, "rewrite the OpenAPI document of /api/v1")

// TestOpenAPIDocument builds the document of /api/v1 from the table of
// routes and the handlers' own types, and fails when the file in the
// repository says anything else: a path, a method, a scope, a parameter or
// a schema.
func TestOpenAPIDocument(t *testing.T) {
	doc, err := openAPIDocument((&Handler{}).routes())
	require.NoError(t, err)
	got, err := marshalDocument(doc)
	require.NoError(t, err)
	if *updateOpenAPI {
		require.NoError(t, os.WriteFile(documentPath, got, 0o644))
		return
	}
	stored, err := os.ReadFile(documentPath)
	require.NoError(t, err)
	if !bytes.Equal(stored, got) {
		as, bs := strings.Split(string(stored), "\n"), strings.Split(string(got), "\n")
		line := "the documents differ in length"
		for i := 0; i < len(as) && i < len(bs); i++ {
			if as[i] != bs[i] {
				line = "line " + strconv.Itoa(i+1) + "\n- " + as[i] + "\n+ " + bs[i]
				break
			}
		}
		t.Fatalf("docs/api/openapi.yaml and the code disagree (%s); run the test with -update-openapi and read the diff", line)
	}
}

// A path with four methods keeps all in the document: a concept is read,
// stored, edited and deprecated at one path.
func TestOpenAPIDocumentKeepsEveryMethodOfAPath(t *testing.T) {
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	path, _ := doc["paths"].(map[string]any)["/api/v1/bundles/{slug}/concepts/{path}"].(map[string]any)
	require.NotNil(t, path)
	for _, method := range []string{"get", "put", "patch", "delete"} {
		require.NotNil(t, path[method], method)
	}
	names := map[string]bool{}
	for _, p := range path["delete"].(map[string]any)["parameters"].([]any) {
		names[p.(map[string]any)["name"].(string)] = true
	}
	for _, name := range []string{"slug", "path", "superseded_by", "expected_version"} {
		require.True(t, names[name], "the deprecation's parameter %q is in the document", name)
	}
}

// A query parameter named path is required in the document only where the
// handler refuses a request without it. The reads' listing answers without
// one — absent is every document — and the document said required there;
// the mark, the card's editor and the journal refuse the request and stay
// required.
func TestOpenAPIDocumentsAQueryPathAsItsHandlerReadsIt(t *testing.T) {
	svc, h, _ := adminAPI(t)
	// Every scope the doors ask: the console's lines behind the admin scope,
	// /api/v1's behind the line's own.
	every, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "every",
		[]string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", every, `{"slug":"ops","title":"Ops"}`).status)

	// The status each line answers a request without the parameter: a 400
	// marks it required, anything else leaves it optional. A line added to
	// the table with a query path asks for its row here.
	answers := map[string]int{
		"GET /api/admin/bundles/{slug}/reads":          http.StatusOK,
		"DELETE /api/admin/bundles/{slug}/review/seen": http.StatusBadRequest,
		"GET /api/admin/bundles/{slug}/tasks/edit":     http.StatusBadRequest,
		"GET /api/admin/bundles/{slug}/tasks/notes":    http.StatusBadRequest,
		"GET /api/v1/bundles/{slug}/tasks/notes":       http.StatusBadRequest,
	}

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	seen := map[string]bool{}
	for key, path := range doc["paths"].(map[string]any) {
		for method, op := range path.(map[string]any) {
			params, ok := op.(map[string]any)["parameters"].([]any)
			if !ok {
				continue
			}
			for _, p := range params {
				param, ok := p.(map[string]any)
				if !ok || param["name"] != keyPath || param["in"] != paramInQuery {
					continue
				}
				id := strings.ToUpper(method) + " " + key
				seen[id] = true
				want, known := answers[id]
				require.True(t, known, "%s: a query path needs its row in answers — what the handler replies to a request without it", id)
				url := strings.ReplaceAll(key, "{slug}", slugOps)
				got := call(t, h, strings.ToUpper(method), url, every, "").status
				require.Equal(t, want, got, "%s: the handler's answer to a request without the parameter", id)
				assert.Equal(t, want == http.StatusBadRequest, param["required"], id)
			}
		}
	}
	require.Len(t, seen, len(answers), "every row of answers is a query path in the document")
}

// A bundle goes in as an archive and comes out as one, and the document says
// which way: an import takes application/gzip and answers its counts as
// JSON; an export takes no body and answers application/gzip.
func TestOpenAPIDocumentNamesTheArchiveOfABundle(t *testing.T) {
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	paths := doc["paths"].(map[string]any)
	imp, _ := paths["/api/v1/bundles/{slug}/import"].(map[string]any)["post"].(map[string]any)
	exp, _ := paths["/api/v1/bundles/{slug}/export"].(map[string]any)["get"].(map[string]any)
	require.NotNil(t, imp, "the import is in the document")
	require.NotNil(t, exp, "the export is in the document")

	body, ok := imp["requestBody"].(map[string]any)
	require.True(t, ok, "an import takes the archive as its body")
	required, _ := body["required"].(bool)
	require.True(t, required)
	require.Contains(t, body["content"], mimeGzip)
	require.NotContains(t, body["content"], mimeJSON)

	content := imp["responses"].(map[string]any)["200"].(map[string]any)["content"]
	require.Contains(t, content, mimeJSON, "an import answers its counts as JSON")
	require.NotContains(t, content, mimeGzip, "the archive is the export's answer, never the import's")
	schema := content.(map[string]any)[mimeJSON].(map[string]any)["schema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	for _, name := range []string{"concepts", "created", "complete"} {
		require.Contains(t, properties, name, "the answer is the import's counts")
	}

	require.NotContains(t, exp, "requestBody", "an export takes no body")
	content = exp["responses"].(map[string]any)["200"].(map[string]any)["content"]
	require.Contains(t, content, mimeGzip, "an export answers the archive")
	require.NotContains(t, content, mimeJSON)
}

// A delete answers 204 with no body when it puts a concept in the trash, and
// the concept when it deprecates it: the document declares both answers.
func TestOpenAPIDocumentNamesTheEmptyAnswerOfADelete(t *testing.T) {
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	path, _ := doc["paths"].(map[string]any)["/api/v1/bundles/{slug}/concepts/{path}"].(map[string]any)
	del, _ := path["delete"].(map[string]any)
	require.NotNil(t, del)
	responses, _ := del["responses"].(map[string]any)
	empty, ok := responses["204"].(map[string]any)
	require.True(t, ok, "the trash's answer is declared")
	assert.NotContains(t, empty, "content", "and carries no body")
	kept, ok := responses["200"].(map[string]any)
	require.True(t, ok, "the deprecation's answer is declared")
	assert.Contains(t, kept, "content", "and carries the concept")
}

// An asset's door answers its row as JSON and, with content=1, its bytes: the document declares the two
// under one status, and its path is the concept's — not a file's name, which the Document's put takes alone.
func TestOpenAPIDocumentNamesTheBytesBesideTheRow(t *testing.T) {
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	paths := doc["paths"].(map[string]any)
	asset, _ := paths["/api/v1/bundles/{slug}/assets/{path}"].(map[string]any)["get"].(map[string]any)
	require.NotNil(t, asset, "the asset's door is in the document")
	content := asset["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	require.Contains(t, content, mimeJSON, "the row")
	require.Contains(t, content, mimeOctetStream, "the bytes beside it")
	for _, p := range asset["parameters"].([]any) {
		if param := p.(map[string]any); param["name"] == "path" {
			assert.Contains(t, param["description"], "the concept's path")
		}
	}
	file, _ := paths["/api/v1/bundles/{slug}/files/{sha256}"].(map[string]any)["get"].(map[string]any)
	content = file["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	assert.Contains(t, content, mimeOctetStream, "a stored file answers bytes alone")
	assert.NotContains(t, content, mimeJSON)
}

// TestRouteTable pins the table against the two APIs: every line is under
// /api/admin; a line of /api/v1 carries the least scope that fits it —
// read for a read, write for a write — and a document with an answer; a
// line of the console alone carries that scope too and is on /api/v1 never;
// a planned line is mounted nowhere; the operation ids are unique.
func TestRouteTable(t *testing.T) {
	routes := (&Handler{}).routes()
	mux := http.NewServeMux()
	NewHandler(nil).Register(mux)
	mounted := func(method, prefix, pattern string) string {
		_, got := mux.Handler(httptest.NewRequest(method, prefix+strings.ReplaceAll(pattern, "{path...}", "x"), http.NoBody))
		return got
	}
	ids := map[string]bool{}
	v1 := 0
	for _, rt := range routes {
		if rt.planned {
			require.Empty(t, mounted(rt.method, v1Prefix, rt.pattern), "a planned line is on no server: %s %s", rt.method, rt.pattern)
			require.Empty(t, mounted(rt.method, prefix, rt.pattern), "a planned line is on no server: %s %s", rt.method, rt.pattern)
			continue
		}
		if rt.admin {
			require.Equal(t, rt.method+" "+prefix+rt.pattern, mounted(rt.method, prefix, rt.pattern))
		}
		if !rt.v1 {
			if rt.console {
				want := store.ScopeWrite
				// An owner's line, and the journal, stand behind read for every method: who the caller is on the
				// base is asked by the door owning, naming the level — never by the scope.
				if rt.method == http.MethodGet || rt.adminBearer {
					want = store.ScopeRead
				}
				require.Equal(t, want, rt.scope, "%s %s: the least scope that fits the console's line", rt.method, rt.pattern)
				// /search is the one pattern two lines share: the other is /api/v1's own.
				if shared := rt.method + " " + rt.pattern; shared != "GET /search" {
					require.Empty(t, mounted(rt.method, v1Prefix, rt.pattern), "a line of the console is on /api/v1 never: %s", shared)
				}
			}
			continue
		}
		v1++
		require.Equal(t, rt.method+" "+v1Prefix+rt.pattern, mounted(rt.method, v1Prefix, rt.pattern))
		want := store.ScopeWrite
		if rt.method == http.MethodGet {
			want = store.ScopeRead
		}
		if rt.open {
			want = "" // a line a provider calls stands behind no scope: the signature is the credential
		}
		require.Equal(t, want, rt.scope, "%s %s: the least scope that fits it", rt.method, rt.pattern)
		require.NotNil(t, rt.doc, "%s %s: the document of the line", rt.method, rt.pattern)
		// An export answers an archive and a file by its hash answers bytes: the document names the media type,
		// and no Go type stands behind it.
		isBytes := (rt.doc.archive || rt.doc.bytesDoc != "") && rt.method == http.MethodGet
		if !isBytes {
			require.NotNil(t, rt.doc.answer, "%s %s: the document needs the answer's type", rt.method, rt.pattern)
		}
		require.NotEmpty(t, rt.doc.summary, "%s %s", rt.method, rt.pattern)
		id := operationID(&rt, v1Prefix)
		require.False(t, ids[id], "the operation id %q is taken twice", id)
		ids[id] = true
	}
	// 41 is the tree's count: every line of /api/v1, among them the trash's listing on both doors, the
	// upload of a file as an asset, the asset's read door, the page of duplicates and Dropbox's webhook —
	// the two open lines, and the receipt of a task.
	require.Equal(t, 41, v1, "the lines of /api/v1")
	require.Len(t, ids, 41, "an operation id a line")
}

// A reason a line of the table carries no opDoc is a const here — why the document leaves it out and docs/api.md
// names it — and undocumentedLines gives it to the line. None stands: every line carries its document, a console
// line of a plugin's included (OnConsole takes a Doc, routes_seam.go).

// undocumentedLines names every line of the table that carries no opDoc, with why the document leaves it out.
// Each is named in docs/api.md under /api/admin by its method and path: a line without a document that is not
// named here fails TestOpenAPIDocumentNamesEveryRouteOfTheAdminDoor, and so does a name of a line the table
// has not. Empty while the table carries a document on every line — a line to come without one is named here
// with its reason, and on the page, before the test is green again.
var undocumentedLines = map[string]string{}

// DocumentPagePath is the page of the API in the repository, from a test's directory.
const DocumentPagePath = "../../docs/api.md"

// TestOpenAPIDocumentNamesEveryRouteOfTheAdminDoor holds the document to both doors: a line with an opDoc is an
// operation under every door that mounts it; a line without one is named in undocumentedLines and in docs/api.md
// by its method and its path under /api/admin — none stands today, and the list's shape holds for a line to
// come; the document holds no operation the table has not; the operation
// ids are unique; and the routes that answer a loopback peer alone — the login's three, the console, the root
// and the metrics — are in no client's document.
func TestOpenAPIDocumentNamesEveryRouteOfTheAdminDoor(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	operations := map[string]bool{}
	ids := map[string]bool{}
	for path, item := range doc.Paths {
		for method, op := range item {
			operations[strings.ToUpper(method)+" "+path] = true
			require.NotEmpty(t, op.OperationID, "%s %s: an operation id", method, path)
			require.False(t, ids[op.OperationID], "the operation id %q is taken twice", op.OperationID)
			ids[op.OperationID] = true
		}
	}
	page, err := os.ReadFile(DocumentPagePath)
	require.NoError(t, err)
	lines, expected := map[string]bool{}, map[string]bool{}
	for _, rt := range (&Handler{}).routes() {
		lines[rt.method+" "+rt.pattern] = true
		if rt.planned {
			continue
		}
		if rt.doc != nil {
			for _, door := range doorsOf(&rt) {
				expected[rt.method+" "+doorPath(door, rt.pattern)] = true
			}
			continue
		}
		require.Contains(t, undocumentedLines, rt.method+" "+rt.pattern, "%s %s: a line without a document is named in the test, with why", rt.method, rt.pattern)
		require.False(t, rt.v1, "%s %s: a line of /api/v1 carries a document", rt.method, rt.pattern)
		require.Contains(t, string(page), rt.method+" "+doorPath(prefix, rt.pattern), "docs/api.md names %s under the admin door", rt.method+" "+rt.pattern)
	}
	for key := range undocumentedLines {
		require.True(t, lines[key], "undocumentedLines names a line the table has not: %s", key)
	}
	require.Equal(t, expected, operations, "the document holds an operation a documented line mounts, and no other")
	for _, rt := range bearer.LoopbackRoutes() {
		require.NotContains(t, doc.Paths, rt.Pattern, "a route that answers a loopback peer alone is in no client's document")
	}
}

// mustDocument is the document as the table builds it.
func mustDocument(t *testing.T) []byte {
	t.Helper()
	doc, err := openAPIDocument((&Handler{}).routes())
	require.NoError(t, err)
	out, err := marshalDocument(doc)
	require.NoError(t, err)
	return out
}
