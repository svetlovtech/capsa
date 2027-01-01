package capsa

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"runtime/debug"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/worker"
)

// The bounds of the worker's passes: how long one runs, at most, under a context of its own. Without one a call
// that waits on a lock, or on a database that does not answer, holds the whole worker — the janitor of the leases
// with it, at every tick that follows.
const (
	// deliveryBound bounds the webhooks' delivery. A post is the client's own ten seconds, and a post the bound
	// cuts is not recorded — the record would be written under the context that ended — so the next pass posts
	// the change again: the delivery is at least once, as a crash between a post and its record makes it.
	deliveryBound = time.Minute
	// passBound bounds a statement and a page: a fold, a retention, a janitor's one statement, the words of a
	// page of chunks. A cut leaves the rest to the next pass, as a failure does.
	passBound = time.Minute
	// startBound bounds the start's relink over every bundle: the next start tries again what a cut leaves.
	startBound = 10 * time.Minute
	// indexBound bounds the indexing with the near page at its end: four batches of the embedder, each three
	// attempts of its setting's thirty seconds, then a page of near edges. A cut leaves the chunks pending, as
	// a provider's outage does.
	indexBound = 10 * time.Minute
	// warmBound bounds the warm-up of the queries' vectors: the file's lines in the client's batches, four at
	// the most, each three attempts of the setting's thirty seconds. A cut leaves the file unwarmed: its hash
	// is noted when the call stood, so the next tick asks again.
	warmBound = 10 * time.Minute

	// queryLogPruneInterval is how often the worker runs its hour's passes — the retentions, the purge and the
	// record of the weeks: on the first pass, then not more than once an hour. A delete's page costs more than a
	// read's, and once a log is kept there is little to delete.
	queryLogPruneInterval = worker.Interval
)

// workerStamps are when the worker's hour's passes last ran: one field a pass. The worker's goroutine alone
// touches them, and they live as long as the process.
type workerStamps struct {
	queryLog, journal, versions, trash, readsWeek, files time.Time
}

// workerPass is one pass of the worker's list — the leaf's row (internal/worker), under the root's own
// Name: the type stood here and moved, and the root reads its exported fields.
type workerPass = worker.Pass

// Pass is the seam's row as a plugin brings it: the leaf's, under the name the root declared before —
// the moved name's alias.
type pass = worker.Pass

// withoutOff leaves out of a list the passes whose plugin is off: on answers for a plugin's id. Asked once, where
// the list of a tick is built — never by a pass under its own context.
func withoutOff(all []workerPass, on func(id string) bool) []workerPass {
	return slices.DeleteFunc(slices.Clone(all), func(p workerPass) bool { return p.Plugin != "" && !on(p.Plugin) })
}

// workerPasses is the list of a tick: every pass in the order the worker runs it, less those whose plugin is off.
func (s *server) workerPasses(first bool) []workerPass {
	return withoutOff(s.allPasses(first), s.svc.PluginOn)
}

// allPasses is every pass in the order the worker runs it — the janitors' block first, the plugin's row of the
// lease janitor before every core row, so a pass that hangs holds no janitor; the start's passes at the first
// tick alone; the indexing last, with a provider alone, the near page at its end. The plugin's rows stand at
// the place their constructor said and carry their plugin, set here from the registry's entry: the registry
// decides at every tick whether they run.
func (s *server) allPasses(first bool) []workerPass {
	// The registered extensions' rows, in the registry's order — the registry asked once — split by their
	// place. Each carries its plugin, set here from the entry; the list of a tick leaves out the rows whose
	// plugin is off.
	var head, start, tail []workerPass
	for _, e := range plugin.All {
		p, ok := e.Ext.(worker.Passes)
		if !ok {
			continue
		}
		for _, row := range p.Passes(s) {
			row.Plugin = e.ID
			switch row.Place {
			case worker.Head:
				head = append(head, row)
			case worker.Start:
				start = append(start, row)
			default:
				tail = append(tail, row)
			}
		}
	}
	hour := &s.stamps
	list := []workerPass{
		{Name: "expire-sessions", Bound: passBound, Run: s.expireSessions},
		{Name: "deliver-webhooks", Bound: deliveryBound, Run: s.deliverWebhooks},
		// The connections' page and its writes: a cut leaves the rest to the next pass, which reads the page
		// again — the cursor is moved by a page that stood whole.
		{Name: "sync-connections", Bound: passBound, Run: s.syncConnections},
		// The idle stores of the bases are closed under no context: a store nobody holds is the process's own to
		// close. Its bound is the walk's alone.
		{Name: "close-idle-base-stores", Bound: passBound, Run: s.closeIdleBaseStores},
		{Name: "fold-query-log", Bound: passBound, Run: s.foldQueryLog},
		s.retention(workerPass{Name: "prune-query-log", Stamp: &hour.queryLog, Bound: passBound},
			func(c *Config) bool { return c.QueryLogRetentionDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				n, err := s.svc.PruneQueryLog(ctx, now.Add(-time.Duration(s.cfg.QueryLogRetentionDays)*24*time.Hour))
				if err != nil {
					s.failure(ctx, "capsa: pruning the query log", err)
					return false
				}
				if n > 0 {
					s.logger.Info("capsa: query log rows pruned", "count", n)
				}
				return false
			}),
		// The ledger's fold stands before the journal's retention: a row is deleted only once a fold has counted it.
		{Name: "fold-journal", Bound: passBound, Run: s.foldJournal},
		s.retention(workerPass{Name: "prune-journal", Stamp: &hour.journal, Bound: passBound},
			func(c *Config) bool { return c.JournalRetentionDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				n, more, err := s.svc.PruneJournal(ctx, now.Add(-time.Duration(s.cfg.JournalRetentionDays)*24*time.Hour))
				if err != nil {
					s.failure(ctx, "capsa: pruning the journal", err)
					return false
				}
				if n > 0 {
					s.logger.Info("capsa: journal rows pruned", "count", n)
				}
				return more // expired rows still stand: the next pass of the worker goes on
			}),
		s.retention(workerPass{Name: "prune-versions", Stamp: &hour.versions, Bound: passBound},
			func(c *Config) bool { return c.VersionsKeep > 0 },
			func(ctx context.Context, _ time.Time) bool {
				gone, more, err := s.svc.PruneVersions(ctx, s.cfg.VersionsKeep)
				if err != nil {
					s.failure(ctx, "capsa: pruning the versions", err)
					return false
				}
				for _, g := range gone {
					base := g.Slug
					if base == "" {
						base = "home" // the home's database, where many bases stand: the count is the database's
					}
					s.logger.Info("capsa: versions pruned", "count", g.Count, "base", base)
				}
				return more // versions still stand to go: the next pass of the worker goes on
			}),
		s.retention(workerPass{Name: "purge-trash", Stamp: &hour.trash, Bound: passBound},
			func(c *Config) bool { return c.TrashDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				gone, more, err := s.svc.PurgeTrash(ctx, now.Add(-time.Duration(s.cfg.TrashDays)*24*time.Hour))
				if err != nil {
					s.failure(ctx, "capsa: purging the trash", err)
					return false
				}
				for _, g := range gone {
					base := g.Slug
					if base == "" {
						base = "home" // the home's database, where many bases stand: the count is the database's
					}
					s.logger.Info("capsa: concepts purged", "count", g.Purged, "held", g.Held, "base", base)
				}
				return more // concepts older than the bound still stand: the next pass of the worker goes on
			}),
		// The record of the weeks reads no setting: asked at the start and not more often than once an hour.
		s.retention(workerPass{Name: "prune-reads-weekly", Stamp: &hour.readsWeek, Bound: passBound},
			nil,
			func(ctx context.Context, now time.Time) bool {
				out, err := s.svc.ReadsWeeklyPass(ctx, now)
				if err != nil {
					s.failure(ctx, "capsa: pruning the record of the weeks", err)
					return false
				}
				for _, d := range out.Databases {
					base := d.Database
					if base == "" {
						base = "home" // the home's database, where many bases stand: the count is the database's
					}
					s.logger.Info("capsa: weeks of reads pruned", "week", out.Week.Format("2006-01-02"), "pruned", d.Pruned, "base", base)
				}
				return false
			}),
		// The file store's sweep reads no setting: asked at the start and not more often than once an hour. A door
		// takes the bytes it freed at once when the blob is old enough; the sweep takes what a door left — a young
		// blob, a store that refused — and what no door named.
		s.retention(workerPass{Name: "sweep-files", Stamp: &hour.files, Bound: passBound},
			nil,
			func(ctx context.Context, _ time.Time) bool {
				n, err := s.svc.SweepFiles(ctx)
				if err != nil {
					s.failure(ctx, "capsa: sweeping the file store", err)
					return false
				}
				if n > 0 {
					s.logger.Info("capsa: files' bytes taken by the sweep", "count", n)
				}
				return false
			}),
		{Name: "reload-plugins", Bound: passBound, Run: s.reloadPlugins},
	}
	// The plugins' rows of the janitors' block, before every core row.
	list = append(head, list...)
	if first {
		// Once a run, over every bundle: the next start tries again what a cut or a failure leaves.
		list = append(list, workerPass{Name: "relink-at-start", Bound: startBound, Run: s.relinkOnce})
		// The plugins' rows of the start's block, between the relink and the notice.
		list = append(list, start...)
		list = append(list, workerPass{Name: "note-no-user", Bound: passBound, Run: s.noteNoUser})
	}
	list = append(list,
		workerPass{Name: "make-normalised-words", Bound: passBound, Run: s.normOnce},
		workerPass{Name: "move-blobs", Bound: passBound, Run: s.blobsOnce})
	if s.warmQueriesOn() {
		list = append(list, workerPass{Name: "warm-queries", Bound: warmBound, Run: s.warmOnce})
	}
	if s.embed != nil {
		list = append(list, workerPass{Name: "index", Bound: indexBound, Run: s.indexOnce})
	}
	// The plugins' rows of no place, in the registry's order, after the core's.
	return append(list, tail...)
}

// retention is the one shape of the hour's passes — the query log's, the journal's and the versions' retentions,
// the trash's purge and the record of the weeks — each under its own setting and its own stamp. A pass runs
// while its setting names it (on is nil when none does); it stamps its start and calls the service; and a call
// that answers more clears the stamp, so the worker's next pass goes on and the hour's wait begins once nothing
// stands. A failure is the call's own line (failure) and leaves the stamp where it is.
func (s *server) retention(row workerPass, on func(*Config) bool, call func(ctx context.Context, now time.Time) bool) workerPass {
	row.Run = func(ctx context.Context) error {
		if on != nil && !on(s.cfg) {
			return nil
		}
		now := time.Now()
		*row.Stamp = now
		if call(ctx, now) {
			*row.Stamp = time.Time{}
		}
		return stopped(ctx)
	}
	return row
}

// failure is a pass's failure: one line, unless the pass's context ended — the worker's own end or the bound's,
// which the walk names.
func (s *server) failure(ctx context.Context, warn string, err error) {
	if !silenced(ctx, err) {
		s.logger.Warn(warn, "error", err)
	}
}

// RunWorker does the server's periodic work every IndexInterval until ctx is
// done: the janitors always — the lease one only while the tasks plugin is on
// —, the webhooks' delivery, the plugins' rows read again, the normalised words of the chunks that
// wait for them, the blobs' bytes to the file store, the vectors of the queries the warm-up file names
// when CAPSA_WARM_QUERIES_FILE names one and a provider is there, the pending chunks and the near edges
// when there is a provider, the fold and the retentions — the query log's, the journal's, the versions' when a setting names
// how many are kept — the trash's purge when CAPSA_TRASH_DAYS names its days, and the record of the
// weeks when a week has closed. The first pass runs at start, so a restart releases what ran out
// while the server was down. A pass that panics ends its tick alone: tick recovers it, names it once
// and the loop goes on to the next. A tick that panicked did not complete, and the loop advances the
// start only after a completed tick — the start's rows run again at the next tick, as a restart would.
// The
// release check runs beside it on a schedule of its own — a minute after the
// start, then once a day — in a goroutine that ends with the same ctx.
func (s *server) RunWorker(ctx context.Context) error {
	go s.checker.Run(ctx)
	// A hand-built Config may leave the interval at zero: then the start pass is the only one.
	var ticks <-chan time.Time
	if s.cfg.IndexInterval > 0 {
		ticker := time.NewTicker(s.cfg.IndexInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for first := true; ; {
		if s.tick(ctx, first) {
			first = false
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
		}
	}
}

// tick is one pass of the worker: the list of the tick built — the registry asked there, once — and walked in
// its order. A pass that runs out holds itself alone: the next one runs, and the janitor at the next tick. A panic
// is caught here, at the tick's boundary: the tick ends where it stood — the rows after the one that panicked
// wait for the next tick, as after a pass — one record names it, and the loop goes on to its wait. The tick
// answers whether it completed: a tick that panicked answers no, so the start's rows — the first tick's alone —
// run again at the next tick, as a restart would run them (the list's own words: a later start tries again what
// a failure leaves). The record
// carries the type of the value and the stack's frames, never the value's text: a panic value can carry a
// literal of the store or of a request. The janitors are rows of the list, so the recover is theirs too; the
// release check runs on a goroutine of its own and keeps its own path.
func (s *server) tick(ctx context.Context, first bool) (done bool) {
	at := "the list" // where the tick stands: its list's build, then the pass the walk is on
	defer func() {
		if v := recover(); v != nil {
			s.logger.Error("capsa: a pass of the worker panicked; the tick ended there and the loop goes on",
				"first", first, "pass", at, "type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
			return // done stays false: the tick did not complete
		}
	}()
	for _, p := range s.workerPasses(first) {
		at = p.Name
		s.runPass(ctx, p)
	}
	return true
}

// runPass runs one pass of the list when its cadence says so, under a context that ends at its bound. A pass
// that runs out is named once, identifiers alone, and the walk goes on.
func (s *server) runPass(ctx context.Context, p workerPass) {
	if !p.Due(time.Now()) {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, p.Bound)
	defer cancel()
	err := p.Run(pctx)
	if err == nil || ctx.Err() != nil || !ended(pctx, err) {
		return
	}
	s.logger.Warn("capsa: a pass of the worker ran out of its bound; the loop goes on", "pass", p.Name, "bound", p.Bound, "error", err)
}

// ended says whether a pass's error is its bound's end: the context the walk gave it ran out of time. A timeout
// of the pass's own — the embedder's — is its failure while its context lives.
func ended(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// stopped answers what a pass ends with: its context's error, wrapped, when the context ended it — the worker's
// own end or the bound's — and nil while the context lives, a failure of the pass's own being its own line. The
// walk reads one thing in it: the bound's end.
func stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the pass's context ended: %w", err)
	}
	return nil
}

// silenced says whether a pass's failure is said elsewhere, so the pass says nothing: the worker's own end, which
// is no failure, or the bound's end, which the walk names once, by the pass's name.
func silenced(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) || ended(ctx, err)
}

// The door is its own needs: a plugin's rows are built and run with the server that joins them (internal/worker).
var _ worker.Door = (*server)(nil)

func (s *server) Service() *service.Service { return s.svc }

func (s *server) Log() *slog.Logger { return s.logger }

func (s *server) Failed(ctx context.Context, warn string, err error) { s.failure(ctx, warn, err) }

func (s *server) Stopped(ctx context.Context) error { return stopped(ctx) }

func (s *server) Silenced(ctx context.Context, err error) bool { return silenced(ctx, err) }

// expireSessions is one pass of the session janitor; it needs no provider.
func (s *server) expireSessions(ctx context.Context) error {
	n, err := s.svc.Console().ExpireSessions(ctx)
	if err != nil {
		s.failure(ctx, "capsa: expiring sessions", err)
		return stopped(ctx)
	}
	if n > 0 {
		s.logger.Info("capsa: sessions removed whose end passed", "count", n)
	}
	return nil
}

// deliverWebhooks is one pass of the webhooks' delivery: the changes after each token's cursor are posted to
// the webhook it names, signed, identifiers alone. It needs no provider — a janitor's place — and a write
// waits for none of it: the pass reads the feed behind the cursor the token keeps. A failure is one line of
// counts and the token's name, and the next pass comes again under the backoff.
func (s *server) deliverWebhooks(ctx context.Context) error {
	st, err := s.svc.WebhookPass(ctx)
	if err != nil {
		s.failure(ctx, "capsa: the webhooks' pass", err)
		return stopped(ctx)
	}
	if st.Posted > 0 || st.Failed > 0 {
		s.logger.Info("capsa: webhooks delivered", "tokens", st.Tokens, "posted", st.Posted, "failed", st.Failed, "given_up", st.GivenUp)
	}
	return nil
}

// syncConnections is one pass of the connections: the connections due — active, their next pass at or before
// now — read one page of changes each behind the cursor they keep and write them as the assets' rows, in every
// database. The bytes are never fetched here — an agent's ask does. A provider's refusal is the connection's
// own backoff, counted; an error of the store is one line, and the next pass reads the page again.
func (s *server) syncConnections(ctx context.Context) error {
	st, err := s.svc.ConnectionPass(ctx)
	if err != nil {
		s.failure(ctx, "capsa: the connections' pass", err)
		return stopped(ctx)
	}
	if st.Changes > 0 || st.Failed > 0 || st.Refused > 0 || st.Skipped > 0 {
		s.logger.Info("capsa: connections synced", "connections", st.Connections, "changes", st.Changes, "created", st.Created,
			"updated", st.Updated, "gone", st.Gone, "failed", st.Failed, "refused", st.Refused, "skipped", st.Skipped)
	}
	return nil
}

// closeIdleBaseStores closes the stores of the bases nobody has held for a while.
func (s *server) closeIdleBaseStores(context.Context) error {
	s.svc.CloseIdleBaseStores()
	return nil
}

// reloadPlugins reads the plugins' rows again, once a tick: another process's
// word. A failed read is the service's one line, and every plugin stands in its
// default until the next ask.
func (s *server) reloadPlugins(ctx context.Context) error {
	if ctx.Err() != nil {
		return stopped(ctx)
	}
	_ = s.svc.ReloadPlugins(ctx) // its one line is the service's
	return nil
}

// foldQueryLog is one pass of the query log's fold: a page of rows goes into
// the statistics' counters, whatever the retention. A failure is one line and
// never stops the worker: the next pass folds.
func (s *server) foldQueryLog(ctx context.Context) error {
	n, err := s.svc.FoldQueryLog(ctx, store.QueryLogFoldPage)
	if err != nil {
		s.failure(ctx, "capsa: folding the query log", err)
		return stopped(ctx)
	}
	if n > 0 {
		s.logger.Info("capsa: query log rows folded", "count", n)
	}
	return nil
}

// foldJournal is one pass of the ledger's fold: pages of the journal's rows go
// into the ledger of the answers' bytes while a page comes back full, at most
// ten — whatever the retention. A failure is one line and never stops the
// worker: the next pass folds, and the retention leaves the unfolded rows.
func (s *server) foldJournal(ctx context.Context) error {
	folded := 0
	for range journalFoldPages {
		n, err := s.svc.FoldJournal(ctx, store.JournalFoldPage)
		if err != nil {
			s.failure(ctx, "capsa: folding the journal", err)
			return stopped(ctx)
		}
		folded += n
		if n < store.JournalFoldPage {
			break
		}
	}
	if folded > 0 {
		s.logger.Info("capsa: journal rows folded", "count", folded)
	}
	return nil
}

// journalFoldPages bounds one pass of the ledger's fold: pages of store.JournalFoldPage rows, at most this many.
const journalFoldPages = 10

// relinkOnce is the relink pass at start, for a write that stopped between its
// two steps. Once a run, never on a timer: a write keeps the links current. A
// failure is logged and left for the next start.
func (s *server) relinkOnce(ctx context.Context) error {
	bundles, edges, err := s.svc.RelinkAll(ctx)
	switch {
	case silenced(ctx, err):
	case err != nil:
		s.logger.Warn("capsa: relinking at start; the next start tries again", "error", err, "bundles", bundles, "edges", edges)
	case edges > 0:
		s.logger.Info("capsa: relinked at start", "bundles", bundles, "edges", edges)
	}
	return stopped(ctx)
}

// noteNoUser says at start, once, when nobody can sign in to the console. A
// store that fails here says nothing: the doctor names it.
func (s *server) noteNoUser(ctx context.Context) error {
	users, err := s.svc.Console().ListUsers(ctx)
	if err != nil {
		return stopped(ctx)
	}
	if len(users) > 0 {
		return nil
	}
	s.logger.Warn("capsa: no user can sign in to the console; make the first with `capsa user add --login NAME`")
	return nil
}

// normOnce makes the normalised words of the chunks that wait for them — written while CAPSA_FTS_NORM was off —
// page by awaited page. With the setting off nothing is sent. A failure is one line and is left to the next tick:
// meanwhile the word search finds those chunks through their text.
func (s *server) normOnce(ctx context.Context) error {
	n, err := s.svc.NormalisedWordsPass(ctx, 256)
	switch {
	case silenced(ctx, err):
	case err != nil:
		s.logger.Warn("capsa: making the chunks' normalised words", "error", err)
	case n > 0:
		s.logger.Info("capsa: normalised words made", "count", n)
	}
	return stopped(ctx)
}

// blobsOnce moves the bytes of the blobs that still carry them in the column to the file store, page by awaited
// page, in every database. With no file store set nothing moves. A failure is one line and is left to the next
// tick; a row the store refuses stands as it was and the next pass tries it again.
func (s *server) blobsOnce(ctx context.Context) error {
	r, err := s.svc.MoveBlobsPass(ctx, 256)
	switch {
	case silenced(ctx, err):
	case err != nil:
		s.logger.Warn("capsa: moving the blobs' bytes to the file store", "error", err)
	case r.Moved > 0 || r.Failed > 0:
		s.logger.Info("capsa: blobs moved to the file store", "moved", r.Moved, "failed", r.Failed, "waiting", r.Waiting)
	}
	return stopped(ctx)
}

// warmQueriesOn says whether the warm-up's pass stands in the list: a file named by the setting and a provider
// to ask. A server built by hand names none.
func (s *server) warmQueriesOn() bool {
	return s.cfg != nil && s.cfg.WarmQueriesFile != "" && s.embed != nil
}

// errWarmNotRegular is the warm-up pass's refusal of a target that is not a regular file: a FIFO without its
// writer would hold the read past the pass's bound, and a directory is no file of queries either. The text
// carries no path — the pass's message says which setting is meant.
var errWarmNotRegular = errors.New("not a regular file")

// warmFile reads the warm-up file's bytes, the target asked of first: a symlink to a regular file stands —
// os.Stat follows it, as the read would — and anything else is refused before it is read, so nothing holds
// the pass.
func (s *server) warmFile() ([]byte, error) {
	fi, err := os.Stat(s.cfg.WarmQueriesFile)
	if err != nil {
		return nil, fmt.Errorf("stat the warm-up file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, errWarmNotRegular
	}
	raw, err := os.ReadFile(s.cfg.WarmQueriesFile) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("reading the warm-up file: %w", err)
	}
	return raw, nil
}

// warmOnce warms the vectors of the queries the file names — a line a query, kept by a person
// (CAPSA_WARM_QUERIES_FILE; docs/design.md, §7) — when the file is not the one last warmed: its bytes' hash
// is noted when the call stood, so a provider that failed is asked again at the next tick, and a file that
// changed is warmed again, the lines the cache holds costing no call. The file may be absent: it is looked
// for at every tick and warmed when it appears. The log carries counts and the failure's class — never a
// line of the file.
func (s *server) warmOnce(ctx context.Context) error {
	raw, err := s.warmFile()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.failure(ctx, "capsa: reading the warm-up file; the next tick looks again", err)
		}
		return stopped(ctx)
	}
	if sum := sha256.Sum256(raw); sum == s.warmed {
		return nil
	}
	r, err := s.svc.WarmQueries(ctx, raw)
	if silenced(ctx, err) {
		return stopped(ctx)
	}
	if err != nil {
		s.logger.Warn("capsa: warming the queries' vectors; the next tick tries again",
			"lines", r.Lines, "embedded", r.Embedded, "skipped", r.Skipped, "class", failureClass(err))
		return stopped(ctx)
	}
	s.warmed = sha256.Sum256(raw)
	s.logger.Info("capsa: the queries' vectors warmed", "lines", r.Lines, "embedded", r.Embedded, "skipped", r.Skipped)
	return stopped(ctx)
}

// failureClass names an error by the type at the end of its chain: a class for a log line, where the error's
// text would carry what a provider said of a text it was asked for.
func failureClass(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return fmt.Sprintf("%T", err)
		}
		err = inner
	}
}

// indexOnce embeds the pending chunks, then makes a page of near edges. A failure is logged and left for the
// next tick: the worker outlives a provider outage.
func (s *server) indexOnce(ctx context.Context) error {
	pass, err := s.svc.IndexPass(ctx, 256)
	switch {
	case silenced(ctx, err):
	case err != nil:
		// Identifiers, as everywhere in this log.
		attrs := []any{"error", err, "embedded", pass.Embedded, "failed", pass.Failed}
		if len(pass.FailedPaths) > 0 {
			attrs = append(attrs, "paths", pass.FailedPaths)
		}
		s.logger.Warn("capsa: indexing pending chunks", attrs...)
	case pass.Failed > 0:
		// Identifiers only; the chunks stay pending, and the next pass tries again.
		s.logger.Warn("capsa: chunks the provider did not embed stay pending; the next pass tries them again",
			"failed", pass.Failed, "paths", pass.FailedPaths, "error", pass.First)
	}
	if s.embed != nil {
		s.nearOnce(ctx)
	}
	return stopped(ctx)
}

// nearOnce makes the near edges of one page of the concepts that wait for
// them, behind a cursor — one a database, in every database: a page of one
// database moves no other's. A full page takes about forty seconds on the measured
// server, so one page a tick. A page that failed makes
// the next start of its database from the beginning: what it skipped waits still.
func (s *server) nearOnce(ctx context.Context) {
	if s.near == nil {
		s.near = service.NearCursors{} // a server built by hand
	}
	made, err := s.svc.NearPassEvery(ctx, s.near, store.NearPage)
	switch {
	case silenced(ctx, err):
	case err != nil:
		s.logger.Warn("capsa: making the near edges", "error", err, "concepts", made)
	}
	if made > 0 {
		s.logger.Info("capsa: near edges made", "concepts", made)
	}
}
