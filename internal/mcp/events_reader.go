package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// idleWait is how long the reader waits when no stream's heartbeat is due: a
// write wakes it before.
const idleWait = time.Hour

// filterSeparator joins the ids of a filter: an id holds none of it.
const filterSeparator = "\x00"

// feedFilter is what one read of the feed is narrowed by: the ids of the
// bundles the token may read, sorted, and the bundle a subscription named.
type feedFilter struct {
	ids, bundle string
}

// feedReader is the one reader of the change feed, a goroutine while an
// events/stream is open. On a wake or when a stream's heartbeat is due it
// looks every stream's token up again, reads the feed once per filter and
// hands the rows to each stream under that filter: one read a wake, whatever
// the count of streams.
type feedReader struct {
	// s is the server whose feed it reads.
	s      *Server
	mu     sync.Mutex
	open   map[*stream]struct{}
	cancel context.CancelFunc
	// reads counts the feed's reads the reader made.
	reads atomic.Int64
}

// add registers an open stream and starts the reader with the first.
func (r *feedReader) add(st *stream) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.open[st] = struct{}{}
	if r.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go r.run(ctx)
}

// remove forgets a stream and stops the reader with the last.
func (r *feedReader) remove(st *stream) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.open, st)
	if len(r.open) == 0 && r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

// count is how many streams are open.
func (r *feedReader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.open)
}

// openStreams are the streams open now.
func (r *feedReader) openStreams() []*stream {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Keys(r.open))
}

// run reads the feed on every wake and whenever a heartbeat falls due, until
// the last stream closed.
func (r *feedReader) run(ctx context.Context) {
	s := r.s
	for {
		timer := time.NewTimer(r.untilDue())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.opts.Wake.Wake(): // nil without a wake: the heartbeat's tick alone
		case <-timer.C:
		}
		timer.Stop()
		r.pass(ctx)
	}
}

// untilDue is how long the reader may wait: until the earliest of the open
// streams' heartbeats falls due, and idleWait when none is due soon.
func (r *feedReader) untilDue() time.Duration {
	now, wait := time.Now(), idleWait
	for _, st := range r.openStreams() {
		st.writes.Lock()
		due := st.last.Add(st.heartbeat).Sub(now)
		st.writes.Unlock()
		wait = min(wait, max(due, 0))
	}
	return wait
}

// pass looks every open stream's token up again and reads the feed once for
// each filter the streams are answered under.
func (r *feedReader) pass(ctx context.Context) {
	s := r.s
	open := r.openStreams()
	groups, gone, failed := r.recheck(ctx, open)
	if failed > 0 {
		s.opts.Logger.Warn("mcp: event streams whose token could not be looked up again", "streams", failed)
	}
	for _, st := range gone {
		st.terminate()
	}
	for filter, group := range groups {
		r.handOut(ctx, filter, group)
	}
	now := time.Now()
	for _, group := range groups {
		for _, st := range group {
			st.beat(now)
		}
	}
}

// recheck is the token's check at each delivery: a revoked or a read-less one
// is among gone, and the others are grouped by the filter they are answered
// under now — a token whose bundles changed is read under the new restriction.
func (r *feedReader) recheck(ctx context.Context, open []*stream) (groups map[feedFilter][]*stream, gone []*stream, failed int) {
	s := r.s
	groups = map[feedFilter][]*stream{}
	for _, st := range open {
		tok, err := s.svc.Tokens().Authenticate(ctx, st.secret)
		switch {
		case err == nil && tok.HasScope(store.ScopeRead):
			key := filterOf(tok, st.bundle)
			groups[key] = append(groups[key], st)
		case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrForbidden):
			gone = append(gone, st)
		case ctx.Err() == nil:
			failed++ // the store fails: the stream stays and is handed nothing now
		}
	}
	return groups, gone, failed
}

// filterOf is the filter a stream is read under: its token's bundles as they
// stand now, and the bundle the subscription named.
func filterOf(tok *store.Token, bundle string) feedFilter {
	ids := slices.Clone(tok.BundleIDs)
	slices.Sort(ids)
	return feedFilter{ids: strings.Join(ids, filterSeparator), bundle: bundle}
}

// handOut reads the feed once for a group — from the least position of its
// streams, a log each, to the head — and gives each stream the rows past its
// own entry.
func (r *feedReader) handOut(ctx context.Context, f feedFilter, group []*stream) {
	s := r.s
	from, first := service.FeedPosition{}, true
	// after is the group's least number: the opening of a feed that names a bundle — one log's.
	after := int64(0)
	for _, st := range group {
		st.writes.Lock()
		if first {
			from, first, after = st.pos.pos.Clone(), false, st.pos.number
		} else {
			from.Below(st.pos.pos)
			after = min(after, st.pos.number)
		}
		st.writes.Unlock()
	}
	rows, log, end, overLogs, err := r.readAll(ctx, f, from, after)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, service.ErrNoBundle) {
			s.opts.Logger.Warn("mcp: the event streams could not read the change feed", "streams", len(group), "error", err)
			for _, st := range group {
				st.readFailed()
			}
		}
		return
	}
	for _, st := range group {
		st.deliver(rows, log, end, overLogs)
	}
}

// readAll reads the feed to the head in pages, under the filter alone: the
// service reads nothing else of the token it is given, and the restriction
// stays inside the store's query. Over several logs the pages are the feed's
// own, each next opened at the position the one before answered; over one log
// the service reads that position as the log's number, and the pages are as
// they always were. A bundle named is one log's — the base's, read after after, the group's least number —
// and answered in numbers. log is the log a base named was read in, when its rows
// need it; end is where the last page ended; overLogs says whether the read
// spanned several logs, as the event ids of its rows say their log then. A
// page that stands where it opened ends the read — a log that could not be
// opened keeps its entry and makes has_more true —: nothing turns on itself
// while the database is away, and the next wake or heartbeat asks again.
func (r *feedReader) readAll(ctx context.Context, f feedFilter, from service.FeedPosition, after int64) (rows []service.Change, log string, end feedPos, overLogs bool, err error) {
	s := r.s
	tok := &store.Token{}
	if f.ids != "" {
		tok.BundleIDs = strings.Split(f.ids, filterSeparator)
	}
	// A bundle named is one log's, the base's: read after the group's least number and answered in numbers. The
	// streams' own positions name no entry of that log — a number stands at the home's —, and read as a position's
	// cursor they would start the base at zero.
	var (
		since *int64
		text  string
	)
	if f.bundle != "" {
		since = &after
	} else {
		text, err = from.Cursor()
		if err != nil {
			return nil, "", feedPos{}, false, fmt.Errorf("the change feed: %w", err)
		}
		log, err = s.bundleLog(ctx, tok, f.bundle, text)
		if err != nil {
			return nil, "", feedPos{}, false, fmt.Errorf("the change feed: %w", err)
		}
	}
	for {
		page, err := s.svc.ChangesCursor(ctx, tok, since, text, f.bundle, "", service.MaxChangesLimit)
		r.reads.Add(1)
		if err != nil {
			return nil, "", feedPos{}, false, fmt.Errorf("the change feed: %w", err)
		}
		rows = append(rows, page.Changes...)
		overLogs = overSeveralLogs(f.bundle, page)
		next := pageCursor(page)
		if page.HasMore && next != text {
			text = next
			continue
		}
		// The page is the last, or it stands where it opened: a log that could not be opened keeps its entry
		// and makes has_more true. What was read is delivered, and the next wake or heartbeat asks again.
		end, err := positionAt(next)
		if err != nil {
			return nil, "", feedPos{}, false, fmt.Errorf("the change feed: %w", err)
		}
		return rows, log, end, overLogs, nil
	}
}

// terminate ends a stream whose token is gone: the termination the extension
// names, then the final message.
func (st *stream) terminate() {
	st.writes.Lock()
	defer st.writes.Unlock()
	st.enqueue(notification{JSONRPC: rpcVersion, Method: notifyTerminated, Params: errorParams{
		Error: errorDetail{Code: codeForbidden, Message: codeName(codeForbidden), Data: map[string]string{"reason": reasonRevoked}}, Meta: st.meta,
	}})
	st.finish()
}

// readFailed tells a stream that the feed could not be read: a recoverable
// error, and the stream stays.
func (st *stream) readFailed() {
	st.writes.Lock()
	defer st.writes.Unlock()
	st.enqueue(notification{JSONRPC: rpcVersion, Method: notifyError, Params: errorParams{
		Error: errorDetail{Code: codeInternal, Message: "InternalError"}, Meta: st.meta,
	}})
}

// finish hands the stream the final message and ends it. writes must be held;
// the goroutine writes the final message with what it was handed before.
func (st *stream) finish() {
	final := finalMessage{JSONRPC: rpcVersion, ID: st.id}
	final.Result.ResultType, final.Result.Meta = resultComplete, st.meta
	st.enqueue(final)
	st.shut()
}

// deliver hands a stream the rows past its own entry in their logs, one frame
// each and in order — to its buffer, never to the connection — and takes its
// position to where the read ended.
func (st *stream) deliver(rows []service.Change, log string, end feedPos, overLogs bool) {
	st.writes.Lock()
	defer st.writes.Unlock()
	for i := range rows {
		if !st.pos.past(&rows[i], log) {
			continue
		}
		if !st.enqueue(st.event(&rows[i], log, overLogs)) {
			return
		}
		if !st.pos.byNumber {
			st.pos.pos.Move(rowLog(&rows[i], log), rows[i].Cursor)
		}
	}
	st.pos = end
	st.pos.pos = end.pos.Clone() // the read's end is every stream's of the group: each moves its own
}

// event is one row of the feed as the stream's frame: identifiers only, in
// the shape events/list announces, and the position after the row.
func (st *stream) event(c *service.Change, log string, overLogs bool) notification {
	o := occurrenceOf(c, overLogs)
	return notification{JSONRPC: rpcVersion, Method: notifyEvent, Params: eventParams{
		EventID: o.EventID, Name: o.Name, Timestamp: o.Timestamp, Data: o.Data, Cursor: st.pos.after(c, log), Meta: st.meta,
	}}
}

// beat sends a stream its heartbeat once its interval passed without another
// message: the position the reader has checked it up to.
func (st *stream) beat(now time.Time) {
	st.writes.Lock()
	defer st.writes.Unlock()
	if st.closed || now.Sub(st.last) < st.heartbeat {
		return
	}
	st.enqueue(notification{JSONRPC: rpcVersion, Method: notifyHeartbeat, Params: heartbeatParams{Cursor: st.pos.text, Meta: st.meta}})
}
