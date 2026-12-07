package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The substring arm: the word search's answer, with the concepts whose text
// carries a question's identifier as it is written placed first — the
// literal matches read from the engine's substring index (store.SearchGrep),
// never found by a scan of ours. A question that carries no identifier is
// answered as the word search answers it, in its own mode: the arm costs
// such a question nothing by construction, and the measurement says whether
// an ordinary question's tokens are taken for identifiers. Nothing here
// changes a search, a default or a tool ([docs/eval/arms_substr.md]).

const (
	// ArmSubstring is the name `--arm` takes.
	ArmSubstring = "substr"
	// ArmSubstringRare is ArmSubstring over the needles few chunks carry: one
	// whose lookup answers SubstrRare chunks or more is a word of the corpus,
	// not an identifier, and lends the arm nothing.
	ArmSubstringRare = "substr-rare"
	// ArmSubstringFew is ArmSubstring over the needles that few concepts
	// carry: one whose literal matches lie in more than SubstrFewConcepts
	// concepts is a word of the corpus, not an identifier, and lends the arm
	// nothing. Counted by concepts, not chunks: a needle of the identifier set
	// sits in a median of fifteen sections, and SubstrRare's chunks kept none.
	ArmSubstringFew = "substr-few"
	// SubstrFewConcepts is how many concepts at most carry an identifier for
	// the few arm — the identifier set's own bound (one to three).
	SubstrFewConcepts = 3
	// SubstrMode is the mode a re-ranked answer is recorded under, as the
	// service records `vector+rerank`.
	SubstrMode = "fts+substr"
	// SubstrRare is how many chunks at most carry an identifier for the rare
	// arm; the lookup is asked for one more than it.
	SubstrRare = 16
	// substrNeedles is the most identifiers one question lends the arm, and
	// substrMin the shortest: a trigram index reads nothing under three.
	substrNeedles = 4
	substrMin     = 3
)

// ErrNoLiteral: the arm without the engine's literal lookup.
var ErrNoLiteral = errors.New("capsa eval: --arm substr needs the engine's literal lookup, and none is given")

// Literal is where the arm reads the engine's literal matches from: the
// chunks whose text carries needle, whatever the case (store.SearchGrep over
// helixdb.EnsureSubstring's index).
type Literal func(ctx context.Context, needle string) ([]store.Hit, error)

// SubstrArms is every substring arm `--arm` takes; IsSubstring says whether
// an arm name is one of theirs.
var SubstrArms = []string{ArmSubstring, ArmSubstringRare, ArmSubstringFew}

// IsSubstring says whether an arm name is the substring arm's.
func IsSubstring(name string) bool { return slices.Contains(SubstrArms, name) }

// SubstringWordsOnly says whether every arm of a list is over the word
// search's answer: such a list needs no embeddings endpoint — `--mode fts`
// is its door too.
func SubstringWordsOnly(arms []Fusion) bool {
	return len(arms) > 0 && !slices.ContainsFunc(arms, func(a Fusion) bool { return !IsSubstring(a.Fusion) })
}

// Needles cuts the identifier-like tokens of a question, in their order and
// once each: runs of letters, digits and `_` that carry an inner capital
// (`memoryChanges`, `HTTPServer`), an underscore between letters
// (`CAPSA_FTS_NORM`), a digit beside a letter (`bge3`, `E4021`) or a code of
// capitals and digits apart by hyphens (`OKF-E-101`) — a name
// the engine's tokeniser keeps whole, or cuts into words that are not the
// name. An ordinary word, an acronym (`MCP`), a number and a token under
// three characters are not identifiers.
func Needles(text string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		tok := strings.Trim(b.String(), "_-")
		b.Reset()
		if len([]rune(tok)) >= substrMin && identifierLike(tok) && !slices.Contains(out, tok) && len(out) < substrNeedles {
			out = append(out, tok)
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

// codeLike says whether a token is written as a code: two parts or more
// apart by hyphens, every part capitals alone or digits alone, a letter in
// one and a digit in another (`OKF-E-101`, `CAPSA-W-003`, `ISO-8601`) — a
// date, a word apart by hyphens and `AI-powered` are not.
func codeLike(tok string) bool {
	parts := strings.Split(tok, "-")
	if len(parts) < 2 {
		return false
	}
	letters, digits := false, false
	for _, p := range parts {
		if p == "" {
			return false
		}
		first, _ := utf8.DecodeRuneInString(p)
		switch {
		case allRunes(p, unicode.IsDigit):
			digits = true
		case unicode.IsLetter(first) && allRunes(p, unicode.IsUpper):
			letters = true
		default:
			return false
		}
	}
	return letters && digits
}

// allRunes says whether every rune of s is one of what is says.
func allRunes(s string, is func(rune) bool) bool {
	for _, r := range s {
		if !is(r) {
			return false
		}
	}
	return true
}

// identifierLike says whether a token is written as an identifier: the
// three shapes of Needles, read over runes so a letter of any script counts.
func identifierLike(tok string) bool {
	if codeLike(tok) {
		return true
	}
	rs := []rune(tok)
	letters, digits := 0, 0
	for i, r := range rs {
		if unicode.IsLetter(r) {
			letters++
		} else if unicode.IsDigit(r) {
			digits++
		}
		if r == '_' && i > 0 && i < len(rs)-1 {
			return true
		}
		if i == 0 {
			continue
		}
		prev := rs[i-1]
		if unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
			return true // memoryChanges, HTTPServer
		}
		if unicode.IsLower(r) && i > 1 && unicode.IsUpper(prev) && unicode.IsUpper(rs[i-2]) {
			return true // HTTPServer: the word after a run of capitals
		}
	}
	return letters > 0 && digits > 0
}

// conceptsOf is the distinct concepts of a lookup's chunks.
func conceptsOf(hits []store.Hit) map[string]struct{} {
	seen := make(map[string]struct{}, len(hits))
	for i := range hits {
		seen[hits[i].Path] = struct{}{}
	}
	return seen
}

// RankSubstring is the arm's order over the word search's answer: the
// literal concepts it does not hold come first — the one with more matching
// chunks before, then by path — each as its best-matching chunk; then the
// answer's own hits of a literal concept, in the answer's order; then the
// rest, in the answer's order. The answer keeps its size.
func RankSubstring(answer []service.Hit, matches []store.Hit) []service.Hit {
	count := map[string]int{}
	best := map[string]store.Hit{}
	for i := range matches {
		m := &matches[i]
		count[m.Path]++
		if b, ok := best[m.Path]; !ok || m.Score > b.Score || (m.Score == b.Score && m.Ord < b.Ord) {
			best[m.Path] = *m
		}
	}
	inAnswer := map[string]bool{}
	for i := range answer {
		inAnswer[answer[i].Path] = true
	}
	var fresh []string
	for p := range count {
		if !inAnswer[p] {
			fresh = append(fresh, p)
		}
	}
	slices.SortFunc(fresh, func(a, b string) int {
		return cmp.Or(cmp.Compare(count[b], count[a]), cmp.Compare(a, b))
	})
	out := make([]service.Hit, 0, len(answer)+len(fresh))
	for _, p := range fresh {
		b := best[p]
		out = append(out, service.Hit{Path: p, Heading: b.Heading, Text: b.Text, Score: float32(count[p])})
	}
	for i := range answer {
		if count[answer[i].Path] > 0 {
			out = append(out, answer[i])
		}
	}
	for i := range answer {
		if count[answer[i].Path] == 0 {
			out = append(out, answer[i])
		}
	}
	if len(out) > len(answer) {
		out = out[:len(answer)]
	}
	return out
}

// askSubstring is one question's answer under the arm: the word search's —
// asked as a server without a reranker answers it, and refused when it fell
// back to another mode — re-ranked by the literal matches of its needles.
func askSubstring(ctx context.Context, svc *service.Service, tok *store.Token, text string, limit int, arm string, lookup Literal) (*service.Result, error) {
	if lookup == nil {
		return nil, ErrNoLiteral
	}
	res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: service.ModeWord, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the search: %w", err)
	}
	if res.Mode != ModeFTS {
		// The reason names no query.
		return nil, fmt.Errorf("%w: the words answered as %s", ErrLegFellBack, res.Mode)
	}
	needles := Needles(text)
	if len(needles) == 0 {
		return res, nil
	}
	var matches []store.Hit
	for _, n := range needles {
		m, err := lookup(ctx, n)
		if err != nil {
			return nil, fmt.Errorf("the literal lookup: %w", err)
		}
		switch {
		case arm == ArmSubstringRare && len(m) >= SubstrRare:
			// a word of the corpus, however it is written
		case arm == ArmSubstringFew && len(conceptsOf(m)) > SubstrFewConcepts:
			// carried by more concepts than an identifier of the set
		default:
			matches = append(matches, m...)
		}
	}
	if len(matches) == 0 {
		return res, nil
	}
	return &service.Result{Mode: SubstrMode, Hits: RankSubstring(res.Hits, matches)}, nil
}
