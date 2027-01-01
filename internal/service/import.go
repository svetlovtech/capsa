package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/obsidian"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ImportStats is what an import did.
type ImportStats struct {
	Concepts  int `json:"concepts"`
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	// ClaimedLeft counts the tasks a live lease kept the import from writing or, under prune, deleting; their paths are named on stderr.
	ClaimedLeft int `json:"claimed_left"`
	Edges       int `json:"edges"`
	Pending     int `json:"pending_chunks"`
	// Excluded is how many files the scan's Exclude patterns left out; under prune their stored concepts go.
	Excluded int `json:"excluded"`
	// Complete is false on a run that failed after it changed something; the same command finishes the work.
	Complete bool `json:"complete"`
	// Kept is how many files were not stored: the stored concept changed since the last import and the file
	// did not, so what capsa holds stands.
	Kept int `json:"kept,omitempty"`
	// KeptTrashed is how many files were not stored: their concepts are in the trash and the files say what
	// the concepts store, so the delete stands. A file that differs is decided as any differing file is, by the
	// base's rule: a kept or a conflicting one writes nothing, and a stored one brings its concept back, an update.
	KeptTrashed int `json:"kept_trashed,omitempty"`
	// KeptTrashedPaths names the files counted KeptTrashed, the first twenty in path order and how many more there
	// are: a client that sends a folder again asks nothing of the concept's door for them — their being in the
	// trash is the rule, not a failure. The counts and the paths are as the import read the bundle: a restore or a
	// delete that lands after a file's way was decided is answered by the write's own rule.
	KeptTrashedPaths cappedPaths `json:"kept_trashed_paths,omitzero"`
	// Conflicts is how many files were not stored: the stored concept changed since the last import by
	// another way and the file did too, or no import wrote it. A file that changed counts here too when
	// another way writes the concept while the import runs, after its read. Yes takes them
	// (TakenConflicts); a file of that last kind at the next run.
	Conflicts int `json:"conflicts,omitempty"`
	// TakenUnknownBase is how many differing files were stored with no version of the concept on record.
	TakenUnknownBase int `json:"taken_unknown_base,omitempty"`
	// TakenConflicts is how many conflicting files Yes stored over what capsa held.
	TakenConflicts int `json:"taken_conflicts,omitempty"`
	// Lint is the linter's counts over the directory. Nothing in it blocks the
	// import but CAPSA-W007, a line that looks like a secret (ErrSecrets).
	Lint ImportLint `json:"lint"`
	// SecretsAllowed is how many lines that look like a secret were stored anyway; zero without AllowSecrets.
	SecretsAllowed int `json:"secrets_allowed,omitempty"`
	// Prune is what the prune did; absent when none was asked for.
	Prune *pruneOutcome `json:"prune,omitempty"`
	// Obsidian is what the adapter did; absent without FromObsidian.
	Obsidian *obsidian.Stats `json:"obsidian,omitempty"`
	// Notice is one line the command's stderr says beside the document: a vault imported without
	// --from obsidian. Identifiers and no text of a file.
	Notice string `json:"notice,omitempty"`
	// SourcesStored is how many Documents' sources the directory held and the import stored by their hash; a
	// blob that stands is not written again and is not counted.
	SourcesStored int `json:"sources_stored,omitempty"`
	// SourcesMissing is how many Documents the import met whose source is in neither the directory nor the
	// store: the concept is stored — or stands — as its text, without its file. A line names their paths.
	SourcesMissing int `json:"sources_missing,omitempty"`
}

// PruneOutcome is the `prune` of an import's stats. The prune takes back only what an import gave: Of is
// how many concepts of the bundle an import gave before the import wrote, and Deleted is what it took.
// KeptNative is how many the directory no longer holds and the prune left, because another way wrote their
// newest version — a concept, a task, a task's state, an edit. WouldDelete with NeedsYes says it took
// nothing: that is more than a tenth of what an import gave, and Yes was not given.
type pruneOutcome struct {
	WouldDelete int  `json:"would_delete,omitempty"`
	Of          int  `json:"of"`
	Deleted     int  `json:"deleted"`
	NeedsYes    bool `json:"needs_yes,omitempty"`
	KeptNative  int  `json:"kept_native,omitempty"`
}

// pruneLine is how many concepts a prune deletes without Yes: a tenth of what an import gave, one at least.
func pruneLine(concepts int) int { return max(1, concepts/10) }

// pruneNamed is how many paths a refusal names.
const pruneNamed = 20

// ErrPruneNeedsYes is a prune of more than a tenth of what an import gave that was not allowed: the files are
// stored and nothing is deleted.
var ErrPruneNeedsYes = errors.New("prune needs --yes")

// PruneNeedsYesError is ErrPruneNeedsYes with what the prune would have deleted; Paths are the first it names.
type PruneNeedsYesError struct {
	WouldDelete int
	Of          int
	Paths       []string
}

func (e *PruneNeedsYesError) Error() string {
	return fmt.Sprintf("prune would delete %d of %d concepts (more than a tenth): rerun with --yes to delete them",
		e.WouldDelete, e.Of)
}

func (e *PruneNeedsYesError) Unwrap() error { return ErrPruneNeedsYes }

// changed is how many concepts the run created, updated or removed.
func (st *ImportStats) changed() int { return st.Created + st.Updated + st.Removed }

// row is the import's audit document: the counts, saying whether the run is complete.
func (st *ImportStats) row(complete bool) (json.RawMessage, error) {
	st.Complete = complete
	raw, err := json.Marshal(st) //nolint:errchkjson // the error is checked below; counts and a bool
	return raw, err              //nolint:wrapcheck // worded by every caller with its action
}

// LintCounts is the errors and warnings of a lint run over one file. The MCP tools' output schema is
// drawn from this type: a field added here is bytes in every write's catalog.
type LintCounts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// ImportLint is the lint of an import over its directory: the counts, and TopRules, at most topShown
// rules with the most findings, the most first and a tie in id order. Nil without a finding.
type ImportLint struct {
	LintCounts
	TopRules []RuleCount `json:"top_rules,omitempty"`
}

// RuleCount is how many findings one rule has.
type RuleCount struct {
	ID       string       `json:"id"`
	Severity okf.Severity `json:"severity"`
	Count    int          `json:"count"`
}

// topShown is how many rules an import's lint names.
const topShown = 5

// ImportOptions is what an import is asked to do, beside the directory and the slug.
type ImportOptions struct {
	// Prune removes the concepts of the bundle that the directory no longer holds.
	Prune bool
	// Wrap turns the directory's plain markdown files (no `type`) into concepts.
	Wrap bool
	// Exclude is the scan's patterns: what they name is never linted, never stored,
	// and under Prune a stored concept of it goes.
	Exclude []string
	// AllowSecrets stores the directory although a line of it looks like a secret
	// (okf.RuleSecret); without it ErrSecrets refuses the import before anything is written.
	AllowSecrets bool
	// Yes lets Prune delete more than a tenth of what an import gave (pruneLine), and stores a file that conflicts
	// with what capsa holds; without it the files are stored, nothing is deleted, and the import answers
	// ErrPruneNeedsYes.
	Yes bool
	// HideDir keeps the directory out of the import's audit rows, which then name no path. An import over HTTP
	// sets it: its directory is a private temporary one, gone when the request ends, and the change feed and the
	// audit log read its rows as an import's — a change of the whole bundle.
	HideDir bool
	// From names what the directory is, when it is not an OKF bundle: FromObsidian converts an
	// Obsidian vault once (importVault); "" is the plain import, which stores nothing converted.
	From string
}

// rowDir is what the import's audit rows name: the directory, or nothing when HideDir keeps it out.
func (o ImportOptions) rowDir(dir string) string {
	if o.HideDir {
		return ""
	}
	return dir
}

// ErrSecrets is the import's gate: the directory holds what looks like a secret (okf.RuleSecret) and
// ImportOptions.AllowSecrets is not set. What is stored goes to the embeddings provider and cannot be
// taken back, so the gate stands before the first write.
var ErrSecrets = errors.New("the directory holds what looks like a secret")

// SecretsError is ErrSecrets with what the linter named: a path, a line and a kind for each finding — identifiers, never a value.
type SecretsError struct {
	Findings []okf.SecretFinding
}

func (e *SecretsError) Error() string {
	s := fmt.Sprintf("%s: %d line(s)", ErrSecrets, len(e.Findings))
	if len(e.Findings) > 0 {
		s += ", the first at " + e.Findings[0].String()
	}
	return s + "; move it out of the bundle, leave the file out with --exclude, or pass --allow-secrets to store it as written"
}

func (e *SecretsError) Unwrap() error { return ErrSecrets }

// ImportBundle stores the OKF bundle under dir as slug; an unchanged concept (same content hash) is left
// alone, and chunks are stored without vectors.
//
// A sequence of requests, not atomic: a run that fails leaves what it wrote, its audit row carries
// complete:false, and the same command finishes the work; the prune runs only after every write succeeded.
// A run that changes nothing writes no row in the change feed.
func (s *Service) ImportBundle(ctx context.Context, actor, dir, slug string, prune, wrap bool) (*ImportStats, error) {
	return s.ImportBundleWith(ctx, actor, dir, slug, ImportOptions{Prune: prune, Wrap: wrap})
}

// ImportBundleWith is ImportBundle under its options: an excluded file has no finding and counts as excluded.
func (s *Service) ImportBundleWith(ctx context.Context, actor, dir, slug string, opts ImportOptions) (*ImportStats, error) {
	// An Obsidian vault is converted at this door, once: it takes its own way to the store.
	if opts.From != "" {
		return s.importVault(ctx, actor, dir, slug, opts)
	}
	src, err := s.readImport(ctx, dir, slug, opts)
	if err != nil {
		return nil, err
	}
	return s.runImport(ctx, actor, src, slug, opts)
}

// importSource is what an import reads of its directory before anything else, a write or a plan.
type importSource struct {
	bundle   *okf.Bundle
	manifest *okf.Manifest
	lint     ImportLint
	// secrets is how many lines that look like a secret the directory holds.
	secrets int
	wrapped map[string][]byte
	// notice is the line the document of a plain import of a vault carries.
	notice string
	// sources is the hashes of the Documents' sources the directory holds under files/.
	sources map[string]bool
}

// readImport is the scan, the lint and its gate, and the wrapped files. The gate stands before the first
// write: the lint is made here, once. The wrapped files are read once, here, so the gate asks of the very
// bytes that would be stored.
func (s *Service) readImport(ctx context.Context, dir, slug string, opts ImportOptions) (*importSource, error) {
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: opts.Exclude})
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = src.Close() }()
	// A vault imported without --from is stored as it is read; its document says what it holds.
	var notice string
	if holdsVault(src) {
		notice = vaultNotice
	}
	lint, secrets, err := lintDirectory(ctx, b, opts.AllowSecrets)
	if err != nil {
		return nil, err
	}
	wrapped, err := readWrapped(src, b, opts.Wrap)
	if err != nil {
		return nil, err
	}
	if err := gateWrapped(wrapped, opts.AllowSecrets); err != nil {
		return nil, err
	}
	return &importSource{bundle: b, manifest: indexManifest(b), lint: lint, secrets: secrets, wrapped: wrapped, notice: notice, sources: heldSources(b)}, nil
}

// runImport is the body of an import: the sequence of its requests over what was read of the directory.
// Nothing is read from the directory inside it: the first write stands after every read.
func (s *Service) runImport(ctx context.Context, actor string, src *importSource, slug string, opts ImportOptions) (*ImportStats, error) {
	b := src.bundle
	want := bundleRecord{Title: cmp.Or(b.Title, slug), Description: b.Description, Version: b.Version}
	bundle, written, err := s.importTarget(ctx, actor, slug, want, src.manifest)
	if err != nil {
		return nil, err
	}
	// The base's store, held for the run: the files, the prune, the links and the row are one sequence, on one database.
	repo, done, err := s.holdStore(ctx, bundle)
	if err != nil {
		return nil, err
	}
	defer done()
	concepts, sourceHashes := importConcepts(b, src.wrapped)
	r := &importRun{
		s: s, actor: actor, slug: slug, root: opts.rowDir(b.Root), bundle: bundle, manifest: importManifest(src.manifest, bundle),
		st:     &ImportStats{Concepts: len(concepts), Excluded: b.Excluded, Complete: true, Lint: src.lint, SecretsAllowed: src.secrets, Notice: src.notice},
		record: written, repo: repo,
	}
	if opts.Prune {
		if err := r.planPrune(ctx, concepts); err != nil {
			return nil, err
		}
	}
	paths, left, err := r.storeConcepts(ctx, concepts, sourceHashes, opts.Yes)
	if err != nil {
		return r.recordFailure(ctx, err)
	}
	if fresh(bundle) {
		// A bundle is created by the run's first stored concept; an import that
		// stores nothing creates nothing and writes no row.
		if r.bundle, err = s.storedDraft(ctx, slug, bundle); errors.Is(err, ErrNoBundle) {
			return r.st, nil
		}
		if err != nil {
			return nil, err
		}
	}
	if err := r.storeSources(ctx, src.bundle.Root, concepts, src.sources, false); err != nil {
		return r.recordFailure(ctx, err)
	}
	return r.finish(ctx, paths, left, opts)
}

// importConcepts is what the import stores: the bundle's concepts and the wrapped plain files, each with
// the hash of the file it was made from, so the synthesized timestamp does not make every re-import a new version.
func importConcepts(b *okf.Bundle, wrapped map[string][]byte) (concepts []*okf.Concept, sourceHashes map[string]string) {
	concepts = b.Concepts
	sourceHashes = map[string]string{}
	if wrapped == nil {
		return concepts, sourceHashes
	}
	for _, rel := range b.NonConcepts {
		raw := wrapped[rel] // read once, before the gate; never again
		c := okf.WrapDocument(okf.ConceptID(rel), path.Dir(rel), raw, time.Now())
		sourceHashes[c.ID] = hash(string(raw))
		concepts = append(concepts, c)
	}
	return concepts, sourceHashes
}

// readWrapped reads the plain files the import wraps, each once; nil without Wrap.
func readWrapped(src *os.Root, b *okf.Bundle, wrap bool) (map[string][]byte, error) {
	if !wrap {
		return nil, nil
	}
	out := make(map[string][]byte, len(b.NonConcepts))
	for _, rel := range b.NonConcepts {
		raw, err := src.ReadFile(rel) // confined to the bundle root, like the scan
		if err != nil {
			return nil, fmt.Errorf("import bundle: %w", err)
		}
		out[rel] = raw
	}
	return out, nil
}

// gateWrapped is the secret gate over the bytes readWrapped captured. It counts nothing: the lint counted
// the same files, and under allow that count is the document's.
func gateWrapped(wrapped map[string][]byte, allow bool) error {
	found := make([]okf.SecretFinding, 0, len(wrapped))
	for rel, raw := range wrapped {
		found = append(found, okf.SecretsIn(okf.ConceptID(rel), raw)...)
	}
	if len(found) == 0 || allow {
		return nil
	}
	slices.SortFunc(found, func(a, b okf.SecretFinding) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return cmp.Compare(a.Line, b.Line)
	})
	return &SecretsError{Findings: found}
}

// lintDirectory is the lint of an import over its directory, and its gate: a finding of okf.RuleSecret
// refuses the import unless allow is set. Nothing else blocks it.
func lintDirectory(ctx context.Context, b *okf.Bundle, allow bool) (ImportLint, int, error) {
	rep := lintOrNothing(ctx, b)
	if rep == nil {
		return ImportLint{}, 0, nil
	}
	secrets := okf.SecretsOf(rep)
	if len(secrets) > 0 && !allow {
		return ImportLint{}, 0, &SecretsError{Findings: secrets}
	}
	return ImportLint{Errors: rep.Errors, Warnings: rep.Warnings, TopRules: topRules(rep.Findings)}, len(secrets), nil
}

// lintOrNothing is the linter's report over a directory; nil when the lint failed, so it counts nothing. The lint
// runs under the import's context: a URL it would ask is asked under it.
func lintOrNothing(ctx context.Context, b *okf.Bundle) *okf.LintReport {
	rep, err := okf.LintBundleWithContext(ctx, b, okf.LintOptions{})
	if err != nil {
		return nil
	}
	return rep
}

func topRules(findings []okf.Finding) []RuleCount {
	counts := map[string]*RuleCount{}
	for _, f := range findings {
		c := counts[f.Rule]
		if c == nil {
			c = &RuleCount{ID: f.Rule, Severity: f.Severity}
			counts[f.Rule] = c
		}
		c.Count++
	}
	out := make([]RuleCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b RuleCount) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out[:min(topShown, len(out))]
}

type importRun struct {
	s      *Service
	actor  string
	slug   string
	root   string
	st     *ImportStats
	bundle *store.Bundle
	// repo is the base's store — the home's, or the database of its own — taken once at the making and held for the
	// run (Service.holdStore): a long import keeps it through the idle pass.
	repo store.Store
	// manifest is the mapping the import links under: what its index.md states, else what the bundle keeps.
	manifest okf.Manifest
	// plan is what the prune would do; set when one was asked for, before the first write.
	plan *prunePlan
	// conflicts and noBase name, by path, the files the import did not store and those it took with no
	// base on record; over, those Yes stored over what capsa held; noSource, the Documents met whose source
	// is in neither the directory nor the store.
	conflicts, noBase, over, noSource []string
	// keptTrashed names, by path, the files left in the trash: the way leaveTrashed chose, and a write the store
	// answered LeftTrashed — a delete that landed between the read and the write.
	keptTrashed []string
	// record says the run wrote the bundle's own record, and became how many links it made edges.
	// Neither is printed: with the concepts they say whether the run is a change.
	record bool
	became int
}

// isChange says whether the run changed the bundle: a concept, the bundle's own record, a link that became
// an edge, or a source stored for a Document that stands as it is. A stored source is a change because a
// row in the feed is how an export in step with the bundle learns of it: the row makes the next window
// whole, and the window carries the source. The change feed is a log of changes, so the run's row is
// written when this is true, and then only.
func (r *importRun) isChange() bool {
	return r.st.changed() > 0 || r.record || r.became > 0 || r.st.SourcesStored > 0
}

// prunePlan is what a prune would do, read before the import's first write: missing, the paths the
// directory does not hold and an import gave, in path order; native, the paths of the others the directory
// does not hold, which the prune leaves — a held task is among them, since its claim wrote its newest
// version; total, how many concepts of the bundle an import gave.
type prunePlan struct {
	missing []string
	native  []string
	total   int
}

// planPrune reads the plan. The count stands before the first write, so a bundle the import fills is
// measured as it was.
func (r *importRun) planPrune(ctx context.Context, concepts []*okf.Concept) error {
	inDirectory := make([]string, len(concepts))
	for i, c := range concepts {
		inDirectory[i] = c.ID
	}
	missing, native, total, err := r.repo.MissingConcepts(ctx, r.bundle.ID, inDirectory)
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	r.plan = &prunePlan{missing: slices.Sorted(slices.Values(missing)), native: slices.Sorted(slices.Values(native)), total: total}
	r.st.Prune = &pruneOutcome{Of: r.plan.total, KeptNative: len(native)}
	return nil
}

// importWay is what the import does with one file.
type importWay uint8

const (
	// take stores the file: the concept is new, or unchanged, or the file alone changed since the last import.
	take importWay = iota
	// takeNoBase stores the file: no version of the concept is on record.
	takeNoBase
	// keep stores nothing: the concept alone changed since the last import.
	keep
	// conflict stores nothing without Yes: the concept and the file both changed, or no import wrote it.
	conflict
	// leaveTrashed stores nothing: the concept is in the trash and its file says what it stores. A delete in
	// capsa is a decision an import does not undo in silence; a file that differs is decided by the base's
	// rule, as any differing file is, and the write that stores it makes the concept live again.
	leaveTrashed
)

// wayOf decides by the base, the content of the concept's newest version an import wrote. An import
// does not overwrite a write made through another way since its last one: a concept no import wrote is
// never taken from it.
func wayOf(base store.ImportBase, fileHash, storedHash string) importWay {
	switch {
	case base.Versions == 0:
		return takeNoBase
	case base.ImportHash == "":
		return conflict
	case base.ImportHash == storedHash:
		return take
	case base.ImportHash == fileHash:
		return keep
	default:
		return conflict
	}
}

// changedFile is a stored concept whose file differs from it: what wayOf is asked of.
type changedFile struct {
	row        int
	id         int64
	fileHash   string
	storedHash string
}

// decideWays is, for each concept of the directory, what the import does with its file, and the bundle as
// the read saw it: each stored concept with the version it stands at, which the write of its file is made
// conditional on. Two reads answer it: the bundle's stored concepts, and the base of each whose content
// differs. A concept that is not stored, or whose file says what it stores, is taken as it always was.
func (r *importRun) decideWays(ctx context.Context, rows []*store.Concept) ([]importWay, map[string]store.StoredConcept, error) {
	stored, err := r.repo.StoredHashes(ctx, r.bundle.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("import bundle: %w", err)
	}
	ways, err := waysUnder(ctx, r.repo, stored, rows)
	return ways, stored, err
}

// fileDiffers says whether a file says something else than its concept stores: what wayOf is asked of, and what
// the import's write would change.
func fileDiffers(s store.StoredConcept, row *store.Concept) bool { return s.Hash != row.ContentHash }

// waysUnder is ways over the bundle's stored concepts as StoredHashes answers them. A concept in the trash
// whose file says what it stores is left there: the one decision the import's write and its plan read.
func waysUnder(ctx context.Context, repo store.Concepts, stored map[string]store.StoredConcept, rows []*store.Concept) ([]importWay, error) {
	ways := make([]importWay, len(rows))
	changed := make([]changedFile, 0, len(rows))
	for i, row := range rows {
		s, ok := stored[row.Path]
		switch {
		case !ok:
		case s.Trashed && !fileDiffers(s, row):
			ways[i] = leaveTrashed
		case fileDiffers(s, row):
			changed = append(changed, changedFile{row: i, id: s.ID, fileHash: row.ContentHash, storedHash: s.Hash})
		}
	}
	ids := make([]int64, len(changed))
	for i, c := range changed {
		ids[i] = c.id
	}
	bases, err := repo.ImportBases(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	for _, c := range changed {
		ways[c.row] = wayOf(bases[c.id], c.fileHash, c.storedHash)
	}
	return ways, nil
}

// storeConcepts is the import's writes, one request a concept, each committed as it answers; the run's
// row is the sequence's record in the change feed, not what makes the writes durable. The import holds
// no lease, and a task a live lease sits on is not its file to change: the
// write's own condition decides (store.WriteOptions.AnyLeaseRefuses), and an unchanged file is never refused.
// Each file is sent under the version the read saw, a path the read saw free as a creation only: a write
// another way lands between the read and the write is not stored over. The store refuses the file, and
// the run counts it as it counts a file it leaves alone.
// Each version it makes is marked as an import's: the next import decides by the content of the last.
// A file whose way is keep, leaveTrashed or conflict is not sent; yes takes a conflict.
func (r *importRun) storeConcepts(ctx context.Context, concepts []*okf.Concept, sourceHashes map[string]string, yes bool) (paths, left []string, err error) {
	// The answer names the files left in the trash as the run ends, failed or not: the counts and the paths
	// collected before a failed write stand in the answer a client reads.
	defer func() {
		if len(r.keptTrashed) > 0 {
			r.st.KeptTrashedPaths = capPaths(r.keptTrashed)
		}
	}()
	rows := r.s.importRows(r.bundle.ID, concepts, sourceHashes)
	paths = make([]string, 0, len(concepts))
	for _, c := range concepts {
		paths = append(paths, c.ID)
	}
	ways, read, err := r.decideWays(ctx, rows)
	if err != nil {
		return nil, nil, err
	}
	// stored is what the import wrote, a concept the store took and left live, with the version its write left it
	// at: the table of the acronyms is made of them alone, after the last write.
	var stored []writtenConcept
	for i, row := range rows {
		// A way that stores counts what it stored only once the write took it: a live lease
		// may still refuse the file.
		var noBase, over bool
		switch ways[i] {
		case keep:
			r.st.Kept++
			continue
		case leaveTrashed:
			r.st.KeptTrashed++
			r.keptTrashed = append(r.keptTrashed, row.Path)
			continue
		case takeNoBase:
			noBase = true
		case conflict:
			if !yes {
				r.conflicts = append(r.conflicts, row.Path)
				r.st.Conflicts++
				continue
			}
			over = true
		case take:
		}
		s, there := read[row.Path]
		res, err := r.repo.UpsertConceptInSeq(ctx, row, r.bundle, r.actor, store.WriteOptions{
			Imported: true, AnyLeaseRefuses: true, ExpectedVersion: s.Version, MustNotExist: !there,
			Chunks: chunkInputs(concepts[i].Body), Links: linkInputs(concepts[i], r.manifest),
		}, store.Unawaited())
		switch {
		case errors.Is(err, store.ErrLeaseHeld):
			left = append(left, row.Path) // its holder's: no version, no chunks, no row
			continue
		case errors.Is(err, store.ErrVersionConflict):
			// Another way wrote the concept between the read that chose the way and the write, and that
			// write stands. The file is left alone as the import leaves its own: a conflict when the file
			// differs from what the read saw of the concept, kept when it does not — capsa alone moved, as
			// a read made now would say.
			if fileDiffers(s, row) {
				r.conflicts = append(r.conflicts, row.Path)
				r.st.Conflicts++
			} else {
				r.st.Kept++
			}
			continue
		case err != nil:
			return nil, nil, fmt.Errorf("import bundle: %s: %w; %d of %d concepts are stored — import again to finish",
				row.Path, err, r.st.Created+r.st.Updated, len(concepts))
		}
		if res.LeftTrashed {
			// The concept was deleted between the read that chose the way and the write: the store left it in the
			// trash, and the file counts as one left there.
			r.st.KeptTrashed++
			r.keptTrashed = append(r.keptTrashed, row.Path)
			continue
		}
		stored = append(stored, writtenConcept{c: concepts[i], version: res.Version})
		if !res.Changed {
			r.st.Unchanged++
			continue
		}
		if noBase {
			r.noBase = append(r.noBase, row.Path)
			r.st.TakenUnknownBase++
		}
		if over {
			r.over = append(r.over, row.Path)
			r.st.TakenConflicts++
		}
		if res.Version == 1 {
			r.st.Created++
		} else {
			r.st.Updated++
		}
	}
	if err := r.storeAcronyms(ctx, stored); err != nil {
		// The table's part of the import is not made: the run stands incomplete, its document says so — and its row,
		// when the run changed something; a run that changed nothing writes none.
		r.st.Complete = false
		return nil, nil, err
	}
	return paths, left, nil
}

// importRows is what the import makes of the directory's concepts: a row a concept, under the bundle, a
// wrapped one with the hash of the file it was made from. The write and the plan read the same rows.
func (s *Service) importRows(bundleID string, concepts []*okf.Concept, sourceHashes map[string]string) []*store.Concept {
	rows := make([]*store.Concept, len(concepts))
	for i, c := range concepts {
		rows[i] = s.conceptRow(bundleID, c)
		if h, ok := sourceHashes[c.ID]; ok {
			rows[i].ContentHash = h
		}
	}
	return rows
}

// finish is the run after its writes: the prune when it was asked for, what follows the stored files, the row
// of the import and its log line. A prune above the line without Yes deletes nothing and is the run's
// error; the files are stored and what changed is written all the same.
func (r *importRun) finish(ctx context.Context, paths, left []string, opts ImportOptions) (*ImportStats, error) {
	r.st.ClaimedLeft = len(left)
	refused := r.decidePrune(opts)
	if opts.Prune && refused == nil {
		if err := r.prune(ctx, paths, left); err != nil {
			return r.recordFailure(ctx, err)
		}
	}
	if err := r.relink(ctx); err != nil {
		return r.recordFailure(ctx, err)
	}
	if st, err := r.writeRow(ctx); err != nil {
		return st, err
	}
	r.s.importLeftAlone(r.slug, r.st, left)
	r.s.importNotTaken(r.slug, r.st, r.conflicts, r.noBase, r.over)
	r.s.importNoSource(r.slug, r.st, r.noSource)
	if r.plan != nil {
		r.s.importKeptNative(r.slug, r.st.Prune.KeptNative, namedPaths(r.plan.native))
	}
	return r.st, refused
}

// decidePrune says whether the prune runs: it does when asked and at most pruneLine concepts would go,
// or when Yes was given. Else the stats say what it would have deleted and the refusal is answered.
func (r *importRun) decidePrune(opts ImportOptions) error {
	if !opts.Prune || len(r.plan.missing) <= pruneLine(r.plan.total) || opts.Yes {
		return nil
	}
	r.st.Prune.WouldDelete, r.st.Prune.NeedsYes = len(r.plan.missing), true
	return &PruneNeedsYesError{WouldDelete: len(r.plan.missing), Of: r.plan.total, Paths: namedPaths(r.plan.missing)}
}

// prune removes what the directory no longer holds and an import gave, only after every write succeeded.
// A candidate a live lease sits on is kept by the delete itself and counted with the files left alone.
func (r *importRun) prune(ctx context.Context, paths, left []string) error {
	gone, kept, err := r.repo.DeleteConceptsNotIn(ctx, r.bundle.ID, paths, &store.AuditRow{Actor: r.actor, Action: store.ActionConceptDelete})
	r.st.Removed, r.st.Prune.Deleted, r.st.ClaimedLeft = int(gone), int(gone), len(left)+int(kept)
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	return nil
}

// relink makes the links of the stored files again, from what each stores, and counts the chunks
// still without a vector.
//
// The pass answers how many links are edges now, not how many it made. A run that changed nothing so far
// asks that: the bundle's edges are counted before the pass, and a link that became an edge is a change,
// whose row follows. No row is certain then, so the pass ends with its own awaited request: nothing of
// the run is left to the next awaited write of another.
func (r *importRun) relink(ctx context.Context) error {
	mode := []store.SendOption{store.Unawaited()}
	var before int
	if !r.isChange() {
		n, err := r.repo.CountLinks(ctx, r.bundle.ID)
		if err != nil {
			return fmt.Errorf("import bundle: %w", err)
		}
		before, mode = n, nil
	}
	edges, err := r.s.relinkBundleWith(ctx, r.repo, r.slug, r.manifest, mode...)
	r.became = max(0, edges-before) // with an error too: what the pass made stands
	if err != nil {
		return err
	}
	r.st.Edges = edges
	pending, err := r.repo.CountPendingChunks(ctx, r.bundle.ID, r.s.chunkIdentity())
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	r.st.Pending = pending
	return nil
}

// writeRow is the import's row: the sequence's record in the change feed, not what makes the writes
// durable. It is written when the run changed something, and then only: the change feed is a log of
// changes. A row the store refuses answers the stats with the error.
//
// The row is written without the caller's cancellation and bounded as the journal's row is
// (journalWriteTimeout), as recordFailure's is: the run's work is done when the row is asked for, and a
// caller that ended meanwhile loses no row. A database that does not answer holds the return this long at
// most.
func (r *importRun) writeRow(ctx context.Context) (*ImportStats, error) {
	if r.isChange() {
		detail, err := r.st.row(true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
		defer cancel()
		if err := r.repo.Audit(ctx, "", r.actor, store.ActionBundleImport, r.bundle.ID, r.root, detail); err != nil {
			// The row did not land, so nothing durable says the run is
			// complete: the stats say so too, and the same command finishes
			// the work.
			r.st.Complete = false
			return r.st, fmt.Errorf("import bundle: %w", err)
		}
		r.s.lints.drop(r.bundle.ID) // the bundle changed: its lint is made at the next read
	}
	args := []any{"bundle", r.slug, "concepts", r.st.Concepts, "created", r.st.Created, "updated", r.st.Updated, "pending", r.st.Pending,
		"claimed_left", r.st.ClaimedLeft, "excluded", r.st.Excluded, "lint_errors", r.st.Lint.Errors, "lint_warnings", r.st.Lint.Warnings}
	if r.st.SecretsAllowed > 0 {
		args = append(args, "secrets_allowed", r.st.SecretsAllowed)
	}
	if n := r.st.Kept + r.st.Conflicts + r.st.TakenUnknownBase + r.st.TakenConflicts; n > 0 {
		args = append(args, "kept", r.st.Kept, "conflicts", r.st.Conflicts, "taken_unknown_base", r.st.TakenUnknownBase, "taken_conflicts", r.st.TakenConflicts)
	}
	if r.st.Prune != nil && r.st.Prune.KeptNative > 0 {
		args = append(args, "kept_native", r.st.Prune.KeptNative)
	}
	if r.st.KeptTrashed > 0 {
		args = append(args, "kept_trashed", r.st.KeptTrashed)
	}
	if n := r.st.SourcesStored + r.st.SourcesMissing; n > 0 {
		args = append(args, "sources_stored", r.st.SourcesStored, "sources_missing", r.st.SourcesMissing)
	}
	if top := r.st.Lint.TopRules; len(top) > 0 {
		keys := make([]string, len(top))
		for i, r := range top {
			keys[i] = r.ID + ":" + strconv.Itoa(r.Count)
		}
		args = append(args, "lint_top", keys)
	}
	r.s.logger.Info("capsa: bundle imported", args...)
	return r.st, nil
}

// storedDraft answers the bundle a draft stood for once a write of this run created it; ErrNoBundle when nobody did.
func (s *Service) storedDraft(ctx context.Context, slug string, draft *store.Bundle) (*store.Bundle, error) {
	stored, err := s.bundle(ctx, slug)
	if err != nil {
		return draft, err
	}
	return stored, nil
}

// recordFailure ends a run that failed after it began to write: what it wrote stands, and its row says so.
// A change is what isChange names, read after the failure: a link the run made an edge before it counts.
// A run that changed something writes its row with complete:false, the awaited write that makes the rest
// durable, on the store the run wrote on; a run that changed nothing writes none.
//
// The tail — the base a draft stood for, read back, and the row — runs without the caller's cancellation and
// bounded as the journal's row is (journalWriteTimeout). A run is often ended by its own context — a client
// that left, a shutdown, a deadline — and the next request under it fails; the row must stand then most,
// since nothing else writes it back: the same command finds the files stored and writes no row. A database
// that does not answer holds the return this long at most.
func (r *importRun) recordFailure(ctx context.Context, err error) (*ImportStats, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	bundle := r.bundle
	if fresh(bundle) {
		stored, derr := r.s.storedDraft(ctx, r.slug, bundle)
		if errors.Is(derr, ErrNoBundle) {
			return r.st, err // nothing was stored, and nothing is to record
		}
		if derr != nil {
			return r.st, errors.Join(err, derr)
		}
		bundle = stored
	}
	if !r.isChange() {
		return r.st, err
	}
	detail, derr := r.st.row(false)
	if derr != nil {
		return r.st, errors.Join(err, fmt.Errorf("bundle.import: %w", derr))
	}
	if aerr := r.repo.Audit(ctx, "", r.actor, store.ActionBundleImport, bundle.ID, r.root, detail); aerr != nil {
		return r.st, errors.Join(err, fmt.Errorf("bundle.import: the row of the failed run was not written: %w", aerr))
	}
	r.s.logger.Warn("capsa: import failed; what it stored stands — import again to finish", "action", store.ActionBundleImport, "bundle", r.slug,
		"changed", r.st.changed(), "error", shortErr(err))
	return r.st, err
}

// importLeftAlone warns of the tasks the import did not touch, by path
// alone. A lease that ran out between the read and the write is counted and not named.
func (s *Service) importLeftAlone(slug string, st *ImportStats, left []string) {
	if st.ClaimedLeft == 0 {
		return
	}
	s.logger.Warn("capsa: import left claimed tasks alone; import again once they are free",
		"bundle", slug, "count", st.ClaimedLeft, "paths", slices.Sorted(slices.Values(left)))
}

// importKeptNative warns, by path alone, of the concepts the directory no longer holds and the prune left:
// another way wrote their newest version, so they are not the import's to take back. A line names at most
// pruneNamed paths.
func (s *Service) importKeptNative(slug string, count int, paths []string) {
	if count == 0 {
		return
	}
	s.logger.Warn("capsa: import kept concepts the prune may not take: their newest version was not written by an import; delete them in capsa, or bring their files back",
		"bundle", slug, "count", count, "paths", namedPaths(paths))
}

// importNotTaken warns, by path alone, of the files the import left alone, of those it took with no base
// on record, and of those Yes took over what capsa held. A line names at most pruneNamed paths.
func (s *Service) importNotTaken(slug string, st *ImportStats, conflicts, noBase, over []string) {
	if st.Conflicts > 0 {
		s.logger.Warn("capsa: import left files alone: capsa changed them since its last import — bring a file to what capsa holds, or import with --yes to take the files",
			"bundle", slug, "count", st.Conflicts, "paths", namedPaths(conflicts))
	}
	if st.TakenUnknownBase > 0 {
		s.logger.Warn("capsa: import took files whose stored concept has no version on record",
			"bundle", slug, "count", st.TakenUnknownBase, "paths", namedPaths(noBase))
	}
	if st.TakenConflicts > 0 {
		s.logger.Warn("capsa: import took files over what capsa changed since its last import",
			"bundle", slug, "count", st.TakenConflicts, "paths", namedPaths(over))
	}
}

// namedPaths is the first paths a line names, in path order: identifiers, at most pruneNamed.
func namedPaths(paths []string) []string {
	sorted := slices.Sorted(slices.Values(paths))
	return sorted[:min(pruneNamed, len(sorted))]
}
