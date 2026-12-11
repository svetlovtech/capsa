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
		assert.Equal(t, want, normWords(text), "%q", text)
	}
	assert.Equal(t, "заголовок текст", normChunkText("Заголовок", "текст"))
	assert.Equal(t, "текст", normChunkText("", "текст"), "no heading: the text alone")
}
