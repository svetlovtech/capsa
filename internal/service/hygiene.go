package service

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// hygieneRows is how many rows a by-dimension table keeps, hygieneKeys how
// many unknown keys the summary names, hygieneWanted how many missing
// targets: the most first, a tie in the order the report or the key gives.
const (
	hygieneRows   = 10
	hygieneKeys   = 10
	hygieneWanted = 5
)

// The key of a row whose concepts have no folder (the bundle's root), no
// type or no writer.
const (
	hygieneRoot = "."
	hygieneNone = "(none)"
)

// The rules a summary counts, one signal a rule.
const (
	ruleIsland        = "CAPSA-I015"
	ruleUnknownKey    = "CAPSA-W005"
	ruleGiant         = "CAPSA-W006"
	ruleOneWordTitle  = "CAPSA-I016"
	ruleSharedTitle   = "CAPSA-I017"
	ruleNoDescription = "OKF-I002"
	ruleUnverified    = "OKF-I003"
	ruleStale         = "OKF-I005"
	ruleDanglingLink  = "OKF-I007"
)

// unknownKeyPrefix is how a CAPSA-W005 message begins: the key's name,
// quoted, comes first.
const unknownKeyPrefix = "the key "

// HygieneGroup is one row of a by-dimension table: the concepts of one
// folder, type or writer, and how many of them carry each signal. The share
// is the row's to read: a row carries its concepts, so a reader sees a
// folder of 176 concepts with 156 islands.
type HygieneGroup struct {
	Key           string `json:"key"`
	Concepts      int    `json:"concepts"`
	Islands       int    `json:"islands"`
	UnknownKeys   int    `json:"unknown_keys"`
	Giants        int    `json:"giants"`
	OneWordTitles int    `json:"one_word_titles"`
	NoDescription int    `json:"no_description"`
}

// HygieneKey is an unknown frontmatter key and how many concepts carry it.
type HygieneKey struct {
	Key      string `json:"key"`
	Concepts int    `json:"concepts"`
}

// HygieneBacklog is the bundle's consolidation queue, read without a page
// of notes: how many episodes wait and when the oldest of them happened.
type HygieneBacklog struct {
	EpisodesWaiting int        `json:"episodes_waiting"`
	OldestAt        *time.Time `json:"oldest_at,omitempty"`
}

// Hygiene says where the mess of a stored bundle is: not a finding a line,
// but the counts — of the whole bundle, then by folder, by type and by
// writer — which is what tells whose template forgets links. Counts and
// identifiers only leave the service: no body, no title, no description (a
// folder, a type, a key's name and a writer are identifiers, as the change
// feed's are).
type Hygiene struct {
	Bundle   string `json:"bundle"`
	Concepts int    `json:"concepts"`
	// Current is how many concepts are current knowledge: draft or stable.
	Current  int `json:"current"`
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Infos    int `json:"infos"`
	// Islands, Giants, OneWordTitles, SharedTitles, NoDescription,
	// Unverified, Stale and DanglingLinks are the findings of each rule: one
	// concept makes at most one, except a shared title and a dangling link.
	Islands int `json:"islands"`
	// UnknownKeys is how many CAPSA-W005 findings there are — a concept with
	// two unknown keys counts two — and Keys names the keys.
	UnknownKeys   int `json:"unknown_keys"`
	Giants        int `json:"giants"`
	OneWordTitles int `json:"one_word_titles"`
	SharedTitles  int `json:"shared_titles"`
	NoDescription int `json:"no_description"`
	Unverified    int `json:"unverified"`
	Stale         int `json:"stale"`
	// DanglingLinks is how many OKF-I007 findings there are; MissingTargets
	// is how many targets they resolve to, and MostWanted the first five.
	DanglingLinks  int                 `json:"dangling_links"`
	MissingTargets int                 `json:"missing_targets"`
	MostWanted     []okf.MissingTarget `json:"most_wanted"`
	Keys           []HygieneKey        `json:"keys"`
	ByFolder       []HygieneGroup      `json:"by_folder"`
	ByType         []HygieneGroup      `json:"by_type"`
	ByWriter       []HygieneGroup      `json:"by_writer"`
	Backlog        HygieneBacklog      `json:"backlog"`
}

// Hygiene summarizes the hygiene of a stored bundle: one lint of it, as
// LintBundle makes it, and the frontmatter of its concepts. A bundle the
// token may not read answers ErrNoBundle, exactly like an unknown one.
func (s *Service) Hygiene(ctx context.Context, tok *store.Token, slug string) (*Hygiene, error) {
	_, h, err := s.lintWithHygiene(ctx, tok, slug)
	return h, err
}

// LintHygieneAs is LintBundleAs and the hygiene of the bundle in one read
// of its concepts, on the CLI's behalf: no calling token, so every bundle is
// visible.
func (s *Service) LintHygieneAs(ctx context.Context, slug string) (*LintReport, *Hygiene, error) {
	return s.lintWithHygiene(ctx, &store.Token{Name: "cli"}, slug)
}

// lintWithHygiene is the one read behind Hygiene: the bundle as the linter
// needs it — every concept with its content, parsed — linted once, and the
// summary built over the report and the parsed concepts.
func (s *Service) lintWithHygiene(ctx context.Context, tok *store.Token, slug string) (*LintReport, *Hygiene, error) {
	b, scan, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	rep, err := okf.LintBundle(scan, okf.LintOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	waiting, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("hygiene bundle %s: %w", slug, err)
	}
	report := &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: LintSourceStored, LintReport: *rep}
	return report, summarizeHygiene(b.Slug, scan.Concepts, rep, waiting, oldest), nil
}

// dimensions is the three by-dimension tables of a summary, in the order
// the answer carries them: folder, type, writer.
type dimensions [3]map[string]*HygieneGroup

// rowOf is the row of a concept in every table, made when it is not there.
func (d *dimensions) rowOf(c *okf.Concept) [3]*HygieneGroup {
	keys := [3]string{folderOf(c), typeOf(c), writerOf(c)}
	var rows [3]*HygieneGroup
	for i, k := range keys {
		if d[i] == nil {
			d[i] = map[string]*HygieneGroup{}
		}
		g, ok := d[i][k]
		if !ok {
			g = &HygieneGroup{Key: k}
			d[i][k] = g
		}
		rows[i] = g
	}
	return rows
}

// summarizeHygiene builds the summary over a bundle's parsed concepts and
// its lint report: the counts of the whole bundle, the rows by folder, by
// type and by writer, and the unknown keys most used.
func summarizeHygiene(slug string, concepts []*okf.Concept, rep *okf.LintReport, waiting int, oldest time.Time) *Hygiene {
	h := &Hygiene{Bundle: slug, Concepts: len(concepts), Errors: rep.Errors, Warnings: rep.Warnings, Infos: rep.Infos,
		MostWanted: []okf.MissingTarget{}, Keys: []HygieneKey{}, ByFolder: []HygieneGroup{}, ByType: []HygieneGroup{},
		ByWriter: []HygieneGroup{}, Backlog: HygieneBacklog{EpisodesWaiting: waiting}}
	if !oldest.IsZero() {
		at := oldest.UTC()
		h.Backlog.OldestAt = &at
	}
	var d dimensions
	byID := make(map[string]*okf.Concept, len(concepts))
	for _, c := range concepts {
		byID[c.ID] = c
		if c.IsCurrent() {
			h.Current++
		}
		for _, g := range d.rowOf(c) {
			g.Concepts++
		}
	}
	carries := carried{}
	for _, f := range rep.Findings {
		h.count(f.Rule)
		c, ok := byID[strings.TrimSuffix(f.Path, ".md")]
		if !ok {
			continue // the bundle's own finding, or a file that is not a concept
		}
		for _, g := range d.rowOf(c) {
			g.count(f.Rule)
		}
		carries.add(c.ID, &f)
	}
	h.Keys = topKeys(carries.use())
	h.ByFolder, h.ByType, h.ByWriter = topRows(d[0]), topRows(d[1]), topRows(d[2])
	h.MissingTargets = len(rep.MissingTargets)
	h.MostWanted = append(h.MostWanted, rep.MissingTargets[:min(hygieneWanted, len(rep.MissingTargets))]...)
	return h
}

// carried is the unknown frontmatter keys the concepts carry, a concept's
// each once.
type carried map[string]map[string]bool

// add notes a finding of a concept: an unknown key (CAPSA-W005) is one,
// under the name its message quotes.
func (k carried) add(id string, f *okf.Finding) {
	if f.Rule != ruleUnknownKey {
		return
	}
	key := unknownKeyOf(f.Message)
	if key == "" {
		return
	}
	if k[id] == nil {
		k[id] = map[string]bool{}
	}
	k[id][key] = true
}

// use is how many concepts carry each key.
func (k carried) use() map[string]int {
	use := map[string]int{}
	for _, ks := range k {
		for key := range ks {
			use[key]++
		}
	}
	return use
}

// count counts a finding's rule as one of the bundle's signals; a rule the
// summary does not count is not one.
func (h *Hygiene) count(rule string) {
	switch rule {
	case ruleIsland:
		h.Islands++
	case ruleUnknownKey:
		h.UnknownKeys++
	case ruleGiant:
		h.Giants++
	case ruleOneWordTitle:
		h.OneWordTitles++
	case ruleSharedTitle:
		h.SharedTitles++
	case ruleNoDescription:
		h.NoDescription++
	case ruleUnverified:
		h.Unverified++
	case ruleStale:
		h.Stale++
	case ruleDanglingLink:
		h.DanglingLinks++
	}
}

// count counts a finding's rule as one of the row's signals; a rule a row
// does not carry is not one.
func (g *HygieneGroup) count(rule string) {
	switch rule {
	case ruleIsland:
		g.Islands++
	case ruleUnknownKey:
		g.UnknownKeys++
	case ruleGiant:
		g.Giants++
	case ruleOneWordTitle:
		g.OneWordTitles++
	case ruleNoDescription:
		g.NoDescription++
	}
}

// folderOf is a concept's row in the by-folder table: the first segment of
// its path, the root's own concepts under ".".
func folderOf(c *okf.Concept) string {
	dir := path.Dir(c.ID)
	if dir == "." {
		return hygieneRoot
	}
	if first, _, found := strings.Cut(dir, "/"); found {
		return first
	}
	return dir
}

// typeOf is a concept's row in the by-type table: the frontmatter's type.
func typeOf(c *okf.Concept) string {
	if c.Type == "" {
		return hygieneNone
	}
	return c.Type
}

// writerOf is a concept's row in the by-writer table: generated.by, or
// "(none)" when the concept has no generated.
func writerOf(c *okf.Concept) string {
	if c.Generated == nil || c.Generated.By == "" {
		return hygieneNone
	}
	return c.Generated.By
}

// unknownKeyOf reads a key's name out of a CAPSA-W005 message, which quotes
// it first ("the key %q is neither …"); "" when the message is not shaped
// so — the finding still counts, under no name.
func unknownKeyOf(message string) string {
	rest, ok := strings.CutPrefix(message, unknownKeyPrefix)
	if !ok || rest == "" || rest[0] != '"' {
		return ""
	}
	for i := 1; i < len(rest); {
		switch rest[i] {
		case '\\':
			i += 2
		case '"':
			k, err := strconv.Unquote(rest[:i+1])
			if err != nil {
				return ""
			}
			return k
		default:
			i++
		}
	}
	return ""
}

// topKeys ranks the unknown keys by the concepts carrying them, the most
// used first, a tie in key order: the first hygieneKeys.
func topKeys(use map[string]int) []HygieneKey {
	keys := make([]HygieneKey, 0, len(use))
	for k, n := range use {
		keys = append(keys, HygieneKey{Key: k, Concepts: n})
	}
	slices.SortFunc(keys, func(a, b HygieneKey) int {
		if a.Concepts != b.Concepts {
			return b.Concepts - a.Concepts
		}
		return strings.Compare(a.Key, b.Key)
	})
	return keys[:min(hygieneKeys, len(keys))]
}

// topRows ranks a table's rows by their concepts, the most first, a tie in
// key order: the first hygieneRows.
func topRows(groups map[string]*HygieneGroup) []HygieneGroup {
	rows := make([]HygieneGroup, 0, len(groups))
	for _, g := range groups {
		rows = append(rows, *g)
	}
	slices.SortFunc(rows, func(a, b HygieneGroup) int {
		if a.Concepts != b.Concepts {
			return b.Concepts - a.Concepts
		}
		return strings.Compare(a.Key, b.Key)
	})
	return rows[:min(hygieneRows, len(rows))]
}
