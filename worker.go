package capsa

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The bounds of the worker's passes: how long one runs, at most, under a context of its own. Without one a call
// that waits on a lock, or on a database that does not answer, holds the whole worker — the janitor of the leases
// with it, at every tick that follows.
const (
	// janitorBound bounds the lease janitor. Its batch is a thousand stale tasks, a read and a write each, a
	// database at a time, and every request is one transaction: a cut between two leaves a task with no lease,
	// which the next pass returns again — nothing is written half and nothing is undone after the cut.
	janitorBound = time.Minute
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

	// queryLogPruneInterval is how often the worker runs its hour's passes — the retentions, the purge and the
	// record of the weeks: on the first pass, then not more than once an hour. A delete's page costs more than a
	// read's, and once a log is kept there is little to delete.
	queryLogPruneInterval = time.Hour
)

// workerStamps are when the worker's hour's passes last ran: one field a pass. The worker's goroutine alone
// touches them, and they live as long as the process.
type workerStamps struct {
	queryLog, journal, versions, trash, readsWeek time.Time
}

// workerPass is one pass of the worker's list.
type workerPass struct {
	// name says the pass in the log: an identifier, never a value of the work.
	name string
	// plugin is the plugin the pass belongs to; "" — the server's own. The list of a tick leaves out a pass
	// whose plugin is off.
	plugin string
	// stamp is where an hour's pass notes its last run: one field of the worker's stamps. Nil for a pass of
	// every tick: the stamp is the cadence.
	stamp *time.Time
	// bound is how long the pass runs, at most, under a context of its own. A pass that runs out is named once
	// by the walk, which goes on to the next.
	bound time.Duration
	// run is the pass under the context the walk gives it. It names its own failures in its own words, and
	// answers stopped(ctx) at its end: nil for a failure of its own, which it named. The
	// walk reads one thing in it — the bound's end, which it names once.
	run func(ctx context.Context) error
}

// due says whether the pass runs at this tick: always for one of every tick; an hour's pass at the start, then
// when an hour has passed since its stamp — sooner while the pass says more stands.
func (p workerPass) due(now time.Time) bool {
	return p.stamp == nil || p.stamp.IsZero() || now.Sub(*p.stamp) >= queryLogPruneInterval
}

// Pass is the seam's row as a plugin brings it: the same type as the worker's (an alias). A
// plugin's package cannot name the fields, so it builds its rows with NewPass — the name it says
// in the log, the plugin it belongs to, its stamp (nil: a pass of every tick), its bound and its run.
type Pass = workerPass

// Passes is what a plugin gives of the worker: its rows, which allPasses joins after the core's.
// A row carries its plugin, so the list of a tick leaves it out while the plugin is off
// (withoutOff) and takes it back when the plugin is on again. A plugin without a pass does not
// implement it.
type Passes interface{ Passes() []Pass }

// NewPass is a plugin's row of the worker's list.
func NewPass(name, pluginID string, stamp *time.Time, bound time.Duration, run func(ctx context.Context) error) Pass {
	return Pass{name: name, plugin: pluginID, stamp: stamp, bound: bound, run: run}
}

// withoutOff leaves out of a list the passes whose plugin is off: on answers for a plugin's id. Asked once, where
// the list of a tick is built — never by a pass under its own context.
func withoutOff(all []workerPass, on func(id string) bool) []workerPass {
	return slices.DeleteFunc(slices.Clone(all), func(p workerPass) bool { return p.plugin != "" && !on(p.plugin) })
}

// workerPasses is the list of a tick: every pass in the order the worker runs it, less those whose plugin is off.
func (s *Server) workerPasses(first bool) []workerPass {
	return withoutOff(s.allPasses(first), s.svc.PluginOn)
}

// allPasses is every pass in the order the worker runs it — the lease janitor first, so a pass that hangs holds
// no janitor; the start's passes at the first tick alone; the indexing last, with a provider alone, the near
// page at its end. The plugin's passes stand at their places and carry their plugin: the registry decides at
// every tick whether they run.
func (s *Server) allPasses(first bool) []workerPass {
	hour := &s.stamps
	list := []workerPass{
		{name: "release-expired-tasks", plugin: plugin.Tasks.ID, bound: janitorBound, run: s.releaseExpiredTasks},
		{name: "expire-sessions", bound: passBound, run: s.expireSessions},
		{name: "deliver-webhooks", bound: deliveryBound, run: s.deliverWebhooks},
		// The connections' page and its writes: a cut leaves the rest to the next pass, which reads the page
		// again — the cursor is moved by a page that stood whole.
		{name: "sync-connections", bound: passBound, run: s.syncConnections},
		// The idle stores of the bases are closed under no context: a store nobody holds is the process's own to
		// close. Its bound is the walk's alone.
		{name: "close-idle-base-stores", bound: passBound, run: s.closeIdleBaseStores},
		{name: "fold-query-log", bound: passBound, run: s.foldQueryLog},
		s.retention(workerPass{name: "prune-query-log", stamp: &hour.queryLog, bound: passBound},
			func(c *Config) bool { return c.QueryLogRetentionDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				n, err := s.svc.PruneQueryLog(ctx, now.Add(-time.Duration(s.cfg.QueryLogRetentionDays)*24*time.Hour))
				if err != nil {
					s.failed(ctx, "capsa: pruning the query log", err)
					return false
				}
				if n > 0 {
					s.logger.Info("capsa: query log rows pruned", "count", n)
				}
				return false
			}),
		s.retention(workerPass{name: "prune-journal", stamp: &hour.journal, bound: passBound},
			func(c *Config) bool { return c.JournalRetentionDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				n, more, err := s.svc.PruneJournal(ctx, now.Add(-time.Duration(s.cfg.JournalRetentionDays)*24*time.Hour))
				if err != nil {
					s.failed(ctx, "capsa: pruning the journal", err)
					return false
				}
				if n > 0 {
					s.logger.Info("capsa: journal rows pruned", "count", n)
				}
				return more // expired rows still stand: the next pass of the worker goes on
			}),
		s.retention(workerPass{name: "prune-versions", stamp: &hour.versions, bound: passBound},
			func(c *Config) bool { return c.VersionsKeep > 0 },
			func(ctx context.Context, _ time.Time) bool {
				gone, more, err := s.svc.PruneVersions(ctx, s.cfg.VersionsKeep)
				if err != nil {
					s.failed(ctx, "capsa: pruning the versions", err)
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
		s.retention(workerPass{name: "purge-trash", stamp: &hour.trash, bound: passBound},
			func(c *Config) bool { return c.TrashDays > 0 },
			func(ctx context.Context, now time.Time) bool {
				gone, more, err := s.svc.PurgeTrash(ctx, now.Add(-time.Duration(s.cfg.TrashDays)*24*time.Hour))
				if err != nil {
					s.failed(ctx, "capsa: purging the trash", err)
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
		s.retention(workerPass{name: "prune-reads-weekly", stamp: &hour.readsWeek, bound: passBound},
			nil,
			func(ctx context.Context, now time.Time) bool {
				out, err := s.svc.ReadsWeeklyPass(ctx, now)
				if err != nil {
					s.failed(ctx, "capsa: pruning the record of the weeks", err)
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
		{name: "reload-plugins", bound: passBound, run: s.reloadPlugins},
	}
	if first {
		list = append(list,
			// Once a run, over every bundle: the next start tries again what a cut or a failure leaves.
			workerPass{name: "relink-at-start", bound: startBound, run: s.relinkOnce},
			workerPass{name: "fill-task-ranks", plugin: plugin.Tasks.ID, bound: passBound, run: s.fillRanksOnce},
			workerPass{name: "note-no-user", bound: passBound, run: s.noteNoUser},
		)
	}
	list = append(list, workerPass{name: "make-normalised-words", bound: passBound, run: s.normOnce})
	if s.embed != nil {
		list = append(list, workerPass{name: "index", bound: indexBound, run: s.indexOnce})
	}
	// The registered extensions' rows join after the core's, in the registry's order: each carries its
	// plugin, and the list of a tick leaves out the ones whose plugin is off.
	for _, e := range plugin.All {
		if p, ok := e.Ext.(Passes); ok {
			list = append(list, p.Passes()...)
		}
	}
	return list
}

// retention is the one shape of the hour's passes — the query log's, the journal's and the versions' retentions,
// the trash's purge and the record of the weeks — each under its own setting and its own stamp. A pass runs
// while its setting names it (on is nil when none does); it stamps its start and calls the service; and a call
// that answers more clears the stamp, so the worker's next pass goes on and the hour's wait begins once nothing
// stands. A failure is the call's own line (failed) and leaves the stamp where it is.
func (s *Server) retention(row workerPass, on func(*Config) bool, call func(ctx context.Context, now time.Time) bool) workerPass {
	row.run = func(ctx context.Context) error {
		if on != nil && !on(s.cfg) {
			return nil
		}
		now := time.Now()
		*row.stamp = now
		if call(ctx, now) {
			*row.stamp = time.Time{}
		}
		return stopped(ctx)
	}
	return row
}

// failed is a pass's failure: one line, unless the pass's context ended — the worker's own end or the bound's,
// which the walk names.
func (s *Server) failed(ctx context.Context, warn string, err error) {
	if !silenced(ctx, err) {
		s.logger.Warn(warn, "error", err)
	}
}

// RunWorker does the server's periodic work every IndexInterval until ctx is
// done: the janitors always — the lease one only while the tasks plugin is on
// —, the webhooks' delivery, the plugins' rows read again, the normalised words of the chunks that
// wait for them, the pending chunks and the near edges when there is a
// provider, the fold and the retentions — the query log's, the journal's, the versions' when a setting names
// how many are kept — the trash's purge when CAPSA_TRASH_DAYS names its days, and the record of the
// weeks when a week has closed. The first pass runs at start, so a restart releases what ran out
// while the server was down. The
// release check runs beside it on a schedule of its own — a minute after the
// start, then once a day — in a goroutine that ends with the same ctx.
func (s *Server) RunWorker(ctx context.Context) error {
	go s.checker.Run(ctx)
	// A hand-built Config may leave the interval at zero: then the start pass is the only one.
	var ticks <-chan time.Time
	if s.cfg.IndexInterval > 0 {
		ticker := time.NewTicker(s.cfg.IndexInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for first := true; ; first = false {
		s.tick(ctx, first)
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
		}
	}
}

// tick is one pass of the worker: the list of the tick built — the registry asked there, once — and walked in
// its order. A pass that runs out holds itself alone: the next one runs, and the janitor at the next tick.
func (s *Server) tick(ctx context.Context, first bool) {
	for _, p := range s.workerPasses(first) {
		s.runPass(ctx, p)
	}
}

// runPass runs one pass of the list when its cadence says so, under a context that ends at its bound. A pass
// that runs out is named once, identifiers alone, and the walk goes on.
func (s *Server) runPass(ctx context.Context, p workerPass) {
	if !p.due(time.Now()) {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, p.bound)
	defer cancel()
	err := p.run(pctx)
	if err == nil || ctx.Err() != nil || !ended(pctx, err) {
		return
	}
	s.logger.Warn("capsa: a pass of the worker ran out of its bound; the loop goes on", "pass", p.name, "bound", p.bound, "error", err)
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

// releaseExpiredTasks is one pass of the lease janitor; it needs no provider. It
// stands in the list only while the tasks plugin is on: a lease that ran out is kept until the
// plugin is on again, and the next pass takes it.
func (s *Server) releaseExpiredTasks(ctx context.Context) error {
	n, err := s.svc.ReleaseExpiredTasks(ctx)
	if err != nil {
		s.failed(ctx, "capsa: releasing expired task leases", err)
		return stopped(ctx)
	}
	if n > 0 {
		s.logger.Info("capsa: tasks released whose lease ran out", "count", n)
	}
	return nil
}

// expireSessions is one pass of the session janitor; it needs no provider.
func (s *Server) expireSessions(ctx context.Context) error {
	n, err := s.svc.Console().ExpireSessions(ctx)
	if err != nil {
		s.failed(ctx, "capsa: expiring sessions", err)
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
func (s *Server) deliverWebhooks(ctx context.Context) error {
	st, err := s.svc.WebhookPass(ctx)
	if err != nil {
		s.failed(ctx, "capsa: the webhooks' pass", err)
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
func (s *Server) syncConnections(ctx context.Context) error {
	st, err := s.svc.ConnectionPass(ctx)
	if err != nil {
		s.failed(ctx, "capsa: the connections' pass", err)
		return stopped(ctx)
	}
	if st.Changes > 0 || st.Failed > 0 || st.Refused > 0 || st.Skipped > 0 {
		s.logger.Info("capsa: connections synced", "connections", st.Connections, "changes", st.Changes, "created", st.Created,
			"updated", st.Updated, "gone", st.Gone, "failed", st.Failed, "refused", st.Refused, "skipped", st.Skipped)
	}
	return nil
}

// closeIdleBaseStores closes the stores of the bases nobody has held for a while.
func (s *Server) closeIdleBaseStores(context.Context) error {
	s.svc.CloseIdleBaseStores()
	return nil
}

// reloadPlugins reads the plugins' rows again, once a tick: another process's
// word. A failed read is the service's one line, and every plugin stands in its
// default until the next ask.
func (s *Server) reloadPlugins(ctx context.Context) error {
	if ctx.Err() != nil {
		return stopped(ctx)
	}
	_ = s.svc.ReloadPlugins(ctx) // its one line is the service's
	return nil
}

// foldQueryLog is one pass of the query log's fold: a page of rows goes into
// the statistics' counters, whatever the retention. A failure is one line and
// never stops the worker: the next pass folds.
func (s *Server) foldQueryLog(ctx context.Context) error {
	n, err := s.svc.FoldQueryLog(ctx, store.QueryLogFoldPage)
	if err != nil {
		s.failed(ctx, "capsa: folding the query log", err)
		return stopped(ctx)
	}
	if n > 0 {
		s.logger.Info("capsa: query log rows folded", "count", n)
	}
	return nil
}

// relinkOnce is the relink pass at start, for a write that stopped between its
// two steps. Once a run, never on a timer: a write keeps the links current. A
// failure is logged and left for the next start.
func (s *Server) relinkOnce(ctx context.Context) error {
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

// fillRanksOnce gives every task written before the rank existed `created_at` as
// its rank, so the queue sees it. Once a run, at the first tick alone, and in
// the list only while the tasks plugin is on; a failure waits for the next start.
func (s *Server) fillRanksOnce(ctx context.Context) error {
	filled, err := s.svc.FillTaskRanks(ctx)
	switch {
	case silenced(ctx, err):
	case err != nil:
		s.logger.Warn("capsa: giving tasks their rank at start; the next start tries again", "error", err, "tasks", filled)
	case filled > 0:
		s.logger.Info("capsa: tasks ranked at start", "tasks", filled)
	}
	return stopped(ctx)
}

// noteNoUser says at start, once, when nobody can sign in to the console. A
// store that fails here says nothing: the doctor names it.
func (s *Server) noteNoUser(ctx context.Context) error {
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
func (s *Server) normOnce(ctx context.Context) error {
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

// indexOnce embeds the pending chunks, then makes a page of near edges. A failure is logged and left for the
// next tick: the worker outlives a provider outage.
func (s *Server) indexOnce(ctx context.Context) error {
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
func (s *Server) nearOnce(ctx context.Context) {
	if s.near == nil {
		s.near = service.NearCursors{} // a Server built by hand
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
