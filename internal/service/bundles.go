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
	Chunks  int64 `json:"chunks"`
	Indexed int64 `json:"indexed"`
	// Links is the bundle's edges: how many links leave its concepts for another, whoever made the link — what
	// the import reports as `edges`. A near edge of meaning is not a link and is not counted.
	Links    int64           `json:"links"`
	Settings json.RawMessage `json:"settings"`
	// CreatedAt is the server's time of bundle.create (or of the import that made it).
	CreatedAt time.Time `json:"created_at"`
}

// ListBundles returns every bundle with its counts. One request: the store's listing answers them for every bundle
// together, never a count a bundle. A base in a database of its own has its numbers read there, one request a
// database more (countsOfOwnBases): the home's row of it counts nothing.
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
			Concepts: r.Concepts, Pending: int(r.Pending), Chunks: r.Chunks, Indexed: r.Indexed, Links: r.Links,
			Settings: r.Settings, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// ListBundlesFor is ListBundles under the token's restriction: a bundle the token may not touch is left out,
// as every read of it answers that it is not there (visible). The listing route's one draw of the restriction.
func (s *Service) ListBundlesFor(ctx context.Context, tok *store.Token) ([]BundleInfo, error) {
	out, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	kept := out[:0]
	for i := range out {
		b := store.Bundle{ID: out[i].ID, Slug: out[i].Slug}
		if visible(tok, &b) == nil {
			kept = append(kept, out[i])
		}
	}
	return kept, nil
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
					rows[j].Concepts, rows[j].Pending, rows[j].Chunks, rows[j].Indexed, rows[j].Links = own[k].Concepts, own[k].Pending, own[k].Chunks, own[k].Indexed, own[k].Links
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

// bundleForWrite resolves the bundle of a write and checks the token against it. A bundle that does not exist yet is
// a draft — nothing is stored, and its id is a fresh one no read can find: the write creates the bundle in its own
// request, so a refused write leaves no empty bundle behind. A token restricted to a list of bundles makes no draft:
// a slug that is not one of them answers as one that does not exist, whichever is true.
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
	// A base in a database of its own is made before the concept's request — never inside it: its database stands
	// when the request is sent to it. A write refused after this leaves the base, empty. Only that making is the
	// service's to say: in the home the draft's flag stays off, and the store's write answers whether its own
	// request made the bundle's row.
	b, made, err := s.makeIfOwn(ctx, tok.Name, s.draftBundle(slug, "", ""))
	if err != nil {
		return nil, err
	}
	b.Made = made
	return b, nil
}

// draftBundle is a bundle no request has stored yet: at the version capsa consumes, with this server's settings.
func (s *Service) draftBundle(slug, title, description string) *store.Bundle {
	return store.DraftBundle(slug, title, description, okf.KnownVersion, s.bundleSettings())
}

// makeIfOwn makes a fresh bundle when the base would live in a database of its own, and says so. In the home
// nothing is made: the draft is left to the caller, whose own request stores it.
func (s *Service) makeIfOwn(ctx context.Context, actor string, draft *store.Bundle) (b *store.Bundle, made bool, err error) {
	if s.baseStores == nil {
		return draft, false, nil
	}
	b, err = s.makeOwnBase(ctx, actor, draft)
	return b, true, err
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

// bundleRecord is what a bundle's row carries beside its slug: what an import, a creation or a refresh writes.
type bundleRecord struct {
	Title       string
	Description string
	Version     string
	Settings    json.RawMessage
}

// recordOf is a stored bundle's record.
func recordOf(b *store.Bundle) bundleRecord {
	return bundleRecord{Title: b.Title, Description: b.Description, Version: b.OKFVersion, Settings: b.Settings}
}

// importTarget is the bundle an import writes into: a stored one, or a draft that its first stored concept creates
// — in a database of its own when bases have one, made before the first request. A stored bundle's record is
// refreshed when the directory says something else, by one request of its own, sent unawaited: the sequence's one
// awaited write is the audit row that ends it (internal/store/postgres/audit_write.go). The answer is the stored
// bundle, and it says whether a record was written — the bundle changed then. A record that already says what the
// import would write is not sent — not in the home, and not in the database of a base of its own.
//
// manifest is what the imported index.md states. Nil is a file that stated none readably (CAPSA-W008): a stored
// bundle then keeps the manifest it had. The defaults take the bundle's away — the store says what the last
// import's file said.
func (s *Service) importTarget(ctx context.Context, actor, slug string, want bundleRecord, manifest *okf.Manifest) (*store.Bundle, bool, error) {
	b, rec, written, err := s.importRecord(ctx, slug, want, manifest)
	if err != nil {
		return nil, false, err
	}
	if fresh(b) {
		// Made with a row of its own (bundle.create): the import's row says what the import changed, not this.
		made, _, err := s.makeIfOwn(ctx, actor, b)
		return made, false, err
	}
	if written {
		if _, err := s.repo.UpsertBundle(ctx, slug, rec.Title, rec.Description, rec.Version, rec.Settings, store.Unawaited()); err != nil {
			return nil, false, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
	}
	told, err := s.ownRecord(ctx, b, rec)
	if err != nil {
		return nil, false, err
	}
	return b, written || told, nil
}

// importRecord is the read before an import writes: the bundle it stores into, as stored or as a draft, with the
// record that would be written of it — its settings made under the manifest kept — and whether that record differs
// from the stored one (sameRecord). Nothing is written and no base is made: a draft stands for the base an import
// would create, and a plan (import_dry.go) makes no database.
func (s *Service) importRecord(ctx context.Context, slug string, want bundleRecord, manifest *okf.Manifest) (b *store.Bundle, rec bundleRecord, written bool, err error) {
	rec = want
	if rec.Version == "" {
		rec.Version = okf.KnownVersion
	}
	b, err = s.bundle(ctx, slug)
	switch {
	case err == nil:
		kept := manifestOf(b)
		if manifest != nil {
			kept = storedManifest(manifest)
		}
		if rec.Settings, err = withManifest(s.bundleSettings(), kept); err != nil {
			return nil, bundleRecord{}, false, err
		}
		return b, rec, !sameRecord(b, rec), nil
	case !errors.Is(err, ErrNoBundle):
		return nil, bundleRecord{}, false, err
	}
	if rec.Settings, err = withManifest(s.bundleSettings(), storedManifest(manifest)); err != nil {
		return nil, bundleRecord{}, false, err
	}
	return store.DraftBundle(slug, rec.Title, rec.Description, rec.Version, rec.Settings), rec, false, nil
}

// ownRecord writes a base's record into the row of its own database when that row says something else, and says
// whether it wrote. The service reads the home's row alone; the base's own row is the database's record of itself,
// kept in step so the two never disagree. The row is read first, so a record both rows already say is not sent, and
// a refresh that stopped between the two writes is finished by the next import. A base of the home has no row of
// its own: nothing is asked.
func (s *Service) ownRecord(ctx context.Context, b *store.Bundle, rec bundleRecord) (bool, error) {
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
	if sameRecord(own, rec) {
		return false, nil
	}
	if _, err := st.UpsertBundle(ctx, b.Slug, rec.Title, rec.Description, rec.Version, rec.Settings, store.Unawaited()); err != nil {
		return false, fmt.Errorf("refresh the record of %s in its database: %w", b.Slug, err)
	}
	return true, nil
}

// sameRecord says whether a stored bundle already carries a record. The settings are compared as JSON: another
// writer may have spaced them another way.
func sameRecord(b *store.Bundle, rec bundleRecord) bool {
	if b.Title != rec.Title || b.Description != rec.Description || b.OKFVersion != rec.Version {
		return false
	}
	var have, want any
	if json.Unmarshal(b.Settings, &have) != nil || json.Unmarshal(rec.Settings, &want) != nil {
		return false
	}
	return reflect.DeepEqual(have, want)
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
	draft := s.draftBundle(slug, title, description)
	// A base in a database of its own is made by its own sequence: the registry's row, the database, the base's row
	// in it, the audit row.
	if b, made, err := s.makeIfOwn(ctx, actor, draft); made {
		return b, err
	}
	b, err := s.repo.CreateBundle(ctx, slug, title, description, draft.OKFVersion, draft.Settings,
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
	if _, err := s.ownRecord(ctx, stored, recordOf(stored)); err != nil {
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
// by the error, until an administrator drops it. The bytes of its files leave the file store after the row, once
// no base cites them; what the base's rows cited is read before the door — a read that fails is logged and
// answers nothing, and the worker's sweep takes the bytes.
func (s *Service) DeleteBundle(ctx context.Context, actor, slug string) error {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	freed := s.hashesOfBase(ctx, b)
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
	s.releaseFiles(ctx, freed, "a deleted base")
	return nil
}

// hashesOfBase is what a base's rows cite in the file store, read where the base lives — the home, or a database
// of its own. A read that fails is one line and answers nothing: the bytes are the sweep's then, and a base whose
// database cannot be opened is deleted as every base's is.
func (s *Service) hashesOfBase(ctx context.Context, b *store.Bundle) []string {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		s.logger.Warn("capsa: what a base's files cite in the file store could not be read; the bytes are the sweep's", "base", b.Slug, "error", err)
		return nil
	}
	freed, err := repo.HashesOfBase(ctx, b)
	if err != nil {
		s.logger.Warn("capsa: what a base's files cite in the file store could not be read; the bytes are the sweep's", "base", b.Slug, "error", err)
		return nil
	}
	return freed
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
