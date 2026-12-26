package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// hanOnly reports whether every rune of a text is a Han character: of such a text the query's normaliser and the
// index's make the same words — of any other, the query's adds a stem to a term of ASCII letters.
func hanOnly(text string) bool {
	for _, r := range text {
		if !isHan(r) {
			return false
		}
	}
	return text != ""
}

// The cut of NormRuleHanPairs: a run of Han characters is its overlapping pairs, joined by one space; one
// character stands as itself; a run beside a Latin identifier or a digit is cut from it, and the Latin cut is as
// under the rule before; anything that is not a term rune separates the runs, as it separates terms.
func TestNormWordsHanPairs(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"公共图书馆", "公共 共图 图书 书馆"},
		{"人", "人"},
		{"的人", "的人"},
		{"读者证", "读者 者证"},
		{"AI公共图书馆", "ai 公共 共图 图书 书馆"},
		{"bge3公共", "bge 3 公共"},
		{"公共bge3", "公共 bge 3"},
		{"公共，图书馆。", "公共 图书 书馆"},
		{"城市 轨道交通", "城市 轨道 道交 交通"},
		{"東京メトロ", "東京 メトロ"},
		{"", ""},
	} {
		assert.Equal(t, c.want, normWordsBy(c.text, NormRuleHanPairs), "index: %q", c.text)
		assert.Equal(t, c.want, normWordsWith(c.text, NormRuleHanPairs, normTerm), "the term's own form: %q", c.text)
		if hanOnly(c.text) {
			assert.Equal(t, c.want, normWordsQuery(c.text, NormRuleHanPairs), "query: %q", c.text)
		}
	}
	// The query is cut by the same rule as the index: 图书馆 is asked as its two pairs, which the document's
	// run holds.
	assert.Equal(t, "图书 书馆", normWordsQuery("图书馆", NormRuleHanPairs))
	assert.Equal(t, "读者 者证", normWordsQuery("读者证", NormRuleHanPairs))
}

// The cut is of NormRuleHanPairs alone: under the rule before it a run of Han characters is one term, as it is
// on the plain index. And the rules of the other scripts change nowhere: what the rule before made of a Latin
// identifier, a Russian word, a French or a Spanish word, an Arabic one and a digit beside a letter, the rule
// after makes the same.
func TestTheHanCutIsOfItsRuleAlone(t *testing.T) {
	for _, run := range []string{"公共图书馆", "人", "AI公共图书馆", "读者证"} {
		for _, rule := range []NormRule{NormRuleWhole, NormRuleCase, NormRuleDigit, NormRuleStem, NormRuleStemLang, NormRuleStemArabic} {
			assert.Zero(t, strings.Count(normWordsBy(run, rule), " "), "under %d, the run is one term: %q", rule, run)
		}
	}
	for _, text := range []string{
		"memoryList HTTPServer bge3 E4021 APIs",
		"Настройкой Сервера: ПЕРЕД Оновленням",
		"Les décisions sont prises, Châteaux bibliothèque",
		"Los animales del país y de la ciudad",
		"المكتبات والمنظمات: حيوان البلدان",
		"don't deployWithAnsible, всё деплоится",
	} {
		assert.Equal(t, normWordsBy(text, NormRuleStemArabic), normWordsBy(text, NormRuleHanPairs), "index: %q", text)
		assert.Equal(t, normWordsQuery(text, NormRuleStemArabic), normWordsQuery(text, NormRuleHanPairs), "query: %q", text)
	}
}

// hanTitles is the set the step was measured on: the ten titles, each a run of its own.
var hanTitles = []string{
	"公共图书馆", "城市轨道交通", "人工智能", "气候变化", "传统医学",
	"远程办公", "可再生能源", "海洋生态", "古代丝绸之路", "家庭教育",
}

// What the pairs cost, on the set: a run of N characters gives N-1 terms and the bytes of two characters a term,
// against one term before; a text without a Han character is the same under both rules, byte for byte — as
// SciFact's is, where none stands. The numbers are logged beside the rule they are held to. The terms are counted
// on the title — a run of its own, its text the same under both rules — and the bytes on the title and its text.
func TestWhatTheHanPairsCost(t *testing.T) {
	var before, after int
	for _, title := range hanTitles {
		b, a := normChunkText("", title, "the text of the concept", 0, NormRuleStemArabic), normChunkText("", title, "the text of the concept", 0, NormRuleHanPairs)
		run := []rune(title)
		assert.Equal(t, len(run)-1, strings.Count(normWordsBy(title, NormRuleHanPairs), " ")+1, "terms: %q", title)
		assert.Equal(t, 1, strings.Count(normWordsBy(title, NormRuleStemArabic), " ")+1, "terms before: %q", title)
		before += len(b)
		after += len(a)
		t.Logf("%q: the title and its text, %d bytes -> %d bytes; the title's terms, %d -> %d", title, len(b), len(a), 1, len(run)-1)
	}
	t.Logf("the ten titles, each with a text without Han: %d bytes -> %d bytes", before, after)
	for _, text := range []string{"Hepatitis B is a disease of the liver.", "Резервная копия: the tool memoryList lists"} {
		assert.Equal(t, normChunkText("", "H", text, 0, NormRuleStemArabic), normChunkText("", "H", text, 0, NormRuleHanPairs), "no Han: %q", text)
	}
}
