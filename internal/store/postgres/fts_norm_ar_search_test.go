package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// arPairs is the set the step was measured on: the document's form — a plural with the article — and the question's
// form, the singular without it. A sound plural, and البلدان among the broken plurals, meets its singular at one
// stem: a term of the question finds the document, in the document's own form and with the article — the withArticle
// column — because the article goes before the stemmer runs: الحيوان is stemmed as حيوان. البلدان meets بلدان and not
// بلد: the bare word loses its ب to the verb's path, as the published algorithm stems it, and the word with its article
// is stemmed as that bare word. A broken plural is no term's: the five are the stemmer's limit. The nearest words
// (SearchSimilar, the service's fallback) find a document or not — by the question and by the question with the
// article — as the last two columns say, on the documents this test writes. Every column is measured, not a claim
// of a stem.
var arPairs = []struct {
	doc, question         string
	term, withArticle     bool
	similar, similarWithA bool
}{
	{"المكتبات", "مكتبة", true, true, true, true},
	{"المنظمات", "منظمة", true, true, true, true},
	{"الحيوانات", "حيوان", true, true, true, true},
	{"البلدان", "بلدان", true, true, true, true},
	{"الخيول", "حصان", false, false, false, false},
	{"الأبحاث", "بحث", false, false, false, false},
	{"أيام", "يوم", false, false, false, false},
	{"المدارس", "مدرسة", false, false, false, false},
	{"الكتب", "كتاب", false, false, false, false},
}

// TestTheArabicSetThroughTheWordSearch: with the normalisation on, the document's Arabic words are stored under the
// store's rule by the Arabic stemmer, and the word search finds a sound plural by its singular at the first place —
// without the article and in the document's own form, with the article too: a word with its article is stemmed as the
// same word without it. A broken plural is found by no term: the nearest words find some and not the rest, as arPairs pins.

func TestTheArabicSetThroughTheWordSearch(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	for i, p := range arPairs {
		slug := fmt.Sprintf("kb%d", i)
		b, err := s.UpsertBundle(ctx, slug, p.doc, "", "0.3", json.RawMessage(`{}`))
		require.NoError(t, err)
		writeNorm(t, s, b, "notes/doc", p.doc, "هذا نص عن "+p.doc+" هنا.")
		writeNorm(t, s, b, "notes/other", "الشمس", "الشمس تشرق في الصباح")
		var rule int16
		var words sql.NullString
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = $1 AND k.ord = 0`, slug+"/notes/doc").Scan(&rule, &words))
		assert.Equal(t, int16(NormRuleFirstTitle), rule, p.doc)
		assert.True(t, strings.HasPrefix(words.String, normWordsBy(p.doc, NormRuleStemArabic)), "%s: %q", p.doc, words.String)

		in := &store.Filter{BundleID: b.ID}
		for _, q := range []struct {
			text string
			term bool
		}{{p.question, p.term}, {"ال" + p.question, p.withArticle}, {p.doc, true}} {
			hits, err := s.SearchFTS(ctx, q.text, in, 10)
			require.NoError(t, err)
			if !q.term {
				assert.Empty(t, hits, "%s, asked %q: by no term", p.doc, q.text)
				continue
			}
			require.NotEmpty(t, hits, "%s, asked %q", p.doc, q.text)
			assert.Equal(t, "notes/doc", hits[0].Path, "%s, asked %q", p.doc, q.text)
		}
		for _, q := range []struct {
			text string
			find bool
		}{{p.question, p.similar}, {"ال" + p.question, p.similarWithA}} {
			hits, err := s.SearchSimilar(ctx, q.text, in)
			require.NoError(t, err)
			if q.find {
				require.NotEmpty(t, hits, "%s, asked %q: by the nearest words", p.doc, q.text)
				assert.Equal(t, "notes/doc", hits[0].Path, "%s, asked %q", p.doc, q.text)
				continue
			}
			assert.Empty(t, hits, "%s, asked %q: by no nearest words", p.doc, q.text)
		}
	}
}
