package service

// The succession of a concept: the walk over superseded_by from a deprecated concept to the concept that
// replaces it. A step exists only where a frontmatter names it — nothing is read from similarity or from time.

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The bounds of the walk: past either it ends as unbounded, naming what it reached.
const (
	// MaxSuccessionSteps is how many steps the walk makes: a chain longer than that has no successor named.
	MaxSuccessionSteps = 8
	// MaxSuccessionReads is how many concepts the walk reads: the chain and every other successor its concepts
	// named over their versions.
	MaxSuccessionReads = 32
	// successionVersionsPage is how many versions of a concept the walk reads for the successors they named:
	// the newest, one page.
	successionVersionsPage = 8
)

// Why a walk ended without a successor.
const (
	// SuccessionStopCurrent: the concept asked is not deprecated — there is nothing to follow.
	SuccessionStopCurrent = "current"
	// SuccessionStopNone: a deprecated concept of the chain names no successor.
	SuccessionStopNone = "none"
	// SuccessionStopMissing: a target the base no longer holds.
	SuccessionStopMissing = "missing"
	// SuccessionStopRestricted: a target the caller is not given; the walk names nothing of it.
	SuccessionStopRestricted = "restricted"
	// SuccessionStopCycle: a chain that closes on a concept already met — a self-reference is a cycle of one.
	SuccessionStopCycle = "cycle"
	// SuccessionStopTwoWays: a concept of the chain named, over its versions, more than one successor that still exists.
	SuccessionStopTwoWays = "two_ways"
	// SuccessionStopUnbounded: the walk reached a bound.
	SuccessionStopUnbounded = "unbounded"
)

// errSuccessionRestricted marks a concept the caller is not given; errSuccessionUnbounded, a read past the bound.
var (
	errSuccessionRestricted = errors.New("capsa: concept not given")
	errSuccessionUnbounded  = errors.New("capsa: succession unbounded")
)

// Succession is the walk from a concept over superseded_by: identifiers, statuses and versions only — no title
// and no line of a body. Steps names each concept the walk left, from the concept asked. Successor is the
// current concept one way reached, absent when the walk stopped — and Stop then says why.
type Succession struct {
	Bundle  string           `json:"bundle"`
	Path    string           `json:"path"`
	Status  string           `json:"status"`
	Version int              `json:"version"`
	Steps   []SuccessionStep `json:"steps"`
	// Successor is the end of the walk: a current concept, reached by one way.
	Successor *SuccessionConcept `json:"successor,omitempty"`
	// Stop is why the walk ended without a successor; empty when Successor stands.
	Stop string `json:"stop,omitempty"`
	// Ways are the competing replacements of SuccessionStopTwoWays: the current naming first, then what the
	// versions named. A way the caller is not given is counted and never named.
	Ways []SuccessionConcept `json:"ways,omitempty"`
}

// SuccessionConcept is a concept of the walk as the answer names it.
type SuccessionConcept struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

// SuccessionStep is one step of the chain: the concept left — by its version, the way into the decision as it
// was written — and the concept it names. To is empty when the target is not given: the step names nothing of it.
type SuccessionStep struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	To      string `json:"to,omitempty"`
}

// successionNode is one concept as the walk reads it.
type successionNode struct {
	path    string
	status  string
	version int
	// by is superseded_by as the frontmatter writes it; dir is the concept's directory, from which a target
	// written without a leading slash resolves.
	by, dir string
	// named is what the concept's versions named, as each wrote it: the newest first, the current naming among them.
	named []string
}

// successionSource is what the walk reads, one concept at a time: errSuccessionRestricted for a concept the
// caller is not given, store.ErrNotFound for one the base does not hold.
type successionSource interface {
	node(ctx context.Context, p string) (*successionNode, error)
}

// storeSuccession reads the walk's concepts from the store of the base.
type storeSuccession struct {
	repo     store.Store
	bundleID string
	// given says whether the token is given the base a concept read is of.
	given func(bundleID string) bool
}

// Succession walks superseded_by from a concept to the concept that replaces it. The token's restriction holds at
// every step: a concept it is not given ends the walk, and nothing of it is named; a base it is not given answers
// as an unknown one.
func (s *Service) Succession(ctx context.Context, tok *store.Token, slug, conceptPath string) (*Succession, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	src := &storeSuccession{repo: repo, bundleID: b.ID, given: tok.AllowsBundle}
	out, err := walkSuccession(ctx, src, NormalizePath(conceptPath))
	switch {
	case errors.Is(err, errSuccessionRestricted):
		return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
	case err != nil:
		return nil, err
	}
	out.Bundle = b.Slug
	return out, nil
}

// node answers the concept at p with what its versions named. A concept of a base the token is not given is
// refused before anything of it is read.
func (s *storeSuccession) node(ctx context.Context, p string) (*successionNode, error) {
	c, err := s.repo.GetConcept(ctx, s.bundleID, p)
	if err != nil {
		return nil, fmt.Errorf("succession: get concept: %w", err)
	}
	if !s.given(c.BundleID) {
		return nil, errSuccessionRestricted
	}
	named, err := s.namedOf(ctx, c)
	if err != nil {
		return nil, err
	}
	return &successionNode{path: c.Path, status: c.Status, version: c.Version, by: c.SupersededBy,
		dir: path.Dir(c.Path), named: named}, nil
}

// namedOf reads what a concept's versions named, the newest first: the frontmatter of one page of them, each as
// it was written. A version that does not read as a concept named nothing capsa can follow.
func (s *storeSuccession) namedOf(ctx context.Context, c *store.Concept) ([]string, error) {
	page, err := s.repo.ListVersionsPage(ctx, c.ID, 0, successionVersionsPage)
	if err != nil {
		return nil, fmt.Errorf("succession: list versions: %w", err)
	}
	var named []string
	for _, vs := range page {
		v, err := s.repo.GetVersion(ctx, c.ID, vs.Version)
		if err != nil {
			return nil, fmt.Errorf("succession: get version: %w", err)
		}
		parsed, err := okf.ParseConcept(c.Path, path.Dir(c.Path), []byte(v.Content))
		if err != nil {
			continue
		}
		named = append(named, parsed.SupersededBy)
	}
	return named, nil
}

// successionTarget resolves what a concept's superseded_by names to a concept id, as the bundle's edges resolve
// it: "" when it names nothing in the bundle.
func successionTarget(dir, by string) string {
	p, ok := okf.ResolvePath(dir, by)
	if !ok {
		return ""
	}
	return strings.TrimSuffix(p, ".md")
}

// readSuccession reads one concept of the walk and counts it: past the bound the walk is unbounded.
func readSuccession(ctx context.Context, src successionSource, p string, reads *int) (*successionNode, error) {
	if *reads == MaxSuccessionReads {
		return nil, errSuccessionUnbounded
	}
	*reads++
	return src.node(ctx, p)
}

// otherSuccessors reads what else a concept's versions named, its current naming aside: those the base still
// holds and the caller is given, as ways. One the caller is not given is counted by withheld alone; one the base
// no longer holds is no way.
func otherSuccessors(ctx context.Context, src successionSource, cur *successionNode, current string, reads *int) (ways []SuccessionConcept, withheld int, err error) {
	seen := map[string]bool{current: true}
	for _, by := range cur.named {
		p := successionTarget(cur.dir, by)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		n, err := readSuccession(ctx, src, p, reads)
		switch {
		case errors.Is(err, errSuccessionRestricted):
			withheld++
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return nil, 0, err
		default:
			ways = append(ways, SuccessionConcept{Path: n.path, Status: n.status, Version: n.version})
		}
	}
	return ways, withheld, nil
}

// walkSuccession follows superseded_by from the concept at start. At each concept of the chain the current naming
// is read first: a target the caller is not given ends the walk there, before anything else is read, and nothing
// of it is named. A target the base holds opens the concept's other namings — what its versions named: one that
// still exists is a second way, so no successor is named and both are ways. One way alone makes a step.
func walkSuccession(ctx context.Context, src successionSource, start string) (*Succession, error) {
	out := &Succession{Steps: []SuccessionStep{}}
	reads := 1
	cur, err := src.node(ctx, start)
	if err != nil {
		return nil, err
	}
	out.Path, out.Status, out.Version = cur.path, cur.status, cur.version
	if cur.status != okf.StatusDeprecated {
		out.Stop = SuccessionStopCurrent
		return out, nil
	}
	met := map[string]bool{cur.path: true}
	for {
		if len(out.Steps) == MaxSuccessionSteps {
			out.Stop = SuccessionStopUnbounded
			return out, nil
		}
		step := SuccessionStep{Path: cur.path, Status: cur.status, Version: cur.version}
		target := successionTarget(cur.dir, cur.by)
		if target == "" {
			out.Stop = SuccessionStopNone
			return out, nil
		}
		next, err := readSuccession(ctx, src, target, &reads)
		if errors.Is(err, errSuccessionRestricted) || errors.Is(err, errSuccessionUnbounded) {
			// No step is made: a target that was not read names nothing, and the one not given must stay unnamed.
			out.Stop = stopOf(err)
			return out, nil
		}
		if errors.Is(err, store.ErrNotFound) {
			step.To = target
			out.Steps = append(out.Steps, step)
			out.Stop = SuccessionStopMissing
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		ways, withheld, err := otherSuccessors(ctx, src, cur, target, &reads)
		if errors.Is(err, errSuccessionUnbounded) {
			step.To = target
			out.Steps = append(out.Steps, step)
			out.Stop = SuccessionStopUnbounded
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(ways)+withheld > 0 {
			// No successor is named: the walk stops here, and the ways are listed.
			out.Stop = SuccessionStopTwoWays
			out.Ways = append([]SuccessionConcept{{Path: next.path, Status: next.status, Version: next.version}}, ways...)
			return out, nil
		}
		step.To = target
		out.Steps = append(out.Steps, step)
		if next.status != okf.StatusDeprecated {
			out.Successor = &SuccessionConcept{Path: next.path, Status: next.status, Version: next.version}
			return out, nil
		}
		if met[next.path] {
			out.Stop = SuccessionStopCycle
			return out, nil
		}
		met[next.path] = true
		cur = next
	}
}

// stopOf names the stop of a target the walk could not read.
func stopOf(err error) string {
	if errors.Is(err, errSuccessionRestricted) {
		return SuccessionStopRestricted
	}
	return SuccessionStopUnbounded
}
