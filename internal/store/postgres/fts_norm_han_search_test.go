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

// hanPairs is the set the step was measured on: the title, a run of its own, and a word of the concept's text
// inside a longer run — the two of three characters among them, which the nearest words did not find. Every
// column is measured, not a claim of a segmenter: a word that is in no concept answers by no term, and the
// nearest words (SearchSimilar, the service's fallback) find a document or not as the last column says, on the
// documents this test writes.
var hanPairs = []struct{ title, inner string }{
	{"公共图书馆", "读者证"},
	{"城市轨道交通", "有轨电车"},
	{"人工智能", "机器学习"},
	{"气候变化", "碳排放"},
	{"传统医学", "草药治疗"},
	{"远程办公", "视频会议"},
	{"可再生能源", "储能技术"},
	{"海洋生态", "珊瑚礁"},
	{"古代丝绸之路", "商队"},
	{"家庭教育", "父母的陪伴"},
}

// nowhere is a word that is in no concept of the set.
const nowhere = "量子计算"

// hanText is a concept's text: the inner word inside a longer run.
func hanText(inner string) string {
	return "这是一条说明：申请办理" + inner + "需要提前预约时间。"
}

// TestTheChineseSetThroughTheWordSearch: with the normalisation on, the documents are stored under the store's
// rule with every run of Han characters in its pairs, and the word search finds by a term the word inside a
// longer run — at the first place — and the whole run of the title, as to-day. A word that is in no concept
// answers by no term.

func TestTheChineseSetThroughTheWordSearch(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	for i, p := range hanPairs {
		slug := fmt.Sprintf("kb%d", i)
		b, err := s.UpsertBundle(ctx, slug, p.title, "", "0.3", json.RawMessage(`{}`))
		require.NoError(t, err)
		writeNorm(t, s, b, "notes/doc", p.title, hanText(p.inner))
		writeNorm(t, s, b, "notes/other", "其他记录", "这是一条无关的记录，内容完全不同。")
		var rule int16
		var words sql.NullString
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = $1 AND k.ord = 0`, slug+"/notes/doc").Scan(&rule, &words))
		assert.Equal(t, int16(NormRuleFirstTitle), rule, p.title)
		assert.True(t, strings.HasPrefix(words.String, normWordsBy(p.title, NormRuleFirstTitle)), "%s: %q", p.title, words.String)
		assert.Contains(t, words.String, strings.Join(strings.Fields(normWordsBy(p.inner, NormRuleFirstTitle)), " "), "%s: the inner word's pairs are terms", p.title)

		in := &store.Filter{BundleID: b.ID}
		for _, q := range []string{p.inner, p.title} {
			hits, err := s.SearchFTS(ctx, q, in, 10)
			require.NoError(t, err)
			require.NotEmpty(t, hits, "%s, asked %q", p.title, q)
			assert.Equal(t, "notes/doc", hits[0].Path, "%s, asked %q", p.title, q)
		}
		hits, err := s.SearchFTS(ctx, nowhere, in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "%s, asked the word of no concept: by no term", p.title)
		near, err := s.SearchSimilar(ctx, s.normWordsOfTerm(nowhere), in)
		require.NoError(t, err)
		t.Logf("%s: the word of no concept — the nearest words find %d", p.title, len(near))
	}
}
