package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/bearer"
	"go.yaml.in/yaml/v3"
)

// The document of /api/v1, served. TestOpenAPIDocument writes it into the repository; the server
// answers the same tree at run time — as the file's bytes, and as JSON, which OpenAPI 3.1 is a
// subset of. The interface's description holds no data of a base: any active token reads it,
// and a session of the console. The two paths are files behind the gate, not lines of the table
// (routes): they are mounted apart from it, so the document does not describe itself and a
// change here regenerates nothing.
const (
	openAPIYAMLPath = "/api/openapi.yaml"
	openAPIJSONPath = "/api/openapi.json"

	mimeYAML = "application/yaml"
)

// registerOpenAPI mounts the document's two paths. The gate is the console's own (WrapAdminAs with
// no scope): a bearer of any active token, a session's cookie from the console's origin and from
// loopback alone, as its files are admitted; an anonymous caller has 401. Not LoopbackOnly: the
// paths are a bearer's too, wherever an automation runs.
func (h *Handler) registerOpenAPI(mux *http.ServeMux) {
	mux.Handle("GET "+openAPIYAMLPath, h.wrapped(bearer.WrapAdminAs(h.svc.Tokens(), h.svc.Console(), "", "", h.servesOpenAPI(marshalDocument, mimeYAML), h.log())))
	mux.Handle("GET "+openAPIJSONPath, h.wrapped(bearer.WrapAdminAs(h.svc.Tokens(), h.svc.Console(), "", "", h.servesOpenAPI(documentJSON, mimeJSON), h.log())))
}

// servesOpenAPI is one of the two paths: the document built again at the request — no file is
// read and no copy is kept, so what is served is what the code says — written by encode.
func (h *Handler) servesOpenAPI(encode func(*yaml.Node) ([]byte, error), contentType string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		doc, err := openAPIDocument(h.routes())
		var body []byte
		if err == nil {
			body, err = encode(doc)
		}
		if err != nil {
			respond(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	})
}

// documentJSON is the document as JSON: the same tree, a mapping in the order of its keys.
// Nothing is translated — only written in the other syntax.
func documentJSON(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeJSONNode(&buf, n); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSONNode(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, child := range n.Content {
			if err := writeJSONNode(buf, child); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		buf.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Tag != "!!str" {
				return errors.New("a JSON object's key is a string alone")
			}
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSONScalar(buf, n.Content[i]); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeJSONNode(buf, n.Content[i+1]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case yaml.SequenceNode:
		buf.WriteByte('[')
		for i, child := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSONNode(buf, child); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case yaml.ScalarNode:
		return writeJSONScalar(buf, n)
	default:
		return errors.New("a node of another kind is not JSON's")
	}
	return nil
}

// writeJSONScalar writes a scalar as JSON: a string as encoding/json quotes it, a boolean and
// null as they are, a number as it is written.
func writeJSONScalar(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Tag {
	case "!!str":
		quoted, err := json.Marshal(n.Value)
		if err != nil {
			return fmt.Errorf("a string as JSON quotes it: %w", err)
		}
		buf.Write(quoted)
	case "!!bool":
		buf.WriteString(strconv.FormatBool(n.Value == "true"))
	case "!!int", "!!float":
		if _, err := strconv.ParseFloat(n.Value, 64); err != nil {
			return fmt.Errorf("a number that is not JSON's: %q", n.Value)
		}
		buf.WriteString(n.Value)
	case "!!null":
		buf.WriteString("null")
	default:
		return fmt.Errorf("a scalar tagged %s is not JSON's", n.Tag)
	}
	return nil
}
