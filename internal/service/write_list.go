package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ConceptWrite is one concept of a list PutConcepts stores in one request: its path, its whole file content,
// and the options of its own write — the version it expects, above all.
type ConceptWrite struct {
	Path    string
	Content string
	Opts    []WriteOption
}

// ItemError is the refusal of one item of a list: its place in the list (Index, from zero) and its path,
// around the answer its write alone would give. errors.Is and errors.As read through it.
type ItemError struct {
	Index int
	Path  string
	Err   error
}

func (e *ItemError) Error() string { return e.Err.Error() }
func (e *ItemError) Unwrap() error { return e.Err }

// ErrPathTwice marks a path named twice in one list: a list is refused, never stored twice under one path.
var ErrPathTwice = errors.New("capsa: a path named twice in the list")

// PutConcepts stores concepts in ONE request of the store. Every item is prepared as PutConcept prepares one
// — its path, its file, the decisions against what is stored under its path — and all of them are written
// together, each with its chunks, its links and its own audit row: every item lands or none does. Each item is
// under its own ExpectVersion; one whose content is unchanged stores nothing. A refused item refuses the list
// with an ItemError that names it and the reason PutConcept would give; a version conflict of an item that
// checked nothing and met a concept is read and decided again, as a single write is — and one of an item that
// went out as a creation is the answer, as a single write's is. The policy stands before anything is
// prepared: a token without the scope, or a base it may not write, stores nothing.
func (s *Service) PutConcepts(ctx context.Context, tok *store.Token, slug string, list []ConceptWrite) ([]*ConceptView, error) {
	views, _, err := s.putList(ctx, tok, slug, list)
	return views, err
}

// listItem is one item of a list as the service prepares it: the normalised path, the parsed file, the options
// of its write, and — once decided — the row to write and what the write met.
type listItem struct {
	p           string
	c           *okf.Concept
	o           writeOptions
	row, stored *store.Concept
}

// putList is PutConcepts with the bundle as stored beside the views.
//
// The store is the base's (storeOf), as a single write's is: a base in a database of its own is read,
// decided and written there.
func (s *Service) putList(ctx context.Context, tok *store.Token, slug string, list []ConceptWrite) ([]*ConceptView, *store.Bundle, error) {
	if err := mayWrite(tok); err != nil {
		return nil, nil, err
	}
	// The policy stands before anything is prepared: the scope above, then the base — the token's restriction
	// on it, and its own.
	b, _, _, err := s.resolveWrite(ctx, tok, slug, writeOptions{})
	if err != nil {
		return nil, nil, err
	}
	if err := writable(b); err != nil {
		return nil, nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	items, err := parseList(list)
	if err != nil || len(items) == 0 {
		return nil, b, err
	}
	var decided []*listItem
	var results []store.UpsertConceptResult
	var ws []store.ConceptWrite
	var at int
	// attempts counts the passes made in the store the base is in now: a list sent again into the base's
	// database starts a count of its own, so the version conflicts met in the home leave it every attempt.
	attempts, moved := 0, false
	for attempts < writeAttempts {
		attempts++
		ws, decided, err = s.decideList(ctx, tok, repo, b, items)
		if err != nil {
			// The home may hold nothing of an item because the base moved since the store was chosen: the
			// registry is asked, and the list is read and decided again in the database it names.
			current, other, merr := s.askMoved(ctx, b, moved)
			if merr != nil {
				return nil, nil, merr
			}
			if other != nil {
				b, repo, moved, attempts = current, other, true, 0
				continue
			}
			return nil, nil, err
		}
		results, at, err = repo.UpsertConceptsIn(ctx, ws, b, tok.Name)
		if err == nil {
			b = s.storedBundleOf(ctx, slug, b)
			views, err := s.writtenList(ctx, b, decided, results)
			return views, b, err
		}
		if errors.Is(err, store.ErrMoved) && !moved {
			// The base was moved while the list waited at its row: nothing landed here. The list is read,
			// decided and written again in the database the registry names now, once.
			current, other, merr := s.movedTo(ctx, b)
			if merr != nil {
				return nil, nil, merr
			}
			b, repo, moved, attempts = current, other, true, 0
			continue
		}
		// The write's answer: a checked conflict, a creation's, a lease, a failure — or the write itself. Nothing landed.
		if !errors.Is(err, store.ErrVersionConflict) || items[at].o.versionChecked || ws[at].Options.MustNotExist {
			break
		}
		// An item that checked nothing met a concept, moved on since: read again, decide again.
	}
	return nil, nil, s.listAnswer(ctx, repo, tok, decided, at, err)
}

// parseList prepares each item as putConceptResult prepares one — the version, the path, the file — and
// refuses a path named twice.
func parseList(list []ConceptWrite) ([]*listItem, error) {
	items := make([]*listItem, 0, len(list))
	seen := make(map[string]int, len(list))
	for i := range list {
		it := &listItem{o: writeOpts(list[i].Opts)}
		if it.o.versionChecked && it.o.expectedVersion < 0 {
			return nil, &ItemError{i, list[i].Path, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, it.o.expectedVersion)}
		}
		if err := validatePath(list[i].Path); err != nil {
			return nil, &ItemError{Index: i, Path: list[i].Path, Err: err}
		}
		it.p = NormalizePath(list[i].Path)
		if first, twice := seen[it.p]; twice {
			return nil, &ItemError{Index: i, Path: it.p, Err: fmt.Errorf("%w: also item %d", ErrPathTwice, first+1)}
		}
		seen[it.p] = i
		c, err := parse(it.p, list[i].Content)
		if err != nil {
			return nil, &ItemError{Index: i, Path: it.p, Err: err}
		}
		it.c = c
		items = append(items, it)
	}
	return items, nil
}

// decideList is decideConcept for each item of a list, against what is stored under its path: the row to write,
// what the write met, and the repository's view of the write.
func (s *Service) decideList(ctx context.Context, tok *store.Token, repo store.Store, b *store.Bundle, items []*listItem) ([]store.ConceptWrite, []*listItem, error) {
	ws := make([]store.ConceptWrite, len(items))
	for i, it := range items {
		next, row, stored, err := s.decideConcept(ctx, tok, repo, b, it.p, it.c, nil, false, false)
		if err != nil {
			return nil, items, &ItemError{Index: i, Path: it.p, Err: err}
		}
		if err := mayWriteReceipt(tok, stored, next, it.o.taskFields); err != nil {
			return nil, items, &ItemError{Index: i, Path: it.p, Err: err}
		}
		it.c, it.row, it.stored = next, row, stored
		ws[i] = store.ConceptWrite{Concept: row, Options: storeWrite(tok, &it.o, next, stored, bundleManifest(b))}
	}
	return ws, items, nil
}

// listAnswer is the error of a list that did not land: the item the store named, and its reason worded as
// the single write words the same refusal. An error no item owns is the list's own.
func (s *Service) listAnswer(ctx context.Context, repo store.Store, tok *store.Token, items []*listItem, at int, err error) error {
	if at < 0 || at >= len(items) {
		return fmt.Errorf("put concepts: %w", err)
	}
	return &ItemError{Index: at, Path: items[at].p, Err: s.writeAnswer(ctx, repo, tok, items[at].stored, err)}
}

// writtenList is what comes after a list's request, for each item as after a single write's: the link step of
// a created path, the concept indexed when it changed, and the view.
func (s *Service) writtenList(ctx context.Context, b *store.Bundle, items []*listItem, results []store.UpsertConceptResult) ([]*ConceptView, error) {
	views := make([]*ConceptView, len(items))
	for i, it := range items {
		v, _, err := s.written(ctx, b, it.row, results[i], false)
		if err != nil {
			return nil, &ItemError{Index: i, Path: it.p, Err: err}
		}
		views[i] = v
	}
	return views, nil
}
