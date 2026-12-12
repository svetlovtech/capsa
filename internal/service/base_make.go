package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrNoCreatedB: the role capsa serves as may not make a database (CREATEDB), and a base in a database of its own
// is refused before anything is written. The error names the grant an administrator runs. 503 on the admin API: the
// token's rights are not what is missing.
var ErrNoCreatedB = errors.New("capsa: the role may not make a database")

// ErrNoTemplate: the template a base's database is made from is missing — capsa serve leaves it missing when the role
// may not make it — and a base in a database of its own is refused before anything is written. The error names the
// three statements an administrator runs. 503 on the admin API.
var ErrNoTemplate = errors.New("capsa: the template database is missing")

// makeOwnBase makes a base in a database of its own from the draft a caller prepared — its id, slug and data: the
// registry's row in the home, naming the database → the database, a copy of the template → the base's row in it, the
// same id, slug and data, naming no database → the audit row bundle.create in the home, the awaited write that ends
// the sequence. A failure after the row was written takes the base back — the database when it was made, then the
// row — and names beside its cause what it could not take back. The answer is the registry's row: a stored one, never
// a draft.
func (s *Service) makeOwnBase(ctx context.Context, actor string, draft *store.Bundle) (*store.Bundle, error) {
	if err := s.mayMakeBase(ctx); err != nil {
		return nil, err
	}
	b := draft
	b.Database = store.DatabaseName(b.ID, b.Slug)
	// The row goes first and alone: its audit row is written when the base stands whole, never before.
	row, err := s.repo.StoreBundle(ctx, b, nil)
	if err != nil {
		return nil, fmt.Errorf("create bundle %s: %w", b.Slug, err)
	}
	made := false
	unmade := func(err error) error {
		if made {
			s.baseStores.closeNamed(b.Database)
		}
		return errors.Join(err, s.takeBack(ctx, b, made))
	}
	if err := s.repo.CreateDatabase(ctx, b.Database, store.TemplateDatabase); err != nil {
		return nil, unmade(fmt.Errorf("create bundle %s: %w", b.Slug, err))
	}
	made = true
	if err := s.rowInOwnDatabase(ctx, row); err != nil {
		return nil, unmade(fmt.Errorf("create bundle %s: %w", b.Slug, err))
	}
	detail, err := json.Marshal(baseDetail{Slug: b.Slug, Database: b.Database})
	if err != nil {
		return nil, unmade(fmt.Errorf("create bundle %s: %w", b.Slug, err))
	}
	if err := s.repo.Audit(ctx, "", actor, "bundle.create", row.ID, b.Slug, detail); err != nil {
		return nil, unmade(fmt.Errorf("create bundle %s: %w", b.Slug, err))
	}
	return row, nil
}

// baseDetail is what the audit rows of a base in a database of its own carry: its slug and the database's name.
type baseDetail struct {
	Slug     string `json:"slug"`
	Database string `json:"database"`
}

// mayMakeBase asks, before anything is written, what the making of a base in a database of its own needs: the role's
// CREATEDB, then the template. Each that is missing is the refusal that names what an administrator runs.
func (s *Service) mayMakeBase(ctx context.Context) error {
	role, may, err := s.repo.CreateDatabaseRight(ctx)
	if err != nil {
		return fmt.Errorf("create bundle: %w", err)
	}
	if !may {
		return fmt.Errorf("%w: the role %s; an administrator runs ALTER ROLE %s CREATEDB", ErrNoCreatedB, role, role)
	}
	stands, err := s.repo.HasDatabase(ctx, store.TemplateDatabase)
	if err != nil {
		return fmt.Errorf("create bundle: %w", err)
	}
	if !stands {
		return fmt.Errorf("%w: capsa serve makes it at its start; an administrator runs %s — %s", ErrNoTemplate, store.TemplateStatements, store.TemplateOwnership)
	}
	return nil
}

// rowInOwnDatabase stores the base's row in the database of its own — the registry's row as the home answered it,
// naming no database: a store is one database's and never routes. The store is the one the base's requests run on,
// opened here for the first time.
func (s *Service) rowInOwnDatabase(ctx context.Context, row *store.Bundle) error {
	own := *row
	own.Database = ""
	st, err := s.storeOf(ctx, row)
	if err != nil {
		return err
	}
	if _, err := st.StoreBundle(ctx, &own, nil); err != nil {
		return fmt.Errorf("the base's row in its own database: %w", err)
	}
	return nil
}

// takeBack removes what the making of a base wrote: the database when it was made, then the registry's row in the home
// — in that order, so a row never names one that is gone. Both are best-effort: each failure is answered, joined.
func (s *Service) takeBack(ctx context.Context, b *store.Bundle, made bool) error {
	var dropped error
	if made {
		dropped = s.repo.DropDatabase(ctx, b.Database)
	}
	return errors.Join(dropped, s.repo.DeleteBundle(ctx, b.Slug, nil))
}
