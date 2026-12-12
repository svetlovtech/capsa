package obsidian

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/okf"
)

// errNotMapping is a frontmatter that is not a mapping: a list or a scalar, which no key can be added to.
var errNotMapping = errors.New("frontmatter: not a mapping")

// frontmatter is the note's frontmatter block as the adapter writes it: a `type` when the block names none, the
// body's tags in `tags` as a list, and a `generated` of the adapter's own when the block has none. Every other
// key is kept as it was read — its order, its comment and its style; a block that needs nothing is returned as
// it was written.
func (r *rewriter) frontmatter(front okf.Frontmatter) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(front.Text()), &doc); err != nil {
		return "", fmt.Errorf("frontmatter: %w", err)
	}
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if len(doc.Content) > 0 {
		if doc.Content[0].Kind != yaml.MappingNode {
			return "", errNotMapping
		}
		m = doc.Content[0]
	}
	edited := false
	if i := keyAt(m, "type"); i < 0 {
		m.Content = append([]*yaml.Node{scalar("type"), scalar(okf.DocumentType)}, m.Content...)
		edited, r.st.TypesGiven = true, r.st.TypesGiven+1
	} else if strings.TrimSpace(m.Content[i+1].Value) == "" {
		m.Content[i+1].Tag, m.Content[i+1].Value = "!!str", okf.DocumentType
		edited, r.st.TypesGiven = true, r.st.TypesGiven+1
	}
	if i := keyAt(m, "tags"); i < 0 {
		if len(r.tags) > 0 {
			m.Content = append(m.Content, scalar("tags"), sequence(sortedTags(r.tags)))
			edited = true
		}
	} else if len(r.tags) > 0 || m.Content[i+1].Kind != yaml.SequenceNode {
		// A list already is kept as written when the body added nothing.
		set := map[string]bool{}
		for _, t := range nodeTags(m.Content[i+1]) {
			set[t] = true
		}
		for t := range r.tags {
			set[t] = true
		}
		m.Content[i+1] = sequence(sortedTags(set))
		edited = true
	}
	if keyAt(m, "generated") < 0 {
		m.Content = append(m.Content, scalar("generated"), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map",
			Content: []*yaml.Node{scalar("by"), scalar(Actor)}})
		edited = true
	}
	if !edited {
		return front.String(), nil
	}
	if len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{m}}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", fmt.Errorf("frontmatter: %w", err)
	}
	_ = enc.Close()
	block := buf.String()
	if crlf(front) {
		block = strings.ReplaceAll(block, "\n", "\r\n")
	}
	return "---\n" + block + "---\n", nil
}

// keyAt is where a mapping holds a top-level key, or -1.
func keyAt(m *yaml.Node, name string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == name {
			return i
		}
	}
	return -1
}

// nodeTags reads the tags a `tags` node names: each item of a list, a scalar as the one tag.
func nodeTags(n *yaml.Node) []string {
	var out []string
	if n.Kind == yaml.SequenceNode {
		for _, it := range n.Content {
			if t := strings.TrimSpace(it.Value); t != "" {
				out = append(out, t)
			}
		}
	} else if t := strings.TrimSpace(n.Value); t != "" {
		out = append(out, t)
	}
	return out
}

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// sequence is a list of strings as a block sequence.
func sequence(values []string) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range values {
		seq.Content = append(seq.Content, scalar(v))
	}
	return seq
}
