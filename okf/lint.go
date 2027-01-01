package okf

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Severity of a Finding.
type Severity string

// An error means the bundle is not conformant with OKF v0.3 (§11.1) or a file cannot be read as OKF, and nothing else
// is: a violated SHOULD of the spec, or what an agent trips on, is a warning; what is only worth knowing (trust,
// staleness, history, structure) is an info.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// Finding is one result of the linter. It may quote a heading, a key or a link target of the file it names, so
// it goes back to the caller and never into a log line.
type Finding struct {
	// Rule is a stable id of the registry: OKF- cites the spec, CAPSA- the Task model or capsa's hygiene.
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	// Path is bundle-relative; "" is the bundle itself.
	Path string `json:"path"`
	// Line is 1-based; 0 is the file or the bundle as a whole.
	Line int `json:"line"`
	// Message is one sentence.
	Message string `json:"message"`
	// Fix is "" or a one-line description of the fix ApplyFixes can make.
	Fix string `json:"fix,omitempty"`
}

// Rule is one entry of the registry. Its JSON keys are its fields' names, as `capsa lint --rules --format json`
// always printed them.
type Rule struct {
	// ID is the stable id a Finding carries.
	ID string `json:"ID"`
	// Name is a short stable name of the rule (the SARIF rule name).
	Name string `json:"Name"`
	// Severity is the rule's severity; a Finding carries the same.
	Severity Severity `json:"Severity"`
	// Section is the part of the spec the rule cites, "capsa: Task" or "capsa: hygiene".
	Section string `json:"Section"`
	// Description is one line.
	Description string `json:"Description"`
}

// The parts of the spec, and of the Task model, that more than two rules cite.
const (
	sectionBody    = "§4.2"           // the document's body: headings, code fences
	sectionStatus  = "§5.4"           // status and superseded_by
	sectionTask    = "capsa: Task"    // the capsa Task model, not the spec
	sectionHygiene = "capsa: hygiene" // what capsa knows of a bundle the spec is silent about
)

// The registry, in id order; an id never changes and is never reused.
var registry = []Rule{
	{ID: "OKF-E001", Name: "frontmatter-invalid", Severity: SeverityError, Section: "§4, §11.1",
		Description: "The frontmatter block has no closing --- line, does not parse as YAML, or is not a mapping."},
	{ID: "OKF-E002", Name: "frontmatter-duplicate-key", Severity: SeverityError, Section: "§4",
		Description: "The frontmatter repeats a key; capsa refuses the file."},
	{ID: "OKF-E003", Name: "file-not-utf8", Severity: SeverityError, Section: "§4",
		Description: "The file is not valid UTF-8."},
	{ID: "OKF-E004", Name: "reserved-frontmatter", Severity: SeverityError, Section: "§8, §9",
		Description: "log.md, or an index.md below the bundle root, carries frontmatter."},
	{ID: "OKF-E005", Name: "log-date-heading", Severity: SeverityError, Section: "§9",
		Description: "A log.md date heading is not an ISO 8601 YYYY-MM-DD date."},
	{ID: "OKF-W001", Name: "no-type", Severity: SeverityWarning, Section: "§3.2",
		Description: "A .md file has frontmatter but no type: it is not a concept, and capsa skips it."},
	{ID: "OKF-W002", Name: "timestamp", Severity: SeverityWarning, Section: "§5",
		Description: "A timestamp is not an RFC 3339 date-time with an offset, nor a full-date."},
	{ID: "OKF-W003", Name: "stale-after-malformed", Severity: SeverityWarning, Section: "§5.5",
		Description: "stale_after does not parse, so the concept is never fresh."},
	{ID: "OKF-W004", Name: "entry-missing-key", Severity: SeverityWarning, Section: "§5.1, §5.2, §10.2, §11.2",
		Description: "A generated, verified, sources or parameters entry lacks its REQUIRED key; consumers ignore it."},
	{ID: "OKF-W005", Name: "actor-form", Severity: SeverityWarning, Section: "§7",
		Description: "generated.by, verified[].by or sources[].author is not in actor form."},
	{ID: "OKF-W006", Name: "status-unknown", Severity: SeverityWarning, Section: sectionStatus,
		Description: "status is not draft, stable or deprecated; capsa excludes the concept from current knowledge."},
	{ID: "OKF-W007", Name: "superseded-by-misplaced", Severity: SeverityWarning, Section: sectionStatus,
		Description: "superseded_by on a concept whose status is not deprecated."},
	{ID: "OKF-W008", Name: "path-missing", Severity: SeverityWarning, Section: "§5.4, §6.2, §10",
		Description: "A path field names a concept or a file that is not in the bundle."},
	{ID: "OKF-W009", Name: "wikilink", Severity: SeverityWarning, Section: "§6.1",
		Description: "A [[wikilink]] is not a link in OKF and never becomes an edge."},
	{ID: "OKF-W010", Name: "link-encoding", Severity: SeverityWarning, Section: "§6",
		Description: "A link target or a path field contains an unencoded space or a bad percent-escape."},
	{ID: "OKF-W011", Name: "path-case-collision", Severity: SeverityWarning, Section: "§6",
		Description: "Two paths differ only by case; paths are case-sensitive."},
	{ID: "OKF-W012", Name: "footnote-no-source", Severity: SeverityWarning, Section: "§5.1",
		Description: "A footnote label has no sources entry with that id."},
	{ID: "OKF-W013", Name: "code-fence-unbalanced", Severity: SeverityWarning, Section: sectionBody,
		Description: "A code fence is never closed: everything after it is code, with no headings."},
	{ID: "OKF-W014", Name: "empty-body", Severity: SeverityWarning, Section: sectionBody,
		Description: "The concept has no body: nothing to read, chunk or embed."},
	{ID: "OKF-W015", Name: "index-entry-missing", Severity: SeverityWarning, Section: "§8",
		Description: "An index entry points at a file that is not in the bundle."},
	{ID: "OKF-W016", Name: "citations-list", Severity: SeverityWarning, Section: "§4.2, Appendix B",
		Description: "A Citations body section is the v0.1 form; claims are attributed with footnotes joined to sources[].id."},
	{ID: "OKF-W017", Name: "attested-runtime", Severity: SeverityWarning, Section: "§10.2",
		Description: "An Attested Computation has no runtime, so it is never attestable."},
	{ID: "OKF-W018", Name: "okf-version-unknown", Severity: SeverityWarning, Section: "§12",
		Description: "The declared okf_version is newer than the 0.3 capsa knows, or not of the form <major>.<minor>."},
	{ID: "OKF-W019", Name: "path-escapes", Severity: SeverityWarning, Section: "§6",
		Description: "A link target or a path field resolves outside the bundle root: it is external, and capsa never resolves it."},
	{ID: "OKF-W020", Name: "okf-version-unquoted", Severity: SeverityWarning, Section: "§4, §8.1",
		Description: "okf_version is a number or a boolean, not a quoted string: 0.10 would read as 0.1."},
	{ID: "OKF-W021", Name: "tags-not-list", Severity: SeverityWarning, Section: "§4.1, §11.2",
		Description: "tags is a scalar, not a YAML list: it reads as one tag and is never split at commas."},
	{ID: "OKF-W022", Name: "source-id-duplicate", Severity: SeverityWarning, Section: "§5.1",
		Description: "Two sources entries share an id, so a footnote cannot tell them apart."},
	{ID: "OKF-W023", Name: "computation-missing", Severity: SeverityWarning, Section: "§10.3",
		Description: "An Attested Computation has neither a computation path nor a fenced block in its Computation section."},
	{ID: "OKF-W024", Name: "superseded-by-loop", Severity: SeverityWarning, Section: sectionStatus,
		Description: "superseded_by names the concept itself, or a chain of superseded_by that closes on itself: a consumer that follows it finds no replacement."},
	{ID: "OKF-W025", Name: "date-in-the-future", Severity: SeverityWarning, Section: "§5.1, §5.2",
		Description: "generated.at, a verified event's at or a source's last_modified is later than now. stale_after, a bound, is never reported."},
	{ID: "OKF-W026", Name: "heading-duplicate", Severity: SeverityWarning, Section: sectionBody,
		Description: "Two headings of one body have the same text: a link's anchor and memory_get's section cannot tell them apart."},
	{ID: "OKF-I001", Name: "title-missing", Severity: SeverityInfo, Section: "§4.1",
		Description: "No title: capsa shows the filename. Fixable from the first heading, else the filename."},
	{ID: "OKF-I002", Name: "description-missing", Severity: SeverityInfo, Section: "§4.1",
		Description: "No description: search snippets and index entries have nothing to show. Fixable from the first prose line."},
	{ID: "OKF-I003", Name: "generated-missing", Severity: SeverityInfo, Section: "§5.2, §5.3",
		Description: "No generated: the concept is unverified by construction."},
	{ID: "OKF-I004", Name: "verification-stale", Severity: SeverityInfo, Section: "§5.3",
		Description: "No verification is current: every verified event is older than generated.at."},
	{ID: "OKF-I005", Name: "stale", Severity: SeverityInfo, Section: "§5.5",
		Description: "now is past stale_after: check the content again; stale does not mean false."},
	{ID: "OKF-I006", Name: "deprecated-without-successor", Severity: SeverityInfo, Section: sectionStatus,
		Description: "A deprecated concept names no superseded_by, so a consumer cannot offer a replacement."},
	{ID: "OKF-I007", Name: "broken-link", Severity: SeverityInfo, Section: "§6.1",
		Description: "A link target is not in the bundle: knowledge that nobody has written yet."},
	{ID: "OKF-I008", Name: "index-concept-missing", Severity: SeverityInfo, Section: "§8",
		Description: "A concept is not listed in the index.md of its directory."},
	{ID: "OKF-I009", Name: "index-entry-no-description", Severity: SeverityInfo, Section: "§8",
		Description: "An index entry has no description."},
	{ID: "OKF-I010", Name: "bom-crlf", Severity: SeverityInfo, Section: "§4",
		Description: "The file starts with a byte order mark or uses CRLF line endings."},
	{ID: "OKF-I011", Name: "heading-skip", Severity: SeverityInfo, Section: sectionBody,
		Description: "Heading levels skip a level; structure helps agents."},
	{ID: "OKF-I012", Name: "no-heading", Severity: SeverityInfo, Section: sectionBody,
		Description: "The body has no heading."},
	{ID: "OKF-I013", Name: "okf-version-legacy", Severity: SeverityInfo, Section: "§12, §12.1",
		Description: "The bundle declares no okf_version, or one before 0.3: capsa reads it with the v0.3 rules and applies no earlier-version fallback."},
	{ID: "OKF-I014", Name: "no-frontmatter", Severity: SeverityInfo, Section: "§3.2",
		Description: "A .md file has no frontmatter: it is not a concept; capsa skips it on import, and memory_store refuses it."},
	{ID: "OKF-I015", Name: "link-to-deprecated", Severity: SeverityInfo, Section: "§5.4, §6.4",
		Description: "A current concept's link or mapped field points at a deprecated concept: the edge stands, and a reader is sent to what was replaced."},
	{ID: "CAPSA-W002", Name: "task-status", Severity: SeverityWarning, Section: sectionTask,
		Description: "A Task status is not one of open, in_progress, done, failed, cancelled."},
	{ID: "CAPSA-W003", Name: "task-depends-on", Severity: SeverityWarning, Section: sectionTask,
		Description: "x-capsa-depends-on names a concept that is missing from the bundle, one that is not a Task, or a deprecated Task. A deprecated Task is never done, so its dependent stays out of the queue while the dependency stands; a dependency the bundle does not hold makes no edge, and the queue does not wait for it."},
	{ID: "CAPSA-W004", Name: "task-rank", Severity: SeverityWarning, Section: sectionTask,
		Description: "A Task's x-capsa-rank is not an integer."},
	{ID: "CAPSA-W005", Name: "frontmatter-unknown-key", Severity: SeverityWarning, Section: "§4.1",
		Description: "A top-level frontmatter key is neither in OKF v0.3's vocabulary nor x-prefixed: capsa keeps it as written and never reads it."},
	{ID: "CAPSA-W006", Name: "body-giant", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "The body is over 32 KiB: larger than one answer's budget, so a reader meets it in parts."},
	{ID: "CAPSA-W007", Name: "looks-like-a-secret", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "A line looks like a secret (a private key, a token by its prefix, a JWT, a value assigned to a secret's name): capsa stores it as written and sends it to the embeddings provider; the import refuses it unless told."},
	{ID: "CAPSA-W008", Name: "manifest-value", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "A value of the bundle's manifest (x-capsa-links, x-capsa-write, x-capsa-required in the root index.md) has the wrong shape: the import stores no manifest and the bundle keeps what it had."},
	{ID: "CAPSA-W009", Name: "mapped-target-missing", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "A field the manifest maps (x-capsa-links) names a value that is not a concept of the bundle: no edge is made."},
	{ID: "CAPSA-W010", Name: "url-unreachable", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "An external URL of a concept — a resource, a source's resource, a link of the body — does not answer in ten seconds or answers 404, 410 or a 5xx. It runs by the flag alone (capsa lint --check-urls): without it the linter asks nothing."},
	{ID: "CAPSA-W011", Name: "personal-data", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "A line, or a value of the frontmatter, looks like personal data — an email address, a phone number, a bank card number, a passport-like number: capsa stores it as written and sends it to the embeddings provider. An email address under a key the spec gives to an actor is the bundle's own record."},
	{ID: "CAPSA-W012", Name: "type-field-missing", Severity: SeverityWarning, Section: sectionHygiene,
		Description: "The bundle's manifest names, for the concept's type (x-capsa-required in the root index.md), a frontmatter field the concept does not carry. memory_store does not check it."},
	{ID: "CAPSA-W013", Name: "task-assign", Severity: SeverityWarning, Section: sectionTask,
		Description: "A Task's x-capsa-assign is not one login as the accounts of an installation are named — lower-case letters, digits, '.', '_', '@' and '-', at most 64 bytes: a list, a second line, an upper-case letter, a space or another form. A write refuses the file."},
	{ID: "CAPSA-W014", Name: "task-receipt", Severity: SeverityWarning, Section: sectionTask,
		Description: "A Task's x-capsa-receipt is neither seen nor declined, a declined receipt carries no x-capsa-receipt-reason, or the reason stands beside a seen receipt or with no receipt. A reader takes any other receipt for no receipt, and a reason beside no decline is shown by nobody; --fix offers nothing."},
	{ID: "CAPSA-I015", Name: "concept-island", Severity: SeverityInfo, Section: sectionHygiene,
		Description: "A current concept has no link in and no link out: it is found by its own words alone."},
	{ID: "CAPSA-I016", Name: "title-one-word", Severity: SeverityInfo, Section: sectionHygiene,
		Description: "The title is one word: not distinctive beside its likes in search and the console."},
	{ID: "CAPSA-I017", Name: "title-repeated", Severity: SeverityInfo, Section: sectionHygiene,
		Description: "Two current concepts share a title once case and whitespace are normalised."},
	{ID: "CAPSA-I018", Name: "manifest-unknown-key", Severity: SeverityInfo, Section: sectionHygiene,
		Description: "A key under x-capsa- in the bundle root's index.md is not one capsa knows: it is not kept at an import."},
	{ID: "CAPSA-I019", Name: "document-long", Severity: SeverityInfo, Section: sectionHygiene,
		Description: "The body is over 400 words: a reader meets it in parts. Split it in concepts that each hold one thing, linked."},
}

// Rules lists the registry in id order; the copy is the caller's.
func Rules() []Rule { return slices.Clone(registry) }

// RuleByID returns the rule with that id.
func RuleByID(id string) (Rule, bool) {
	for _, r := range registry {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// KnownVersion is the OKF version this package consumes.
const KnownVersion = "0.3"

// LintOptions tunes the linter.
type LintOptions struct {
	// Now is the instant the staleness rule compares against (§5.5); the zero value is time.Now() in UTC.
	Now time.Time
	// OKFVersion is the version the bundle declares (§12); "" takes the one the scan read from the root index.md.
	OKFVersion string
	// URLClient turns on CAPSA-W010 and is how a URL is asked; nil — the zero value — the rule does not run and
	// the linter makes no network call. One ask is bounded by ten seconds whatever the client's own timeout.
	URLClient *http.Client
}

// LintReport is the result of LintBundle.
type LintReport struct {
	// Findings are sorted by path, line and rule: the same bundle always lints to the same report.
	Findings []Finding `json:"findings"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Infos    int       `json:"infos"`
	// Files is how many files were linted.
	Files int `json:"files"`
	// MissingTargets are the link targets not in the bundle (OKF-I007, and a mapped field's that resolves inside
	// it: CAPSA-W009), the most referenced first, a tie in target order; absent when every link resolves.
	MissingTargets []MissingTarget `json:"missing_targets,omitempty"`
}

// MissingTarget is one link target that is not in the bundle.
type MissingTarget struct {
	// Target is the bundle path the links resolve to.
	Target string `json:"target"`
	// References is how many links point at it.
	References int `json:"references"`
	// From is where the links stand, the first MostLinkPlaces in path and line order: the target is found by
	// the concept and the line that name it. References counts them all.
	From []LinkPlace `json:"from"`
}

// LinkPlace is where a link to a target stands: the concept it is written in, by its id, and the line of the
// concept's file.
type LinkPlace struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// MostLinkPlaces is how many links a MissingTarget names.
const MostLinkPlaces = 5

// GiantBodyBytes is the size over which a body is a giant (CAPSA-W006): the
// default byte budget of one answer (CAPSA_MCP_MAX_RESULT_BYTES, 32 KiB).
const GiantBodyBytes = 32 * 1024

// knownKeys is the top-level frontmatter vocabulary of OKF v0.3 (§4.1, §5, §10.2) with the legacy `timestamp`
// that Appendix B still lets a consumer read; anything else is an extension key, named x-<producer>-<name> (§4.1).
var knownKeys = map[string]bool{
	"type": true, "title": true, "description": true, "resource": true, "tags": true,
	"sources": true, "generated": true, "verified": true, "status": true, "superseded_by": true,
	"stale_after": true, "runtime": true, "parameters": true, "computation": true, "executor": true,
	"attester": true, "usage_window": true, "timestamp": true,
}

// Fixable returns the findings that carry a fix, in report order.
func (r *LintReport) Fixable() []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Fix != "" {
			out = append(out, f)
		}
	}
	return out
}

// LintBundle lints a scanned bundle: every concept, the files a lenient scan could not read, the reserved files,
// and, against the files the Bundle lists, the rules that need the other files of the bundle.
// A Bundle built in memory (no Root, no Reserved, no Assets) has concepts only: its non-concept .md files are not
// read, and a link to an asset, to a plain .md file or to a directory reads as broken.
// The asks of CAPSA-W010 run under no caller's context here, each bounded by its own ten seconds; a lint whose
// end another decides is LintBundleWithContext.
func LintBundle(b *Bundle, opts LintOptions) (*LintReport, error) {
	return LintBundleWithContext(context.Background(), b, opts)
}

// LintBundleWithContext is LintBundle under the caller's context: a URL the rule CAPSA-W010 asks is asked under
// it. A context that ends cancels the asks at once — the URLs not yet asked are not asked, and the report carries no
// finding of that rule: a URL is not "cannot be reached" because the lint stopped asking.
func LintBundleWithContext(ctx context.Context, b *Bundle, opts LintOptions) (*LintReport, error) {
	if b == nil {
		return nil, errors.New("okf: lint: nil bundle")
	}
	l := newLinter(opts, b.Version)
	l.mapped = b.Manifest.Links
	l.required = b.Manifest.Required
	l.bom = make(map[string]bool, len(b.ByteOrderMark))
	for _, rel := range b.ByteOrderMark {
		l.bom[rel] = true
	}
	for _, c := range b.Concepts {
		l.addFile(c.ID + ".md")
	}
	for _, rel := range b.NonConcepts {
		l.addFile(rel)
	}
	for _, rel := range b.Assets {
		l.addFile(rel)
	}
	for _, fe := range b.FileErrors {
		l.addFile(fe.Path)
	}
	for _, c := range b.Concepts {
		l.file(c.ID, c.Dir, []byte(c.Content), c)
	}
	for _, fe := range b.FileErrors {
		l.file(ConceptID(fe.Path), path.Dir(fe.Path), fe.Content, nil)
	}
	l.nonConcepts(b)
	for i := range b.Reserved {
		l.reserved(b.Reserved[i])
	}
	l.indexEntries(b)
	l.resolvePending()
	// The rules below need every concept: one alone cannot show a chain, an island or a shared title.
	l.supersessionLoops()
	l.islands()
	l.sharedTitles()
	l.caseCollisions()
	l.versionRules()
	l.checkURLs(ctx)
	return l.report(), nil
}

// LintContent lints one file without bundle context, the check before a memory_store: the rules that need the
// other files of the bundle do not run. id is the concept id (the path without ".md") and dir its directory.
func LintContent(id, dir string, content []byte, opts LintOptions) []Finding {
	l := newLinter(opts, "")
	l.file(id, dir, content, nil)
	return l.sortFindings()
}

// longDocumentWords is the bound of a document's words over which CAPSA-I019 is reported. OKF v0.3 names no bound. It is
// the 90th percentile of the words of a document's body on the public corpus (svetlovtech/capsa-eval, tag v0.1.0, its
// bundle of 5184 Markdown files), rounded to the next hundred: the median is 205 and the 90th percentile 310 by the
// nearest rank, whitespace-separated words of the body (2026-12-16).
const longDocumentWords = 400

// whole lints the rules that read one concept as a whole once its frontmatter and its body are linted: a date of record
// later than now, two headings of one body alike and the length of a document. It reads the document and the body scan
// the first pass made — a file is opened, parsed and walked once by a lint, never twice —, so file calls it last with its
// own; a file that did not read as a concept is never brought here.
func (f *fileLint) whole() {
	l, d := f.l, f.d
	l.datedRecords(d)
	l.alikeHeadings(d, f.sc)
	if n := len(strings.Fields(d.body())); n > longDocumentWords {
		l.emitf("CAPSA-I019", d.path, d.bodyLine(), "the body is %d words, over the %d a document is given: split it in concepts that each hold one thing, linked", n, longDocumentWords)
	}
}

// linter is one run: the findings so far and the bundle it lints against.
type linter struct {
	now      time.Time
	version  string
	findings []Finding
	linted   int
	counted  map[string]bool
	// bom holds the files the scan saw starting with a byte order mark.
	bom map[string]bool
	// files holds every file of the bundle; dirs every directory that has a file.
	files    map[string]bool
	dirs     map[string]bool
	concepts map[string]*conceptSummary
	// versionSeen is set once a root index.md was linted: the version is then the bundle's declared one.
	versionSeen bool
	// linked holds, per concept, the concepts its body links and its mapped fields resolve to and those that resolve to it;
	// missing holds, per target that is not in the bundle, where each link to it stands.
	linked  map[string]map[string]bool
	missing map[string][]LinkPlace
	// mapped is the manifest's mapping of a frontmatter field to the kind of the edge it makes; nil lints no mapped field.
	mapped map[string]string
	// required is the manifest's mapping of a type's name to the frontmatter fields its concepts carry; nil lints no
	// required field — CAPSA-W012 runs by LintBundle alone.
	required map[string][]string
	// urlClient is how CAPSA-W010 asks a URL, nil when the rule does not run; urls are the places the concepts carry one.
	urlClient *http.Client
	urls      []urlPlace
	// steps counts the successors the supersession walk follows. A test asserts the count over a bundle that is
	// walked once through; nothing else reads it.
	steps int
}

// datedRecords reports a date of record that is later than now (OKF-W025): the `at` of the `generated` event and of a
// `verified` event (§5.2), and a source's last_modified (§5.1). stale_after is a bound and not a record: a future one is a
// fresh concept, and OKF-I005 reads it. A timestamp of another form is OKF-W002's alone. An alias is read as the
// consumer reads it — the event, the list or the date it stands for —, and the finding is on the alias-use line.
func (l *linter) datedRecords(d *fileDoc) {
	_, gv := d.key("generated")
	l.recordDate(d, "generated.at", "§5.2", datedValue(gv).field("at"))
	_, vv := d.key("verified")
	for i, item := range datedValue(vv).entries() {
		l.recordDate(d, fmt.Sprintf("verified[%d].at", i), "§5.2", item.field("at"))
	}
	_, sv := d.key("sources")
	for i, item := range datedValue(sv).entries() {
		l.recordDate(d, fmt.Sprintf("sources[%d].last_modified", i), "§5.1", item.field("last_modified"))
	}
}

// dated is a value on the way to a date of record: node is the value as the consumer reads it — an alias is the
// node it stands for —, and alias is the file line of the first alias met on the way, 0 when the value is written
// in place.
type dated struct {
	node  *yaml.Node
	alias int
}

// datedValue makes a node of the frontmatter a dated one: an alias is followed to the node it stands for.
func datedValue(n *yaml.Node) dated {
	v := dated{node: n}
	for v.node != nil && v.node.Kind == yaml.AliasNode {
		if v.alias == 0 {
			v.alias = v.node.Line + 1 // the file line of the block's node (fileLine)
		}
		v.node = v.node.Alias
	}
	return v
}

// under is n below v: the first alias on the way is v's own when v came through one, else n's.
func (v dated) under(n *yaml.Node) dated {
	w := datedValue(n)
	if v.alias != 0 {
		w.alias = v.alias
	}
	return w
}

// field is the value of key k under a mapping.
func (v dated) field(k string) dated { return v.under(sub(v.node, k)) }

// line is the file line a value is read on: the first alias met on the way to it, else the node's own; fallback
// when there is neither.
func (v dated) line(d *fileDoc, fallback int) int {
	if v.alias != 0 {
		return v.alias
	}
	return nodeLine(d, v.node, fallback)
}

// entries lists the entries of a list value, each under v.
func (v dated) entries() []dated {
	ns := items(v.node)
	out := make([]dated, len(ns))
	for i, n := range ns {
		out[i] = v.under(n)
	}
	return out
}

// recordDate reports one date of record that is later than now, on the line it is written on — the line of the
// alias when the date is reached through one; section is the part of the spec the field comes from.
func (l *linter) recordDate(d *fileDoc, field, section string, v dated) {
	n := v.node
	if n == nil || !timestampOK(n) {
		return
	}
	t, ok := parseTime(n.Value)
	if !ok || !laterThanNow(t, n.Value, l.now) {
		return
	}
	l.emitf("OKF-W025", d.path, v.line(d, 0), "%s is %s, later than now (%s): a clock ahead, a year mistyped, or a record that was not made (%s)", field, n.Value, l.now.Format("2006-01-02"), section)
}

// laterThanNow tells whether a date of record is later than now. A date-time is an instant. A full-date is a day that the
// reader takes at its start in UTC: it is later only when now is a whole day before it, so a day written where it already
// is tomorrow is not reported.
func laterThanNow(t time.Time, asWritten string, now time.Time) bool {
	if timestampDateRe.MatchString(strings.TrimSpace(asWritten)) {
		now = now.Add(24 * time.Hour)
	}
	return t.After(now)
}

// alikeSays is what two headings alike cost a reader; it ends every message of OKF-W026.
const alikeSays = ": a link's anchor and memory_get's section cannot tell the two apart; name each section once (§4.2)"

// alikeHeadings reports every heading whose text a heading before it in the body already has (OKF-W026): the first of
// alike headings stands, and a link's anchor and memory_get's section read the others ambiguously. A heading that
// looks like a secret is never quoted — a message that copied it would carry a key into a report (CAPSA-W007 names
// the line and the kind alone) —: the finding names the two lines and the heading's length.
func (l *linter) alikeHeadings(d *fileDoc, sc *bodyScan) {
	first := map[string]int{}
	for _, h := range sc.headings {
		k := strings.ToLower(strings.Join(strings.Fields(h.text), " "))
		if line, ok := first[k]; ok {
			if secretAt(h.text) != "" {
				l.emitf("OKF-W026", d.path, h.line, "a heading that looks like a secret, %d characters, on line %d is already on line %d"+alikeSays, utf8.RuneCountInString(h.text), h.line, line)
			} else {
				l.emitf("OKF-W026", d.path, h.line, "the heading %q is already on line %d"+alikeSays, h.text, line)
			}
			continue
		}
		first[k] = h.line
	}
}

// The key a Task's dependencies live under: concept ids, bundle-relative, without ".md".
const dependsOnKey = "x-capsa-depends-on"

// conceptSummary is what the bundle rules need to know about a concept once every file is linted.
type conceptSummary struct {
	id, dir, typ string
	// current is whether the concept is draft or stable; titleLine is the line its title is on.
	current   bool
	title     string
	titleLine int
	// deprecated is whether the status is deprecated.
	deprecated bool
	// successor is the id of the concept superseded_by resolves to, "" when it names none; successorLine is
	// the line superseded_by is written on.
	successor     string
	successorLine int
	// pending holds the targets to resolve once the whole bundle is known.
	pending []pendingTarget
	depends []string
	// dependsLine is the line of x-capsa-depends-on, where its findings point.
	dependsLine int
}

// pendingTarget is a link target, a path field or a mapped field's value, checked once every file was linted.
type pendingTarget struct {
	// key is "" for a body link, else the name of the path field or of the mapped one.
	key, target string
	line        int
	// concept is set when the target must be a concept (superseded_by).
	concept bool
	// mapped is set for the value of a field the manifest maps.
	mapped bool
}

func newLinter(opts LintOptions, version string) *linter {
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if opts.OKFVersion != "" {
		version = opts.OKFVersion
	}
	return &linter{now: now, version: version, counted: map[string]bool{},
		files: map[string]bool{}, dirs: map[string]bool{}, concepts: map[string]*conceptSummary{},
		linked: map[string]map[string]bool{}, missing: map[string][]LinkPlace{}, urlClient: opts.URLClient}
}

func (l *linter) emit(id, p string, line int, msg, fix string) {
	r, ok := RuleByID(id)
	if !ok {
		panic("okf: lint: unknown rule " + id) // the registry and the rules are one code change
	}
	l.findings = append(l.findings, Finding{Rule: r.ID, Severity: r.Severity, Path: p, Line: line, Message: msg, Fix: fix})
}

// emitf is emit with a formatted message; a formatted message carries no fix.
func (l *linter) emitf(id, p string, line int, format string, args ...any) {
	l.emit(id, p, line, fmt.Sprintf(format, args...), "")
}

func (l *linter) report() *LintReport {
	rep := &LintReport{Findings: l.sortFindings(), Errors: l.count(SeverityError),
		Warnings: l.count(SeverityWarning), Infos: l.count(SeverityInfo), Files: l.linted}
	for target, places := range l.missing {
		slices.SortFunc(places, func(a, b LinkPlace) int {
			if a.Path != b.Path {
				return strings.Compare(a.Path, b.Path)
			}
			return a.Line - b.Line
		})
		rep.MissingTargets = append(rep.MissingTargets, MissingTarget{Target: target, References: len(places),
			From: slices.Clone(places[:min(len(places), MostLinkPlaces)])})
	}
	slices.SortStableFunc(rep.MissingTargets, func(a, b MissingTarget) int {
		if a.References != b.References {
			return b.References - a.References // the most wanted first
		}
		return strings.Compare(a.Target, b.Target)
	})
	return rep
}

// link records an edge of the bundle's link graph (§6.4): a body link that resolves to a concept; a self-link is none.
func (l *linter) link(from, to string) {
	if from == to {
		return
	}
	if l.linked[from] == nil {
		l.linked[from] = map[string]bool{}
	}
	if l.linked[to] == nil {
		l.linked[to] = map[string]bool{}
	}
	l.linked[from][to], l.linked[to][from] = true, true
}

// islands reports a current concept with no link in and no link out (CAPSA-I015); a path field makes no edge
// unless the manifest maps it, and a Task is never an island.
func (l *linter) islands() {
	for _, id := range l.conceptIDs() {
		c := l.concepts[id]
		if c.typ == TaskType || !c.current || len(l.linked[id]) > 0 {
			continue
		}
		l.emitf("CAPSA-I015", c.id+".md", 0, "an island: no link in and no link out, so it is found by its own words alone; link it to what it belongs with, or deprecate it")
	}
}

// sharedTitles reports current concepts that share a title once case and whitespace are normalised (CAPSA-I017).
// The finding is on each concept of a group, and the group is named once: by the finding on its first concept in
// path order, which names the others. Every other finding says how many other concepts carry the title — a finding
// that named the rest of its group would write the group's paths once a concept, and a title that many concepts
// share would grow the report with the square of their count.
func (l *linter) sharedTitles() {
	groups := map[string][]*conceptSummary{}
	for _, id := range l.conceptIDs() {
		c := l.concepts[id]
		if k := titleKey(c.title); c.current && k != "" {
			groups[k] = append(groups[k], c)
		}
	}
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		// The group follows its paths, the order the report sorts by: an id's order is not its path's — "a"
		// sorts under "a-", and "a.md" over "a-.md".
		slices.SortFunc(g, func(a, b *conceptSummary) int { return strings.Compare(a.id+".md", b.id+".md") })
		paths := make([]string, len(g))
		for i, c := range g {
			paths[i] = c.id + ".md"
		}
		noun := "concepts"
		if len(g) == 2 {
			noun = "concept"
		}
		for i, c := range g {
			who := fmt.Sprintf("%d other %s", len(g)-1, noun)
			if i == 0 {
				who = quoteList(paths[1:])
			}
			l.emitf("CAPSA-I017", paths[i], c.titleLine, "the title %q is also the title of %s: a title shared is not distinctive in search and the console", c.title, who)
		}
	}
}

func titleKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func (l *linter) sortFindings() []Finding {
	out := slices.Clone(l.findings)
	slices.SortStableFunc(out, func(a, b Finding) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return out
}

func (l *linter) count(s Severity) int {
	n := 0
	for _, f := range l.findings {
		if f.Severity == s {
			n++
		}
	}
	return n
}

// countFile counts a file once, however many times it is opened.
func (l *linter) countFile(p string) {
	if !l.counted[p] {
		l.counted[p] = true
		l.linted++
	}
}

func (l *linter) addFile(p string) {
	l.files[p] = true
	for d := path.Dir(p); ; d = path.Dir(d) {
		l.dirs[d] = true
		if d == "" || d == "." {
			return
		}
	}
}

// exists reports whether p is a file of the bundle, as written or as the
// concept id of a ".md" file (capsa resolves both forms).
func (l *linter) exists(p string) bool { return l.files[p] || l.files[p+".md"] }

func (l *linter) isConcept(p string) bool {
	_, ok := l.concepts[strings.TrimSuffix(p, ".md")]
	return ok
}

func (l *linter) conceptIDs() []string {
	ids := make([]string, 0, len(l.concepts))
	for id := range l.concepts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// nonConcepts reads the .md files the scan skipped (§3.2) from the bundle root to say why each is not a
// concept; a bundle without a Root lists none.
func (l *linter) nonConcepts(b *Bundle) {
	if b.Root == "" || len(b.NonConcepts) == 0 {
		return
	}
	rt, err := os.OpenRoot(b.Root)
	if err != nil {
		return // the scan read the root already; one that cannot be opened now has nothing more to lint
	}
	defer func() { _ = rt.Close() }()
	for _, rel := range b.NonConcepts {
		raw, err := rt.ReadFile(rel)
		if err != nil {
			continue
		}
		l.file(ConceptID(rel), path.Dir(rel), raw, nil)
	}
}

// reserved lints an index.md or a log.md (§8, §9).
func (l *linter) reserved(r ReservedFile) {
	l.addFile(r.Path)
	if path.Base(r.Path) == "log.md" {
		l.logFile(r)
		return
	}
	l.indexFile(r)
}

func (l *linter) logFile(r ReservedFile) {
	d := l.openDoc(r.Path, path.Dir(r.Path), r.Content)
	if d.fatal != nil {
		l.findings = append(l.findings, *d.fatal)
		return
	}
	l.secrets(d)
	if d.hasFrontmatter {
		l.emitf("OKF-E004", r.Path, 1, "log.md has no frontmatter (§9)")
	}
	if d.bomOrCRLF != "" {
		l.emitf("OKF-I010", r.Path, 1, "%s (§4: a line that is exactly --- is the frontmatter delimiter)", d.bomOrCRLF)
	}
	for i, line := range d.lines {
		if h, ok := headingOf(line, 2); ok {
			if _, err := time.Parse("2006-01-02", h); err != nil {
				l.emitf("OKF-E005", r.Path, i+1, "the log.md date heading %q is not an ISO 8601 YYYY-MM-DD date (§9)", h)
			}
		}
	}
}

func (l *linter) indexFile(r ReservedFile) {
	root := r.Path == indexFile
	d := l.openDoc(r.Path, path.Dir(r.Path), r.Content)
	if d.fatal != nil {
		l.findings = append(l.findings, *d.fatal)
		return
	}
	l.secrets(d)
	if root {
		l.rootIndexVersion(d, r.Path)
	} else if d.hasFrontmatter {
		l.emitf("OKF-E004", r.Path, 1, "an index.md below the bundle root has no frontmatter (§8)")
		return
	}
	if d.bomOrCRLF != "" {
		l.emitf("OKF-I010", r.Path, 1, "%s (§4: a line that is exactly --- is the frontmatter delimiter)", d.bomOrCRLF)
	}
}

// rootIndexVersion reads the version from the bundle root's index.md (§8.1, §12); a root index without
// frontmatter is the legacy form.
func (l *linter) rootIndexVersion(d *fileDoc, p string) {
	l.versionSeen = true
	if !d.hasFrontmatter {
		l.versionFindings("", 0, "")
		return
	}
	if !l.parse(d) {
		return
	}
	l.rootVersion(d, p)
	l.manifest(d, p)
}

// manifest lints the manifest of the bundle root's index.md (CAPSA-W008, CAPSA-I018): a finding on each key that
// is not as written. A block that does not parse is OKF-E001's, said above.
func (l *linter) manifest(d *fileDoc, p string) {
	_, problems := manifestOf(d.fm)
	for _, pr := range problems {
		id := "CAPSA-W008"
		if pr.Unknown {
			id = "CAPSA-I018"
		}
		l.emit(id, p, d.manifestLine(pr), pr.Message, "")
	}
}

// manifestLine is the file line a manifest problem points at: the entry of x-capsa-links it names, else its key.
func (d *fileDoc) manifestLine(pr ManifestProblem) int {
	_, val := d.key(pr.Key)
	if pr.Field == "" || val == nil || val.Kind != yaml.MappingNode {
		return d.keyLine(pr.Key)
	}
	for i := 0; i+1 < len(val.Content); i += 2 {
		if val.Content[i].Value == pr.Field {
			return d.fileLine(val.Content[i])
		}
	}
	return d.keyLine(pr.Key)
}

func (l *linter) rootVersion(d *fileDoc, p string) {
	k, v := d.key("okf_version")
	if v == nil || v.Tag == tagNull {
		l.versionFindings("", 0, "")
		return
	}
	line := d.fileLine(k)
	if v.Tag != "!!str" {
		// A number or a boolean: not worth a second finding until it is a string.
		l.emit("OKF-W020", p, line, "okf_version is a number or a boolean, not a quoted string: 0.10 would read as 0.1 (§8.1, §4)", "quote okf_version")
		return
	}
	l.versionFindings(str(d.fm["okf_version"]), line, p)
}

// versionFindings reports what capsa makes of a declared version (§12): nothing for 0.3, a warning for anything
// newer or malformed, an info for an older one or for none. at is the file that declares it, "" the bundle.
func (l *linter) versionFindings(declared string, line int, at string) {
	if declared == "" {
		l.emitf("OKF-I013", "", 0, "the bundle declares no okf_version: capsa reads it with the v0.3 rules (§12)")
		return
	}
	major, minor, ok := parseVersion(declared)
	switch {
	case !ok:
		l.emitf("OKF-W018", at, line, "okf_version %q is not of the form <major>.<minor> (§12); capsa reads the bundle with the v0.3 rules", declared)
	case major > 0 || minor > 3:
		l.emitf("OKF-W018", at, line, "okf_version %q is newer than the %s capsa knows: the bundle is read with the v0.3 rules, best effort (§12)", declared, KnownVersion)
	case minor < 3:
		l.emitf("OKF-I013", at, line, "the bundle declares okf_version %q: capsa reads it with the v0.3 rules and applies no earlier-version fallback (§12.1)", declared)
	}
}

// versionRules covers a bundle without a root index.md, one of stored concepts, with the version the scan or
// the store recorded.
func (l *linter) versionRules() {
	if !l.versionSeen {
		l.versionFindings(l.version, 0, "")
	}
}

func parseVersion(s string) (major, minor int, ok bool) {
	a, b, found := strings.Cut(s, ".")
	if !found {
		return 0, 0, false
	}
	x, err := strconv.Atoi(a)
	if err != nil || x < 0 || x > 999 {
		return 0, 0, false
	}
	y, err := strconv.Atoi(b)
	if err != nil || y < 0 || y > 999 {
		return 0, 0, false
	}
	return x, y, true
}

// caseCollisions lists the paths that differ only by case (§6).
func (l *linter) caseCollisions() {
	seen := map[string][]string{}
	for p := range l.files {
		k := strings.ToLower(p)
		seen[k] = append(seen[k], p)
	}
	var keys []string
	for k, ps := range seen {
		if len(ps) > 1 {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		ps := seen[k]
		slices.Sort(ps)
		l.emitf("OKF-W011", "", 0, "the paths %s differ only by case; paths are case-sensitive, and a link to the other one does not resolve (§6)", quoteList(ps))
	}
}

func quoteList(ss []string) string {
	quoted := make([]string, len(ss))
	for i, s := range ss {
		quoted[i] = strconv.Quote(s)
	}
	return strings.Join(quoted, " and ")
}

// indexEntries checks every index.md against the bundle (§8).
func (l *linter) indexEntries(b *Bundle) {
	for _, r := range b.Reserved {
		if path.Base(r.Path) == indexFile {
			l.indexFileEntries(r)
		}
	}
	var root *ReservedFile
	for i := range b.Reserved {
		if b.Reserved[i].Path == indexFile {
			root = &b.Reserved[i]
		}
	}
	if root != nil {
		l.indexCoverage(*root)
	}
}

func (l *linter) indexFileEntries(r ReservedFile) {
	d := l.openDoc(r.Path, path.Dir(r.Path), r.Content)
	if d.fatal != nil || (r.Path != indexFile && d.hasFrontmatter) {
		return // already reported: unreadable, or frontmatter where none belongs
	}
	sc := scanBody(d.bodyLines(), d.bodyLine())
	for _, ln := range sc.links {
		l.indexEntry(r, d, ln)
	}
	for _, w := range sc.wikilinks {
		l.emit("OKF-W009", r.Path, w.line, wikilinkMessage, "")
	}
}

func (l *linter) indexEntry(r ReservedFile, d *fileDoc, ln bodyLink) {
	state, p := resolveTarget(d.dir, ln.target)
	switch state {
	case targetSkip:
	case targetEscapes:
		l.emitf("OKF-W019", r.Path, ln.line, "the index entry %q resolves outside the bundle root: it is external, and capsa never resolves it (§6)", ln.target)
	case targetBadEncoding:
		l.emitf("OKF-W010", r.Path, ln.line, "the index entry %q contains an unencoded space or a bad escape: percent-encode it, as in my%%20concept.md (§6)", ln.target)
	case targetInBundle:
		if !l.exists(p) && !l.dirs[p] {
			l.emitf("OKF-W015", r.Path, ln.line, "the index entry %q points at a file that is not in the bundle (§8)", ln.target)
		} else if l.isConcept(p) && !hasDescription(ln.tail) {
			l.emitf("OKF-I009", r.Path, ln.line, "the index entry for %q has no description (§8: entries SHOULD include the description of the concept)", ln.target)
		}
	}
}

func (l *linter) indexCoverage(r ReservedFile) {
	d := l.openDoc(r.Path, path.Dir(r.Path), r.Content)
	if d.fatal != nil {
		return
	}
	listed := map[string]bool{}
	for _, ln := range scanBody(d.bodyLines(), d.bodyLine()).links {
		if state, p := resolveTarget(d.dir, ln.target); state == targetInBundle {
			listed[strings.TrimSuffix(p, ".md")] = true
		}
	}
	for _, id := range l.conceptIDs() {
		if c := l.concepts[id]; c.dir == d.dir && !listed[id] {
			l.emitf("OKF-I008", r.Path, 0, "the concept %q is not listed in the index.md of its directory (§8)", id)
		}
	}
}

// resolvePending judges, once every concept is known, the targets collected while the files were linted, and
// the Task model.
func (l *linter) resolvePending() {
	for _, id := range l.conceptIDs() {
		c := l.concepts[id]
		seen := map[string]bool{}
		for _, t := range c.pending {
			if seen[t.key+"="+t.target] {
				continue
			}
			seen[t.key+"="+t.target] = true
			l.pendingTarget(c, t)
		}
		l.taskRules(c)
	}
}

func (l *linter) pendingTarget(c *conceptSummary, t pendingTarget) {
	state, resolved := resolveTarget(c.dir, t.target)
	if t.mapped {
		l.mappedTarget(c, t, state, resolved)
		return
	}
	if state != targetInBundle {
		return // external, escaping or malformed: reported while the file was linted
	}
	file := c.id + ".md"
	switch {
	case t.concept:
		if l.isConcept(resolved) {
			c.successor, c.successorLine = strings.TrimSuffix(resolved, ".md"), t.line
		} else {
			l.emitf("OKF-W008", file, t.line, "%s names a concept that is not in the bundle (§5.4)", t.key)
		}
	case t.key != "":
		if !l.exists(resolved) {
			l.emitf("OKF-W008", file, t.line, "%s names a file that is not in the bundle (§6.2)", t.key)
		}
	case !l.exists(resolved) && !l.dirs[resolved]:
		l.missing[resolved] = append(l.missing[resolved], LinkPlace{Path: c.id, Line: t.line})
		l.emitf("OKF-I007", file, t.line, "%s", l.brokenLinkMessage(c, t, resolved))
	case t.key == "" && l.isConcept(resolved):
		to := strings.TrimSuffix(resolved, ".md")
		l.link(c.id, to)
		l.toDeprecated(c, to, t.line, "a body link points at")
	}
}

// brokenLinkMessage words OKF-I007 for a link that resolves to no file of the bundle (§6.1). A concept in a
// folder says where the link resolves from and to — the path missing_targets names —; and when the link as
// written names a file of the bundle read from the root, the message says so and gives the link from the
// bundle's root to write: a link is read from the concept's own folder, and one that starts with / from the
// root (ResolvePath), as on a file system.
func (l *linter) brokenLinkMessage(c *conceptSummary, t pendingTarget, resolved string) string {
	if c.dir == "" {
		return fmt.Sprintf("the link target %q is not in the bundle: knowledge that nobody has written yet (§6.1)", t.target)
	}
	msg := fmt.Sprintf("the link target %q resolves from %s/ to %q, which is not in the bundle: knowledge that nobody has written yet (§6.1)",
		t.target, c.dir, resolved)
	if root, isDir, ok := l.readFromRoot(t.target); ok && root != resolved {
		if isDir {
			root += "/"
		}
		msg += fmt.Sprintf("; %q is in the bundle: a link is read from the concept's own folder, so write %q — one that starts with / is read from the bundle's root",
			root, "/"+root)
	}
	return msg
}

// readFromRoot is the file or the directory of the bundle a target names when it is read from the bundle's
// root — the way a path is written that is not a link; ok is false when it names none.
func (l *linter) readFromRoot(target string) (p string, isDir, ok bool) {
	p, in := ResolvePath("", target)
	switch {
	case !in:
	case l.files[p]:
		ok = true
	case l.dirs[p]:
		isDir, ok = true, true
	case l.files[p+".md"]:
		p, ok = p+".md", true
	}
	return p, isDir, ok
}

// toDeprecated reports a current concept's link or mapped field that resolves to a deprecated concept (OKF-I015).
// A deprecated concept is kept for links and history: the edge stands and nothing is violated, so this is worth
// knowing and no more. A deprecated concept's own links are no findings.
func (l *linter) toDeprecated(c *conceptSummary, to string, line int, how string) {
	if t := l.concepts[to]; c.current && t.deprecated {
		l.emitf("OKF-I015", c.id+".md", line, "%s the deprecated concept %q: the edge stands (§6.4), and a reader is sent to what was replaced (§5.4)", how, t.id+".md")
	}
}

// mappedTarget judges the value of a mapped field (CAPSA-W009): a concept of the bundle joins the two as a
// body link does; anything else makes no edge. A target inside the bundle is counted with the missing ones.
func (l *linter) mappedTarget(c *conceptSummary, t pendingTarget, state targetState, resolved string) {
	if state == targetInBundle {
		if l.isConcept(resolved) {
			to := strings.TrimSuffix(resolved, ".md")
			l.link(c.id, to)
			l.toDeprecated(c, to, t.line, "the mapped field `"+t.key+"` points at")
			return
		}
		l.missing[resolved] = append(l.missing[resolved], LinkPlace{Path: c.id, Line: t.line})
	}
	l.emitf(ruleMappedMissing, c.id+".md", t.line, "the field %s names %q, which is not a concept of the bundle: no edge is made", t.key, t.target)
}

// taskRules checks the capsa Task model: every dependency names a Task.
func (l *linter) taskRules(c *conceptSummary) {
	for _, dep := range c.depends {
		target, ok := l.concepts[dep]
		switch {
		case !ok:
			l.emitf("CAPSA-W003", c.id+".md", c.dependsLine, "%s names %q, which is not a concept of the bundle (ids are bundle-relative, without .md)", dependsOnKey, dep)
		case target.typ != "Task":
			l.emitf("CAPSA-W003", c.id+".md", c.dependsLine, "%s names %q, which is a concept of type %s, not a Task", dependsOnKey, dep, target.typ)
		case target.deprecated:
			// The queue takes a task whose dependencies are all done; a deprecated one is never done, so the claim
			// never takes this task while the dependency stands.
			l.emitf("CAPSA-W003", c.id+".md", c.dependsLine, "%s names %q, a deprecated Task: only done satisfies a dependency, so this task is never ready until that one is done or the dependency is rewritten", dependsOnKey, dep)
		}
	}
}

// supersessionLoops reports a supersession that reaches no current concept (OKF-W024): superseded_by names the
// concept itself, or a chain of superseded_by that closes on itself. A chain that ends in a current concept is
// right — a concept moved twice. The finding stands on each deprecated concept whose chain closes, and names the
// chain from there. A chain that does not close is walked once: fine holds the concepts of it, and a later walk
// stops on the first of them it meets.
func (l *linter) supersessionLoops() {
	fine := map[string]bool{}
	for _, id := range l.conceptIDs() {
		c := l.concepts[id]
		if fine[id] || !c.deprecated || c.successor == "" {
			continue
		}
		chain, closed := l.supersessionChain(c, fine)
		if closed {
			l.emitf("OKF-W024", c.id+".md", c.successorLine, "superseded_by names a chain that closes on itself, %s: a consumer that follows it finds no replacement (§5.4)", chainPath(chain))
			continue
		}
		for _, m := range chain {
			fine[m.id] = true
		}
	}
}

// supersessionChain follows superseded_by from c for as long as each concept is deprecated, names a concept and
// is not in fine: what follows a concept known to close nothing closes nothing either, so the walk ends there.
// It answers the concepts met — the last one met twice when the chain closed — and whether it closed. A chain
// that ends in a current concept, or in a deprecated concept that names no successor, does not close.
func (l *linter) supersessionChain(c *conceptSummary, fine map[string]bool) ([]*conceptSummary, bool) {
	chain, on := []*conceptSummary{c}, map[string]bool{c.id: true}
	for cur := c; ; {
		l.steps++
		next := l.concepts[cur.successor]
		if fine[next.id] || !next.deprecated || next.successor == "" {
			return chain, false
		}
		chain = append(chain, next)
		if on[next.id] {
			return chain, true
		}
		on[next.id] = true
		cur = next
	}
}

// chainPath names a chain by the paths of its concepts.
func chainPath(chain []*conceptSummary) string {
	paths := make([]string, len(chain))
	for i, c := range chain {
		paths[i] = strconv.Quote(c.id + ".md")
	}
	return strings.Join(paths, " → ")
}

func headingOf(line string, level int) (text string, ok bool) {
	got, text, ok := ATXHeading(line)
	return text, ok && got == level
}

// hasDescription tells whether the text after an index entry says something.
func hasDescription(tail string) bool {
	return strings.TrimSpace(strings.TrimLeft(tail, " \t-–—:*.~")) != ""
}

const wikilinkMessage = "a [[wikilink]] is not a link in OKF and never becomes an edge; write [text](target.md) (§6.1)"

// actorOK is the actor convention of §7: `<tool>/<model>` or `<scheme>:<id>`.
func actorOK(s string) bool {
	scheme, id, colon := strings.Cut(s, ":")
	if colon {
		return validScheme(scheme) && id != "" && !strings.ContainsAny(id, " \t")
	}
	tool, model, slash := strings.Cut(s, "/")
	return slash && tool != "" && model != "" && !strings.ContainsAny(s, " \t")
}

// validScheme reports whether s is a URI scheme (RFC 3986), as `human:` is:
// a letter, then letters, digits, `+`, `-` and `.`.
func validScheme(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !isASCIILetter(r) && (i == 0 || !isSchemeTail(r)) {
			return false
		}
	}
	return true
}

func isASCIILetter(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

func isSchemeTail(r rune) bool {
	return r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'
}

// looksLikePath reports whether a `resource` value is a bundle path, not a URI or a scope descriptor (§5.1, §6.2).
func looksLikePath(v string) bool {
	if strings.ContainsAny(v, " \t") {
		return false
	}
	p, _, _ := strings.Cut(v, "#")
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") ||
		strings.HasSuffix(strings.ToLower(p), ".md")
}

// targetState is what §6 makes of a link target or a path field value.
type targetState int

const (
	// targetSkip is an empty value, a fragment or an absolute URL: nothing to check.
	targetSkip targetState = iota
	// targetBadEncoding is a value with a space or a bad percent-escape.
	targetBadEncoding
	// targetEscapes resolves outside the bundle root: external (§6).
	targetEscapes
	// targetInBundle resolves to the returned bundle path.
	targetInBundle
)

func resolveTarget(dir, target string) (state targetState, p string) {
	t, _, _ := strings.Cut(strings.TrimSpace(target), "#")
	switch {
	case t == "":
		return targetSkip, ""
	case strings.HasPrefix(t, "//"), hasScheme(t):
		return targetSkip, ""
	case strings.ContainsAny(t, " \t"):
		return targetBadEncoding, ""
	}
	if _, err := url.PathUnescape(t); err != nil {
		return targetBadEncoding, ""
	}
	p, in := ResolvePath(dir, t)
	if !in {
		return targetEscapes, ""
	}
	return targetInBundle, p
}

func hasScheme(t string) bool {
	u, err := url.Parse(t)
	return err == nil && u.Scheme != ""
}
