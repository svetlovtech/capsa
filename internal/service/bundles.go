package service

// Bundles: the listing with its counts, the drafts a write creates, the stored ones, and what a slug may be

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	// Pending counts the chunks waiting for the configured model: no vector
	// yet, or one another model made, or one of no recorded model (they are
	// made again, and count as pending until then — what a model switch or
	// an upgrade looks like before `capsa index` has run;
	// Stats.StaleEmbeddings says how many of them carry a stale vector).
	Pending int `json:"pending_chunks"`
	// Chunks is every chunk of the bundle; Indexed those with a vector of the
	// configured identity — «chunks indexed of all» is the pair.
	Chunks  int64 `json:"chunks"`
	Indexed int64 `json:"indexed"`
	// EpisodesWaiting is the bundle's queue: notes memory_remember wrote
	// that no agent consolidated yet.
	EpisodesWaiting int64           `json:"episodes_waiting"`
	Settings        json.RawMessage `json:"settings"`
	// CreatedAt is the server's time of bundle.create (or of the import
	// that made it).
	CreatedAt time.Time `json:"created_at"`
}

// ListBundles returns every bundle with its counts. One request: the store's
// listing answers the concepts, the pending and the indexed chunks and the
// waiting episodes of every bundle together — never a count a bundle, which
// was 1 + 2N requests for N bundles.
func (s *Service) ListBundles(ctx context.Context) ([]BundleInfo, error) {
	rows, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	out := make([]BundleInfo, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, BundleInfo{ID: r.ID, Slug: r.Slug, Title: r.Title, Description: r.Description, OKFVersion: r.OKFVersion,
			Concepts: r.Concepts, Pending: int(r.Pending), Chunks: r.Chunks, Indexed: r.Indexed, EpisodesWaiting: r.Waiting,
			Settings: r.Settings, CreatedAt: r.CreatedAt})
	}
	return out, nil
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
// its id is a fresh one no read can find: the write creates the bundle in its
// own request (store.UpsertConceptIn), so a refused write leaves no empty
// bundle behind. A token restricted to a list of bundles holds existing ones
// by definition, so it may not write into a bundle that is not there.
func (s *Service) bundleForWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
		return b, allowed(tok, b)
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	case len(tok.BundleIDs) > 0:
		return nil, fmt.Errorf("%w: %s is not one of the token's bundles", ErrForbidden, slug)
	}
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	return store.DraftBundle(slug, "", "", "0.3", s.bundleSettings()), nil
}

// fresh reports whether b is a draft: a bundle no request has stored yet. A
// stored one carries the instant the server made it.
func fresh(b *store.Bundle) bool { return b.CreatedAt.IsZero() }

// importTarget is the bundle an import writes into: a stored one — whose
// metadata the import refreshes, one request of its own, as it always did —
// or a draft that the first concept it stores creates. An import that stores
// nothing creates nothing. The answer carries the stored id, never the one
// of a refresh: the request of a refresh keeps the node it found.
//
// The refresh goes Unawaited: it is one of the import's own requests, and
// the sequence's one awaited write is the audit row that ends it (store/doc.go,
// "A sequence of requests"). A run that writes no row leaves the refresh to the
// log's next flush, and nothing is lost that the next import does not write
// again: the metadata as the directory has it.
func (s *Service) importTarget(ctx context.Context, slug, title, description, version string) (*store.Bundle, error) {
	if version == "" {
		version = "0.3"
	}
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
		if _, err := s.repo.UpsertBundle(ctx, slug, title, description, version, s.bundleSettings(), store.Unawaited()); err != nil {
			return nil, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
		return b, nil
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	}
	return store.DraftBundle(slug, title, description, version, s.bundleSettings()), nil
}

// CreateBundle makes an empty bundle.
func (s *Service) CreateBundle(ctx context.Context, actor, slug, title, description string) (*store.Bundle, error) {
	if !validSlug(slug) {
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
	if _, err := s.bundle(ctx, slug); err == nil {
		return nil, fmt.Errorf("%w: bundle %s", ErrExists, slug)
	} else if !errors.Is(err, ErrNoBundle) {
		return nil, err
	}
	b, err := s.repo.CreateBundle(ctx, slug, title, description, "0.3", s.bundleSettings(),
		&store.AuditRow{Actor: actor, Action: "bundle.create", Extra: map[string]any{"slug": slug}})
	if err != nil {
		return nil, fmt.Errorf("create bundle %s: %w", slug, err)
	}
	return b, nil
}

// DeleteBundle removes a bundle with everything in it.
func (s *Service) DeleteBundle(ctx context.Context, actor, slug string) error {
	if _, err := s.bundle(ctx, slug); err != nil {
		return err
	}
	err := s.repo.DeleteBundle(ctx, slug, &store.AuditRow{Actor: actor, Action: "bundle.delete", Extra: map[string]any{"slug": slug}})
	if err != nil {
		return fmt.Errorf("delete bundle: %w", err)
	}
	return nil
}

func validSlug(s string) bool {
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
