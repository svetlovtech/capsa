package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrBaseDatabase: the database of its own a base lives in cannot be opened — it was dropped by hand, or stands at a
// schema this binary refuses. The base's row stands in the registry, and every request for the base answers so, naming
// it: 503 on the admin API.
var ErrBaseDatabase = errors.New("capsa: the database of the base cannot be opened")

// OpenDatabase opens a database of the installation as a store — the sequence every database runs at its open: reach,
// the ledger, the index. It never answers the home: the service holds that one. The configuration wires it; nil, no
// database is opened and every base is the home's.
type OpenDatabase func(ctx context.Context, database string) (store.Store, error)

const (
	// maxOpenBaseStores is how many bases in a database of their own hold a store at once: the least recently used is
	// closed when one more is needed, and opened again at its next request.
	maxOpenBaseStores = 16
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
	p.mu.Lock()
	o, is := p.open[b.Database]
	p.mu.Unlock()
	if is && !p.dropped(ctx, o, b.Database) && p.reused(o, b.Database) {
		return o.st, nil
	}
	st, err := open(ctx, b.Database)
	if err != nil {
		return nil, baseDatabaseError(b, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Another request opened the same database while this one did: that store is the one kept.
	if o, ok := p.open[b.Database]; ok {
		_ = st.Close()
		o.used = time.Now()
		p.toBack(b.Database)
		return o.st, nil
	}
	if len(p.order) >= maxOpenBaseStores {
		p.closeFront()
	}
	p.open[b.Database] = &openStore{st: st, used: time.Now()}
	p.order = append(p.order, b.Database)
	return st, nil
}

// reused marks the store of a database the most recently used while it is still the one open. The home was asked
// of it without the lock, and another request may have closed it meanwhile: then this one opens again.
func (p *baseStores) reused(o *openStore, name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open[name] != o {
		return false
	}
	o.used = time.Now()
	p.toBack(name)
	return true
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
	for i, n := range p.order {
		if n == name {
			copy(p.order[i:], p.order[i+1:])
			p.order[len(p.order)-1] = name
			return
		}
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

// hold is get for a request that runs long — an import, an export that streams: the store stays open until the
// release it answers is called, whatever the idle pass and the seventeenth store would do. A store closed between
// the two — its base was deleted meanwhile — is not held: the release does nothing, and the request's next call
// fails as it would have.
func (p *baseStores) hold(ctx context.Context, b *store.Bundle, open OpenDatabase) (store.Store, func(), error) {
	st, err := p.get(ctx, b, open)
	if err != nil {
		return nil, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	o, ok := p.open[b.Database]
	if !ok {
		return st, func() {}, nil
	}
	o.held++
	return st, func() { p.unhold(b.Database) }, nil
}

// unhold takes back a hold: the store's last use is now, and the idle pass counts from it.
func (p *baseStores) unhold(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	o, ok := p.open[name]
	if !ok || o.held == 0 {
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
	for _, name := range append([]string(nil), p.order...) {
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
	for _, name := range append([]string(nil), p.order...) {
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
	for i, n := range p.order {
		if n == name {
			p.order = append(p.order[:i], p.order[i+1:]...)
			return
		}
	}
}

// baseDatabaseError words a store that could not be opened: the base, and why — the opener's error carries no address.
func baseDatabaseError(b *store.Bundle, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrBaseDatabase, b.Slug, err)
}
