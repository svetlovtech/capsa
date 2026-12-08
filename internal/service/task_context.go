package service

// The context of a claim: what the memory holds on the task — the concepts
// nearest to its title, and its dependencies

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// taskContextHits is how many concepts the context of a claim answers: the
// nearest to the task's title, and no more.
const taskContextHits = 5

// noTitleReason is what the context says when the task has no title to
// search by.
const noTitleReason = "the task has no title to search by"

// TaskContext is what the memory holds on a task: the concepts nearest to
// its title, and the task's dependencies as the listing shows them. The
// concepts are one search — the call memory_search makes, by the title alone
// (never the body: it is long, and a query's vector is one call), with a
// configured reranker left out. No model is called: the one embedding is the
// search's own. Mode and Fallback say which leg answered as memory_search
// does ("fts" and the reason without an embeddings provider); a task without
// a title answers no concept, with the reason.
type TaskContext struct {
	Mode      string     `json:"mode"`
	Fallback  string     `json:"fallback_reason,omitempty"`
	Related   []Hit      `json:"related"`
	DependsOn []TaskView `json:"depends_on"`
	BlockedBy []TaskView `json:"blocked_by"`
}

// TaskContext reads the context of the task at path: a read of its own, made
// after a claim and never inside its request. It writes nothing — the search
// leaves the query log alone (Query.Unlogged), the log being the searches an
// agent asked for, and the claim being audited as task.claim already. A Task
// is not current knowledge, so the search never answers one; the task itself
// is left out all the same, and the token's bundle restriction holds as on
// every read: a foreign bundle is ErrNoBundle, like an unknown one.
func (s *Service) TaskContext(ctx context.Context, tok *store.Token, slug, conceptPath string) (*TaskContext, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	out := &TaskContext{Related: []Hit{}, DependsOn: []TaskView{}, BlockedBy: []TaskView{}}
	if title := strings.TrimSpace(c.Title); title == "" {
		out.Fallback = noTitleReason
	} else {
		res, err := s.Search(ctx, tok, &Query{Text: title, Bundle: b.Slug, Limit: taskContextHits, SkipRerank: true, Unlogged: true})
		if err != nil {
			return nil, wrap("the context's search", err)
		}
		out.Mode, out.Fallback = res.Mode, res.Fallback
		for i := range res.Hits {
			if res.Hits[i].Bundle != b.Slug || res.Hits[i].Path != c.Path {
				out.Related = append(out.Related, res.Hits[i])
			}
		}
	}
	if err := s.contextDependencies(ctx, b, c, out); err != nil {
		return nil, err
	}
	return out, nil
}

// contextDependencies fills a context with the task's dependencies — every
// one, and the ones not done yet — as the listing shows them: path, title,
// status, and whether each is ready. The bundle's tasks are read once, as
// the board reads them, and the views are built by the listing's own three
// reads.
func (s *Service) contextDependencies(ctx context.Context, b *store.Bundle, c *store.Concept, out *TaskContext) error {
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	if err != nil {
		return wrap("the context's dependencies", err)
	}
	views, err := s.taskViews(ctx, b, rows)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(views, func(v TaskView) bool { return v.Path == c.Path })
	if i < 0 {
		return fmt.Errorf("%w: %s", store.ErrNotFound, c.Path)
	}
	byPath := make(map[string]TaskView, len(views))
	for i := range views {
		byPath[views[i].Path] = views[i]
	}
	for _, list := range []struct {
		paths []string
		into  *[]TaskView
	}{{views[i].DependsOn, &out.DependsOn}, {views[i].BlockedBy, &out.BlockedBy}} {
		for _, p := range list.paths {
			if v, ok := byPath[p]; ok {
				*list.into = append(*list.into, v)
			}
		}
	}
	return nil
}
