package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrPerBaseOff: the move of the home's bases is for an installation that turned a base's database of its own on
// (CAPSA_DATABASE_PER_BASE). With it off no base has a database, and a registry row naming one would make the base
// invisible. Nothing is read.
var errPerBaseOff = errors.New("capsa: the move is for an installation with a base's database of its own on")

// The states of one base in a basesMigration.
const (
	// MovePlanned: a dry run — the base would move into the database named.
	movePlanned = "would_move"
	// MoveDone: the base moved.
	moveDone = "moved"
	// MoveHas: the base has a database of its own — moved before, or made there by its first write — and is left.
	moveHas = "has_database"
)

// BaseMove is one base's line in the answer of MigrateBases: identifiers and counts, never a text.
type baseMove struct {
	// Bundle is the base's slug.
	Bundle string `json:"bundle"`
	// State is movePlanned, moveDone or moveHas.
	State string `json:"state"`
	// Database is the database the base would take, took, or has.
	Database string `json:"database"`
	// Rows is how many rows of the base stood in each table that holds a base's rows — the home's in a dry run,
	// the same on both sides of a move.
	Rows map[string]int64 `json:"rows,omitempty"`
	// Head is the number of the move's row in both logs: every row the base writes after the move stands above it.
	Head int64 `json:"head,omitempty"`
	// Stray says that the database of an earlier run stood, registered for no base, and was dropped first.
	Stray bool `json:"stray,omitempty"`
}

// BasesMigration is the answer of MigrateBases.
type basesMigration struct {
	// Apply says whether the bases were moved (true) or the answer is the plan of the move, read with nothing written.
	Apply bool `json:"apply"`
	// Bases are the bases asked for, in the registry's order: moved, planned, or named as left in a database of their own.
	Bases []baseMove `json:"bases"`
	// Moved is how many bases the run moved.
	Moved int `json:"moved"`
	// Complete is false when the run failed after it moved a base: the base named by Stopped did not move, and the
	// bases after it were not asked. A failure before anything moved is complete — nothing stands half-way.
	Complete bool `json:"complete"`
	// Stopped names the base whose move failed, when one did.
	Stopped string `json:"stopped,omitempty"`
}

// MigrateBases moves bases of the home — the database the registry is in — into a database of their own, one at a
// time, in the registry's order. slugs names them; empty, every base of the home that has no database of its own. A
// base that has one is named and left. Without apply nothing is written: the answer says what would move — a base,
// its rows by table, the database it would take. With apply each base is one request of the store's: its rows are
// read in the home under a lock that no write passes, written into its database and verified there, and the home
// forgets them, names the database and writes the audit row in one commit. A base whose move fails takes nothing
// back but the database it made; the run stops there and answers the document with the error, so a caller says how
// far it went.
//
// One run of the move stands in an installation at a time: it takes the home's advisory lock before it first reads
// the registry — a dry run's too — and holds it to its end, over the cleanup of a failure as well. A second run
// waits, and when it runs it reads the registry as the first left it: a base the first moved it names as one that
// has a database, and no database under another run's hands is dropped. The bases are read from the registry by
// their slug, or — none named — a page at a time: never through the listing, which refuses past ten thousand.
func (s *Service) MigrateBases(ctx context.Context, actor string, slugs []string, apply bool) (*basesMigration, error) {
	if !s.cfg.DatabasePerBase {
		return nil, fmt.Errorf("%w: turn CAPSA_DATABASE_PER_BASE on first — with it off no base has a database, and a registry row naming one would make a base invisible", errPerBaseOff)
	}
	if s.cfg.OpenDatabase == nil {
		return nil, errors.New("capsa: no opener of a base's database is configured; the move cannot open one")
	}
	release, err := s.repo.LockBaseMoves(ctx)
	if err != nil {
		return nil, fmt.Errorf("move the bases: %w", err)
	}
	defer release()
	home, err := s.basesOfHome(ctx, slugs)
	if err != nil {
		return nil, err
	}
	out := &basesMigration{Apply: apply, Complete: true, Bases: make([]baseMove, 0, len(home))}
	if !apply {
		return out, s.planBases(ctx, home, out)
	}
	return out, s.moveBases(ctx, actor, home, out)
}

// planBases is the dry run: one pass in the registry's order, nothing written. A base that has a database is named
// and left; another would move into the database the registry's rule gives, with the rows the home holds by table.
func (s *Service) planBases(ctx context.Context, home []store.Bundle, out *basesMigration) error {
	for i := range home {
		b := &home[i]
		if b.Database != "" {
			out.Bases = append(out.Bases, baseMove{Bundle: b.Slug, State: moveHas, Database: b.Database})
			continue
		}
		counts, err := s.repo.CountBaseRows(ctx, b.ID)
		if err != nil {
			return fmt.Errorf("count the rows of the base %s: %w", b.Slug, err)
		}
		out.Bases = append(out.Bases, baseMove{Bundle: b.Slug, State: movePlanned, Database: store.DatabaseName(b.ID, b.Slug), Rows: counts})
	}
	return nil
}

// moveBases is the applied run: one pass in the registry's order, one base at a time. A base that has a database is
// named and left. The role's right is asked once, before the first base that would move; a base that names a
// database meanwhile — another process moved it — is left as one that has one (the store's ErrMoved). The first
// failure stops the run: the bases after it are not asked.
func (s *Service) moveBases(ctx context.Context, actor string, home []store.Bundle, out *basesMigration) error {
	asked := false
	for i := range home {
		b := &home[i]
		if b.Database != "" {
			out.Bases = append(out.Bases, baseMove{Bundle: b.Slug, State: moveHas, Database: b.Database})
			continue
		}
		if !asked {
			if err := s.mayCreateDatabase(ctx); err != nil {
				return fmt.Errorf("move the bases: %w", err)
			}
			// The template is the door's when it is missing — the same door as a making's; one that stands is left to the
			// store's move. Without a door the store stands a missing one itself, as it always did.
			if s.cfg.StandTemplate != nil {
				stands, err := s.repo.HasDatabase(ctx, store.TemplateDatabase)
				if err != nil {
					return fmt.Errorf("move the bases: the template %s: %w", store.TemplateDatabase, err)
				}
				if !stands {
					if err := s.templateMissing(ctx); err != nil {
						return fmt.Errorf("move the bases: %w", err)
					}
				}
			}
			asked = true
		}
		moved, err := s.repo.MigrateBase(ctx, b, s.cfg.HomeURL, store.OpenDatabase(s.cfg.OpenDatabase), store.AuditRow{Actor: actor, Action: store.ActionBundleMigrate})
		if errors.Is(err, store.ErrMoved) {
			// The base is named as one that has a database only on a reread that gave the database's name: one that
			// failed stops the run here, as a failed move does.
			current, readErr := s.bundle(ctx, b.Slug)
			if readErr != nil {
				out.Complete = out.Moved == 0
				out.Stopped = b.Slug
				return errors.Join(fmt.Errorf("move the base %s: another run moved it, and the registry could not be read again", b.Slug), readErr)
			}
			out.Bases = append(out.Bases, baseMove{Bundle: b.Slug, State: moveHas, Database: current.Database})
			continue
		}
		if err != nil {
			out.Complete = out.Moved == 0
			out.Stopped = b.Slug
			return s.templateStood(ctx, fmt.Errorf("move the base %s: %w", b.Slug, err))
		}
		out.Bases = append(out.Bases, baseMove{Bundle: moved.Bundle, State: moveDone, Database: moved.Database, Rows: moved.Rows, Head: moved.Head, Stray: moved.Stray})
		out.Moved++
	}
	return nil
}

// mayCreateDatabase asks the role's CREATEDB — what the making of a base's database needs, a first write's and a
// move's alike. Without it the move is refused before anything is written, naming the grant an administrator runs.
func (s *Service) mayCreateDatabase(ctx context.Context) error {
	role, may, err := s.repo.CreateDatabaseRight(ctx)
	if err != nil {
		return fmt.Errorf("create database: %w", err)
	}
	if !may {
		return fmt.Errorf("%w: the role %s; an administrator runs ALTER ROLE %s CREATEDB", ErrNoCreatedB, role, role)
	}
	return nil
}

// templateStood names the service's refusal when a move failed with the template still missing: the store stands a
// missing template itself when the role may, so one that is not there after the attempt is the refusal that names
// the statements an administrator runs. The cause stays beside it. A template that stands leaves the error as it is.
func (s *Service) templateStood(ctx context.Context, err error) error {
	stands, askErr := s.repo.HasDatabase(ctx, store.TemplateDatabase)
	if askErr != nil || stands {
		return err
	}
	return errors.Join(fmt.Errorf("%w: the template could not be stood; an administrator runs %s — %s",
		ErrNoTemplate, store.TemplateStatements, store.TemplateOwnership), err)
}

// registryPage is how many rows of the registry a run of the move reads at a time when no base is named: a
// registry of any size is read, a page at a time, and the listing's bound is never met.
const registryPage = 500

// basesOfHome is what a run of the move asks for, in the registry's order — by slug. slugs names bases, and each is
// read from the registry by its slug; empty, every row of the registry is read, a page at a time. Never through the
// listing: it counts every base of the home and refuses past ten thousand, and a registry that large has bases to
// move, a named one included. The caller holds the lock of the moves, so no move changes a row under the read.
func (s *Service) basesOfHome(ctx context.Context, slugs []string) ([]store.Bundle, error) {
	if len(slugs) > 0 {
		return basesNamed(ctx, slugs, s.bundle)
	}
	var out []store.Bundle
	after := ""
	for {
		page, next, err := s.repo.BundlesAfter(ctx, after, registryPage)
		if err != nil {
			return nil, fmt.Errorf("read the registry: %w", err)
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		after = next
	}
}

// basesNamed resolves the bases slugs names — one read of the registry each, bySlug — and answers them in the
// registry's order, by slug. A slug repeated is asked for once. A slug no base answers is ErrNoBundle, the first of
// them as given.
func basesNamed(ctx context.Context, slugs []string, bySlug func(context.Context, string) (*store.Bundle, error)) ([]store.Bundle, error) {
	seen := make(map[string]bool, len(slugs))
	var out []store.Bundle
	for _, slug := range slugs {
		if seen[slug] {
			continue
		}
		seen[slug] = true
		b, err := bySlug(ctx, slug)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b store.Bundle) int { return strings.Compare(a.Slug, b.Slug) })
	return out, nil
}

// movedTo is where a write goes when its base was moved while the write waited at the registry's row: the store
// answered ErrMoved, nothing landed, and the row — read again — names the database now. The base's row and the
// store of its database are answered, and the caller reads and decides again there, once. A row that names no
// database is the refusal as it was. The row read again is the base the write was allowed to, by its id and never
// by its slug alone: one deleted and made again under the same slug between the store's answer and this read is
// another base, and answers as an unknown one — nothing of the write reaches it.
func (s *Service) movedTo(ctx context.Context, b *store.Bundle) (*store.Bundle, store.Store, error) {
	current, err := s.bundle(ctx, b.Slug)
	if err != nil {
		return nil, nil, err
	}
	if current.ID != b.ID {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	if current.Database == "" {
		return nil, nil, fmt.Errorf("the base %s: %w", b.Slug, store.ErrMoved)
	}
	repo, err := s.storeOf(ctx, current)
	if err != nil {
		return nil, nil, err
	}
	return current, repo, nil
}

// onMoved runs a write once more in the store of the database the registry names for the base. The store answered
// ErrMoved — nothing was written: a move of the base took its rows while the write waited at the registry's row.
// The base's row and its store are read again, and the write reads and decides again among the rows that stand.
// The second answer is returned as it is: a write is sent again once.
func onMoved[T any](ctx context.Context, s *Service, b *store.Bundle, run func(context.Context, *store.Bundle, store.Store) (T, error)) (T, error) {
	current, repo, err := s.movedTo(ctx, b)
	if err != nil {
		var zero T
		return zero, err
	}
	return run(ctx, current, repo)
}

// askMoved is asked when a decision read nothing where the home held the concept: the base may have moved between
// the store the service chose and the read, and what the home answers now is what a move leaves behind. The
// registry is read once while the write has not moved and the base stood in the home — a base in a database of
// its own is never moved again. A base the registry names a database for is answered with its store; one that
// names none, or that could not be read, leaves the decision's own refusal. A base that is gone, or another one
// under the same slug, is the error: the write answers as an unknown bundle.
func (s *Service) askMoved(ctx context.Context, b *store.Bundle, moved bool) (*store.Bundle, store.Store, error) {
	if moved || b.Database != "" || fresh(b) {
		// A draft stood never in the registry: no move took it, and its slug is no base's yet — to ask would
		// answer an unknown bundle for a write that is refused for its own reason.
		return nil, nil, nil
	}
	current, repo, err := s.movedTo(ctx, b)
	if err != nil {
		if errors.Is(err, ErrNoBundle) {
			return nil, nil, err
		}
		return nil, nil, nil
	}
	return current, repo, nil
}

// releaseMoved releases a task's lease in the database the registry names for its base: the home's store answered
// ErrMoved — the base was moved after the caller read the task, or while a write of its status waited — and the
// lease stands there. The base is the one the caller read, and its row is read again as for a write sent again
// (movedTo): the same base by its id, never another under the slug. Without the caller's cancellation, as the
// release's, and bounded as it is (leaseReleaseTimeout): a statement that waits holds a fourth of a database's
// pool, and a context that runs out is the error answered.
func (s *Service) releaseMoved(ctx context.Context, b *store.Bundle, conceptID int64, tok *store.Token) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaseReleaseTimeout)
	defer cancel()
	_, repo, err := s.movedTo(ctx, b)
	if err != nil {
		return false, err
	}
	gone, err := repo.ReleaseTaskLease(ctx, b.ID, conceptID, tok.ID)
	if err != nil {
		return false, fmt.Errorf("release the lease in the base's database: %w", err)
	}
	return gone, nil
}
