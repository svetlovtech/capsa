// Command fidelity is the Go side of the experiment's comparison.
//
// The experiment ports the package okf to Rust (experiment/okf-rs). This program reads the corpus as any
// caller of the package does and prints one line per fact — the bundle, the path, the field and a value —
// in a form the Rust port prints again: no two ways of writing one fact differ, for the keys of a mapping
// stand in byte order, a string is quoted once, a number is in Go's shortest form, and the three names
// of a fact — its bundle, its path and its field — are written through key. With -compare it sets
// two such dumps against each other: a fact the Rust side prints must be the Go side's fact; a fact the Go
// side prints and the Rust side does not yet is pending, for a port made file by file can only tighten.
//
// It is a main package of the experiment alone: it imports okf and the standard library, and nothing of the
// tree reads it.
//
// Usage:
//
//	fidelity [-now RFC3339] DIR...          a bundle, or a directory of fuzz corpora by the name fuzz
//	fidelity -compare [-complete] GO RS     two dumps set against each other; exit 1 on a difference
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/okf"
)

// fixedNow is the instant the staleness rule compares against on both sides: the job reads no clock.
const fixedNow = "2026-12-26T00:00:00Z"

// seedFamilies are the fuzz corpora a directory of seeds is read through: the three functions of okf whose
// inputs are text alone.
var seedFamilies = []string{"FuzzParseConcept", "FuzzChunkBody", "FuzzResolvePath"}

func main() {
	compare := flag.Bool("compare", false, "the two arguments are dumps, the Go side's and the Rust side's, set against each other")
	complete := flag.Bool("complete", false, "with -compare: a fact the Rust side does not print is a difference")
	nowFlag := flag.String("now", fixedNow, "the instant the staleness rule compares against, RFC 3339")
	flag.Parse()
	now, err := time.Parse(time.RFC3339, *nowFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fidelity: -now:", err)
		os.Exit(2)
	}
	if *compare {
		if flag.NArg() != 2 {
			fmt.Fprintln(os.Stderr, "usage: fidelity -compare [-complete] GO RS")
			os.Exit(2)
		}
		os.Exit(runCompare(flag.Arg(0), flag.Arg(1), *complete))
	}
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: fidelity [-now RFC3339] DIR...")
		os.Exit(2)
	}
	d := &dumper{w: bufio.NewWriter(os.Stdout), now: now}
	for _, dir := range flag.Args() {
		if filepath.Base(dir) == "fuzz" {
			d.ofSeeds(dir)
		} else {
			d.ofBundle(dir)
		}
		if d.err != nil {
			break
		}
	}
	if d.err == nil {
		d.err = d.w.Flush()
	}
	if d.err != nil {
		fmt.Fprintln(os.Stderr, "fidelity:", d.err)
		os.Exit(1)
	}
}

// dumper prints the facts; the first error ends the printing and is main's to report.
type dumper struct {
	w      *bufio.Writer
	now    time.Time
	bundle string
	err    error
}

func (d *dumper) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// fact prints one line: the bundle, the path, the field and the value as show writes it. The three names
// go through key: a file's name and a frontmatter key may hold a tab, a line feed or a percent sign, and
// a line of the dump is cut by its tabs.
func (d *dumper) fact(rel, field, value string) {
	if d.err == nil {
		_, d.err = fmt.Fprintf(d.w, "%s\t%s\t%s\t%s\n", key(d.bundle), key(rel), key(field), value)
	}
}

// key writes one of a fact's three names — the bundle, the path or the field — so that a tab, a line feed,
// a carriage return or a percent sign in it does not cut the line or move a byte into another column: each
// of the four is `%XX` in upper case, and no other byte changes. The Rust port writes the same.
func key(s string) string {
	if !strings.ContainsAny(s, "%\t\n\r") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		switch c := s[i]; c {
		case '%':
			b.WriteString("%25")
		case '\t':
			b.WriteString("%09")
		case '\n':
			b.WriteString("%0A")
		case '\r':
			b.WriteString("%0D")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// errBadKey is a name in a dump that no dumper wrote: a percent sign that two hex digits do not follow, or
// an escape of a byte key never writes.
var errBadKey = errors.New("a name that is not written by a dumper")

// unkey reads back what key wrote. The hex digits are read in either case.
func unkey(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
			return "", errBadKey
		}
		c := unhex(s[i+1])<<4 | unhex(s[i+2])
		if c != '%' && c != '\t' && c != '\n' && c != '\r' {
			return "", errBadKey
		}
		b.WriteByte(c)
		i += 2
	}
	return b.String(), nil
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

func (d *dumper) factv(rel, field string, v any) { d.fact(rel, field, show(v)) }

// ofBundle prints the facts of a bundle: the scan's lists, the root index's manifest, the edges, and of every
// concept its fields, its frontmatter and its chunks; then the linter's rule ids with their lines.
func (d *dumper) ofBundle(dir string) {
	d.bundle = dir
	b, err := okf.ScanBundle(dir)
	if err != nil {
		d.fail(err)
		return
	}
	d.factv(".", "version", b.Version)
	d.factv(".", "title", b.Title)
	d.factv(".", "description", b.Description)
	d.factv(".", "assets", b.Assets)
	d.factv(".", "nonconcepts", b.NonConcepts)
	d.factv(".", "skipped", b.Skipped)
	d.factv(".", "excluded", b.Excluded)
	d.factv(".", "bom", b.ByteOrderMark)
	reserved := make([]string, len(b.Reserved))
	for i, r := range b.Reserved {
		reserved[i] = r.Path
	}
	d.factv(".", "reserved", reserved)
	d.factv(".", "manifest.write", b.Manifest.Write)
	d.factv(".", "manifest.read_only", b.Manifest.ReadOnly())
	d.factv(".", "manifest.default", b.Manifest.IsDefault())
	d.factv(".", "manifest.links", b.Manifest.Links)
	edges := b.Edges()
	lines := make([]string, len(edges))
	for i, e := range edges {
		lines[i] = e.From + " " + e.To + " " + e.Kind
	}
	sort.Strings(lines)
	d.factv(".", "edges", lines)
	for _, fe := range b.FileErrors {
		// The text of the error is each implementation's own; its class is the fact.
		d.fact(fe.Path, "error", "s:frontmatter")
	}
	for _, c := range b.Concepts {
		d.concept(c.ID+".md", c)
	}
	report, err := okf.LintBundle(b, okf.LintOptions{Now: d.now})
	if err != nil {
		d.fail(err)
		return
	}
	for i := 0; i < len(report.Findings); {
		f := report.Findings[i]
		var rules []string
		for j := i; j < len(report.Findings) && report.Findings[j].Path == f.Path && report.Findings[j].Line == f.Line; j++ {
			rules = append(rules, report.Findings[j].Rule)
		}
		d.factv(f.Path, fmt.Sprintf("lint.%d", f.Line), rules)
		i += len(rules)
	}
}

// concept prints the facts of one parsed concept: every field the product reads, every key of its
// frontmatter in byte order, and its chunks.
func (d *dumper) concept(rel string, c *okf.Concept) {
	d.factv(rel, "type", c.Type)
	d.factv(rel, "dir", c.Dir)
	d.factv(rel, "title", c.Title)
	d.factv(rel, "description", c.Description)
	d.factv(rel, "tags", c.Tags)
	d.factv(rel, "status", c.Status)
	d.factv(rel, "current", c.IsCurrent())
	d.factv(rel, "stale", c.IsStale(d.now))
	d.factv(rel, "stale_malformed", c.StaleMalformed)
	d.factv(rel, "superseded_by", c.SupersededBy)
	d.factv(rel, "trust_tier", c.TrustTier())
	d.factv(rel, "links", c.Links)
	if c.StaleAfter == nil {
		d.fact(rel, "stale_after", "null")
	} else {
		d.factv(rel, "stale_after", *c.StaleAfter)
	}
	if c.Generated == nil {
		d.fact(rel, "generated", "null")
	} else {
		d.factv(rel, "generated", event(*c.Generated))
	}
	verified := make([]string, len(c.Verified))
	for i, e := range c.Verified {
		verified[i] = event(e)
	}
	d.factv(rel, "verified", verified)
	sources := make([]string, len(c.Sources))
	for i, s := range c.Sources {
		sources[i] = show(map[string]string{"id": s.ID, "resource": s.Resource, "title": s.Title})
	}
	d.factv(rel, "sources", sources)
	d.factv(rel, "body", c.Body)
	keys := make([]string, 0, len(c.Frontmatter))
	for k := range c.Frontmatter {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		d.factv(rel, "fm."+k, c.Frontmatter[k])
	}
	d.chunks(rel, okf.ChunkBody(c.Body, okf.DefaultChunkOptions()))
}

// event is a `generated` or `verified` entry as a mapping: `by`, `has_at`, and `at` when it has one.
func event(e okf.Event) string {
	m := map[string]any{"by": e.By, "has_at": e.HasAt}
	if e.HasAt {
		m["at"] = e.At
	}
	return show(m)
}

func (d *dumper) chunks(rel string, cs []okf.Chunk) {
	d.factv(rel, "chunks", len(cs))
	for _, c := range cs {
		d.factv(rel, fmt.Sprintf("chunk.%d.heading", c.Ord), c.Heading)
		d.factv(rel, fmt.Sprintf("chunk.%d.text", c.Ord), c.Text)
	}
}

// ofSeeds prints the facts of a directory of Go fuzz corpora: every file of a family is one input.
func (d *dumper) ofSeeds(dir string) {
	d.bundle = dir
	for _, fam := range seedFamilies {
		entries, err := os.ReadDir(filepath.Join(dir, fam))
		if err != nil {
			if !os.IsNotExist(err) {
				d.fail(err)
			}
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			file := filepath.Join(dir, fam, e.Name())
			vals, err := corpus(file)
			if err != nil {
				d.fail(err)
				return
			}
			d.ofSeed(fam+"/"+e.Name(), fam, vals)
			if d.err != nil {
				return
			}
		}
	}
}

// ofSeed prints the facts of one seed of a family, as the Go fuzz function reads its arguments
// (okf/fuzz_test.go, okf/chunk_fuzz_test.go): the inputs, then what the function answers.
func (d *dumper) ofSeed(name, fam string, vals []corpusValue) {
	inputs := make([]any, len(vals))
	for i, v := range vals {
		if v.kind == "int" {
			n, _ := strconv.Atoi(v.text)
			inputs[i] = n
		} else {
			inputs[i] = v.text
		}
	}
	d.factv(name, "input", inputs)
	if d.err != nil {
		return
	}
	switch fam {
	case "FuzzParseConcept":
		if len(vals) != 2 || vals[0].kind != "[]byte" || vals[1].kind != "string" {
			d.fail(fmt.Errorf("%s: the arguments are a byte slice and a string", name))
			return
		}
		dir := vals[1].text
		// The fuzz function reads a directory that is a clean local path, and the root otherwise.
		if dir != "" && (path.Clean(dir) != dir || !filepath.IsLocal(filepath.FromSlash(dir))) {
			dir = ""
		}
		c, err := okf.ParseConcept("concepts/fuzz", dir, []byte(vals[0].text))
		switch {
		case errors.Is(err, okf.ErrNotConcept):
			d.factv(name, "dir", dir)
			d.fact(name, "parse", "s:notconcept")
		case err != nil:
			d.factv(name, "dir", dir)
			d.fact(name, "parse", "s:error")
		default:
			d.fact(name, "parse", "s:ok")
			d.concept(name, c)
		}
	case "FuzzChunkBody":
		if len(vals) != 3 || vals[0].kind != "string" || vals[1].kind != "int" || vals[2].kind != "int" {
			d.fail(fmt.Errorf("%s: the arguments are a string and two integers", name))
			return
		}
		minSize, _ := strconv.Atoi(vals[1].text)
		maxSize, _ := strconv.Atoi(vals[2].text)
		d.chunks(name, okf.ChunkBody(vals[0].text, okf.ChunkOptions{Min: minSize, Max: maxSize}))
	case "FuzzResolvePath":
		if len(vals) != 2 || vals[0].kind != "string" || vals[1].kind != "string" {
			d.fail(fmt.Errorf("%s: the arguments are two strings", name))
			return
		}
		p, in := okf.ResolvePath(vals[0].text, vals[1].text)
		d.factv(name, "path", p)
		d.factv(name, "in", in)
	}
}

// corpusValue is one value of a Go fuzz corpus file: its type as the corpus names it, and its text — for
// an integer its decimal form, for a byte slice the bytes themselves.
type corpusValue struct {
	kind, text string
}

// corpus reads a Go fuzz corpus file: its first line names the version, every next line is one value as
// the corpus writes it — `string("…")`, `[]byte("…")` or `int(…)`.
func corpus(file string) ([]corpusValue, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	var vals []corpusValue
	for _, l := range strings.Split(string(data), "\n")[1:] {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		kind, rest, ok := strings.Cut(l, "(")
		if !ok || !strings.HasSuffix(rest, ")") || (kind != "string" && kind != "[]byte" && kind != "int") {
			return nil, fmt.Errorf("%s: a corpus line that is not a string, a byte slice or an integer", filepath.Base(file))
		}
		text := rest[:len(rest)-1]
		if kind != "int" {
			text, err = strconv.Unquote(text)
		} else if _, err = strconv.Atoi(text); err != nil {
			err = fmt.Errorf("an integer: %w", err)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		vals = append(vals, corpusValue{kind, text})
	}
	return vals, nil
}

// show writes a value of a parsed frontmatter, or of a fact, so that two implementations write it alike: a
// type letter and a colon, then null; a string quoted once, as quote writes it; a bool; an
// integer; a float in Go's shortest form; a timestamp in RFC 3339 with its nanoseconds; a sequence in
// square brackets and a mapping in braces, its keys in byte order.
func show(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return "s:" + quote(t)
	case bool:
		return "b:" + strconv.FormatBool(t)
	case int:
		return "i:" + strconv.Itoa(t)
	case int64:
		return "i:" + strconv.FormatInt(t, 10)
	case uint64:
		return "u:" + strconv.FormatUint(t, 10)
	case float64:
		return "f:" + strconv.FormatFloat(t, 'g', -1, 64)
	case time.Time:
		return "t:" + t.Format(time.RFC3339Nano)
	case []string:
		parts := make([]string, len(t))
		for i, s := range t {
			parts[i] = show(s)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []any:
		parts := make([]string, len(t))
		for i, s := range t {
			parts[i] = show(s)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]string:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = quote(k) + "=" + show(t[k])
		}
		return "{" + strings.Join(parts, ",") + "}"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = quote(k) + "=" + show(t[k])
		}
		return "{" + strings.Join(parts, ",") + "}"
	case map[any]any:
		keys := make([]string, 0, len(t))
		shown := map[string]any{}
		for k := range t {
			s := show(k)
			keys = append(keys, s)
			shown[s] = t[k]
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + "=" + show(shown[k])
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	return "?:" + quote(fmt.Sprintf("%T", v))
}

// quote writes a string between double quotes: the quote, the backslash, line feed, carriage return and
// tab as their two-character escapes, any other byte under 0x20 as `\u00xx`, a byte that is not UTF-8 —
// a corpus seed holds them, and a port must not lose one — as `\xNN`, and every other character as it
// is. Two strings never read alike: the port is held to every byte.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
			i++
		case '\\':
			b.WriteString(`\\`)
			i++
		case '\n':
			b.WriteString(`\n`)
			i++
		case '\r':
			b.WriteString(`\r`)
			i++
		case '\t':
			b.WriteString(`\t`)
			i++
		default:
			switch {
			case c < 0x20:
				fmt.Fprintf(&b, `\u%04x`, c)
				i++
			case c < utf8.RuneSelf:
				b.WriteByte(c)
				i++
			default:
				_, size := utf8.DecodeRuneInString(s[i:])
				if size == 1 {
					fmt.Fprintf(&b, `\x%02x`, c)
				} else {
					b.WriteString(s[i : i+size])
				}
				i += size
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// factKey is what a fact is known by: the bundle, the path and the field. A key may carry more than one
// fact on a line (the lint rules of a line are one fact; a dumper may write a key twice).
type factKey struct {
	bundle, path, field string
}

type tally struct {
	goSide, equal, pending, different, extra int
	// design counts the facts the port answers differently by design, each named by byDesign.
	design int
}

// byDesign names every fact the port answers differently BY DESIGN, with its reason. The comparison
// counts such a fact apart, prints its line and does not fail on it; a difference named nowhere here is
// one, whoever makes it. The key is the path alone: the corpus is read under whatever name the job gives
// it. A field names itself; one ending in a dot names every field under it.
var byDesign = map[string]struct {
	fields []string
	reason string
}{
	"FuzzParseConcept/df92bd5773d4229b": {
		fields: []string{"body", "links", "chunk."},
		reason: "an invalid byte in a body — a Go string keeps it, a Rust str is UTF-8 and the port reads U+FFFD in its place",
	},
}

// byDesignReason is the reason a fact is named by design, or "" when it is not.
func byDesignReason(factPath, field string) string {
	d, ok := byDesign[factPath]
	if !ok {
		return ""
	}
	for _, f := range d.fields {
		if f == field || strings.HasSuffix(f, ".") && strings.HasPrefix(field, f) {
			return d.reason
		}
	}
	return ""
}

// runCompare sets two dumps against each other and prints the table. A key the Rust side prints must carry
// the Go side's values: the first that does not is named with its file and its field — never with the
// values, for a fact may be a body or a chunk, and content reaches no log and no summary (AGENTS.md,
// rule 1); its size in bytes stands in their place. A fact byDesign names is printed as such, with its
// reason, and is no difference. A key the Go side prints alone is pending — the port is made file by
// file — and complete makes it a difference. The status is 1 on a difference, 2 on a dump that does not
// read.
func runCompare(goFile, rsFile string, complete bool) int {
	goD, err := readDump(goFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fidelity:", err)
		return 2
	}
	rsD, err := readDump(rsFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fidelity:", err)
		return 2
	}
	bundles := map[string]*tally{}
	of := func(bundle string) *tally {
		t := bundles[bundle]
		if t == nil {
			t = &tally{}
			bundles[bundle] = t
		}
		return t
	}
	first := ""
	var design []string
	for k, rv := range rsD {
		gv := goD[k]
		t := of(k.bundle)
		t.goSide += len(gv)
		why := byDesignReason(k.path, k.field)
		switch {
		case len(gv) == 0:
			t.extra += len(rv)
			if first == "" {
				first = fmt.Sprintf("First difference — %s %s %s: the Rust side prints a fact the Go side does not (%s)", k.bundle, k.path, k.field, size(rv[0]))
			}
		case why != "" && !equal(rv, gv):
			t.design += len(rv)
			design = append(design, fmt.Sprintf("By design — %s %s %s: %s.", k.bundle, k.path, k.field, why))
		case !equal(rv, gv):
			t.different += len(rv)
			if first == "" {
				first = fmt.Sprintf("First difference — %s %s %s: the two sides' values differ (go: %s, rs: %s)", k.bundle, k.path, k.field, size(gv[0]), size(rv[0]))
			}
		default:
			t.equal += len(rv)
		}
	}
	for k, gv := range goD {
		t := of(k.bundle)
		if len(rsD[k]) == 0 {
			t.goSide += len(gv)
			t.pending += len(gv)
		}
	}
	names := make([]string, 0, len(bundles))
	for n := range bundles {
		names = append(names, n)
	}
	sort.Strings(names)
	all := &tally{}
	fmt.Println("| bundle | facts of the Go side | equal | pending | different | not in the Go side |")
	fmt.Println("|---|---|---|---|---|---|")
	for _, n := range names {
		t := bundles[n]
		fmt.Printf("| %s | %d | %d | %d | %d | %d |\n", n, t.goSide, t.equal, t.pending, t.different, t.extra)
		all.goSide += t.goSide
		all.equal += t.equal
		all.pending += t.pending
		all.different += t.different
		all.extra += t.extra
	}
	fmt.Printf("| all | %d | %d | %d | %d | %d |\n", all.goSide, all.equal, all.pending, all.different, all.extra)
	if len(design) > 0 {
		sort.Strings(design)
		fmt.Println()
		for _, line := range design {
			fmt.Println(line)
		}
	}
	if first != "" {
		fmt.Println()
		fmt.Println(first)
	}
	switch {
	case all.different+all.extra > 0:
		fmt.Printf("The port differs from the Go side on %d facts.\n", all.different+all.extra)
		return 1
	case complete && all.pending > 0:
		fmt.Printf("%d facts of the Go side are not printed by the Rust side: the port is not whole.\n", all.pending)
		return 1
	default:
		fmt.Printf("Every fact the Rust side prints is the Go side's; %d are pending.\n", all.pending)
		return 0
	}
}

func readDump(file string) (map[factKey][]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	defer func() { _ = f.Close() }()
	out := map[factKey][]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		bundle, rest, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			return nil, fmt.Errorf("%s: a line without a path", file)
		}
		rel, rest, ok := strings.Cut(rest, "\t")
		if !ok {
			return nil, fmt.Errorf("%s: a line without a field", file)
		}
		field, value, _ := strings.Cut(rest, "\t")
		k := factKey{}
		for _, name := range []struct {
			to   *string
			text string
		}{{&k.bundle, bundle}, {&k.path, rel}, {&k.field, field}} {
			if *name.to, err = unkey(name.text); err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
		}
		out[k] = append(out[k], value)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out, nil
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// size is a value's length in bytes: what the table's one line of difference says of a value.
func size(s string) string {
	return strconv.Itoa(len(s)) + " bytes"
}
