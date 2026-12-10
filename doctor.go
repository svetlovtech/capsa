package capsa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
)

// Status is the outcome of one check of the doctor's report.
type Status string

const (
	// StatusOK: the check found what capsa needs.
	StatusOK Status = "ok"
	// StatusWarn: the server can be used, and the check says what to run.
	StatusWarn Status = "warn"
	// StatusFailed: a process of capsa cannot start against this server.
	StatusFailed Status = "failed"
)

// Check is one line of the doctor's report: its name, status, what it found and the fix.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Report is what `capsa doctor` answers. Ready is true when no check failed;
// IndexesBuilt names the indexes this run created, which the server cannot list.
type Report struct {
	URL          string   `json:"url"`
	Mode         string   `json:"mode,omitempty"`
	Storage      string   `json:"storage,omitempty"`
	IndexesBuilt []string `json:"indexes_built"`
	Checks       []Check  `json:"checks"`
	Ready        bool     `json:"ready"`
}

// doctorReachFix is said when the server does not answer.
const doctorReachFix = "check CAPSA_HELIX_URL and that the HelixDB server runs"

// Doctor examines the HelixDB server the way every process of capsa uses it and
// builds a missing index as at every start: fix is accepted and adds nothing.
// The error is only for a report that could not be made; a server that does not answer is a failed check.
func Doctor(ctx context.Context, client *helixdb.Client, dim uint, fix bool, logger *slog.Logger, opts ...DoctorOption) (*Report, error) {
	if logger == nil {
		logger = slog.Default()
	}
	var cfg doctorConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	r := &Report{Checks: []Check{}, IndexesBuilt: []string{}}
	if client != nil {
		// Masked: the address may carry a password, and the report is printed and logged.
		r.URL = maskURL(client.URL())
		r.checkTransport(client.URL())
	}
	if fix {
		logger.Debug("capsa: doctor --fix: nothing to fix by hand — a missing index is built as at every start")
	}
	h, reached := r.checkServer(ctx, client)
	if !reached {
		return r, nil
	}
	r.checkMode(h)
	agree, err := r.checkIndexes(ctx, client, dim)
	if err != nil {
		return nil, err
	}
	if err := r.checkUsers(ctx, client); err != nil {
		return nil, err
	}
	r.checkVectors(ctx, client, dim, cfg.identity, agree)
	checks, read := r.checkDiagnostics(ctx, client, dim)
	if !read {
		return r, nil
	}
	r.storageChecks(checks)
	r.setReady()
	return r, nil
}

// checkServer: a server that does not answer fails the check and ends the report there.
func (r *Report) checkServer(ctx context.Context, client *helixdb.Client) (*helixdb.Health, bool) {
	h, err := client.Reach(ctx)
	if err != nil {
		r.add("server", StatusFailed, "the server did not answer: "+reachReason(err), doctorReachFix)
		return nil, false
	}
	if !h.Ready || h.Storage != "open" {
		state := h.Storage
		if state == "" {
			state = "unknown"
		}
		r.add("server", StatusFailed, fmt.Sprintf("the server answers but is not ready: ready=%t, storage=%s", h.Ready, state),
			"wait for the server to open its storage, or read its /v2/diagnostics")
		return nil, false
	}
	r.Mode, r.Storage = h.Mode, h.Storage
	r.add("server", StatusOK, "reached and ready", "")
	return h, true
}

// checkMode: capsa writes, so a reader refuses it.
func (r *Report) checkMode(h *helixdb.Health) {
	if h.Mode != "writer" {
		r.add("mode", StatusFailed, fmt.Sprintf("the server is a %q: capsa writes, and needs the writer", h.Mode), "point CAPSA_HELIX_URL at the writer")
		return
	}
	r.add("mode", StatusOK, "writer", "")
}

// checkIndexes has every index of the graph built, as every process builds them
// at its start. The bool says whether the indexes agree with the configuration:
// the vectors are counted only while they do.
func (r *Report) checkIndexes(ctx context.Context, client *helixdb.Client, dim uint) (bool, error) {
	built, err := client.Ensure(ctx, dim)
	if built != nil {
		r.IndexesBuilt = built
	}
	var conflict *helixdb.DefinitionConflictError
	var build *helixdb.IndexBuildError
	switch {
	case err == nil:
		r.add("indexes", StatusOK, fmt.Sprintf("%d of the graph's %d indexes built this run, the rest already there", len(built), len(helixdb.Indexes(dim))), "")
	case errors.As(err, &conflict):
		r.add("indexes", StatusFailed, err.Error(), "set CAPSA_EMBEDDINGS_MODEL and CAPSA_EMBEDDINGS_DIM to the model and the width the graph was built with — the detail names them — or start again on a fresh graph and `capsa import`; a dropped index is a person's decision, and what it indexed is made again")
	case errors.As(err, &build):
		r.add("indexes", StatusFailed, err.Error(), "read the server's /v2/diagnostics for the blocked build")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false, fmt.Errorf("doctor: %w", err)
	default:
		r.add("indexes", StatusFailed, "an index could not be built: "+helixdb.CodeOf(err), doctorReachFix)
	}
	return err == nil, nil
}

// checkUsers is the console's login count: no user is a warning, not a failure,
// since agents reach capsa over /mcp with bearer tokens all the same.
func (r *Report) checkUsers(ctx context.Context, client *helixdb.Client) error {
	users, err := store.New(client).ListUsers(ctx)
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("doctor: %w", err)
	case err != nil:
		r.add("users", StatusWarn, "the users could not be counted: "+helixdb.CodeOf(err), "")
	case len(users) == 0:
		r.add("users", StatusWarn, "no user: nobody can sign in to the console", "capsa user add --login NAME")
	default:
		r.add("users", StatusOK, fmt.Sprintf("%d users", len(users)), "")
	}
	return nil
}

// checkVectors is the `vectors` check, asked when an option gave it an identity.
// While the indexes disagree with the configuration the stored vectors are not counted.
func (r *Report) checkVectors(ctx context.Context, client *helixdb.Client, dim uint, identity string, agree bool) {
	if identity == "" {
		return
	}
	if !agree {
		r.add("vectors", StatusWarn, "the stored vectors are not counted while the indexes disagree with the configuration", "none until the indexes check is met: its fix is the way out")
		return
	}
	r.vectors(ctx, client, dim, identity)
}

// checkDiagnostics reads the server's own checks and repeats each failure and
// each warning here. The bool is false when they could not be read: a warning.
// dim says which indexes of the contract are the server's.
func (r *Report) checkDiagnostics(ctx context.Context, client *helixdb.Client, dim uint) ([]helixdb.Check, bool) {
	checks, err := client.Diagnostics(ctx)
	if err != nil {
		r.add("diagnostics", StatusWarn, "the server's own checks could not be read: "+helixdb.CodeOf(err), "")
		return nil, false
	}
	for _, c := range checks {
		switch c.ID {
		case "storage.durability", "storage.data_device":
			continue
		case checkUnboundedScans:
			r.unboundedScans(&c)
			continue
		case checkMissingIndexes:
			r.missingIndexes(&c, dim)
			continue
		}
		switch c.Status {
		case "fail":
			r.add(c.ID, StatusFailed, c.Summary, c.Fix)
		case "warn":
			r.add(c.ID, StatusWarn, c.Summary, c.Fix)
		}
	}
	return checks, true
}

// checkUnboundedScans is the engine's own check of the reads that take a whole label.
const checkUnboundedScans = "queries.unbounded_scans"

// unboundedScans is the doctor's reading of `queries.unbounded_scans`, said in
// capsa's words: a line of a label on the list of capsa's whole-label reads is
// `ok`, any other is a `warn` that keeps the engine's lines.
func (r *Report) unboundedScans(c *helixdb.Check) {
	switch c.Status {
	case "fail":
		r.add(checkUnboundedScans, StatusFailed, c.Summary, c.Fix)
	case "pass":
		said := c.Detail
		if said == "" {
			said = c.Summary
		}
		r.add(checkUnboundedScans, StatusOK, said, "")
	case "warn":
		r.unboundedWarned(c)
	}
}

// unboundedWarned reads a `warn` of the engine line by line: capsa's own with its reason, any other as written.
func (r *Report) unboundedWarned(c *helixdb.Check) {
	reads := store.WholeLabelReads()
	var own, lines []string
	for _, scan := range store.UnboundedScans(c.Detail) {
		reason, listed := reasonOf(reads, scan.Label)
		if !listed {
			lines = append(lines, scan.Line)
			continue
		}
		own = append(own, scan.Line+" — "+reason)
		lines = append(lines, scan.Line+" (capsa's own)")
	}
	if len(own) == len(lines) && len(lines) > 0 {
		r.add(checkUnboundedScans, StatusOK, fmt.Sprintf("%d of the server's query shapes read a whole label, and each is a read of capsa's own: %s. Nothing is to be run.", len(lines), strings.Join(own, "; ")), "")
		return
	}
	r.add(checkUnboundedScans, StatusWarn, c.Summary+" — "+strings.Join(lines, "; "), c.Fix)
}

// checkMissingIndexes is the engine's own check of the reads that filter on a property no index serves.
const checkMissingIndexes = "queries.missing_indexes"

// missingIndexes is the doctor's reading of `queries.missing_indexes`. A line
// whose label and property the contract indexes is said with the contract's
// name for it; any other is repeated as the engine wrote it, nothing to run.
func (r *Report) missingIndexes(c *helixdb.Check, dim uint) {
	switch c.Status {
	case "fail":
		r.add(checkMissingIndexes, StatusFailed, c.Summary, c.Fix)
	case "pass":
		said := c.Detail
		if said == "" {
			said = c.Summary
		}
		r.add(checkMissingIndexes, StatusOK, said, "")
	default:
		r.missingWarned(c, dim)
	}
}

// missingWarned reads a `warn` of the engine line by line, the way out named when one is.
func (r *Report) missingWarned(c *helixdb.Check, dim uint) {
	contract := helixdb.Indexes(dim)
	var lines []string
	named := 0
	for _, m := range store.MissingIndexes(c.Detail) {
		ix, in := indexServing(contract, m.Label, m.Property)
		switch {
		case !in:
			lines = append(lines, m.Line+" (not in the contract: nothing to run)")
		case slices.Contains(r.IndexesBuilt, ix.Name):
			named++
			lines = append(lines, m.Line+" (in the contract as "+ix.Name+": built this run)")
		default:
			named++
			lines = append(lines, m.Line+" (in the contract as "+ix.Name+")")
		}
	}
	fix := ""
	if named > 0 {
		fix = "a missing index of the contract is built at the next start of a process, or by capsa doctor --fix at once; a line stays until its read runs under the index"
	}
	r.add(checkMissingIndexes, StatusWarn, c.Summary+" — "+strings.Join(lines, "; "), fix)
}

// indexServing is the index of the contract built over the label's property, not
// its unique one while another serves the property too. in is false when none is.
func indexServing(contract []helixdb.Index, label, property string) (ix helixdb.Index, in bool) {
	if label == "" {
		return helixdb.Index{}, false
	}
	for _, candidate := range contract {
		if candidate.Label() != label || candidate.Property() != property {
			continue
		}
		if !candidate.Unique() {
			return candidate, true
		}
		ix, in = candidate, true
	}
	return ix, in
}

// reasonOf is the reason a label stands on the list of capsa's whole-label reads; own is false when it is not there.
func reasonOf(reads []store.WholeLabelRead, label string) (reason string, own bool) {
	if label == "" {
		return "", false
	}
	for _, read := range reads {
		if read.Label == label {
			return read.Reason, true
		}
	}
	return "", false
}

// setReady: the report is ready when no check failed.
func (r *Report) setReady() {
	r.Ready = true
	for _, c := range r.Checks {
		if c.Status == StatusFailed {
			r.Ready = false
		}
	}
}

// checkTransport only inspects the configured address: a URL can contain credentials.
func (r *Report) checkTransport(rawURL string) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return // the client's URL validator reports invalid configuration
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	addr, err := netip.ParseAddr(host)
	if u.Scheme == "https" {
		r.add("transport", StatusOK, "HTTPS configured for HelixDB", "")
		return
	}
	if err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() {
			r.add("transport", StatusOK, "HTTP to a loopback or private IP address", "")
			return
		}
	} else if !strings.Contains(host, ".") {
		r.add("transport", StatusOK, "HTTP to a single-label service name", "")
		return
	}
	r.add("transport", StatusWarn, "plain HTTP to a potentially public HelixDB address",
		"put HelixDB behind an authenticating TLS proxy and set CAPSA_HELIX_URL to its https:// address")
}

// DoctorOption changes what the doctor examines.
type DoctorOption func(*doctorConfig)

// doctorConfig is what the options set.
type doctorConfig struct {
	// identity is what a vector of the configured model, recipe and width is recorded with; "": no vectors check.
	identity string
	// width is the width the index of the vector search is built at; 0: no provider, no index and no check.
	width uint
}

// WithVectorIdentity adds the `vectors` check: the chunks whose stored vector
// the configured identity did not make are counted, and a warning names `capsa index`.
func WithVectorIdentity(identity string) DoctorOption {
	return func(c *doctorConfig) { c.identity = identity }
}

// WithVectorWidth adds the `index` check of the store on PostgreSQL: the index of the vector search is built
// at the width given, as at every start, and the check says whether it stands.
func WithVectorWidth(width uint) DoctorOption {
	return func(c *doctorConfig) { c.width = width }
}

// vectors is the `vectors` check: a warning, never a failure; the old vectors are not ranked meanwhile.
func (r *Report) vectors(ctx context.Context, client *helixdb.Client, dim uint, identity string) {
	n, err := store.NewDim(client, dim).CountStaleEmbeddings(ctx, "", identity)
	const op = "vectors"
	switch {
	case err != nil:
		r.add(op, StatusWarn, "the stored vectors could not be counted: "+helixdb.CodeOf(err), "")
	case n > 0:
		r.add(op, StatusWarn, fmt.Sprintf("%d chunks carry a vector that is not the configured model's, recipe's or width's, or that was made before the model was recorded: not ranked, or ranked without a record", n),
			"run capsa index: it makes every waiting vector again")
	default:
		r.add(op, StatusOK, "every stored vector is the configured model's, recipe's and width's", "")
	}
}

// storageChecks says the two checks of the server's storage in capsa's words: a
// store in memory loses every write at the stop, a warning for a throwaway server.
func (r *Report) storageChecks(checks []helixdb.Check) {
	for _, c := range checks {
		switch c.ID {
		case "storage.durability":
			if c.Status != "pass" {
				r.add("storage", StatusWarn, "the server keeps every write in memory only: all of it is lost when the server stops", "give the server HELIX_DATA_DIR, a volume, to keep its data")
			} else {
				r.add("storage", StatusOK, c.Summary, "")
			}
		case "storage.data_device":
			if c.Status != "pass" {
				r.add(c.ID, StatusWarn, c.Summary, c.Fix)
			}
		}
	}
}

func (r *Report) add(name string, status Status, detail, fix string) {
	r.Checks = append(r.Checks, Check{Name: name, Status: status, Detail: strings.TrimSpace(detail), Fix: strings.TrimSpace(fix)})
}

// reachReason is the first line of the client's error: its text names the path
// and the status. No secret reaches the line.
func reachReason(err error) string {
	if reason := firstLine(err.Error()); reason != "" {
		return reason
	}
	return helixdb.CodeOf(err)
}

func firstLine(s string) string {
	if line, _, found := strings.Cut(s, "\n"); found {
		return line
	}
	return s
}
