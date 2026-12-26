package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// ErrBaseDatabase: the database of its own a base lives in cannot be opened — it was dropped by hand, or stands at a
// schema this binary refuses. The base's row stands in the registry, and every request for the base answers so, naming
// it: 503 on the admin API.
var ErrBaseDatabase = errors.New("capsa: the database of the base cannot be opened")

// OpenDatabase opens a database of the installation as a store — the sequence every database runs at its open: reach,
// the ledger, the index. It never answers the home: the service holds that one. The configuration wires it; nil, no
// database is opened and every base is the home's. A wrapper put over the store implements store.Unwrapper: the store
// on PostgreSQL follows it where a statement needs its own type.
type OpenDatabase func(ctx context.Context, database string) (store.Store, error)

const (
	// maxOpenBaseStores is how many bases in a database of their own hold a store at once: the least recently used is
	// closed before one more is opened, and opened again at its next request.
	maxOpenBaseStores = 16
	// maxHeldStores is how many stores one request holds at once over several databases — a search or a pulse that
	// names no base: the databases are asked in batches of eight, a batch's holds let go before the next is taken.
	maxHeldStores = 8
	// baseStoreIdle is how long a store of a base goes unasked before the worker's pass closes it.
	baseStoreIdle = 10 * time.Minute
)

// baseStores are the stores of the bases that live in a database of their own, by the database's name. A store is
// opened at its base's first request and kept; one closed — the least recently used, or idle — is opened again.
type baseStores struct {
	mu    sync.Mutex
	open  map[string]*openStore
	order []string // the names of those open, the least recently used first
	// stands asks the home whether a database is still there: the store of one that was dropped by hand is taken
	// out of the registry, and the base's request answers as one whose database cannot be opened. Nil: not asked.
	stands func(ctx context.Context, database string) (bool, error)
	// wake is the change feed's signal, on every store the registry opens and on each one open when it is set
	// (Service.SetWake): a write in a base's own database wakes the feed's reader as a write in the home does.
	wake *feedsignal.Signal
}

type openStore struct {
	st   store.Store
	used time.Time // the last request for the base
	held int       // the long requests that keep it open, a release each (hold)
}

func newBaseStores() *baseStores {
	return &baseStores{open: map[string]*openStore{}}
}

// get answers the store of the base's database: the open one — when its database still stands —, or one opened now.
// A store that cannot be opened is ErrBaseDatabase naming the base, and nothing is kept of the attempt.
func (p *baseStores) get(ctx context.Context, b *store.Bundle, open OpenDatabase) (store.Store, error) {
	o, err := p.take(ctx, b, open, false)
	if err != nil {
		return nil, err
	}
	return o.st, nil
}

// take answers the open store of the base's database — opened now when none is — and holds it when asked. The store a
// request gets and the hold on it are set in the one locked region that finds the store in the registry or puts it
// there. Another request may close a store while this one asks the home of it or opens it — both without the lock —
// but not between the store this one answers and its hold: one closed meanwhile is opened again, and that one is held.
// At the registry's bound a store no request holds is closed before one is opened (makeRoom), never after it alone:
// the open needs what the closing frees.
func (p *baseStores) take(ctx context.Context, b *store.Bundle, open OpenDatabase, held bool) (*openStore, error) {
	p.mu.Lock()
	o, is := p.open[b.Database]
	p.mu.Unlock()
	if is && !p.dropped(ctx, o, b.Database) && p.reused(o, b.Database, held) {
		return o, nil
	}
	p.makeRoom()
	st, err := open(ctx, b.Database)
	if err != nil {
		return nil, baseDatabaseError(b, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Another request opened the same database while this one did: that store is the one kept.
	if o, ok := p.open[b.Database]; ok {
		_ = st.Close()
		p.markUsed(o, b.Database, held)
		return o, nil
	}
	// Another request may have filled the registry while this one opened.
	if len(p.order) >= maxOpenBaseStores {
		p.closeFront()
	}
	// The signal reaches the store before it is anyone's, read under the lock setWake takes: a wake set before is
	// read here, and one set after finds this store open.
	if p.wake != nil {
		st.SetWake(p.wake)
	}
	o = &openStore{st: st, used: time.Now()}
	if held {
		o.held = 1
	}
	p.open[b.Database] = o
	p.order = append(p.order, b.Database)
	return o, nil
}

// makeRoom closes the least recently used store no request holds when the registry is at its bound — before the next
// store is opened, so the open sees the connections the closing freed. Opened first, a store can fail with none
// freed: every connection of PostgreSQL is held by the pools that stand open, and the base's database is left out of
// a read over every base. A store a request holds is never the one let go; when every one open is held nothing is
// closed, and the caller's store opens beyond the bound, as it does after its open.
func (p *baseStores) makeRoom() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.order) >= maxOpenBaseStores {
		p.closeFront()
	}
}

// reused marks the store of a database the most recently used while it is still the one open, and holds it when
// asked. The home was asked of it without the lock, and another request may have closed it meanwhile: then this one
// opens again.
func (p *baseStores) reused(o *openStore, name string, held bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open[name] != o {
		return false
	}
	p.markUsed(o, name, held)
	return true
}

// markUsed marks the store of a database the most recently used and holds it when asked: the caller holds the lock,
// and the store is the one open under its name.
func (p *baseStores) markUsed(o *openStore, name string, held bool) {
	o.used = time.Now()
	p.toBack(name)
	if held {
		o.held++
	}
}

// dropped asks of the home whether the database of an open store is still there, and takes the store out of the
// registry when it is not — the base's request opens it again, and cannot. The home's own failure is not the base's:
// the store is left as it is.
func (p *baseStores) dropped(ctx context.Context, o *openStore, name string) bool {
	if p.stands == nil {
		return false
	}
	there, err := p.stands(ctx, name)
	if err != nil || there {
		return false
	}
	p.mu.Lock()
	if p.open[name] == o {
		p.forget(name)
	}
	p.mu.Unlock()
	_ = o.st.Close() // outside the lock: it waits for what the store holds in flight
	return true
}

// toBack marks a name the most recently used: the caller holds the lock, and the name is open.
func (p *baseStores) toBack(name string) {
	if i := slices.Index(p.order, name); i >= 0 {
		p.order = append(slices.Delete(p.order, i, i+1), name)
	}
}

// closeFront closes the least recently used store no request holds. When every one open is held nothing is closed,
// and the caller's store opens beyond the bound: a store a request holds is not closed under it.
func (p *baseStores) closeFront() {
	for _, name := range p.order {
		if p.open[name].held > 0 {
			continue
		}
		_ = p.close(name)
		return
	}
}

// closeNamed closes the store of a database if one is open: a base's own, before and after its database is dropped.
func (p *baseStores) closeNamed(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.open[name]; ok {
		_ = p.close(name)
	}
}

// hold is get for a request that runs long — an import, an export that streams, a read over every base: the store
// stays open until the release it answers is called, whatever the idle pass and the seventeenth store would do. The
// hold is taken where the store is answered (take), so no request closes the store before it is taken. One closed
// afterwards — its base's database was dropped — fails the request as it would have.
func (p *baseStores) hold(ctx context.Context, b *store.Bundle, open OpenDatabase) (store.Store, func(), error) {
	o, err := p.take(ctx, b, open, true)
	if err != nil {
		return nil, nil, err
	}
	return o.st, func() { p.unhold(b.Database, o) }, nil
}

// unhold takes back the hold taken on a store: its last use is now, and the idle pass counts from it. The hold
// belongs to that store alone — the registry having closed it, and another request having opened the database
// again, the release leaves that store's holds as they are.
func (p *baseStores) unhold(name string, o *openStore) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open[name] != o || o.held == 0 {
		return
	}
	o.held--
	o.used = time.Now()
}

// closeIdle closes every store not asked for since the given instant and no request holds. It answers how many it
// closed.
func (p *baseStores) closeIdle(since time.Time) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	closed := 0
	for _, name := range slices.Clone(p.order) {
		if !p.open[name].used.Before(since) || p.open[name].held > 0 {
			continue
		}
		_ = p.close(name)
		closed++
	}
	return closed
}

// closeAll closes every store and answers their errors joined.
func (p *baseStores) closeAll() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var errs []error
	for _, name := range slices.Clone(p.order) {
		if err := p.close(name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// close closes the store of a name: the caller holds the lock.
func (p *baseStores) close(name string) error {
	o, ok := p.open[name]
	if !ok {
		return nil
	}
	err := o.st.Close()
	if err != nil {
		err = fmt.Errorf("close the store of %s: %w", name, err)
	}
	p.forget(name)
	return err
}

// forget takes a name out of the registry: the caller holds the lock, and the name is open.
func (p *baseStores) forget(name string) {
	delete(p.open, name)
	if i := slices.Index(p.order, name); i >= 0 {
		p.order = slices.Delete(p.order, i, i+1)
	}
}

// setWake gives the registry the change feed's signal: every store open now takes it, and one opened later takes it
// in take, before any request writes through it. The stores open now are written through by none when the server
// calls it — once, before a request is served.
func (p *baseStores) setWake(sig *feedsignal.Signal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wake = sig
	for name := range p.open {
		p.open[name].st.SetWake(sig)
	}
}

// SetWake gives the change feed's signal to every store this process writes through: the home's, and each store the
// registry opens — the ones open now, and one opened later, in take. A write in a base's own database then wakes the
// reader of the feed — an events/stream of this process — as a write in the home does; a write of another process
// stays the heartbeat's. The server calls it once, before a request is served.
func (s *Service) SetWake(sig *feedsignal.Signal) {
	s.wake = sig
	s.repo.SetWake(sig)
	if s.baseStores != nil {
		s.baseStores.setWake(sig)
	}
}

// baseDatabaseError words a store that could not be opened: the base, and why — the opener's error carries no address.
func baseDatabaseError(b *store.Bundle, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrBaseDatabase, b.Slug, err)
}
