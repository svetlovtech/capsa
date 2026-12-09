package store

import (
	"encoding/json"
	"slices"
)

// requestShape is one request: name is the query's ("page" for a page), by
// the properties a page filters on, props the ones it projects.
type requestShape struct {
	name  string
	by    []string
	props []string
}

// shapeOf names a request by its body: the SDK's envelope carries the
// query's name, and a page — they are all named "page" — says in its root
// which properties it filters on and which it projects. Names only, never a
// value (AGENTS.md, rule 1).
func shapeOf(body []byte) requestShape {
	var top struct {
		Name  string          `json:"query_name"`
		Query json.RawMessage `json:"query"`
	}
	if err := json.Unmarshal(body, &top); err != nil || top.Name != shapePage || len(top.Query) == 0 {
		return requestShape{name: top.Name}
	}
	var read struct {
		Read struct {
			Entries []struct {
				Query struct {
					Root json.RawMessage `json:"root"`
				} `json:"query"`
			} `json:"entries"`
		} `json:"read"`
	}
	if err := json.Unmarshal(top.Query, &read); err != nil || len(read.Read.Entries) == 0 {
		return requestShape{name: "?"}
	}
	var root any
	if err := json.Unmarshal(read.Read.Entries[0].Query.Root, &root); err != nil {
		return requestShape{name: "?"}
	}
	s := requestShape{name: shapePage}
	collect(root, "", false, &s)
	slices.Sort(s.by)
	slices.Sort(s.props)
	return s
}

// collect walks a page's root: a filter names its property under the key
// "property" (the node's own "$label" aside), and the projection is the
// array under the key "properties".
func collect(v any, key string, inProps bool, s *requestShape) {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			if k == "property" {
				if name, ok := y.(string); ok && name != "$label" {
					s.by = append(s.by, name)
				}
				continue
			}
			collect(y, k, false, s)
		}
	case []any:
		for _, y := range x {
			collect(y, key, key == "properties", s)
		}
	case string:
		if inProps {
			s.props = append(s.props, x)
		}
	}
}
