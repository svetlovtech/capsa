package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The stemmer's own words: a fixture of one word each.
const (
	wordReserve        = "резервная"
	wordReservnoy      = "резервной"
	wordError          = "ошибка"
	wordFile           = "файл"
	wordStopBackup     = "创建备份之前先停止服务"
	termBackendRunetIP = "backend_runet_ip"
)

// One lexeme, whatever its ending: its forms share one stem — cut or, for
// a word that is its own stem ("сервер", "файл"), kept.
func TestStemRUInflectionsShareAStem(t *testing.T) {
	for _, family := range [][]string{
		{"нормализация", "нормализации", "нормализацию", "нормализацией", "нормализаций"},
		{"настройка", "настройки", "настройку", "настройкой"},
		{"сервер", "сервера", "серверу", "сервером", "сервере", "серверы", "серверов", "серверами"},
		{"база", "базы", "базе", "базу", "базой", "базах"},
		{wordReserve, "резервное", "резервные", wordReservnoy, "резервных", "резервным"},
		{"установить", "установил", "установила", "установили", "установим"},
		{wordError, "ошибки", "ошибке", "ошибку", "ошибкой", "ошибкам"},
		{"человек", "человека", "человеку", "человеком"},
		{"специальность", "специальности", "специальностью"},
		{"проверить", "проверил", "проверит", "проверь"},
		{"проверяют", "проверять"}, // another stem of one verb: a fleeting vowel
		{"сделать", "сделал", "сделал", "сделан", "сделанный", "сделайте"},
		{"делать", "делает", "делают", "делал", "делали", "делаю"},
		{"говорить", "говорит", "говорил"},
		{"журнал", "журнала", "журналы"},
		{"новость", "новости"},
		{"обновление", "обновления", "обновлению", "обновлением"},
		{wordFile, "файла", "файлы", "файлов"},
		{"архив", "архива", "архиве", "архивов"},
	} {
		stem := stemRU(family[0])
		for _, w := range family[1:] {
			assert.Equal(t, stem, stemRU(w), "%q and %q", family[0], w)
		}
	}
}

// A stem is not a lemma: these words differ, and their stems do.
func TestStemRUKeepsWordsApart(t *testing.T) {
	words := []string{"сервер", "сервис", "база", "данные", "порт", "хост", wordError, "лог"}
	stems := map[string]string{}
	for _, w := range words {
		s := stemRU(w)
		if other, seen := stems[s]; seen {
			t.Errorf("%q and %q share the stem %q", other, w, s)
		}
		stems[s] = w
	}
	// What the tables pin, each beside the rule that makes it: a genitive
	// plural is not a gerund, a past tense meets its present, a short
	// participle its verb, and `ин` is left to its noun.
	for w, want := range map[string]string{
		"в":      "в",  // nothing after the first vowel
		"из":     "из", // no vowel
		"ум":     "ум",
		"год":    "год",
		"план":   "пла",
		wordFile: wordFile,
		"домен":  "доме",
		"логин":  "логин",
		"данные": "данн",
		"мост":   "мост",
		"просто": "прост",
	} {
		assert.Equal(t, want, stemRU(w), "%q", w)
	}
}

// The normaliser does to a term what the index would not: lower case, `ё`,
// a Russian stem — and nothing to an identifier or a digit.
func TestNormWords(t *testing.T) {
	for text, want := range map[string]string{
		"ПЕРЕД Оновленням":                            "перед оновле", // Ukrainian: Cyrillic, stemmed by the Russian tables alike
		"Настройкой Сервера":                          "настройк сервер",
		termBackendRunetIP:                            "backend runet ip",
		"deployWithAnsible, всё деплоится ansible'ом": "deploywithansible все депло ansible ом",
		"ЁЖ, Порт-8115":                               "еж порт 8115",
		"":                                            "",
		"  —— !!! ":                                   "",
		wordStopBackup:                                wordStopBackup,
	} {
		assert.Equal(t, want, normWordsBy(text, NormRuleWhole), "%q", text)
	}
	assert.Equal(t, "заголовок текст", normChunkText("Заголовок", "текст", NormRuleWhole))
	assert.Equal(t, "текст", normChunkText("", "текст", NormRuleWhole), "no heading: the text alone")
}

// An identifier by the rules (normRule): whole under NormRuleWhole, cut at its case boundaries under
// NormRuleCase, and where a digit meets a letter too under NormRuleDigit. The first letter is never cut, a run
// of capitals stays one term — before a word (HTTPServer) and before the one letter of a plural (APIs) — and
// the rest of the normaliser stands: lower case, a Russian stem.
func TestNormWordsByCutsAnIdentifier(t *testing.T) {
	for _, c := range []struct {
		text           string
		whole, caseCut string
		digit          string
	}{
		{"memoryList", "memorylist", "memory list", "memory list"},
		{"HTTPServer", "httpserver", "http server", "http server"},
		{"getURLValue", "geturlvalue", "get url value", "get url value"},
		{"parseURL", "parseurl", "parse url", "parse url"},
		{"OpenAI", "openai", "open ai", "open ai"},
		{"404Error", "404error", "404 error", "404 error"},
		{"APIs", "apis", "apis", "apis"},
		{"JSONParser", "jsonparser", "json parser", "json parser"},
		{"ABc", "abc", "abc", "abc"},
		{"bge3 E4021", "bge3 e4021", "bge3 e4021", "bge 3 e 4021"},
		{"Порт memoryList открыт", "порт memorylist открыт", "порт memory list открыт", "порт memory list открыт"},
		{"мойМетод", stemRU("мойметод"), stemRU("мой") + " " + stemRU("метод"), stemRU("мой") + " " + stemRU("метод")},
		{"don't", "don t", "don t", "don t"},
		{"", "", "", ""},
	} {
		assert.Equal(t, c.whole, normWordsBy(c.text, NormRuleWhole), "whole: %q", c.text)
		assert.Equal(t, c.whole, normWordsBy(c.text, NormRuleWhole), "the whole rule: %q", c.text)
		assert.Equal(t, c.caseCut, normWordsBy(c.text, NormRuleCase), "case: %q", c.text)
		assert.Equal(t, c.digit, normWordsBy(c.text, NormRuleDigit), "digit: %q", c.text)
	}
}
