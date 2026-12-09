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
)

// The write policies of a manifest.
const (
	// WriteReadOnly is the policy of a bundle that is not to be written into.
	WriteReadOnly = "read_only"
	// WriteWritable is the default policy.
	WriteWritable = "writable"
)

// Manifest is what a bundle says of itself. The zero value is the defaults: no mapping, writable.
type Manifest struct {
	// Links maps a frontmatter field of a concept to the kind of the edge the path in that field makes.
	Links map[string]string `json:"links,omitempty"`
	// Write is WriteReadOnly for a bundle that is not to be written into; "" is writable.
	Write string `json:"write,omitempty"`
}

// ReadOnly reports whether the manifest makes the bundle read-only.
func (m Manifest) ReadOnly() bool { return m.Write == WriteReadOnly }

// IsDefault reports whether the manifest says nothing beyond the defaults.
func (m Manifest) IsDefault() bool { return !m.ReadOnly() && len(m.Links) == 0 }

// Frontmatter is the manifest as the lines of a frontmatter block, the keys sorted; nothing for the defaults. A
// field and a kind are letters, digits, - and _, so no value needs a quote.
func (m Manifest) Frontmatter() string {
	var sb strings.Builder
	if len(m.Links) > 0 {
		sb.WriteString(ManifestLinksKey + ":\n")
		for _, field := range slices.Sorted(maps.Keys(m.Links)) {
			fmt.Fprintf(&sb, "  %s: %s\n", field, m.Links[field])
		}
	}
	if m.ReadOnly() {
		fmt.Fprintf(&sb, "%s: %s\n", ManifestWriteKey, m.Write)
	}
	return sb.String()
}

// ManifestProblem is a key of a manifest that capsa cannot read as written.
type ManifestProblem struct {
	// Key is the manifest key; Field is the entry of x-capsa-links that is wrong, "" for the key itself.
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
		default:
			problems = append(problems, ManifestProblem{Key: key, Unknown: true, Message: fmt.Sprintf(
				"%s is under capsa's prefix and is not a key capsa knows: it is not kept at an import (capsa's keys are %s and %s)",
				key, ManifestLinksKey, ManifestWriteKey)})
		}
	}
	return m, problems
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
	manifestOK      manifestShape = iota // the field and the kind are as written
	manifestNoField                      // the field is not a name
	manifestNoKind                       // the kind is not a name
)

// manifestLink reads one entry of x-capsa-links. A string that is not a name is "a string" to valueKind, which is
// all a finding says of it: a value may not be quoted.
func manifestLink(field string, v any) (kind string, shape manifestShape) {
	if !manifestName(field) {
		return "", manifestNoField
	}
	kind, ok := v.(string)
	if !ok || !manifestName(kind) {
		return "", manifestNoKind
	}
	return kind, manifestOK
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
