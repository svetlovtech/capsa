package service

// The trust rule of a write: who may say a person read this text, and when
// a changed text stops counting as read.

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// mayVerify applies the scope rule to the verification events of a write. A
// `verified` event is a person's word that they read this text, and
// okf.TrustTier believes the file: a write that adds or changes one takes
// `admin`, whatever path it takes — memory_put, the import, a skill. An
// unchanged list passes (a re-publish of an exported file), and so does a
// removal: nobody is made more trusted by it. Without this rule a token
// with `write` could dress its own text as human-reviewed by writing
// `verified: [{by: human:alice, at: now}]`, which is the cheapest poisoning
// path there is, and needs no prompt injection at all. stored is nil for a
// new concept: its first verification is an admin's too.
func mayVerify(tok *store.Token, stored *store.Concept, c *okf.Concept) error {
	if tok.HasScope(store.ScopeAdmin) || len(c.Verified) == 0 {
		return nil
	}
	var known []okf.Event
	if stored != nil {
		if before, err := okf.ParseConcept(stored.Path, path.Dir(stored.Path), []byte(stored.Content)); err == nil {
			known = before.Verified
		}
	}
	for _, e := range c.Verified {
		if !slices.ContainsFunc(known, func(k okf.Event) bool { return sameEvent(k, e) }) {
			return fmt.Errorf("%w: a verified event is added or changed, and only an %q token writes one", ErrForbidden, store.ScopeAdmin)
		}
	}
	return nil
}

// sameEvent is one verification event as two files write it: the same
// actor, and the same instant when both have one.
func sameEvent(a, b okf.Event) bool {
	return a.By == b.By && a.HasAt == b.HasAt && (!a.HasAt || a.At.Equal(b.At))
}

// newGeneration decides whether a put is a generation capsa authors, and
// returns the file with its stamp when it is. A put whose text differs from
// the stored file while `generated.at` did not move forward is a new
// generation: capsa stamps generated.at (renewGenerated — a file without
// `verified` is left as it is), so the concept reads as unverified until a
// person confirms it again (OKF §5.3). Without the stamp a human-reviewed
// runbook kept its badge over a paragraph nobody read. The two files are
// compared with their generated lines set aside: a re-publish of an
// exported file that only moved the stamp is not a generation, and a put
// that moved the stamp forward itself declared one. An identical re-put is
// a no-op before this is asked. A stamp that cannot be written refuses the
// write: a file with events is never stored with a badge nobody confirmed.
func (s *Service) newGeneration(tok *store.Token, stored *store.Concept, content string, c *okf.Concept) (stamped string, is bool, err error) {
	if withoutGenerated(stored.Content) == withoutGenerated(content) {
		return "", false, nil // only the stamp differs, or nothing does
	}
	if before, err := okf.ParseConcept(stored.Path, path.Dir(stored.Path), []byte(stored.Content)); err == nil && generatedMovedForward(before.Generated, c.Generated) {
		return "", false, nil // the caller declared the generation
	}
	stamped, err = renewGenerated(content, "capsa/"+tok.Name)
	if err != nil {
		return "", false, fmt.Errorf("stamp generation: %w", err)
	}
	return stamped, true, nil
}

// generatedMovedForward says whether a file's generated.at is later than
// the one it replaces: a caller that moved it declared the generation.
func generatedMovedForward(before, after *okf.Event) bool {
	if after == nil || !after.HasAt {
		return false
	}
	return before == nil || !before.HasAt || after.At.After(before.At)
}

// withoutGenerated is a concept file with its `generated` lines taken out:
// the key line, and the indented lines of a block mapping under it. What
// remains is the text a person reads.
func withoutGenerated(content string) string {
	stripped, err := editFrontmatter(content, func(lines []string, _ string) []string {
		out := make([]string, 0, len(lines))
		skip := false // inside the generated key's block
		for _, line := range lines {
			switch {
			case strings.HasPrefix(line, "generated:"):
				skip = true
				continue
			case skip && indented(line):
				continue
			default:
				skip = false
			}
			out = append(out, line)
		}
		return out
	})
	if err != nil {
		return content // not a concept file: compared as it is
	}
	return stripped
}
