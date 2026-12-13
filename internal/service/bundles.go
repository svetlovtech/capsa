package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// BundleInfo is a bundle with its counts and when it was made.
type BundleInfo struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	OKFVersion  string `json:"okf_version"`
	Concepts    int64  `json:"concepts"`
	// Pending counts the chunks waiting for the configured model: no vector yet, or one another
	// model made, or one of no recorded model — what a model switch looks like before `capsa index` has run.
	Pending int `json:"pending_chunks"`
	// Chunks is every chunk of the bundle; Indexed those with a vector of the
	// configured identity — «chunks indexed of all» is the pair.
	Chunks   int64           `json:"chunks"`
	Indexed  int64           `json:"indexed"`
	Settings json.RawMessage `json:"settings"`
	// CreatedAt is the server's time of bundle.create (or of the import that made it).
	CreatedAt time.Time `json:"created_at"`
}

// ListBundles returns every bundle with its counts. One request: the store's listing answers
// them for every bundle together — never a count a bundle, which was 1 + 2N requests for N bundles.
// A base in a database of its own has its numbers read there, one request a database more
// (countsOfOwnBases): the home's row of it counts nothing.
func (s *Service) ListBundles(ctx context.Context) ([]BundleInfo, error) {
	rows, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	s.countsOfOwnBases(ctx, rows)
	out := make([]BundleInfo, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, BundleInfo{ID: r.ID, Slug: r.Slug, Title: r.Title, Description: r.Description, OKFVersion: r.OKFVersion,
			Concepts: r.Concepts, Pending: int(r.Pending), Chunks: r.Chunks, Indexed: r.Indexed,
			Settings: r.Settings, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// countsOfOwnBases reads the counts of the bases that live in a database of their own in that database: one
// request a database, in the registry's order. With the setting off none does, and nothing is asked. A database
// that cannot be opened leaves its bases' counts as the home's row of them — zeros — and the log names the base;
// a listing that fails there leaves them so too, and the log says why.
func (s *Service) countsOfOwnBases(ctx context.Context, rows []store.BundleWithCount) {
	if s.baseStores == nil {
		return
	}
	seen := map[string]bool{}
	for i := range rows {
		b := &rows[i].Bundle
		if b.Database == "" || seen[b.Database] {
			continue
		}
		seen[b.Database] = true
		repo, err := s.storeOf(ctx, b)
		if err != nil {
			s.logger.Warn("capsa: the counts of a base are not read", "base", b.Slug, "error", err)
			continue
		}
		own, err := repo.ListBundles(ctx, s.chunkIdentity())
		if err != nil {
			s.logger.Warn("capsa: the counts of a base are not read", "base", b.Slug, "error", fmt.Errorf("list bundles: %w", err))
			continue
		}
		for j := range rows {
			if rows[j].Database != b.Database {
				continue
			}
			for k := range own {
				if own[k].ID == rows[j].ID {
					rows[j].Concepts, rows[j].Pending, rows[j].Chunks, rows[j].Indexed = own[k].Concepts, own[k].Pending, own[k].Chunks, own[k].Indexed
				}
			}
		}
	}
}

// bundleSettings records how a bundle is indexed; the experiment checks it
// to tell a re-index from a model switch.
func (s *Service) bundleSettings() json.RawMessage {
	provider, model, dim := "none", "", 0
	if s.embed != nil {
		provider, model, dim = "openai-compatible", s.embed.Name(), s.embed.Dim()
	}
	raw, _ := json.Marshal(map[string]any{
		"embedding": map[string]any{"provider": provider, "model": model, "dim": dim},
		"chunk":     map[string]any{"min": okf.DefaultChunkOptions().Min, "max": okf.DefaultChunkOptions().Max},
	})
	return raw
}

// bundle resolves a slug; an unknown slug is ErrNoBundle.
func (s *Service) bundle(ctx context.Context, slug string) (*store.Bundle, error) {
	if slug == "" {
		return nil, ErrNoBundle
	}
	b, err := s.repo.GetBundle(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
	}
	if err != nil {
		return nil, fmt.Errorf("get bundle %s: %w", slug, err)
	}
	return b, nil
}

// bundleForWrite resolves the bundle of a write and checks the token against
// it. A bundle that does not exist yet is a draft — nothing is stored, and
// its id is a fresh one no read can find: the write creates the bundle in
// its own request, so a refused write leaves no empty bundle behind. A
// token restricted to a list of bundles makes no draft: a slug that is not
// one of them answers as one that does not exist, whichever is true.
func (s *Service) bundleForWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
		return b, bundlePolicy(tok, b)
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	case len(tok.BundleIDs) > 0:
		return nil, err
	}
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	draft := store.DraftBundle(slug, "", "", "0.3", s.bundleSettings())
	if s.baseStores == nil {
		return draft, nil
	}
	// A base in a database of its own is made before the concept's request — never inside it: its database stands
	// when the request is sent to it. A write refused after this leaves the base, empty.
	return s.makeOwnBase(ctx, tok.Name, draft)
}

// bundlePolicy is what a write asks of a stored bundle before anything else: the token's restriction,
// then the bundle's policy — refused before a lease is taken or a path is read, so that no step of a
// task's claim is undone by it.
func bundlePolicy(tok *store.Token, b *store.Bundle) error {
	if err := visible(tok, b); err != nil {
		return err
	}
	return writable(b)
}

// fresh reports whether b is a draft: a bundle no request has stored yet.
// A stored one carries the instant the server made it.
func fresh(b *store.Bundle) bool { return b.CreatedAt.IsZero() }

// importTarget is the bundle an import writes into: a stored one — whose metadata the import
// refreshes when the directory says something else, one request of its own — or a draft that the first
// concept it stores creates — in a database of its own, made before the first request, when the setting is on. The
// answer carries the stored id, and says whether a record was written: the bundle changed then. The refresh goes
// Unawaited: the sequence's one awaited write is the audit row that ends it (store/doc.go). A record that already
// says what the import would write is not sent — in the home, and in the database of a base of its own.
//
// manifest is what the imported index.md states; nil is a file that stated none readably (CAPSA-W008),
// and a stored bundle then keeps the manifest it had. The defaults take the bundle's away: the store
// says what the last import's file said.
func (s *Service) importTarget(ctx context.Context, actor, slug, title, description, version string, manifest *okf.Manifest) (*store.Bundle, bool, error) {
	b, settings, written, err := s.importRecord(ctx, slug, title, description, version, manifest)
	if err != nil {
		return nil, false, err
	}
	if fresh(b) {
		if s.baseStores == nil {
			return b, false, nil
		}
		// Made with a row of its own (bundle.create): the import's row says what the import changed, not this.
		made, err := s.makeOwnBase(ctx, actor, b)
		return made, false, err
	}
	if written {
		if _, err := s.repo.UpsertBundle(ctx, slug, title, description, version, settings, store.Unawaited()); err != nil {
			return nil, false, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
	}
	told, err := s.ownRecord(ctx, b, title, description, version, settings)
	if err != nil {
		return nil, false, err
	}
	return b, written || told, nil
}

// importRecord is importTarget's read: the bundle an import stores into — as stored, or a draft when none
// is — with the settings it keeps there, and whether its own record would be written, which sameRecord
// says of the title, the description, the version and the manifest. Nothing is written here, and no base
// is made: a draft stands for a base the import would create, and a plan (import_dry.go) makes no database.
func (s *Service) importRecord(ctx context.Context, slug, title, description, version string, manifest *okf.Manifest) (b *store.Bundle, settings json.RawMessage, written bool, err error) {
	if version == "" {
		version = "0.3"
	}
	b, err = s.bundle(ctx, slug)
	switch {
	case err == nil:
		kept := manifestOf(b)
		if manifest != nil {
			kept = storedManifest(manifest)
		}
		if settings, err = withManifest(s.bundleSettings(), kept); err != nil {
			return nil, nil, false, err
		}
		return b, settings, !sameRecord(b, title, description, version, settings), nil
	case !errors.Is(err, ErrNoBundle):
		return nil, nil, false, err
	}
	if settings, err = withManifest(s.bundleSettings(), storedManifest(manifest)); err != nil {
		return nil, nil, false, err
	}
	return store.DraftBundle(slug, title, description, version, settings), settings, false, nil
}

// ownRecord tells the row of a base in its own database what an import says of the base, when that row says
// something else. The service reads the home's row alone; the base's own is the database's record of itself, and
// is kept in step so the two never disagree. The row is read first, so a record both rows already say is not
// sent, and a refresh that stopped between the two writes is finished at the next import. It says whether
// something was written. A base of the home has no row of its own: nothing is asked.
func (s *Service) ownRecord(ctx context.Context, b *store.Bundle, title, description, version string, settings json.RawMessage) (bool, error) {
	if s.baseStores == nil || b.Database == "" {
		return false, nil
	}
	st, err := s.storeOf(ctx, b)
	if err != nil {
		return false, err
	}
	own, err := st.GetBundle(ctx, b.Slug)
	if err != nil {
		return false, fmt.Errorf("read the record of %s in its database: %w", b.Slug, err)
	}
	if sameRecord(own, title, description, version, settings) {
		return false, nil
	}
	if _, err := st.UpsertBundle(ctx, b.Slug, title, description, version, settings, store.Unawaited()); err != nil {
		return false, fmt.Errorf("refresh the record of %s in its database: %w", b.Slug, err)
	}
	return true, nil
}

// sameRecord says whether a stored bundle already says what an import would write of it. The settings
// are read as JSON: another writer may have spaced them another way.
func sameRecord(b *store.Bundle, title, description, version string, settings json.RawMessage) bool {
	if b.Title != title || b.Description != description || b.OKFVersion != version {
		return false
	}
	var have, want any
	if json.Unmarshal(b.Settings, &have) != nil || json.Unmarshal(settings, &want) != nil {
		return false
	}
	return reflect.DeepEqual(have, want)
}

// Manifest is what the bundle slug names says of itself: the mapping of a frontmatter field to the
// kind of the edge it makes, and whether the bundle is read-only. A bundle that was never imported
// with a manifest answers the defaults: no mapping, writable.
func (s *Service) Manifest(ctx context.Context, slug string) (okf.Manifest, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return okf.Manifest{}, err
	}
	return bundleManifest(b), nil
}

// bundleManifest reads a bundle's manifest out of its settings; the defaults when it has none, or
// when what is there does not read as one.
func bundleManifest(b *store.Bundle) okf.Manifest {
	var m okf.Manifest
	if raw := manifestOf(b); raw != nil {
		_ = json.Unmarshal(raw, &m)
	}
	if m.Write != okf.WriteReadOnly {
		m.Write = "" // any other policy is writable
	}
	return m
}

// manifestOf is the `manifest` of a bundle's settings as stored; nil when the bundle has none.
func manifestOf(b *store.Bundle) json.RawMessage {
	fields := map[string]json.RawMessage{}
	if json.Unmarshal(b.Settings, &fields) != nil {
		return nil
	}
	return fields["manifest"]
}

// storedManifest is a manifest as the settings hold it; nil for the defaults.
func storedManifest(m *okf.Manifest) json.RawMessage {
	if m == nil || m.IsDefault() {
		return nil
	}
	raw, _ := json.Marshal(m) // a map of strings and a string: it cannot fail
	return raw
}

// withManifest is settings with that under `manifest`: nil takes the key out. Settings with nothing to
// change are answered as they are.
func withManifest(settings, manifest json.RawMessage) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(settings, &fields); err != nil {
		return nil, fmt.Errorf("bundle settings: %w", err)
	}
	if manifest == nil {
		if _, has := fields["manifest"]; !has {
			return settings, nil
		}
		delete(fields, "manifest")
	} else {
		fields["manifest"] = manifest
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("bundle settings: %w", err)
	}
	return raw, nil
}

// CreateBundle makes an empty bundle.
func (s *Service) CreateBundle(ctx context.Context, actor, slug, title, description string) (*store.Bundle, error) {
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	if title == "" {
		title = slug
	}
	if _, err := s.bundle(ctx, slug); err == nil {
		return nil, fmt.Errorf("%w: bundle %s", ErrExists, slug)
	} else if !errors.Is(err, ErrNoBundle) {
		return nil, err
	}
	// A base in a database of its own is made by its own sequence: the registry's row, the database, the base's row
	// in it, the audit row.
	if s.baseStores != nil {
		return s.makeOwnBase(ctx, actor, store.DraftBundle(slug, title, description, "0.3", s.bundleSettings()))
	}
	b, err := s.repo.CreateBundle(ctx, slug, title, description, "0.3", s.bundleSettings(),
		&store.AuditRow{Actor: actor, Action: store.ActionBundleCreate, Extra: map[string]any{"slug": slug}})
	if err != nil {
		return nil, fmt.Errorf("create bundle %s: %w", slug, err)
	}
	return b, nil
}

// UpdateBundle changes the title and the description of a base as they are given — nil leaves one as it stands —,
// by the hand named: below an owner is ErrBelowOwner. They are written and validated as CreateBundle writes and
// validates them — an empty title is the slug — and the slug never changes: it is the record's key. The version and
// the settings stand. The same record again moves nothing and writes no row. The audit row is `bundle.update`, with the slug; a base in a
// database of its own is told what the home says of it, as an import tells it (ownRecord), and a row of its own
// that cannot be written is said by the error, the home's record standing changed: the next import finishes it.
func (s *Service) UpdateBundle(ctx context.Context, actor, slug string, title, description *string, by Standing) (*store.Bundle, error) {
	if by == BelowOwner {
		return nil, ErrBelowOwner
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	name, text := b.Title, b.Description
	if title != nil {
		name = *title
	}
	if description != nil {
		text = *description
	}
	if name == "" {
		name = slug
	}
	if b.Title == name && b.Description == text {
		return b, nil
	}
	stored, err := s.repo.UpdateBundle(ctx, slug, name, text,
		&store.AuditRow{Actor: actor, Action: store.ActionBundleUpdate, Extra: map[string]any{"slug": slug}})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
		}
		return nil, fmt.Errorf("update bundle %s: %w", slug, err)
	}
	if _, err := s.ownRecord(ctx, stored, stored.Title, stored.Description, stored.OKFVersion, stored.Settings); err != nil {
		return nil, fmt.Errorf("the record of %s is changed in the home, and the row of its own database stands as it was: %w", slug, err)
	}
	return stored, nil
}

// ErrConfirmSlug refuses the deletion of a base by an owner's hand without the base's slug typed as the route
// wants it. Nothing is written.
var ErrConfirmSlug = errors.New("capsa: an owner deletes a base under confirm set to the base's own slug")

// DeleteBundleAs removes a bundle as DeleteBundle does, by the hand named: below an owner is ErrBelowOwner. An
// owner's hand deletes under confirm — the base's slug, exactly as the route names it —; without it, or with
// another value, ErrConfirmSlug answers and nothing is written. An administrator's deletes as today, confirm
// or not.
func (s *Service) DeleteBundleAs(ctx context.Context, actor, slug, confirm string, by Standing) error {
	if by == BelowOwner {
		return ErrBelowOwner
	}
	if by == Owner && confirm != slug {
		return ErrConfirmSlug
	}
	return s.DeleteBundle(ctx, actor, slug)
}

// DeleteBundle removes a bundle with everything in it. A base in a database of its own loses its store first; the
// home's row and the grants go as every base's do — one request, with its audit row — and the database is dropped
// after: a row never names a database that is gone, and one the server refused to drop stands without a row, said
// by the error, until an administrator drops it.
func (s *Service) DeleteBundle(ctx context.Context, actor, slug string) error {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	own := s.baseStores != nil && b.Database != ""
	if own {
		s.baseStores.closeNamed(b.Database)
	}
	detail := map[string]any{"slug": slug}
	if own {
		detail["database"] = b.Database
	}
	if err := s.repo.DeleteBundle(ctx, slug, &store.AuditRow{Actor: actor, Action: "bundle.delete", Extra: detail}); err != nil {
		return fmt.Errorf("delete bundle: %w", err)
	}
	if own {
		// A request that opened the store again between the two is ended by WITH (FORCE): its store is taken out too.
		defer s.baseStores.closeNamed(b.Database)
		if err := s.repo.DropDatabase(ctx, b.Database); err != nil {
			return fmt.Errorf("the base %s is deleted, and its database %s stands: %w", slug, b.Database, err)
		}
	}
	return nil
}

// ValidSlug says whether s is a slug — the one grammar, read by every door that keeps the identifier a
// call names. A value that is not a slug is never kept: it may be any text a client sent.
func ValidSlug(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if !slugRune(r) {
			return false
		}
	}
	return true
}

func slugRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
}
