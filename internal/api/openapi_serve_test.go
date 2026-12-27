package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// signedIn is the session's token of a console user, as the browser holds it in the cookie.
func signedIn(t *testing.T, svc *service.Service, h http.Handler) string {
	t.Helper()
	add(t, svc, userAlice)
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	return sessionCookie(t, rec).Value
}

// treeOf reads JSON keeping its numbers as written.
func treeOf(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	require.NoError(t, dec.Decode(&tree))
	return tree
}

// TestOpenAPIServed: the document answers at its two paths. An anonymous caller has 401 on both; a
// session of the console — from loopback, from the console's own origin — and a bearer of any
// scope have 200. The YAML is the committed document, byte for byte, and the JSON is the same tree.
func TestOpenAPIServed(t *testing.T) {
	svc, h, _ := adminAPI(t)
	session := signedIn(t, svc, h)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)

	for _, served := range []struct{ path, contentType string }{{OpenAPIYAMLPath, mimeYAML}, {OpenAPIJSONPath, mimeJSON}} {
		// Fail closed: no credentials is 401, and a session is nobody's from another site.
		assert.Equal(t, http.StatusUnauthorized, get(t, h, from(t, http.MethodGet, served.path, "")).status, "%s: no token", served.path)
		assert.Equal(t, http.StatusForbidden, get(t, h, carrying(from(t, http.MethodGet, served.path, "", headerSecFetchSite, "same-site"), session)).status,
			"%s: a session from another site", served.path)
		assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, served.path, "not-a-token", "").status, "%s: an unknown token", served.path)

		// A session: loopback and the same origin, as the console's files are admitted.
		rec := write(h, carrying(from(t, http.MethodGet, served.path, ""), session))
		require.Equal(t, http.StatusOK, rec.Code, "%s: a session", served.path)
		assert.Equal(t, served.contentType, rec.Header().Get("Content-Type"))
		// A bearer of any scope reads it: the interface holds no data of a base.
		for _, tok := range []struct{ name, plaintext string }{{"reader", reader}, {"writer", writer}} {
			r := call(t, h, http.MethodGet, served.path, tok.plaintext, "")
			require.Equal(t, http.StatusOK, r.status, "%s: a %s's token", served.path, tok.name)
			assert.Equal(t, rec.Body.String(), r.raw, "%s: the same document to every caller", served.path)
		}
	}

	// The YAML served is the file in the repository — what TestOpenAPIDocument writes.
	rec := write(h, carrying(from(t, http.MethodGet, OpenAPIYAMLPath, ""), session))
	require.Equal(t, http.StatusOK, rec.Code)
	committed, err := os.ReadFile(DocumentPath)
	require.NoError(t, err)
	require.Equal(t, string(committed), rec.Body.String(), "the served document is the committed one")

	// The JSON parses, is 3.1.0, and is the YAML's tree: every path, every operation, every schema.
	rec = write(h, carrying(from(t, http.MethodGet, OpenAPIJSONPath, ""), session))
	require.Equal(t, http.StatusOK, rec.Code)
	asJSON, ok := treeOf(t, rec.Body.Bytes()).(map[string]any)
	require.True(t, ok, "the document is a JSON object")
	assert.Equal(t, openAPIRevision, asJSON["openapi"])
	var asYAML any
	require.NoError(t, yaml.Unmarshal(committed, &asYAML))
	back, err := json.Marshal(asYAML)
	require.NoError(t, err)
	assert.Equal(t, asJSON, treeOf(t, back), "the JSON is the YAML's tree")
	paths, ok := asJSON["paths"].(map[string]any)
	require.True(t, ok)
	assert.NotEmpty(t, paths)
	for path := range paths {
		assert.True(t, strings.HasPrefix(path, V1Prefix+"/") || strings.HasPrefix(path, Prefix+"/"), path)
	}
}

// TestOpenAPIServedNamesItselfInTheIndex: the index names the two paths, to every token.
func TestOpenAPIServedNamesItselfInTheIndex(t *testing.T) {
	f := newV1Fix(t)
	for _, tok := range []string{f.full, f.reader} {
		r := call(t, f.h, "GET", V1Prefix, tok, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, []any{OpenAPIYAMLPath, OpenAPIJSONPath}, r.obj()["document"])
	}
}

// A session from outside is refused on the document's paths as on the console's files: 403 from
// another origin, 401 from a peer outside loopback that names the console's own; and the other
// methods are the mux's own 405 — before any gate runs.
func TestOpenAPIServedKeepsTheGatesOfTheConsole(t *testing.T) {
	svc, h, admin := adminAPI(t)
	session := signedIn(t, svc, h)
	for _, path := range []string{OpenAPIYAMLPath, OpenAPIJSONPath} {
		// httptest's own peer and host are not loopback's, and its request names no site.
		outside := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		outside.AddCookie(&http.Cookie{Name: bearer.SessionCookie, Value: session})
		assert.Equal(t, http.StatusForbidden, write(h, outside).Code, "%s: a session from outside the console's origin", path)
		outside.Header.Set(headerSecFetchSite, "same-origin")
		assert.Equal(t, http.StatusUnauthorized, write(h, outside).Code, "%s: a session from a peer outside loopback", path)

		r := call(t, h, http.MethodPost, path, admin, "")
		assert.Equal(t, http.StatusMethodNotAllowed, r.status, "%s: GET alone", path)
	}
}

// TestDocumentJSON: a document's node is JSON — its keys in their order, every scalar as its tag
// says — and a node that is not JSON's is an error, never a guess. Unit: no server.
func TestDocumentJSON(t *testing.T) {
	doc := ymap(
		nodePair{"openapi", ystr(openAPIRevision)},
		nodePair{"required", ybool(true)},
		nodePair{"gone", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}},
		nodePair{"ratio", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: "1.5"}},
		nodePair{"list", yseq(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: "200"}, ystr("a \"quote\""))},
	)
	got, err := documentJSON(doc)
	require.NoError(t, err)
	assert.Equal(t, `{"openapi":"3.1.0","required":true,"gone":null,"ratio":1.5,"list":[200,"a \"quote\""]}`, string(got))

	for name, node := range map[string]*yaml.Node{
		"an alias":         {Kind: yaml.AliasNode},
		"a list for a key": {Kind: yaml.MappingNode, Content: []*yaml.Node{yseq(), ystr("a")}},
		"another tag":      yseq(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!timestamp", Value: "2026-12-11"}),
		"not a number":     yseq(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: "one"}),
	} {
		_, err := documentJSON(node)
		assert.Error(t, err, name)
	}
}
