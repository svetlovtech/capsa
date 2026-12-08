package okf

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// fileDoc is one file opened for linting: its lines (byte order mark
// stripped, CRLF normalized, the way ParseConcept reads them), and — when
// the frontmatter parses — the YAML node tree next to the decoded mapping.
// The tree gives every key and value its file line; the mapping gives the
// values the way the consumer reads them.
type fileDoc struct {
	path, dir      string
	lines          []string
	hasFrontmatter bool
	// close is the index of the closing "---" line; -1 when the block
	// never closes.
	close int
	root  *yaml.Node
	fm    map[string]any
	// bomOrCRLF is "" or says what the file has (OKF-I010).
	bomOrCRLF string
	// fatal is set for a file nothing else can be said about (OKF-E003).
	fatal *Finding
}

// openDoc reads raw for linting under the bundle-relative path p.
func (l *linter) openDoc(p, dir string, raw []byte) *fileDoc {
	l.countFile(p)
	if dir == "." {
		dir = ""
	}
	d := &fileDoc{path: p, dir: dir, close: -1}
	if !utf8.Valid(raw) {
		fatal := Finding{Rule: "OKF-E003", Severity: SeverityError, Path: p, Line: 1,
			Message: "the file is not valid UTF-8 (§4: a concept is a UTF-8 Markdown file)"}
		d.fatal = &fatal
		return d
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if text != string(raw) || l.bom[p] {
		d.bomOrCRLF = "the file starts with a byte order mark"
	}
	if strings.Contains(text, "\r\n") {
		d.bomOrCRLF = strings.TrimSpace(d.bomOrCRLF + " and uses CRLF line endings")
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	d.lines = strings.Split(norm, "\n")
	if sp, ok := findFrontmatter(norm); ok {
		d.hasFrontmatter = true
		d.close = strings.Count(norm[:sp.closeAt], "\n") // the closing line's index: one line feed per line before it
	} else {
		d.hasFrontmatter = sp.open > 0 // an opening line whose block never closes: OKF-E001 below
	}
	return d
}

// tagNull is the YAML tag of a null node: a key set to null or to `~` reads
// the same as an absent key (§11.2 rule 1).
const tagNull = "!!null"

var yamlLineRe = regexp.MustCompile(`line (\d+)`)

// parse lints the frontmatter block (§4, §11.1) and reads it. It reports
// false when the block cannot be read; a file without frontmatter parses.
func (l *linter) parse(d *fileDoc) bool {
	if !d.hasFrontmatter {
		return true
	}
	if d.close < 0 {
		l.emit("OKF-E001", d.path, 1, "the frontmatter block has no closing --- line, so the file cannot be read as a concept (§4)", "")
		return false
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(d.lines[1:d.close], "\n")+"\n"), &doc); err != nil {
		l.emitf("OKF-E001", d.path, d.blockLine(err), "the frontmatter does not parse as YAML (§4)")
		return false
	}
	d.fm = map[string]any{}
	if len(doc.Content) == 0 {
		return true // "---\n---": an empty block, so a file without a type
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		if root.Kind == yaml.ScalarNode && root.Tag == tagNull {
			return true // the same as an empty block
		}
		l.emitf("OKF-E001", d.path, d.fileLine(root), "the frontmatter is not a YAML mapping (§4)")
		return false
	}
	d.root = root
	if err := root.Decode(&d.fm); err != nil {
		if !l.duplicateKeys(d, root) {
			l.emitf("OKF-E001", d.path, d.blockLine(err), "the frontmatter does not parse as YAML (§4)")
		}
		return false
	}
	return true
}

// duplicateKeys reports every top-level key the block repeats (§4: producers
// MUST NOT write duplicate keys), and whether it found any.
func (l *linter) duplicateKeys(d *fileDoc, root *yaml.Node) bool {
	seen, found := map[string]bool{}, false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i]; seen[k.Value] {
			found = true
			l.emitf("OKF-E002", d.path, d.fileLine(k), "the frontmatter repeats the key %q; keys must be unique, and capsa refuses the file (§4)", k.Value)
		} else {
			seen[k.Value] = true
		}
	}
	return found
}

// blockLine is the file line of a YAML error, which counts from the first
// line after "---"; 1 when the error names none.
func (d *fileDoc) blockLine(err error) int {
	if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
		if n, e := strconv.Atoi(m[1]); e == nil && n > 0 {
			return n + 1
		}
	}
	return 1
}

// fileLine is the file line of a node of the frontmatter block.
func (d *fileDoc) fileLine(n *yaml.Node) int { return n.Line + 1 }

// key returns the top-level key node named k and its value.
func (d *fileDoc) key(k string) (key, val *yaml.Node) {
	if d.root != nil {
		for i := 0; i+1 < len(d.root.Content); i += 2 {
			if d.root.Content[i].Value == k {
				return d.root.Content[i], d.root.Content[i+1]
			}
		}
	}
	return nil, nil
}

// keyLine is the line of a top-level key; 1 when the key is absent.
func (d *fileDoc) keyLine(k string) int {
	if key, _ := d.key(k); key != nil {
		return d.fileLine(key)
	}
	return 1
}

// typeLine is the line of `type:`: where a missing key would be inserted.
func (d *fileDoc) typeLine() int { return d.keyLine("type") }

// sub returns the value node of key k in mapping m, or nil.
func sub(m *yaml.Node, k string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == k {
			return m.Content[i+1]
		}
	}
	return nil
}

// subLine is the file line of key k in mapping m, or fallback.
func (d *fileDoc) subLine(m *yaml.Node, k string, fallback int) int {
	if v := sub(m, k); v != nil {
		return d.fileLine(v)
	}
	return fallback
}

// items lists the entries of a list field: a sequence as it is, a bare
// mapping as one item (§11.2 rule 2), anything else as none.
func items(v *yaml.Node) []*yaml.Node {
	switch {
	case v == nil:
		return nil
	case v.Kind == yaml.SequenceNode:
		return v.Content
	case v.Kind == yaml.MappingNode:
		return []*yaml.Node{v}
	}
	return nil
}

// mappingsOf is items over the decoded value, index by index: nil marks an
// entry that is not a mapping. (listOf in okf.go keeps the raw items; the
// file rules need the mappings and their positions.)
func mappingsOf(v any) []map[string]any {
	switch t := v.(type) {
	case []any:
		out := make([]map[string]any, len(t))
		for i, it := range t {
			out[i], _ = it.(map[string]any)
		}
		return out
	case map[string]any:
		return []map[string]any{t}
	}
	return nil
}

func at(ms []map[string]any, i int) map[string]any {
	if i < len(ms) {
		return ms[i]
	}
	return nil
}

func (d *fileDoc) bodyLines() []string { return d.lines[d.close+1:] }

func (d *fileDoc) body() string { return strings.Join(d.bodyLines(), "\n") }

// bodyLine is the file line of the first line after the frontmatter.
func (d *fileDoc) bodyLine() int { return d.close + 2 }

// file lints one Markdown file: id is the concept id, c the parsed concept
// when the caller already has it (nil: it is parsed here).
func (l *linter) file(id, dir string, raw []byte, c *Concept) {
	p := id + ".md"
	d := l.openDoc(p, dir, raw)
	if d.fatal != nil {
		l.findings = append(l.findings, *d.fatal)
		return
	}
	// Before the parse: a file whose block never closes (OKF-E001) is
	// stored by --wrap all the same, and a key in it is a key.
	l.secrets(d)
	if !l.parse(d) {
		return
	}
	if !d.hasFrontmatter {
		l.emit("OKF-I014", p, 1, "not a concept: the file has no frontmatter; capsa skips it on import (import --wrap stores it as a Document) and memory_put refuses it (§3.2)", "")
		return
	}
	if c == nil {
		c, _ = ParseConcept(id, d.dir, raw) // the block parses: the only failure left is "no type"
	}
	if c == nil {
		l.emit("OKF-W001", p, d.typeLine(), "the file has frontmatter but no type: it is not a concept, and capsa skips it (§3.2)", "")
		return
	}
	if d.bomOrCRLF != "" {
		l.emitf("OKF-I010", p, 1, "the %s (§4: a line that is exactly --- is the frontmatter delimiter)", d.bomOrCRLF)
	}
	s := &conceptSummary{id: id, dir: d.dir, typ: c.Type, current: c.IsCurrent(), title: c.Title, titleLine: d.keyLine("title")}
	l.concepts[id] = s
	f := &fileLint{l: l, d: d, c: c, s: s, p: p, sc: scanBody(d.bodyLines(), d.bodyLine())}
	f.frontmatter()
	f.body()
}

// fileLint is one concept being linted.
type fileLint struct {
	l   *linter
	d   *fileDoc
	c   *Concept
	s   *conceptSummary
	p   string // the file path of the concept
	sc  *bodyScan
	ids map[string]bool // the sources[].id of the concept
}

// frontmatter lints the frontmatter of one concept, a rule group at a time
// and in the order of the spec: the title and the description (§4.1), the
// status and its successor (§5.4), the freshness (§5.5), the trust (§5.2,
// §5.3), the provenance (§5.1), the tags (§4.1), the keys of its type, and
// last the keys that are nobody's (CAPSA-W005).
func (f *fileLint) frontmatter() {
	f.identifiers()
	f.status()
	f.successor()
	f.freshness()
	f.generated()
	f.verified()
	f.verificationCurrent()
	f.provenance()
	f.tags()
	f.typeKeys()
	f.unknownKeys()
}

// unknownKeys reports every top-level key that is neither in the vocabulary
// of OKF v0.3 nor an `x-` extension key (CAPSA-W005). §4.1 asks producers
// to name their own keys x-<producer>-<name>; a key with another name stays
// in the file as written, and capsa neither reads nor ranks it.
func (f *fileLint) unknownKeys() {
	if f.d.root == nil {
		return
	}
	for i := 0; i+1 < len(f.d.root.Content); i += 2 {
		k := f.d.root.Content[i]
		if !knownKeys[k.Value] && !strings.HasPrefix(k.Value, "x-") {
			f.l.emitf("CAPSA-W005", f.p, f.d.fileLine(k), "the key %q is neither in OKF v0.3's frontmatter vocabulary nor x-prefixed: capsa keeps it in the file as written and neither reads nor ranks it; name your own keys x-<producer>-<name> (§4.1)", k.Value)
		}
	}
}

// identifiers lints the title and the description (§4.1): recommended, and
// both have a fix.
func (f *fileLint) identifiers() {
	l, d, c, p := f.l, f.d, f.c, f.p
	if c.Title == "" {
		fix := "add title from the filename"
		if len(f.sc.headings) > 0 {
			fix = "add title from the first heading"
		}
		l.emit("OKF-I001", p, d.typeLine(), "no title: capsa shows the filename in listings and search results (§4.1)", fix)
	} else if len(strings.Fields(c.Title)) == 1 {
		l.emitf("CAPSA-I016", p, d.keyLine("title"), "the title %q is one word: not distinctive beside its likes in search and the console", c.Title)
	}
	if c.Description == "" {
		fix := ""
		if prose := firstProseLine(d.body()); prose != "" {
			fix = "add description from the first prose line"
		}
		l.emit("OKF-I002", p, d.typeLine(), "no description: search snippets and index entries have nothing to show (§4.1)", fix)
	}
}

// status lints the status (§5.4): a Task has the statuses of the capsa Task
// model instead.
func (f *fileLint) status() {
	l, d, c, p := f.l, f.d, f.c, f.p
	_, statusNode := d.key("status")
	hasStatus := statusNode != nil && statusNode.Tag != tagNull && strings.TrimSpace(statusNode.Value) != ""
	if c.Type == TaskType {
		if hasStatus && !IsTaskStatus(c.Status) {
			l.emitf("CAPSA-W002", p, d.keyLine("status"), "task status %s is not one of open, in_progress, done, failed, cancelled", quoteValue(c.Status))
		}
		f.rank()
	} else if c.Status != StatusStable && c.Status != StatusDraft && c.Status != StatusDeprecated {
		l.emitf("OKF-W006", p, d.keyLine("status"), "status %s is not draft, stable or deprecated; capsa excludes the concept from current knowledge (§5.4)", quoteValue(c.Status))
	}
}

// rank lints a Task's rank (x-capsa-rank): an integer, the lowest first;
// any other value warns here, and the write leaves the stored rank alone.
func (f *fileLint) rank() {
	if _, v := f.d.key(RankKey); v != nil && f.c.TaskRank() == nil {
		f.l.emitf("CAPSA-W004", f.p, f.d.keyLine(RankKey), "task rank %s is not an integer", RankKey)
	}
}

// successor lints superseded_by (§5.4): a deprecated concept names one, and
// it has a meaning only under that status.
func (f *fileLint) successor() {
	l, d, c, p := f.l, f.d, f.c, f.p
	if c.Status == StatusDeprecated && c.SupersededBy == "" {
		l.emit("OKF-I006", p, d.keyLine("status"), "deprecated without superseded_by: a consumer cannot offer a replacement (§5.4)", "")
	}
	if c.SupersededBy != "" {
		if c.Status != StatusDeprecated {
			l.emit("OKF-W007", p, d.keyLine("superseded_by"), "superseded_by has a meaning only with status: deprecated (§5.4)", "")
		}
		f.target(c.SupersededBy, "superseded_by", d.keyLine("superseded_by"), true)
	}
}

// freshness lints stale_after (§5.5).
func (f *fileLint) freshness() {
	l, d, c, p := f.l, f.d, f.c, f.p
	if _, v := d.key("stale_after"); v != nil {
		switch {
		case c.StaleMalformed:
			l.emit("OKF-W003", p, d.keyLine("stale_after"), "stale_after does not parse as an RFC 3339 date-time or a full-date: the concept is never fresh (§5.5)", "")
		case c.StaleAfter != nil && !l.now.Before(*c.StaleAfter):
			l.emit("OKF-I005", p, d.keyLine("stale_after"), "stale: now is past stale_after, so check the content again — stale does not mean false (§5.5)", "")
		}
	}
}

// generated lints the `generated` event (§5.2).
func (f *fileLint) generated() {
	l, d, p := f.l, f.d, f.p
	gk, gv := d.key("generated")
	if isNull(d.fm["generated"]) {
		l.emit("OKF-I003", p, 1, "no generated: the concept is unverified by construction (§5.2, §5.3)", "")
	} else if gm, _ := d.fm["generated"].(map[string]any); gm == nil || str(gm["by"]) == "" {
		l.emit("OKF-W004", p, d.fileLine(gk), "generated needs `by`; consumers ignore it (§5.2)", "")
	} else {
		f.actor(gm["by"], "generated.by", sub(gv, "by"), d.fileLine(gk))
		f.timestamp(gm["at"], "generated.at", sub(gv, "at"), d.fileLine(gk))
	}
}

// verified lints every `verified` event (§5.2): an entry without both `by`
// and `at` is ignored by a consumer (§11.2 rule 3).
func (f *fileLint) verified() {
	l, d, p := f.l, f.d, f.p
	_, vv := d.key("verified")
	events := mappingsOf(d.fm["verified"])
	for i, item := range items(vv) {
		m := at(events, i)
		if m == nil || str(m["by"]) == "" || isNull(m["at"]) {
			l.emitf("OKF-W004", p, d.fileLine(item), "verified[%d] needs `by` and `at`; consumers ignore it (§5.2)", i)
			continue
		}
		f.actor(m["by"], fmt.Sprintf("verified[%d].by", i), sub(item, "by"), d.fileLine(item))
		f.timestamp(m["at"], fmt.Sprintf("verified[%d].at", i), sub(item, "at"), d.fileLine(item))
	}
}

// verificationCurrent reports a concept none of whose verification events
// is current (§5.3): every one is older than generated.at.
func (f *fileLint) verificationCurrent() {
	l, d, c, p := f.l, f.d, f.c, f.p
	if len(c.Verified) == 0 || c.Generated == nil || !c.Generated.HasAt {
		return
	}
	for _, e := range c.Verified {
		if !e.At.Before(c.Generated.At) {
			return
		}
	}
	l.emit("OKF-I004", p, d.keyLine("verified"), "no verification is current: every verified event is older than generated.at, so capsa reads the concept as unverified (§5.3)", "")
}

// provenance lints `sources` (§5.1) and a `resource` of the concept.
func (f *fileLint) provenance() {
	l, d, p := f.l, f.d, f.p
	_, sv := d.key("sources")
	f.ids = map[string]bool{}
	sources := mappingsOf(d.fm["sources"])
	for i, item := range items(sv) {
		m := at(sources, i)
		if m == nil || str(m["resource"]) == "" {
			l.emitf("OKF-W004", p, d.fileLine(item), "sources[%d] needs `resource`; consumers ignore it (§5.1)", i)
			continue
		}
		f.source(i, item, m)
	}
	if r := str(d.fm["resource"]); looksLikePath(r) {
		f.target(r, "resource", d.keyLine("resource"), false)
	}
}

// source lints one `sources` entry (§5.1) — item its node, m the decoded
// mapping — and remembers its id for the footnotes of the body.
func (f *fileLint) source(i int, item *yaml.Node, m map[string]any) {
	l, d, p := f.l, f.d, f.p
	if id := str(m["id"]); id != "" {
		if f.ids[id] {
			l.emitf("OKF-W022", p, d.subLine(item, "id", d.fileLine(item)), "two sources entries share the id %q: a footnote cannot tell them apart (§5.1)", id)
		}
		f.ids[id] = true
	}
	if a := m["author"]; !isNull(a) && !actorOK(str(a)) {
		l.emitf("OKF-W005", p, d.subLine(item, "author", d.fileLine(item)), "sources[%d].author is not an actor: write <scheme>:<id> (human:alice) or <tool>/<model> (§7)", i)
	}
	f.timestamp(m["last_modified"], fmt.Sprintf("sources[%d].last_modified", i), sub(item, "last_modified"), d.fileLine(item))
	if looksLikePath(str(m["resource"])) {
		f.target(str(m["resource"]), fmt.Sprintf("sources[%d].resource", i), d.subLine(item, "resource", d.fileLine(item)), false)
	}
}

// tags lints the `tags` key (§4.1, §11.2 rule 2).
func (f *fileLint) tags() {
	if t, _ := f.d.fm["tags"].(string); strings.TrimSpace(t) != "" {
		f.l.emit("OKF-W021", f.p, f.d.keyLine("tags"), "tags is a scalar, not a YAML list: capsa reads it as ONE tag and never splits it at commas (§4.1, §11.2)", "")
	}
}

// typeKeys lints the keys that only some types carry: an Attested
// Computation's (§10), and a Task's dependencies.
func (f *fileLint) typeKeys() {
	d := f.d
	if f.c.Type == "Attested Computation" {
		f.computation()
	}
	if f.c.Type == TaskType {
		if k, v := d.key(dependsOnKey); v != nil {
			f.s.depends, f.s.dependsLine = strList(d.fm[dependsOnKey]), d.fileLine(k)
		}
	}
}

// computation lints an Attested Computation (§10).
func (f *fileLint) computation() {
	l, d, p := f.l, f.d, f.p
	if str(d.fm["runtime"]) == "" {
		l.emit("OKF-W017", p, d.typeLine(), "an Attested Computation without runtime is never attestable: capsa must not show its values as attested (§10.2)", "")
	}
	f.parameters()
	hasPath := false
	if v := str(d.fm["computation"]); v != "" {
		hasPath = true
		f.target(v, "computation", d.keyLine("computation"), false)
	}
	for _, k := range []string{"executor", "attester"} {
		_, vn := d.key(k)
		if m, _ := d.fm[k].(map[string]any); m != nil && str(m["resource"]) != "" {
			f.target(str(m["resource"]), k+".resource", d.subLine(vn, "resource", d.keyLine(k)), false)
		}
	}
	if !hasPath && !f.sc.computationFence {
		l.emit("OKF-W023", p, d.typeLine(), "an Attested Computation with neither a computation path nor a fenced block in its Computation section is not attestable (§10.3)", "")
	}
}

// parameters lints the `parameters` of an Attested Computation (§10.2): an
// entry without `name` and `type` is ignored by a consumer.
func (f *fileLint) parameters() {
	l, d, p := f.l, f.d, f.p
	params := mappingsOf(d.fm["parameters"])
	_, pv := d.key("parameters")
	if pv == nil {
		return
	}
	for i, item := range items(pv) {
		if m := at(params, i); m == nil || str(m["name"]) == "" || str(m["type"]) == "" {
			l.emitf("OKF-W004", p, d.fileLine(item), "parameters[%d] needs `name` and `type`; consumers ignore it (§10.2)", i)
		}
	}
}

// actor checks the actor convention (§7) of one identity field.
func (f *fileLint) actor(v any, field string, n *yaml.Node, fallback int) {
	if !isNull(v) && !actorOK(str(v)) {
		f.l.emitf("OKF-W005", f.p, nodeLine(f.d, n, fallback), "%s is not an actor: write <scheme>:<id> (human:alice) or <tool>/<model> (§7)", field)
	}
}

// timestamp checks one timestamp key (§5) against its scalar as written:
// an RFC 3339 date-time with an offset, or a full-date.
func (f *fileLint) timestamp(v any, field string, n *yaml.Node, fallback int) {
	if isNull(v) || timestampOK(n) {
		return
	}
	f.l.emitf("OKF-W002", f.p, nodeLine(f.d, n, fallback), "%s is not an RFC 3339 date-time with an offset (2026-06-30T14:00:00Z), nor a full-date (2026-06-30); capsa reads it as absent (§5)", field)
}

func nodeLine(d *fileDoc, n *yaml.Node, fallback int) int {
	if n == nil {
		return fallback
	}
	return d.fileLine(n)
}

var (
	timestampDateTimeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(\.\d+)?([Zz]|[+-]\d{2}:\d{2})$`)
	timestampDateRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// timestampOK tells whether a timestamp node is written in one of the two
// forms of §5, as the consumer that keeps text sees it.
func timestampOK(n *yaml.Node) bool {
	if n == nil {
		return true // an absent key is not a timestamp to check
	}
	v := strings.TrimSpace(n.Value)
	return timestampDateTimeRe.MatchString(v) || timestampDateRe.MatchString(v)
}

// target checks a link target or a path field for what can be known without
// the bundle (§6), and queues the existence check for when it is known.
func (f *fileLint) target(value, key string, line int, concept bool) {
	what := "the link target %q"
	if key != "" {
		what = "`" + key + "` value %q"
	}
	state, _ := resolveTarget(f.d.dir, value)
	switch state {
	case targetSkip:
		// an empty value, a fragment or an absolute URL: nothing to check
	case targetBadEncoding:
		f.l.emitf("OKF-W010", f.p, line, what+" contains an unencoded space or a bad escape: percent-encode it, as in my%%20concept.md (§6)", value)
	case targetEscapes:
		f.l.emitf("OKF-W019", f.p, line, what+" resolves outside the bundle root: it is external, and capsa never resolves it (§6)", value)
	case targetInBundle:
		f.s.pending = append(f.s.pending, pendingTarget{key: key, target: value, line: line, concept: concept})
	}
}

// body lints the body of one concept: an empty body, a body without a
// heading, the headings (§4.2), a fence that never closes, the wikilinks
// (§6.1), the footnotes (§5.1) and the links (§6).
func (f *fileLint) body() {
	l, d, p, sc := f.l, f.d, f.p, f.sc
	if strings.TrimSpace(d.body()) == "" {
		l.emit("OKF-W014", p, d.close+1, "the body is empty: there is nothing to read, chunk or embed (§4.2)", "")
		return
	}
	if n := len(d.body()); n > GiantBodyBytes {
		l.emitf("CAPSA-W006", p, d.bodyLine(), "the body is %d bytes, over the %d KiB budget of one answer (CAPSA_MCP_MAX_RESULT_BYTES, 32 KiB by default): memory_get pages it and a reader meets it in parts; split it, or give it headings so that its chunks follow its structure", n, GiantBodyBytes/1024)
	}
	if len(sc.headings) == 0 {
		l.emit("OKF-I012", p, sc.firstLine, "the body has no heading: structure helps agents (§4.2)", "")
	}
	f.headingRules()
	if sc.openFence > 0 {
		l.emit("OKF-W013", p, sc.openFence, "the code fence opened here is never closed: everything after it is code, with no headings (§4.2)", "")
	}
	for _, w := range sc.wikilinks {
		l.emit("OKF-W009", p, w.line, wikilinkMessage, "")
	}
	f.footnoteRules()
	for _, ln := range sc.links {
		f.target(ln.target, "", ln.line, false)
	}
}

// headingRules lints every heading of the body (§4.2): a level that skips
// the one before, and a Citations section, the v0.1 form.
func (f *fileLint) headingRules() {
	for _, h := range f.sc.headings {
		if h.from > 0 && h.level > h.from+1 {
			f.l.emitf("OKF-I011", f.p, h.line, "heading levels skip from %s to %s (§4.2: structure helps agents)", strings.Repeat("#", h.from), strings.Repeat("#", h.level))
		}
		if strings.EqualFold(h.text, "Citations") {
			f.l.emit("OKF-W016", f.p, h.line, "a Citations section is the v0.1 form: attribute claims with a footnote whose label is a sources[].id (§4.2, Appendix B)", "")
		}
	}
}

// footnoteRules lints the footnotes of the body (§5.1): a label is the id of
// a `sources` entry. Each missing one is reported once.
func (f *fileLint) footnoteRules() {
	seen := map[string]bool{}
	for _, fn := range f.sc.footnotes {
		if !f.ids[fn.target] && !seen[fn.target] {
			seen[fn.target] = true
			f.l.emitf("OKF-W012", f.p, fn.line, "the footnote [^%s] has no sources entry with that id (§5.1)", fn.target)
		}
	}
}

// A body scan: the headings, the links, the wikilinks and the footnote
// references outside code, with their file lines.
type bodyScan struct {
	headings []bodyHeading
	links    []bodyLink
	// wikilinks and footnotes carry the label in target.
	wikilinks []bodyLink
	footnotes []bodyLink
	// openFence is the line of a fence that never closes; 0 when they balance.
	openFence int
	// computationFence tells whether a fenced block sits in the Computation
	// section (§10.3).
	computationFence bool
	// firstLine is the first non-blank line; 0 when all are blank.
	firstLine int
}

type bodyHeading struct {
	level int
	text  string
	line  int
	// from is the level of the heading before, 0 for the first.
	from int
}

// bodyLink is a link of a line: its target, the rest of the line after
// it (what an index entry says about its concept), and the line.
type bodyLink struct {
	target, tail string
	line         int
}

var (
	// lintInlineLink is the consumer's link, with a destination that may
	// hold a space (the consumer's own regex cannot see those).
	lintInlineLink = regexp.MustCompile(`\[[^\]]*\]\(\s*(<[^>]*>|[^)]*?)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)`)
	lintRefDef     = regexp.MustCompile(`^ {0,3}\[([^\]^][^\]]*)\]:[ \t]*(.*)$`)
	lintTitle      = regexp.MustCompile(`^(.*)[ \t]+(?:"[^"]*"|'[^']*'|\([^)]*\))$`)
	lintWiki       = regexp.MustCompile(`\[\[([^\[\]]+)\]\]`)
	lintFootnote   = regexp.MustCompile(`\[\^([^\]\s]+)\]`)
	lintInlineCode = regexp.MustCompile("`[^`]*`")
)

// scanBody walks the lines of a body that start at file line first: a code
// fence hides its lines from every rule, and so does indented code.
func scanBody(lines []string, first int) *bodyScan {
	sc := &bodyScan{firstLine: firstNonBlank(lines, first)}
	w := &bodyWalk{}
	for i, raw := range lines {
		n := first + i
		t := strings.TrimLeft(raw, " ")
		indent := len(raw) - len(t)
		if w.fenceLen > 0 {
			if closesFence(t, w.fenceChar, w.fenceLen) {
				w.fenceLen = 0
			}
			continue
		}
		if indent <= 3 && opensFence(t) {
			w.openFence(t, n, sc)
			continue
		}
		if level, text, ok := ATXHeading(raw); ok && indent <= 3 {
			w.heading(level, text, n, sc)
		}
		sc.readLine(raw, indent, n)
	}
	if w.fenceLen > 0 {
		sc.openFence = w.openLine
	}
	return sc
}

// firstNonBlank is the file line of the first line that is not blank, the
// first being at file line first; 0 when every line is blank.
func firstNonBlank(lines []string, first int) int {
	for i, raw := range lines {
		if strings.TrimSpace(raw) != "" {
			return first + i
		}
	}
	return 0
}

// bodyWalk is the state of a walk through the lines of a body: the code
// fence open at the line being read, the heading before it, and the
// Computation section (§10.3) a fence may sit in.
type bodyWalk struct {
	fenceChar byte
	fenceLen  int
	// openLine is the file line of the fence that is open.
	openLine int
	// prevLevel is the level of the heading before the line, 0 before the first.
	prevLevel int
	// inComputation tells whether the line is under a Computation heading of
	// level computationLevel.
	inComputation    bool
	computationLevel int
}

// openFence reads a line that opens a fence: inside the Computation section
// it is the computation's fenced block. The walk is outside a fence here, so
// this fence is the one a line never closes.
func (w *bodyWalk) openFence(t string, n int, sc *bodyScan) {
	if w.inComputation {
		sc.computationFence = true
	}
	w.fenceChar, w.fenceLen, w.openLine = t[0], fenceLength(t), n
}

// heading reads a heading line: it closes the Computation section when it
// does not nest under it, opens one when it is the Computation heading, and
// is recorded with the level of the heading before it.
func (w *bodyWalk) heading(level int, text string, n int, sc *bodyScan) {
	if w.inComputation && level <= w.computationLevel {
		w.inComputation = false
	}
	if strings.EqualFold(text, "Computation") {
		w.inComputation, w.computationLevel = true, level
	}
	sc.headings = append(sc.headings, bodyHeading{level: level, text: text, line: n, from: w.prevLevel})
	w.prevLevel = level
}

// readLine collects what one line outside a fence carries: the wikilinks and
// the footnote references wherever on it, and the links unless the line is
// indented code. Inline code is not read.
func (sc *bodyScan) readLine(raw string, indent, n int) {
	line := lintInlineCode.ReplaceAllString(raw, "")
	for _, m := range lintWiki.FindAllStringSubmatch(line, -1) {
		sc.wikilinks = append(sc.wikilinks, bodyLink{target: m[1], line: n})
	}
	for _, m := range lintFootnote.FindAllStringSubmatch(line, -1) {
		sc.footnotes = append(sc.footnotes, bodyLink{target: m[1], line: n})
	}
	if indent >= 4 || strings.HasPrefix(raw, "\t") {
		return // indented code
	}
	for _, m := range lintInlineLink.FindAllStringSubmatchIndex(line, -1) {
		target := strings.TrimSpace(line[m[2]:m[3]])
		sc.links = append(sc.links, bodyLink{target: strings.Trim(target, "<>"), tail: line[m[1]:], line: n})
	}
	if m := lintRefDef.FindStringSubmatch(line); m != nil {
		sc.links = append(sc.links, bodyLink{target: refTarget(m[2]), line: n})
	}
}

// refTarget is the destination of a reference definition, with its optional
// title taken off.
func refTarget(rest string) string {
	s := strings.TrimSpace(rest)
	if strings.HasPrefix(s, "<") {
		if end := strings.Index(s, ">"); end >= 0 {
			return s[1:end]
		}
	}
	if m := lintTitle.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return s
}

func opensFence(t string) bool {
	if len(t) < 3 || t[0] != '`' && t[0] != '~' {
		return false
	}
	n := fenceLength(t)
	if n < 3 {
		return false
	}
	return t[0] == '~' || !strings.Contains(t[n:], "`") // the info string of a backtick fence has no backtick
}

// closesFence tells whether t closes the fence: the same character, at
// least as long, and nothing else but spaces.
func closesFence(t string, c byte, length int) bool {
	if t == "" || t[0] != c || fenceLength(t) < length {
		return false
	}
	return strings.TrimSpace(t[fenceLength(t):]) == ""
}

func fenceLength(t string) int {
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	return n
}

// quoteValue quotes a vocabulary value for a message, cut short.
func quoteValue(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 40 {
		r = append(r[:39], '…')
	}
	return strconv.Quote(string(r))
}
