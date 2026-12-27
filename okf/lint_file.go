package okf

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// fileDoc is one file opened for linting. Its lines are read as ParseConcept reads them (byte order mark
// stripped, every line end a line feed); the frontmatter is kept twice, as the YAML tree (a file line for every key) and
// as the decoded mapping (the values as the consumer reads them).
type fileDoc struct {
	path, dir      string
	lines          []string
	hasFrontmatter bool
	// close is the index of the closing "---" line, -1 when the block never closes.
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
	norm := normaliseLineEnds(text)
	d.lines = strings.Split(norm, "\n")
	if sp, ok := findFrontmatter(norm); ok {
		d.hasFrontmatter = true
		d.close = strings.Count(norm[:sp.closeAt], "\n") // the closing line's index: one line feed per line before it
	} else {
		d.hasFrontmatter = sp.open > 0 // an opening line whose block never closes: OKF-E001 below
	}
	return d
}

// tagNull is the YAML tag of a null node: a key set to null or to `~` reads as absent (§11.2 rule 1).
const tagNull = "!!null"

var yamlLineRe = regexp.MustCompile(`line (\d+)`)

// yamlNoScalarKey is the sentence of a TypeError: the decoder's message quotes a value of the file (up to
// seven characters of it), so the cause is the linter's own. Read into a map of any, a frontmatter that
// is a mapping fails so when a key is not a scalar — a list or a block where a key is written as one line.
const yamlNoScalarKey = "a key of the block is a list or a block, not the one line a key is written as"

// yamlCause ends OKF-E001's sentence with the cause: «: » and the parser's problem for a plain error of
// the parser, «: » and the sentence of a TypeError, and nothing for an error whose words are not the
// parser's or quote a value of the file — an anchor's name. The file's text never enters a finding.
func yamlCause(err error) string {
	if _, isType := errors.AsType[*yaml.TypeError](err); isType {
		return ": " + yamlNoScalarKey
	}
	if reason := YAMLReason(err); reason != "" {
		return ": " + reason
	}
	return ""
}

// parse lints the frontmatter block (§4, §11.1) and reads it; it reports false when the block cannot be read. A file without frontmatter parses.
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
		l.emitf("OKF-E001", d.path, d.blockLine(err), "the frontmatter does not parse as YAML (§4)%s", yamlCause(err))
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
			l.emitf("OKF-E001", d.path, d.blockLine(err), "the frontmatter does not parse as YAML (§4)%s", yamlCause(err))
		}
		return false
	}
	return true
}

// duplicateKeys reports every top-level key the block repeats (§4) and whether it found any.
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

// asWritten names a top-level value as the file holds it: a scalar's text, else the shape's name.
func (d *fileDoc) asWritten(k string) string {
	_, v := d.key(k)
	switch {
	case v == nil || v.Tag == tagNull:
		return "nothing"
	case v.Kind == yaml.SequenceNode:
		return "a list"
	case v.Kind != yaml.ScalarNode:
		return "a mapping"
	}
	return quoteValue(v.Value)
}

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

// items lists the entries of a list field (§11.2 rule 2): a sequence as it is, a bare mapping as one item, anything else as none.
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

// mappingsOf is items over a decoded value, index by index; nil marks an entry that is not a mapping.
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

// file lints one Markdown file: id is the concept id, c the parsed concept when the caller has it (nil: parsed here).
func (l *linter) file(id, dir string, raw []byte, c *Concept) {
	p := id + ".md"
	d := l.openDoc(p, dir, raw)
	if d.fatal != nil {
		l.findings = append(l.findings, *d.fatal)
		return
	}
	// Before the parse: a block that never closes (OKF-E001) is stored by --wrap all the same, and a key in it is a key.
	l.secrets(d)
	parsed := l.parse(d)
	l.personal(d) // after the parse: a frontmatter line is placed by the key the tree gives it
	if !parsed {
		return
	}
	if !d.hasFrontmatter {
		l.emit("OKF-I014", p, 1, "not a concept: the file has no frontmatter; capsa skips it on import (import --wrap stores it as a Document) and memory_store refuses it (§3.2)", "")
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
	s := &conceptSummary{id: id, dir: d.dir, typ: c.Type, current: c.IsCurrent(), title: c.Title, titleLine: d.keyLine("title"),
		deprecated: c.Status == StatusDeprecated}
	l.concepts[id] = s
	f := &fileLint{l: l, d: d, c: c, s: s, p: p, sc: scanBody(d.bodyLines(), d.bodyLine())}
	f.frontmatter()
	f.body()
	f.whole()
	l.requiredFields(d, c)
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

// frontmatter lints the frontmatter of one concept, a rule group at a time, in the order of the spec.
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
	f.mapped()
}

// unknownKeys reports every top-level key that is neither OKF v0.3's, an `x-` extension key nor a field the manifest maps (CAPSA-W005).
func (f *fileLint) unknownKeys() {
	if f.d.root == nil {
		return
	}
	for i := 0; i+1 < len(f.d.root.Content); i += 2 {
		k := f.d.root.Content[i]
		_, mapped := f.l.mapped[k.Value]
		if !knownKeys[k.Value] && !strings.HasPrefix(k.Value, "x-") && !mapped {
			f.l.emitf("CAPSA-W005", f.p, f.d.fileLine(k), "the key %q is neither in OKF v0.3's frontmatter vocabulary nor x-prefixed: capsa keeps it in the file as written and neither reads nor ranks it; name your own keys x-<producer>-<name> (§4.1)", k.Value)
		}
	}
}

// identifiers lints the title and the description (§4.1); both have a fix.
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
		if prose := FirstProseLine(d.body()); prose != "" {
			fix = "add description from the first prose line"
		}
		l.emit("OKF-I002", p, d.typeLine(), "no description: search snippets and index entries have nothing to show (§4.1)", fix)
	}
}

// status lints the status (§5.4); a Task has the statuses of the Task model instead.
func (f *fileLint) status() {
	l, d, c, p := f.l, f.d, f.c, f.p
	_, statusNode := d.key("status")
	hasStatus := statusNode != nil && statusNode.Tag != tagNull && strings.TrimSpace(statusNode.Value) != ""
	if c.Type == TaskType {
		if hasStatus && !IsTaskStatus(c.Status) {
			l.emitf("CAPSA-W002", p, d.keyLine("status"), "task status %s is not one of open, in_progress, done, failed, cancelled", quoteValue(c.Status))
		}
		f.rank()
		f.assign()
		f.receipt()
	} else if c.Status != StatusStable && c.Status != StatusDraft && c.Status != StatusDeprecated {
		l.emitf("OKF-W006", p, d.keyLine("status"), "status %s is not draft, stable or deprecated; capsa excludes the concept from current knowledge (§5.4)", quoteValue(c.Status))
	}
}

// rank lints a Task's rank (x-capsa-rank): an integer; any other value warns here and leaves the stored rank alone.
func (f *fileLint) rank() {
	if _, v := f.d.key(RankKey); v != nil && f.c.TaskRank() == nil {
		f.l.emitf("CAPSA-W004", f.p, f.d.keyLine(RankKey), "task rank %s is not an integer", RankKey)
	}
}

// assign lints a Task's addressee (x-capsa-assign): one login on one line, as the accounts are named (ValidLogin
// judges the value as written). A list, a second line or another form — an upper-case letter, a space, another
// character, past the grammar's length — warns here, and a write refuses the file. Whether the installation has
// the account is the write's to judge.
func (f *fileLint) assign() {
	if f.c.TaskAssignMalformed() {
		f.l.emitf("CAPSA-W013", f.p, f.d.keyLine(AssignKey), "task addressee %s is not one login as the accounts are named: a list, a second line, an upper-case letter, a space, another character or past %d bytes", AssignKey, loginMaxBytes)
	}
}

// receipt lints a Task's receipt (x-capsa-receipt) and its reason (x-capsa-receipt-reason) the way the
// reader reads them (Concept.TaskReceipt): the receipt is seen or declined, and any other value reads as
// no receipt — which is why this warns where a write refuses. A decline names its reason; a reason stands
// beside a decline alone. Nothing of a receipt is rewritten by a machine, so the rule has no fix.
func (f *fileLint) receipt() {
	_, val := f.d.key(ReceiptKey)
	s, _ := f.d.fm[ReceiptKey].(string)
	_, reason := f.d.key(ReceiptReasonKey)
	reasonStands := reason != nil && reason.Tag != tagNull && strings.TrimSpace(reason.Value) != ""
	switch {
	case val != nil && s != ReceiptSeen && s != ReceiptDeclined:
		f.l.emitf("CAPSA-W014", f.p, f.d.keyLine(ReceiptKey), "task receipt %s holds %s, which is neither seen nor declined: a reader takes it for no receipt", ReceiptKey, f.d.asWritten(ReceiptKey))
	case s == ReceiptDeclined && !reasonStands:
		f.l.emitf("CAPSA-W014", f.p, f.d.keyLine(ReceiptKey), "task receipt %s is declined and names no reason: say why the task was declined under %s", ReceiptKey, ReceiptReasonKey)
	case reasonStands && s != ReceiptDeclined:
		f.l.emitf("CAPSA-W014", f.p, f.d.keyLine(ReceiptReasonKey), "%s stands beside a receipt that is seen or with no receipt at all: a reason goes with a decline alone", ReceiptReasonKey)
	}
}

// successor lints superseded_by (§5.4): it has a meaning only under status: deprecated.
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
		f.timestamp(gm["at"], "generated.at", datedValue(gv).field("at"), d.fileLine(gk))
	}
}

// verified lints every `verified` event (§5.2); an entry without both `by` and `at` is ignored by a consumer (§11.2 rule 3).
// A list and an event reached through a YAML alias are read as the consumer reads them, and a finding is on the
// alias-use line, as OKF-W025's is.
func (f *fileLint) verified() {
	l, d, p := f.l, f.d, f.p
	_, vv := d.key("verified")
	events := mappingsOf(d.fm["verified"])
	for i, item := range datedValue(vv).entries() {
		m, n := at(events, i), item.node
		line := item.line(d, d.keyLine("verified"))
		if m == nil || str(m["by"]) == "" || isNull(m["at"]) {
			l.emitf("OKF-W004", p, line, "verified[%d] needs `by` and `at`; consumers ignore it (§5.2)", i)
			continue
		}
		f.actor(m["by"], fmt.Sprintf("verified[%d].by", i), sub(n, "by"), line)
		f.timestamp(m["at"], fmt.Sprintf("verified[%d].at", i), item.field("at"), line)
	}
}

// verificationCurrent reports a concept none of whose `verified` events is as late as generated.at (§5.3).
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
	for i, item := range datedValue(sv).entries() {
		m := at(sources, i)
		if m == nil || str(m["resource"]) == "" {
			l.emitf("OKF-W004", p, item.line(d, d.keyLine("sources")), "sources[%d] needs `resource`; consumers ignore it (§5.1)", i)
			continue
		}
		f.source(i, item, item.line(d, d.keyLine("sources")), m)
	}
	f.askURL(str(d.fm["resource"]), "resource", d.keyLine("resource"))
	if r := str(d.fm["resource"]); looksLikePath(r) {
		f.target(r, "resource", d.keyLine("resource"), false)
	}
}

// source lints one `sources` entry (§5.1) and remembers its id for the footnotes of the body. e is the entry on
// the way to its values — an alias is followed —, and line the file line it is read on: the alias-use line when it
// came through one.
func (f *fileLint) source(i int, e dated, line int, m map[string]any) {
	l, d, p := f.l, f.d, f.p
	if id := str(m["id"]); id != "" {
		if f.ids[id] {
			l.emitf("OKF-W022", p, e.field("id").line(d, line), "two sources entries share the id %q: a footnote cannot tell them apart (§5.1)", id)
		}
		f.ids[id] = true
	}
	if a := m["author"]; !isNull(a) && !actorOK(str(a)) {
		l.emitf("OKF-W005", p, e.field("author").line(d, line), "sources[%d].author is not an actor: write <scheme>:<id> (human:alice) or <tool>/<model> (§7)", i)
	}
	f.timestamp(m["last_modified"], fmt.Sprintf("sources[%d].last_modified", i), e.field("last_modified"), line)
	f.askURL(str(m["resource"]), fmt.Sprintf("sources[%d].resource", i), e.field("resource").line(d, line))
	if looksLikePath(str(m["resource"])) {
		f.target(str(m["resource"]), fmt.Sprintf("sources[%d].resource", i), e.field("resource").line(d, line), false)
	}
}

// tags lints the `tags` key (§4.1, §11.2 rule 2).
func (f *fileLint) tags() {
	if t, _ := f.d.fm["tags"].(string); strings.TrimSpace(t) != "" {
		f.l.emit("OKF-W021", f.p, f.d.keyLine("tags"), "tags is a scalar, not a YAML list: capsa reads it as ONE tag and never splits it at commas (§4.1, §11.2)", "")
	}
}

// typeKeys lints the keys only some types carry: an Attested Computation's (§10) and a Task's dependencies.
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

// parameters lints the `parameters` of an Attested Computation (§10.2); an entry without `name` and `type` is ignored by a consumer.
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

// timestamp checks one timestamp (§5) against its scalar as written, not against the parsed value. An alias is
// read as the consumer reads it — the value it stands for —, and the finding is on the alias-use line, as
// OKF-W025's is.
func (f *fileLint) timestamp(v any, field string, w dated, fallback int) {
	if isNull(v) || timestampOK(w.node) {
		return
	}
	f.l.emitf("OKF-W002", f.p, w.line(f.d, fallback), "%s is not an RFC 3339 date-time with an offset (2026-06-30T14:00:00Z), nor a full-date (2026-06-30); capsa reads it as absent (§5)", field)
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

// timestampOK tells whether a timestamp node is written in one of the two forms of §5.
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
	case targetBadEncoding:
		f.l.emitf("OKF-W010", f.p, line, what+" contains an unencoded space or a bad escape: percent-encode it, as in my%%20concept.md (§6)", value)
	case targetEscapes:
		f.l.emitf("OKF-W019", f.p, line, what+" resolves outside the bundle root: it is external, and capsa never resolves it (§6)", value)
	case targetInBundle:
		f.s.pending = append(f.s.pending, pendingTarget{key: key, target: value, line: line, concept: concept})
	}
}

// mapped queues the values of the fields the manifest maps: each names a concept, as a link does, and is judged once the bundle is known.
func (f *fileLint) mapped() {
	for _, m := range f.c.mappedLinks(f.l.mapped) {
		line := f.d.keyLine(m.field)
		if _, v := f.d.key(m.field); v != nil && m.at >= 0 && m.at < len(v.Content) {
			line = f.d.fileLine(v.Content[m.at]) // its own line in a list
		}
		f.s.pending = append(f.s.pending, pendingTarget{key: m.field, target: m.value, line: line, mapped: true})
	}
}

// body lints the body of one concept (§4.2, §5.1, §6).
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
		f.askURL(ln.target, "", ln.line)
	}
}

// headingRules lints every heading of the body (§4.2).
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

// footnoteRules lints the footnotes of the body (§5.1); each missing label is reported once.
func (f *fileLint) footnoteRules() {
	seen := map[string]bool{}
	for _, fn := range f.sc.footnotes {
		if !f.ids[fn.target] && !seen[fn.target] {
			seen[fn.target] = true
			f.l.emitf("OKF-W012", f.p, fn.line, "the footnote [^%s] has no sources entry with that id (§5.1)", fn.target)
		}
	}
}

// A body scan: the headings, the links, the wikilinks and the footnote references outside code, with their file lines.
type bodyScan struct {
	headings []bodyHeading
	links    []bodyLink
	// wikilinks and footnotes carry the label in target.
	wikilinks []bodyLink
	footnotes []bodyLink
	// openFence is the line of a fence that never closes; 0 when they balance.
	openFence int
	// computationFence is whether a fenced block sits in the Computation section (§10.3).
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
	// lintInlineLink is the consumer's link, with a destination that may hold a space, which the consumer's own regex cannot see.
	lintInlineLink = regexp.MustCompile(`\[[^\]]*\]\(\s*(<[^>]*>|[^)]*?)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)`)
	lintRefDef     = regexp.MustCompile(`^ {0,3}\[([^\]^][^\]]*)\]:[ \t]*(.*)$`)
	lintTitle      = regexp.MustCompile(`^(.*)[ \t]+(?:"[^"]*"|'[^']*'|\([^)]*\))$`)
	lintWiki       = regexp.MustCompile(`\[\[([^\[\]]+)\]\]`)
	lintFootnote   = regexp.MustCompile(`\[\^([^\]\s]+)\]`)
	lintInlineCode = regexp.MustCompile("`[^`]*`")
)

// scanBody walks the lines of a body that start at file line first; a code fence and indented code hide their lines from every rule.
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

// firstNonBlank is the file line of the first line that is not blank (the first is at file line first); 0 when all are blank.
func firstNonBlank(lines []string, first int) int {
	for i, raw := range lines {
		if strings.TrimSpace(raw) != "" {
			return first + i
		}
	}
	return 0
}

// bodyWalk is the state of a walk through a body: the fence open at the line being read, the heading before it, the Computation section (§10.3).
type bodyWalk struct {
	fenceChar byte
	fenceLen  int
	// openLine is the file line of the fence that is open.
	openLine int
	// prevLevel is the level of the heading before the line, 0 before the first.
	prevLevel int
	// inComputation tells whether the line is under a Computation heading of level computationLevel.
	inComputation    bool
	computationLevel int
}

// openFence reads a line that opens a fence: inside the Computation section it is the computation's fenced block.
// A fence is opened only from outside one, so the last opened is the one never closed.
func (w *bodyWalk) openFence(t string, n int, sc *bodyScan) {
	if w.inComputation {
		sc.computationFence = true
	}
	w.fenceChar, w.fenceLen, w.openLine = t[0], fenceLength(t), n
}

// heading reads a heading line: it closes or opens the Computation section and is recorded with the level of the heading before it.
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

// readLine collects what one line outside a fence carries; inline code is not read, and indented code has no links.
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

// refTarget is the destination of a reference definition, its optional title taken off.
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

// closesFence tells whether t closes the fence: the same character, at least as long, nothing else but spaces.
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
