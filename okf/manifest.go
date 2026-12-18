package okf

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// A bundle's manifest is what it says of itself: capsa's keys in the frontmatter of its root index.md, the way a
// concept carries its `x-` extensions. An import keeps it in the bundle's settings and an export writes it into the
// index.md it makes, so it travels with the files.

// The keys of a manifest, under capsa's prefix.
const (
	// ManifestPrefix is the prefix of capsa's keys in a manifest. A key under it that capsa does not know is not kept.
	ManifestPrefix = "x-capsa-"
	// ManifestLinksKey maps a frontmatter field of a concept to the kind of the edge the path in that field makes.
	ManifestLinksKey = "x-capsa-links"
	// ManifestWriteKey is the bundle's write policy: WriteReadOnly, or WriteWritable.
	ManifestWriteKey = "x-capsa-write"
	// ManifestRequiredKey maps the name of a type to the frontmatter fields a concept of that type carries; the
	// linter warns on a concept that lacks one (CAPSA-W012).
	ManifestRequiredKey = "x-capsa-required"
)

// The write policies of a manifest.
const (
	// WriteReadOnly is the policy of a bundle that is not to be written into.
	WriteReadOnly = "read_only"
	// WriteWritable is the default policy.
	WriteWritable = "writable"
)

// Manifest is what a bundle says of itself. The zero value is the defaults: no mapping, no required field, writable.
type Manifest struct {
	// Links maps a frontmatter field of a concept to the kind of the edge the path in that field makes.
	Links map[string]string `json:"links,omitempty"`
	// Write is WriteReadOnly for a bundle that is not to be written into; "" is writable.
	Write string `json:"write,omitempty"`
	// Required maps the name of a type to the frontmatter fields a concept of that type carries (CAPSA-W012).
	Required map[string][]string `json:"required,omitempty"`
}

// ReadOnly reports whether the manifest makes the bundle read-only.
func (m Manifest) ReadOnly() bool { return m.Write == WriteReadOnly }

// IsDefault reports whether the manifest says nothing beyond the defaults.
func (m Manifest) IsDefault() bool { return !m.ReadOnly() && len(m.Links) == 0 && len(m.Required) == 0 }

// Frontmatter is the manifest as the lines of a frontmatter block, the keys sorted; nothing for the defaults. A
// field, a kind, a type's name and a required field are letters, digits, - and _, written plain unless the YAML
// decoder would read that as another scalar — a number, a boolean, a null — which is quoted, so the block reads
// back as the same manifest. The fields are sorted, the types are sorted and a type's fields as written, one a
// line.
func (m Manifest) Frontmatter() string {
	var sb strings.Builder
	if len(m.Links) > 0 {
		sb.WriteString(ManifestLinksKey + ":\n")
		for _, field := range slices.Sorted(maps.Keys(m.Links)) {
			fmt.Fprintf(&sb, "  %s: %s\n", yamlScalar(field), yamlScalar(m.Links[field]))
		}
	}
	if len(m.Required) > 0 {
		sb.WriteString(ManifestRequiredKey + ":\n")
		for _, typ := range slices.Sorted(maps.Keys(m.Required)) {
			fmt.Fprintf(&sb, "  %s:\n", yamlScalar(typ))
			for _, field := range m.Required[typ] {
				fmt.Fprintf(&sb, "    - %s\n", yamlScalar(field))
			}
		}
	}
	if m.ReadOnly() {
		fmt.Fprintf(&sb, "%s: %s\n", ManifestWriteKey, m.Write)
	}
	return sb.String()
}

// ManifestProblem is a key of a manifest that capsa cannot read as written.
type ManifestProblem struct {
	// Key is the manifest key; Field is the entry of x-capsa-links or of x-capsa-required that is wrong, "" for the
	// key itself.
	Key, Field string
	// Unknown is set for a key under capsa's prefix that capsa does not know: the other keys are read all the same.
	// Else a value has the wrong shape, and the manifest is not to be stored.
	Unknown bool
	// Message is one sentence.
	Message string
}

// ParseManifest reads the manifest out of a bundle root's index.md. A file without frontmatter has none: the
// defaults. The error is a frontmatter that does not parse as a mapping. problems names each key under capsa's
// prefix that is not as written; one that is not Unknown means the manifest is not to be stored.
func ParseManifest(content []byte) (m Manifest, problems []ManifestProblem, err error) {
	fm, err := indexFrontmatter(content)
	if err != nil || fm == nil {
		return Manifest{}, nil, err
	}
	m, problems = manifestOf(fm)
	return m, problems, nil
}

// keptTail ends a problem of the wrong shape: nothing of that manifest is stored.
const keptTail = "; the import stores no manifest and the bundle keeps what it had"

// manifestOf reads the manifest keys out of decoded frontmatter, with a problem for each one that is not as written.
func manifestOf(fm map[string]any) (m Manifest, problems []ManifestProblem) {
	for _, key := range slices.Sorted(maps.Keys(fm)) {
		if !strings.HasPrefix(key, ManifestPrefix) {
			continue
		}
		switch key {
		case ManifestLinksKey:
			m.Links, problems = manifestLinks(fm[key], problems)
		case ManifestWriteKey:
			m.Write, problems = manifestWrite(fm[key], problems)
		case ManifestRequiredKey:
			m.Required, problems = manifestRequired(fm[key], problems)
		default:
			problems = append(problems, ManifestProblem{Key: key, Unknown: true, Message: fmt.Sprintf(
				"%s is under capsa's prefix and is not a key capsa knows: it is not kept at an import (capsa's keys are %s, %s and %s)",
				key, ManifestLinksKey, ManifestRequiredKey, ManifestWriteKey)})
		}
	}
	return m, problems
}

// manifestRequired reads x-capsa-required; a null and an empty value are an absent key (§11.2 rule 1), and so is a
// type that names no field.
func manifestRequired(v any, problems []ManifestProblem) (map[string][]string, []ManifestProblem) {
	if isNull(v) {
		return nil, problems
	}
	entries, ok := v.(map[string]any)
	if !ok {
		return nil, append(problems, ManifestProblem{Key: ManifestRequiredKey, Message: fmt.Sprintf(
			"%s is %s, not a mapping of a type's name to the list of the frontmatter fields its concepts carry%s",
			ManifestRequiredKey, valueKind(v), keptTail)})
	}
	required := make(map[string][]string, len(entries))
	for _, typ := range slices.Sorted(maps.Keys(entries)) {
		if !manifestName(typ) {
			problems = append(problems, ManifestProblem{Key: ManifestRequiredKey, Field: typ, Message: fmt.Sprintf(
				"%s maps %q: a type's name is a non-empty name of letters, digits, - and _%s", ManifestRequiredKey, typ, keptTail)})
			continue
		}
		list, isList := entries[typ].([]any)
		if !isList {
			problems = append(problems, ManifestProblem{Key: ManifestRequiredKey, Field: typ, Message: fmt.Sprintf(
				"%s maps %q to %s, not a list of field names%s", ManifestRequiredKey, typ, valueKind(entries[typ]), keptTail)})
			continue
		}
		for _, field := range list {
			name, isStr := field.(string)
			if !isStr || !manifestName(name) {
				problems = append(problems, ManifestProblem{Key: ManifestRequiredKey, Field: typ, Message: fmt.Sprintf(
					"%s lists under %q an entry that is %s: a field is a non-empty name of letters, digits, - and _%s",
					ManifestRequiredKey, typ, valueKind(field), keptTail)})
				continue
			}
			required[typ] = append(required[typ], name)
		}
	}
	if len(required) == 0 {
		return nil, problems // an empty mapping is no mapping
	}
	return required, problems
}

// manifestLinks reads x-capsa-links; a null and an empty value are an absent key (§11.2 rule 1).
func manifestLinks(v any, problems []ManifestProblem) (map[string]string, []ManifestProblem) {
	if isNull(v) {
		return nil, problems
	}
	entries, ok := v.(map[string]any)
	if !ok {
		return nil, append(problems, ManifestProblem{Key: ManifestLinksKey, Message: fmt.Sprintf(
			"%s is %s, not a mapping of a frontmatter field to the kind of an edge%s", ManifestLinksKey, valueKind(v), keptTail)})
	}
	links := make(map[string]string, len(entries))
	for _, field := range slices.Sorted(maps.Keys(entries)) {
		kind, shape := manifestLink(field, entries[field])
		switch shape {
		case manifestOK:
			links[field] = kind
		case manifestNoField:
			problems = append(problems, ManifestProblem{Key: ManifestLinksKey, Field: field, Message: fmt.Sprintf(
				"%s maps %q: a frontmatter field is a non-empty name of letters, digits, - and _%s", ManifestLinksKey, field, keptTail)})
		case manifestOwnEdges:
			problems = append(problems, ManifestProblem{Key: ManifestLinksKey, Field: field, Message: fmt.Sprintf(
				"%s maps %s: that field makes the depends_on edges of its own and is never mapped%s", ManifestLinksKey, field, keptTail)})
		default:
			problems = append(problems, ManifestProblem{Key: ManifestLinksKey, Field: field, Message: fmt.Sprintf(
				"%s maps %q to %s: the kind of an edge is a non-empty string of letters, digits, - and _%s",
				ManifestLinksKey, field, valueKind(entries[field]), keptTail)})
		}
	}
	if len(links) == 0 {
		return nil, problems // an empty mapping is no mapping
	}
	return links, problems
}

// manifestShape is what manifestLink read in one entry of x-capsa-links.
type manifestShape int

const (
	manifestOK       manifestShape = iota // the field and the kind are as written
	manifestNoField                       // the field is not a name
	manifestNoKind                        // the kind is not a name
	manifestOwnEdges                      // the field makes edges of its own
)

// manifestLink reads one entry of x-capsa-links. A string that is not a name is "a string" to valueKind, which is
// all a finding says of it: a value may not be quoted. The dependency key makes its own edges and is never mapped.
func manifestLink(field string, v any) (kind string, shape manifestShape) {
	if field == dependsOnKey {
		return "", manifestOwnEdges
	}
	if !manifestName(field) {
		return "", manifestNoField
	}
	kind, ok := v.(string)
	if !ok || !manifestName(kind) {
		return "", manifestNoKind
	}
	return kind, manifestOK
}

// mappedLink is what one value of a concept's mapped field names.
type mappedLink struct {
	field, kind, value string
	// path is the bundle path the value resolves to, as a link does; "" for a value that is empty, external or outside the bundle.
	path string
	// at is the value's place in a list; -1 for a string.
	at int
}

// MappedEdges lists the edges the manifest's mapping makes of a concept's fields: each string a mapped field
// names — itself, or one of its list — resolves as a link does, and To is the bundle path without ".md". A
// value that is empty, external or outside the bundle is not listed; whether To is a concept of the bundle
// is the caller's to say.
func (c *Concept) MappedEdges(links map[string]string) []Edge {
	var out []Edge
	for _, m := range c.mappedLinks(links) {
		if m.path != "" {
			out = append(out, Edge{From: c.ID, To: strings.TrimSuffix(m.path, ".md"), Kind: m.kind})
		}
	}
	return out
}

// mappedLinks lists what the mapped fields of c name, the fields in name order and a field's values as
// written. Only a string and a list of strings name anything.
func (c *Concept) mappedLinks(links map[string]string) []mappedLink {
	if len(links) == 0 {
		return nil
	}
	var out []mappedLink
	for _, field := range slices.Sorted(maps.Keys(links)) {
		v, ok := c.Frontmatter[field]
		if !ok || isNull(v) {
			continue
		}
		if s, isStr := v.(string); isStr {
			out = append(out, mappedOf(c, links, field, s, -1))
			continue
		}
		list, isList := v.([]any)
		if !isList {
			continue
		}
		for i, it := range list {
			if s, isStr := it.(string); isStr && s != "" {
				out = append(out, mappedOf(c, links, field, s, i))
			}
		}
	}
	return out
}

// mappedOf is one value of a mapped field, resolved from the concept's directory.
func mappedOf(c *Concept, links map[string]string, field, value string, at int) mappedLink {
	p, _ := ResolvePath(c.Dir, value)
	return mappedLink{field: field, kind: links[field], value: value, path: p, at: at}
}

// manifestWrite reads x-capsa-write; writable and an absent key are the same to the store.
func manifestWrite(v any, problems []ManifestProblem) (string, []ManifestProblem) {
	if isNull(v) {
		return "", problems
	}
	if s, ok := v.(string); ok {
		switch s {
		case WriteReadOnly:
			return WriteReadOnly, problems
		case WriteWritable:
			return "", problems
		}
	}
	if _, ok := v.(string); ok {
		return "", append(problems, ManifestProblem{Key: ManifestWriteKey, Message: fmt.Sprintf(
			"%s is a string other than %s and %s%s", ManifestWriteKey, WriteReadOnly, WriteWritable, keptTail)})
	}
	return "", append(problems, ManifestProblem{Key: ManifestWriteKey, Message: fmt.Sprintf(
		"%s is %s, not %s or %s%s", ManifestWriteKey, valueKind(v), WriteReadOnly, WriteWritable, keptTail)})
}

// manifestName reports whether s is a frontmatter field or an edge kind as a manifest takes it.
func manifestName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isASCIILetter(r) && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// valueKind names what a decoded value is. It is never the value: a finding may not quote it.
func valueKind(v any) string {
	switch v.(type) {
	case nil:
		return "empty"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case map[string]any:
		return "a mapping"
	case []any:
		return "a list"
	default:
		return "a number"
	}
}
