// The hygiene of a bundle: where the mess is, as counts — a pure function of a lint report and of the facts of the concepts.

package okf

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// hygieneRows, hygieneKeys and hygieneWanted bound the tables, the unknown keys and the missing targets a summary keeps: the most first, a tie in the order the report or the key gives.
const (
	hygieneRows   = 10
	hygieneKeys   = 10
	hygieneWanted = 5
)

// The key of a row whose concepts have no folder (the bundle's root), no type or no writer.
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
	ruleMappedMissing = "CAPSA-W009"
	// ruleSupersessionLoop and ruleLinkToDeprecated are the lifecycle's: a supersession that reaches no current
	// concept, and a current concept's link or mapped field to a deprecated one.
	ruleSupersessionLoop = "OKF-W024"
	ruleLinkToDeprecated = "OKF-I015"
)

// unknownKeyPrefix is how a CAPSA-W005 message begins: the key's name, quoted, comes first.
const unknownKeyPrefix = "the key "

// ConceptFacts is what the hygiene reads of a concept: its path, whether it is current knowledge, its type and
// its writer. A scanned concept and a stored one give the same facts (FactsOf); nothing of the body is one.
type ConceptFacts struct {
	// Path is the concept's id, the bundle-relative path without ".md": the key a finding's path is matched by.
	Path string
	// Current tells whether the concept is current knowledge: draft or stable.
	Current bool
	// Type is the frontmatter's type; "" when the concept has none.
	Type string
	// Writer is generated.by; "" when the concept has no generated or it names no writer.
	Writer string
}

// FactsOf is the facts of parsed concepts, in their order: what a caller hands HygieneOf, from a directory or from what it stored.
func FactsOf(concepts []*Concept) []ConceptFacts {
	facts := make([]ConceptFacts, 0, len(concepts))
	for _, c := range concepts {
		facts = append(facts, ConceptFacts{Path: c.ID, Current: c.IsCurrent(), Type: c.Type, Writer: generatedBy(c)})
	}
	return facts
}

func generatedBy(c *Concept) string {
	if c.Generated == nil {
		return ""
	}
	return c.Generated.By
}

// HygieneGroup is one row of a by-dimension table: the concepts of one folder, type or writer, and how many of them carry each signal.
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

// HygieneSummary says where the mess of a bundle is: the counts of the whole bundle, then by folder, by type and by
// writer. Counts and identifiers only — no body, no title, no description.
type HygieneSummary struct {
	Bundle   string `json:"bundle"`
	Concepts int    `json:"concepts"`
	// Current is how many concepts are current knowledge: draft or stable.
	Current  int `json:"current"`
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Infos    int `json:"infos"`
	// Islands, Giants, OneWordTitles, SharedTitles, NoDescription, Unverified, Stale, SupersessionLoops, LinksToDeprecated and DanglingLinks count the findings of each rule.
	Islands int `json:"islands"`
	// UnknownKeys is how many CAPSA-W005 findings there are — a concept with two unknown keys counts two; Keys names them.
	UnknownKeys   int `json:"unknown_keys"`
	Giants        int `json:"giants"`
	OneWordTitles int `json:"one_word_titles"`
	SharedTitles  int `json:"shared_titles"`
	NoDescription int `json:"no_description"`
	Unverified    int `json:"unverified"`
	Stale         int `json:"stale"`
	// SupersessionLoops is how many findings of OKF-W024 there are — one on each deprecated concept of a loop; LinksToDeprecated is how many of OKF-I015 — one on each current concept's link or mapped field.
	SupersessionLoops int `json:"supersession_loops"`
	LinksToDeprecated int `json:"links_to_deprecated"`
	// DanglingLinks is how many findings of a broken link (OKF-I007) and of a mapped field that names no concept (CAPSA-W009) there are; MissingTargets is how many targets they resolve to, MostWanted the first five.
	DanglingLinks  int             `json:"dangling_links"`
	MissingTargets int             `json:"missing_targets"`
	MostWanted     []MissingTarget `json:"most_wanted"`
	Keys           []HygieneKey    `json:"keys"`
	ByFolder       []HygieneGroup  `json:"by_folder"`
	ByType         []HygieneGroup  `json:"by_type"`
	ByWriter       []HygieneGroup  `json:"by_writer"`
}

// HygieneOf summarizes the hygiene of a bundle over its lint report and the facts of its concepts: the
// report's counts, one count a signal, the unknown keys most used, the missing targets most wanted, and the same
// counts by folder, by type and by writer, ten rows a table at most, the most first, a tie in key order. bundle is
// the name the summary carries. A nil report reads as an empty one: the concepts are counted, and no finding.
func HygieneOf(bundle string, report *LintReport, concepts []ConceptFacts) *HygieneSummary {
	if report == nil {
		report = &LintReport{}
	}
	h := &HygieneSummary{Bundle: bundle, Concepts: len(concepts), Errors: report.Errors, Warnings: report.Warnings, Infos: report.Infos,
		MostWanted: []MissingTarget{}, Keys: []HygieneKey{}, ByFolder: []HygieneGroup{}, ByType: []HygieneGroup{},
		ByWriter: []HygieneGroup{}}
	var d dimensions
	byID := make(map[string]*ConceptFacts, len(concepts))
	for i := range concepts {
		c := &concepts[i]
		byID[c.Path] = c
		if c.Current {
			h.Current++
		}
		for _, g := range d.rowOf(c) {
			g.Concepts++
		}
	}
	carries := carried{}
	for _, f := range report.Findings {
		h.count(f.Rule)
		c, ok := byID[strings.TrimSuffix(f.Path, ".md")]
		if !ok {
			continue // the bundle's own finding, or a file that is not a concept
		}
		for _, g := range d.rowOf(c) {
			g.count(f.Rule)
		}
		carries.add(c.Path, &f)
	}
	h.Keys = topKeys(carries.use())
	h.ByFolder, h.ByType, h.ByWriter = topRows(d[0]), topRows(d[1]), topRows(d[2])
	h.MissingTargets = len(report.MissingTargets)
	h.MostWanted = append(h.MostWanted, report.MissingTargets[:min(hygieneWanted, len(report.MissingTargets))]...)
	return h
}

// dimensions is the three by-dimension tables of a summary, in the order the answer carries them: folder, type, writer.
type dimensions [3]map[string]*HygieneGroup

// rowOf is the row of a concept in every table, made when it is not there.
func (d *dimensions) rowOf(c *ConceptFacts) [3]*HygieneGroup {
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

// carried is the unknown frontmatter keys the concepts carry, a concept's each once.
type carried map[string]map[string]bool

// add notes a finding of a concept: an unknown key (CAPSA-W005) is one, under the name its message quotes.
func (k carried) add(id string, f *Finding) {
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

// count counts a finding's rule as one of the bundle's signals; a rule the summary does not count is not one.
func (h *HygieneSummary) count(rule string) {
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
	case ruleSupersessionLoop:
		h.SupersessionLoops++
	case ruleLinkToDeprecated:
		h.LinksToDeprecated++
	case ruleDanglingLink, ruleMappedMissing:
		h.DanglingLinks++
	}
}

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

// folderOf is a concept's row in the by-folder table: the first segment of its path, the root's own concepts under ".".
func folderOf(c *ConceptFacts) string {
	dir := path.Dir(c.Path)
	if dir == "." {
		return hygieneRoot
	}
	if first, _, found := strings.Cut(dir, "/"); found {
		return first
	}
	return dir
}

func typeOf(c *ConceptFacts) string {
	if c.Type == "" {
		return hygieneNone
	}
	return c.Type
}

func writerOf(c *ConceptFacts) string {
	if c.Writer == "" {
		return hygieneNone
	}
	return c.Writer
}

// unknownKeyOf reads a key's name out of a CAPSA-W005 message, which quotes it first ("the key %q is neither …"); "" when the message is not shaped so — the finding still counts, under no name.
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
