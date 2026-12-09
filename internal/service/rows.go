package service

// A parsed concept onto the rows the store takes — the concept, its chunks, the episodes it cites, its links — and the links made again from stored files

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// conceptRow maps a parsed concept onto its stored row.
func (s *Service) conceptRow(bundleID string, c *okf.Concept) *store.Concept {
	fm, err := json.Marshal(c.Frontmatter)
	if err != nil {
		// A frontmatter that does not serialize (non-string keys) is stored
		// as the raw text of the block instead of refusing the concept.
		//nolint:errchkjson // the fallback below is always marshalable
		fm, _ = json.Marshal(map[string]string{"_raw": c.Content[:min(len(c.Content), 8192)]})
	}
	title := c.Title
	if title == "" {
		title = path.Base(c.ID)
	}
	return &store.Concept{
		BundleID: bundleID, Path: c.ID, Type: c.Type, Title: title, Description: c.Description, Tags: c.Tags,
		Status: c.Status, StaleAfter: c.StaleAfter, StaleMalformed: c.StaleMalformed, SupersededBy: c.SupersededBy,
		TrustTier: c.TrustTier(), Frontmatter: fm, Body: c.Body, Content: c.Content, ContentHash: hash(c.Content),
		Rank: c.TaskRank(),
	}
}

// chunkInputs splits a body into the chunks the service stores.
func chunkInputs(body string) []store.ChunkInput {
	chunks := okf.ChunkBody(body, okf.DefaultChunkOptions())
	out := make([]store.ChunkInput, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, store.ChunkInput{Ord: c.Ord, Heading: c.Heading, Text: c.Text})
	}
	return out
}

// citedEpisodes is the episodes a concept's file cites (x-capsa-derived-from): an
// empty set, never nil, when it cites none. The store (concepts_write.go)
// drops the old edges under a non-empty set only today, so an empty one
// leaves them until that guard is widened.
func citedEpisodes(c *okf.Concept) []int64 {
	if ids := derivedFromOf(c.Frontmatter); ids != nil {
		return ids
	}
	return []int64{}
}

// linkInputs is what a concept's file says its own links are: the kinds
// okf.Bundle.Edges stores — link, source, resource, superseded_by and
// depends_on — and the kinds the bundle's manifest maps a frontmatter field
// to, each target a bundle-relative concept path. A link to a path that is
// not there is not an edge, and becomes one when the path is written or the
// relink pass runs.
func linkInputs(c *okf.Concept, m okf.Manifest) []store.LinkInput {
	var out []store.LinkInput
	add := func(target, kind string) {
		if p, ok := okf.ResolvePath(c.Dir, target); ok {
			out = append(out, store.LinkInput{Kind: kind, Path: strings.TrimSuffix(p, ".md")})
		}
	}
	for _, l := range c.Links {
		add(l, okf.EdgeLink)
	}
	if c.SupersededBy != "" {
		add(c.SupersededBy, okf.EdgeSupersededBy)
	}
	if r, ok := c.Frontmatter["resource"]; ok {
		add(fmt.Sprint(r), okf.EdgeResource)
	}
	for _, src := range c.Sources {
		add(src.Resource, okf.EdgeSource)
	}
	// A dependency is already a concept id (DependsOn normalizes it).
	for _, dep := range c.DependsOn() {
		out = append(out, store.LinkInput{Kind: okf.EdgeDependsOn, Path: dep})
	}
	for _, e := range c.MappedEdges(m.Links) {
		out = append(out, store.LinkInput{Kind: e.Kind, Path: e.To})
	}
	return out
}

// linksOfStored is the parser the relink pass hands the store
// (store.RelinkBundle): the links a stored file says its concept has, under
// the bundle's manifest.
func linksOfStored(src store.RelinkSource, m okf.Manifest) ([]store.LinkInput, error) {
	c, err := okf.ParseConcept(src.Path, path.Dir(src.Path), []byte(src.Content))
	if err != nil {
		return []store.LinkInput{}, nil //nolint:nilerr // a stored non-concept (should not happen): no links to make edges
	}
	return linkInputs(c, m), nil
}

// relinkBundle links every concept of the bundle again from its stored file,
// under the bundle's manifest.
func (s *Service) relinkBundle(ctx context.Context, slug string, opts ...store.SendOption) (int, error) {
	m, err := s.Manifest(ctx, slug)
	if err != nil {
		return 0, wrap("relink bundle", err)
	}
	return s.relinkBundleWith(ctx, slug, m, opts...)
}

// relinkBundleWith links every concept of the bundle again from its stored
// file, under the manifest the caller read: a pass over many bundles reads
// each one's once, with its row. A concept's own links are replaced at its
// version inside one request, so two passes agree and nothing is locked. It
// answers how many links became edges. The mode is the caller's: a pass of
// its own (RelinkAll) sends every request unawaited but the last; an import
// hands Unawaited.
func (s *Service) relinkBundleWith(ctx context.Context, slug string, m okf.Manifest, opts ...store.SendOption) (int, error) {
	edges, err := s.repo.RelinkBundle(ctx, slug, "", func(src store.RelinkSource) ([]store.LinkInput, error) {
		return linksOfStored(src, m)
	}, opts...)
	return edges, wrap("relink bundle", err)
}

// RelinkAll is the relink pass: every bundle is linked again from its stored
// files — what the server runs once at its start, for a write that stopped
// between its two steps. A bundle's failure ends the pass with what was
// done before it — counted, as the answer says — and the next start tries again.
func (s *Service) RelinkAll(ctx context.Context) (bundles, edges int, err error) {
	rows, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return 0, 0, fmt.Errorf("list bundles: %w", err)
	}
	for i := range rows {
		n, err := s.relinkBundleWith(ctx, rows[i].Slug, bundleManifest(&rows[i].Bundle))
		if err != nil {
			return bundles, edges, fmt.Errorf("relink %s: %w", rows[i].Slug, err)
		}
		bundles++
		edges += n
	}
	return bundles, edges, nil
}
