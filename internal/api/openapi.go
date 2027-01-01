package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/bearer"
)

// The document of the two doors: docs/api/openapi.yaml, an OpenAPI document built
// from the table of routes and from the handlers' own types — the body and
// the answer of each operation are the Go types the handler decodes and
// writes, so the schema cannot drift from the code. A line of the table that
// carries an opDoc stands in the document under every door that mounts it:
// /api/v1 and /api/admin, a console line under /api/admin alone. Every line of
// the table carries one: a line without it fails the test that holds the
// document to the table (TestOpenAPIDocumentNamesEveryRouteOfTheAdminDoor,
// openapi_test.go), which names what is left out while any is.
// TestOpenAPIDocument builds it again and
// fails on a difference; `go test ./internal/api/ -run TestOpenAPIDocument
// -update-openapi` rewrites the file.

// openAPIRevision is the document's revision. Looked up at
// https://spec.openapis.org/ on 2026-12-07: 3.1.0 is listed there among the
// versions in force.
const openAPIRevision = "3.1.0"

// DocumentPath is the document in the repository, from a test's directory.
const documentPath = "../../docs/api/openapi.yaml"

// The document's own vocabulary: the key of a node's type, its one security
// scheme, the MIME type of every body, the type of a parameter or of a
// schema, and the two places a parameter has.
const (
	keyType        = "type"
	securityScheme = "bearerAuth"
	mimeJSON       = "application/json"
	typeString     = "string"
	typeInteger    = "integer"
	typeBoolean    = "boolean"
	keyContent     = "content"
	keySchema      = "schema"
	paramInPath    = "path"
	paramInQuery   = "query"
	paramInHeader  = "header"
)

// opDoc is what the document says of one operation of the table: its
// summary, the resource it is of (the document's tag), the query parameters
// the handler reads, the headers it requires, and the Go types of its body
// and its answer — nil for a body it has none. status is the answer's code:
// 200 unless the operation creates, then 201.
type opDoc struct {
	summary string
	kind    string
	query   []queryDoc
	header  []headerDoc
	body    reflect.Type
	answer  reflect.Type
	status  int
	// refuses is what the operation answers 400 for beside the common causes, or empty.
	refuses string
	// archive says the operation carries a bundle as an archive in gzip in place of JSON: a POST takes it
	// as its body and answers its counts as JSON, a GET takes no body and answers with it.
	archive bool
	// bytesDoc is set when the operation carries a file's bytes in place of JSON: a PUT takes them as its
	// body under the client's Content-Type, a GET answers them under the blob's type — application/octet-stream
	// in the document, whichever the blob's.
	bytesDoc string
	// multipartDoc is set when the operation takes a file's upload as a multipart body in place of JSON: a POST
	// takes it under multipart/form-data — the first part that names a file is the file.
	multipartDoc string
	// media is the media type of the bytes a line answers when it is not application/octet-stream: a provider's
	// verification echoes its challenge as text/plain. Empty is the default.
	media string
	// empty says the operation answers 200 with the body null — respond(w, nil, nil), a write whose answer
	// is its status alone; the document says so, and takes no answer type.
	empty bool
	// noContent says the operation answers 204 with no body beside its answer: a line whose answer depends on a
	// parameter and carries nothing when the parameter is absent.
	noContent bool
	// stood is a second status the answer is written under, with the same body: an operation that makes answers
	// status when it made and stood when the thing stood already (200 for a keep that stood, 201 for a new one).
	stood int
}

// queryDoc is one query parameter a handler reads. required says the handler
// refuses a request without the parameter: the document marks the parameter
// required only there.
type queryDoc struct {
	name, typ, description string
	required               bool
}

// headerDoc is one header an operation requires — the credential of a line a provider calls, which the handler
// reads as it came. The document names it required, under its description.
type headerDoc struct {
	name, description string
}

// openAPIDocument builds the document of the two doors: every line of the table that carries an opDoc, once
// under /api/v1 where the line is mounted there and once under /api/admin where it is mounted there. A line
// without one stands in no door's document.
func openAPIDocument(routes []route) (*yaml.Node, error) {
	paths := ymap()
	kinds := yseq()
	seen := map[string]bool{}
	for i := range routes {
		rt := &routes[i]
		if rt.doc == nil {
			continue
		}
		if !seen[rt.doc.kind] {
			seen[rt.doc.kind] = true
			kinds.Content = append(kinds.Content, ymap(nodePair{keyName, ystr(rt.doc.kind)}))
		}
		for _, door := range doorsOf(rt) {
			op, err := operation(rt, door)
			if err != nil {
				return nil, fmt.Errorf("%s %s%s: %w", rt.method, door, rt.pattern, err)
			}
			put(pathItem(paths, doorPath(door, rt.pattern)), strings.ToLower(rt.method), op)
		}
	}
	return ymap(
		nodePair{"openapi", ystr(openAPIRevision)},
		nodePair{"info", ymap(
			nodePair{keyTitle, ystr("capsa — the HTTP API: /api/v1 for automations, /api/admin for the administrator")},
			nodePair{keyVersion, ystr(aPIVersion)},
			nodePair{keyDescription, ystr(documentIntro)},
		)},
		nodePair{"security", yseq(ymap(nodePair{securityScheme, yseq()}))},
		nodePair{"tags", kinds},
		nodePair{"paths", paths},
		nodePair{"components", ymap(nodePair{"securitySchemes", ymap(
			nodePair{securityScheme, ymap(nodePair{keyType, ystr("http")}, nodePair{"scheme", ystr("bearer")})},
			nodePair{sessionScheme, ymap(nodePair{keyType, ystr("apiKey")}, nodePair{"in", ystr("cookie")}, nodePair{keyName, ystr(bearer.SessionCookie)})},
		)})},
	), nil
}

// doorsOf names the doors a documented line is mounted on, in the document's order: /api/v1, then /api/admin.
func doorsOf(rt *route) []string {
	var doors []string
	if rt.v1 {
		doors = append(doors, v1Prefix)
	}
	if rt.admin {
		doors = append(doors, prefix)
	}
	return doors
}

// doorPath is a route's pattern as a client writes it under a door: the door's prefix, a wildcard shown as
// one name.
func doorPath(door, pattern string) string {
	return door + strings.ReplaceAll(pattern, "{path...}", "{path}")
}

// documentIntro says what the API is, and what it has not.
const documentIntro = "The routes of /api/v1, each behind the least scope that fits it: read for a read, " +
	"write for a write. A token restricted to some bundles sees those alone: a foreign bundle answers 404 on every route, " +
	"like an unknown one. GET /api/v1 answers the routes the calling token may call. An error is {\"detail\": …}. " +
	"A provider's webhook is the exception: it carries no token — its credential is the signature under a connection's secret. " +
	"Not in v1: CORS (a bearer token has no place in a browser), rate limits beyond the login's, a token's webhook (the admin " +
	"API's alone), and the console's session cookie. A route marked planned is in this document and on no server yet. " +
	"The routes of /api/admin are here too, under that prefix, where their line carries a document: the administrator's door, " +
	"reached by a bearer token or by the cookie of the console's login. x-scope is the scope a bearer token is held to there — " +
	"admin on the installation's routes, the line's own read or write on the console's — and x-session-scope the scope a " +
	"session's cookie is held to: any where a session of every active account reaches the line and the handler asks the service " +
	"who may do what. A line of an owner of the base names it by x-owner: an owner or an administrator passes, a member below " +
	"owner is 403. The routes of the console and of the login that answer a loopback peer alone are in no client's document."

// operation is one operation of the document, from its line of the table and the door it stands under:
// its id, summary, tag and security; the parameters of its pattern and of
// its query; then — a planned line has no more — its body and its answers.
func operation(rt *route, door string) (*yaml.Node, error) {
	op := ymap(
		nodePair{"operationId", ystr(operationID(rt, door))},
		nodePair{"summary", ystr(rt.doc.summary)},
		nodePair{"tags", yseq(ystr(rt.doc.kind))},
	)
	put(op, "security", securityOf(rt, door))
	if door == v1Prefix {
		if rt.scope != "" {
			put(op, "x-scope", ystr(rt.scope))
		}
	} else {
		put(op, "x-scope", ystr(rt.bearerScope()))
		put(op, "x-session-scope", ystr(sessionScopeDoc(rt)))
		if rt.owners {
			put(op, "x-owner", ybool(true))
		}
	}
	if rt.planned {
		put(op, "x-planned", ystr("not on a server yet"))
	}
	if params := operationParameters(rt); len(params.Content) > 0 {
		put(op, "parameters", params)
	}
	if rt.planned {
		return op, nil
	}
	body, err := operationBody(rt)
	if err != nil {
		return nil, err
	}
	if body != nil {
		put(op, "requestBody", body)
	}
	responses, err := operationResponses(rt, door)
	if err != nil {
		return nil, err
	}
	put(op, "responses", responses)
	return op, nil
}

// sessionScheme is the document's security scheme of the console's login: the cookie its session is carried in,
// admitted on the admin API alone.
const sessionScheme = "sessionCookie"

// securityOf is the operation's security under a door: a line a provider calls carries no token — the root's
// bearerAuth does not apply to it, said by an empty list, the document's way out of a root security; a line
// of /api/v1 takes a bearer alone; a line of /api/admin takes a bearer token or the cookie of a session.
func securityOf(rt *route, door string) *yaml.Node {
	switch {
	case rt.open:
		return yseq()
	case door == v1Prefix:
		return yseq(ymap(nodePair{securityScheme, yseq()}))
	}
	return yseq(ymap(nodePair{securityScheme, yseq()}), ymap(nodePair{sessionScheme, yseq()}))
}

// sessionScopeDoc is what the document says of the scope a session's cookie is held to on a line of /api/admin:
// the scope's name, or `any` where a session of every active account reaches the line (route.sessionScope).
func sessionScopeDoc(rt *route) string {
	if scope := rt.sessionScope(); scope != "" {
		return scope
	}
	return "any"
}

// pathDoc is what the document says of a path parameter: a file's line says of its name and of its hash
// what they are there, the rest is the common text — a line that answers a row with a query beside its
// bytes (an asset's door) takes the concept's path, as any concept's line does.
func pathDoc(rt *route, name string) string {
	doc := rt.doc
	switch {
	case doc.bytesDoc == "" || doc.answer != nil && rt.method == http.MethodGet:
	case name == "path":
		return "the file's name under the bundle; the Document's path is it with its extension taken off"
	case name == "sha256":
		return "the stored file's SHA-256: 64 lower-case hex characters"
	}
	return paramDoc(name)
}

// operationParameters is the operation's parameters: the {names} of its
// pattern, then the query parameters its handler reads, then the headers it
// requires.
func operationParameters(rt *route) *yaml.Node {
	params := yseq()
	for _, name := range pathParams(rt.pattern) {
		params.Content = append(params.Content, parameter(name, paramInPath, pathParamType(name), pathDoc(rt, name), true))
	}
	for _, q := range rt.doc.query {
		params.Content = append(params.Content, parameter(q.name, paramInQuery, q.typ, q.description, q.required))
	}
	for _, h := range rt.doc.header {
		params.Content = append(params.Content, parameter(h.name, paramInHeader, typeString, h.description, true))
	}
	return params
}

// pathParamType is a path parameter's type in the document: an integer for
// an id or a version's number, a string for the rest.
func pathParamType(name string) string {
	if name == "id" || name == "n" {
		return typeInteger
	}
	return typeString
}

// operationBody is the operation's requestBody — the handler's type as a
// JSON Schema under application/json, the archive an import takes under
// application/gzip — and nil for a line with no body: an export answers
// the archive and takes none.
func operationBody(rt *route) (*yaml.Node, error) {
	if rt.doc.archive {
		if rt.method != http.MethodPost {
			return nil, nil
		}
		return requiredBinary(mimeGzip, importBodyDoc), nil
	}
	if rt.doc.multipartDoc != "" {
		if rt.method != http.MethodPost {
			return nil, nil
		}
		return requiredBinary(mimeMultipart, rt.doc.multipartDoc), nil
	}
	if rt.doc.bytesDoc != "" {
		if rt.method != http.MethodPut {
			return nil, nil
		}
		return requiredBinary(mimeOctetStream, rt.doc.bytesDoc), nil
	}
	if rt.doc.body == nil {
		return nil, nil
	}
	schema, err := schemaOf(rt.doc.body)
	if err != nil {
		return nil, err
	}
	return ymap(
		nodePair{"required", ybool(true)},
		nodePair{keyContent, ymap(nodePair{mimeJSON, ymap(nodePair{keySchema, schema})})},
	), nil
}

// emptyAnswerDoc ends the description of an answer whose body is null (opDoc.empty).
const emptyAnswerDoc = " — the body is null"

// noContentDoc is the description of an answer with no body (opDoc.noContent).
const noContentDoc = "No content: the operation answered and carries no body"

// stoodAnswerDoc ends the description of the answer under a line's second status (opDoc.stood).
const stoodAnswerDoc = " — it stood already: the same answer"

// operationResponses is the operation's answers: the line's status (200
// when it names none) with the answer's type as a JSON Schema, the same
// answer under a second status when the line declares one (opDoc.stood), a
// 204 with no body when it declares one (opDoc.noContent), and the default —
// the body of every error. An export alone answers the archive.
func operationResponses(rt *route, door string) (*yaml.Node, error) {
	if rt.doc.archive && rt.method == http.MethodGet {
		return binaryAnswer(rt, door), nil
	}
	if rt.doc.bytesDoc != "" && rt.method == http.MethodGet && rt.doc.answer == nil {
		media := rt.doc.media
		if media == "" {
			media = mimeOctetStream
		}
		return bytesAnswer(rt.doc.summary, media, rt.doc.bytesDoc, errorDescription(rt, door)), nil
	}
	if rt.doc.answer == nil && !rt.doc.empty {
		return nil, errors.New("the document needs the answer's type")
	}
	schema := (*yaml.Node)(nil)
	var err error
	if !rt.doc.empty {
		schema, err = schemaOf(rt.doc.answer)
		if err != nil {
			return nil, err
		}
	}
	summary := rt.doc.summary
	if rt.doc.empty {
		// The body of a write whose answer is its status alone: null, as respond writes a nil value.
		schema = ymap(nodePair{keyType, ystr("null")})
		summary += emptyAnswerDoc
	}
	status := rt.doc.status
	if status == 0 {
		status = 200
	}
	content := func() *yaml.Node {
		c := ymap(nodePair{mimeJSON, ymap(nodePair{keySchema, schema})})
		if rt.doc.bytesDoc != "" && rt.method == http.MethodGet {
			// A line whose answer depends on a query: the row as JSON, and the bytes beside it (an asset's door).
			c.Content = append(c.Content, ystr(mimeOctetStream), ymap(nodePair{keySchema, binarySchema(rt.doc.bytesDoc)}))
		}
		return c
	}
	answers := []nodePair{{strconv.Itoa(status), ymap(
		nodePair{keyDescription, ystr(summary)},
		nodePair{keyContent, content()},
	)}}
	if rt.doc.stood != 0 {
		// The same answer under the second status, under a node of its own.
		answers = append(answers, nodePair{strconv.Itoa(rt.doc.stood), ymap(
			nodePair{keyDescription, ystr(summary + stoodAnswerDoc)},
			nodePair{keyContent, content()},
		)})
	}
	if rt.doc.noContent {
		answers = append(answers, nodePair{"204", ymap(nodePair{keyDescription, ystr(noContentDoc)})})
	}
	responses := ymap(answers...)
	put(responses, "default", ymap(
		nodePair{keyDescription, ystr(errorDescription(rt, door))},
		nodePair{keyContent, ymap(nodePair{mimeJSON, ymap(nodePair{keySchema, errorSchema()})})},
	))
	return responses, nil
}

// requiredBinary is the requestBody of an import: an archive, required, under application/gzip.
func requiredBinary(media, doc string) *yaml.Node {
	schema := ymap(nodePair{keySchema, binarySchema(doc)})
	content := ymap(nodePair{media, schema})
	return ymap(nodePair{"required", ybool(true)}, nodePair{keyContent, content})
}

// binaryAnswer is the answer of an export: the archive under application/gzip, and the default — the body
// of every error.
func binaryAnswer(rt *route, door string) *yaml.Node {
	return bytesAnswer(rt.doc.summary, mimeGzip, exportBodyDoc, errorDescription(rt, door))
}

// bytesAnswer is an answer of bytes under a media type, with what the operation says of them, and the default
// — an export's archive, a stored file's bytes.
func bytesAnswer(summary, media, doc, refused string) *yaml.Node {
	schema := ymap(nodePair{keySchema, binarySchema(doc)})
	content := ymap(nodePair{media, schema})
	responses := ymap(nodePair{"200", ymap(
		nodePair{keyDescription, ystr(summary)},
		nodePair{keyContent, content},
	)})
	put(responses, "default", ymap(
		nodePair{keyDescription, ystr(refused)},
		nodePair{keyContent, ymap(nodePair{mimeJSON, ymap(nodePair{keySchema, errorSchema()})})},
	))
	return responses
}

// binarySchema is an archive in the document: a string of bytes, with what the operation says of it.
func binarySchema(doc string) *yaml.Node {
	return ymap(nodePair{keyType, ystr(typeString)}, nodePair{"format", ystr("binary")}, nodePair{"description", ystr(doc)})
}

// errorDescription is the document's line for an operation's errors: its own 400s stand among the common causes —
// and a line a provider calls has no token, no scope and no bundle: its refusals are the signature's and the body's.
// On /api/admin the credential is a session's cookie too, and an owner's line names the level it asks for.
func errorDescription(rt *route, door string) string {
	if rt.open {
		return "An error with {\"detail\": …}" + extra400(rt.doc) + "."
	}
	if door == prefix {
		owner := ""
		if rt.owners {
			owner = ", or a member below owner on a line of an owner of the base"
		}
		return "An error with {\"detail\": …}: 400 an invalid argument or body" + extra400(rt.doc) + ", 401 no credential, a token or a session that is inactive, ran out or stands outside the console's own origin, 403 a scope the caller lacks" + owner + ", a bundle its manifest makes read-only or a task another token's lease holds, 404 a bundle or a concept not there for this caller, outside a restriction alike, 409 a conflict (expected_version, a lease held, a version), 413 a body too large, 422 a malformed one."
	}
	return "An error with {\"detail\": …}: 400 an invalid argument or body" + extra400(rt.doc) + ", 401 no token or an inactive one, 403 a scope the token lacks, a bundle its manifest makes read-only or a task another token's lease holds, 404 a bundle or a concept not there for this token, outside its restriction alike, 409 a conflict (expected_version, a lease held, a version), 413 a body too large, 422 a malformed one."
}

// extra400 is what one operation answers 400 for beside an invalid argument, with its comma; empty for most.
func extra400(doc *opDoc) string {
	if doc.refuses == "" {
		return ""
	}
	return ", " + doc.refuses
}

// operationID is the operation's id in the document under a door: the method and the pattern, a path's
// wildcards dropped — post-bundles-slug-tasks-claim-next. Unique in the document, as the document takes one
// line a method and a pattern under a door: a line of /api/admin carries the door's name before the rest —
// admin-get-stats —, so a line both doors mount has two ids, and /search, a line of each, never meets itself.
func operationID(rt *route, door string) string {
	id := strings.ToLower(rt.method) + "-" + idChars.Replace(strings.TrimPrefix(rt.pattern, "/"))
	if door == prefix {
		return "admin-" + id
	}
	return id
}

// idChars drops from a pattern what an id cannot hold.
var idChars = strings.NewReplacer("/", "-", "{", "", "}", "", "...", "")

// paramDoc is what a path parameter is.
func paramDoc(name string) string {
	switch name {
	case "slug":
		return "the bundle's slug"
	case keyPath:
		return "the concept's path under the bundle"
	case "id":
		return "the id of what the route names"
	case "n":
		return "the version's number, from 1"
	}
	return name
}

// pathParams names the {parameters} of a pattern, in its order.
func pathParams(pattern string) []string {
	var names []string
	for part := range strings.SplitSeq(pattern, "/") {
		if name, ok := strings.CutPrefix(part, "{"); ok {
			name, _, _ = strings.Cut(name, "...")
			names = append(names, strings.TrimSuffix(name, "}"))
		}
	}
	return names
}

// parameter is the document's parameter: a path parameter and a header are
// required — a request without either names no thing; a query parameter is
// required only where the line's documentation says the handler refuses a
// request without it.
func parameter(name, in, typ, description string, required bool) *yaml.Node {
	return ymap(
		nodePair{keyName, ystr(name)}, nodePair{"in", ystr(in)}, nodePair{"required", ybool(required)},
		nodePair{keyDescription, ystr(description)}, nodePair{keySchema, ymap(nodePair{keyType, ystr(typ)})},
	)
}

// errorSchema is the body of every error: {"detail": …}.
func errorSchema() *yaml.Node {
	return ymap(nodePair{keyType, ystr("object")}, nodePair{"properties",
		ymap(nodePair{"detail", ymap(nodePair{keyType, ystr("string")})})})
}

// schemaOf is the JSON Schema of a handler's type, as the document's node:
// the properties and their types are the code's, with the comment above a
// field as its description; the validation-only keys are dropped — the
// `required` list and the closed `additionalProperties` (a body's unknown
// field is ignored, as the decoder reads it), the rule of the MCP server's
// output schemas.
func schemaOf(t reflect.Type) (*yaml.Node, error) {
	s, err := schemaType(t)
	if err != nil {
		return nil, err
	}
	slim(s)
	data, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("the schema of %s as JSON: %w", t, err)
	}
	return jsonNode(data)
}

// schemaType derives the schema of a handler's type as the document reads
// it: the deriver's reading, with the rule for a raw JSON message.
func schemaType(t reflect.Type) (*jsonschema.Schema, error) {
	s, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: rawIsAnyJSON})
	if err != nil {
		return nil, fmt.Errorf("the schema of %s: %w", t, err)
	}
	return s, nil
}

// rawIsAnyJSON is the deriver's rule for a raw JSON message: the type says
// a byte array, the wire carries whatever JSON it holds (a bundle's settings
// are an object) — so any JSON is the schema, and nothing narrower.
var rawIsAnyJSON = map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[json.RawMessage](): {}}

// slim drops the validation-only keys of a derived schema, recursively, and
// the revision's own $schema: a document in OpenAPI 3.1 carries it once.
func slim(s *jsonschema.Schema) {
	s.Required, s.AdditionalProperties, s.Schema = nil, nil, ""
	for _, child := range s.Properties {
		slim(child)
	}
	for _, group := range [][]*jsonschema.Schema{s.PrefixItems, s.ItemsArray, s.AnyOf, s.OneOf, s.AllOf} {
		for _, child := range group {
			slim(child)
		}
	}
	if s.Items != nil {
		slim(s.Items)
	}
}

// jsonNode reads one JSON document as a YAML node, keeping the order of its
// keys: a schema's type, its properties, its items.
func jsonNode(data []byte) (*yaml.Node, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	n, err := jsonValue(dec)
	if err != nil {
		return nil, fmt.Errorf("a schema as a YAML node: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON document")
	}
	return n, nil
}

func jsonValue(dec *json.Decoder) (*yaml.Node, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("a JSON token: %w", err)
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			return jsonObject(dec)
		}
		return jsonArray(dec)
	case string:
		return ystr(t), nil
	case json.Number:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: t.String()}, nil
	case bool:
		return ybool(t), nil
	default: // null
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
}

// jsonObject reads an object's members up to its closing brace: the keys in
// their order.
func jsonObject(dec *json.Decoder) (*yaml.Node, error) {
	m := ymap()
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("a JSON key: %w", err)
		}
		v, err := jsonValue(dec)
		if err != nil {
			return nil, fmt.Errorf("a JSON value: %w", err)
		}
		m.Content = append(m.Content, ystr(key.(string)), v)
	}
	if _, err := dec.Token(); err != nil { // }
		return nil, fmt.Errorf("closing a JSON object: %w", err)
	}
	return m, nil
}

// jsonArray reads an array's items up to its closing bracket.
func jsonArray(dec *json.Decoder) (*yaml.Node, error) {
	s := yseq()
	for dec.More() {
		v, err := jsonValue(dec)
		if err != nil {
			return nil, fmt.Errorf("a JSON value: %w", err)
		}
		s.Content = append(s.Content, v)
	}
	if _, err := dec.Token(); err != nil { // ]
		return nil, fmt.Errorf("closing a JSON array: %w", err)
	}
	return s, nil
}

// The YAML nodes the document is built of.

type nodePair struct {
	key string
	val *yaml.Node
}

func ymap(pairs ...nodePair) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode}
	for _, p := range pairs {
		m.Content = append(m.Content, ystr(p.key), p.val)
	}
	return m
}

// pathItem is a path's node in the document — its operations by method — made when the path is first
// met. A path with two methods keeps both: put alone would give the second the first's place.
func pathItem(paths *yaml.Node, path string) *yaml.Node {
	for i := 0; i+1 < len(paths.Content); i += 2 {
		if paths.Content[i].Value == path {
			return paths.Content[i+1]
		}
	}
	item := ymap()
	paths.Content = append(paths.Content, ystr(path), item)
	return item
}

func put(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, ystr(key), val)
}

func yseq(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Content: items}
}

// ystr is a string; a long one, or one with a quote in it, is written as a
// block scalar, which needs no escaping.
func ystr(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if len(s) > 80 || strings.ContainsAny(s, "'\n") {
		n.Style = yaml.FoldedStyle
	}
	return n
}

func ybool(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
}

// marshalDocument is the document as the file holds it.
func marshalDocument(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, fmt.Errorf("encoding the document: %w", err)
	}
	return buf.Bytes(), enc.Close()
}
