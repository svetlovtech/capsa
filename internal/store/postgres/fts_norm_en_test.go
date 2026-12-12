package postgres

import (
	"bufio"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// enLines reads a test file of the stemmer: one word a line.
func enLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	require.NoError(t, sc.Err())
	return lines
}

// TestStemENVocabulary is the English stemmer's own test: the vocabulary the algorithm's page publishes, every
// line — a word and the stem it publishes beside. The words of the stemmer's steps are tested before they are
// wired into the normaliser (normTerm).
func TestStemENVocabulary(t *testing.T) {
	words := enLines(t, "testdata/en_vocabulary.txt")
	stems := enLines(t, "testdata/en_stems.txt")
	require.Len(t, stems, len(words))
	require.Greater(t, len(words), 40000)
	shown := 0
	for i, w := range words {
		if got := stemEN(w); got != stems[i] {
			shown++
			if shown <= 40 {
				t.Errorf("line %d: %q gives %q, the published stem is %q", i+1, w, got, stems[i])
			}
		}
	}
	require.Zero(t, shown, "%d of %d lines differ", shown, len(words))
}

// TestStemEN names the cases the algorithm's page names: the exceptional forms, each step, and the steps in their
// order — one suffix gives another, which a later step takes.
func TestStemEN(t *testing.T) {
	cases := []struct{ word, stem string }{
		// The step's reason: an English word is reduced to its stem.
		{"run", "run"}, {"runs", "run"}, {"running", "run"}, {"runner", "runner"},
		{"consign", "consign"}, {"consignment", "consign"}, {"consisting", "consist"},
		// The exceptional forms.
		{"skis", "ski"}, {"skiing", "ski"}, {"skies", "sky"}, {"sky", "sky"}, {"news", "news"}, {"howe", "howe"},
		{"atlas", "atlas"}, {"cosmos", "cosmos"}, {"bias", "bias"}, {"andes", "andes"},
		{"idly", "idl"}, {"gently", "gentl"}, {"ugly", "ugli"}, {"early", "earli"}, {"only", "onli"}, {"singly", "singl"},
		// A word of two letters or less stands.
		{"as", "as"}, {"is", "is"}, {"a", "a"}, {"be", "be"},
		// Step 0 and an apostrophe.
		{"john's", "john"}, {"'tis", "tis"}, {"o'clock", "o'clock"},
		// Step 1a.
		{"gaps", "gap"}, {"gas", "gas"}, {"this", "this"}, {"kiwis", "kiwi"}, {"ties", "tie"}, {"cries", "cri"},
		{"pluses", "pluse"}, {"caresses", "caress"},
		// Step 1b: eed in R1, and its three exceptions.
		{"agreed", "agre"}, //nolint:misspell // the stem the page publishes
		{"feed", "feed"}, {"succeed", "succeed"}, {"exceed", "exceed"}, {"proceed", "proceed"},
		{"plastered", "plaster"}, {"motoring", "motor"}, {"sing", "sing"}, {"conflated", "conflat"},
		{"troubled", "troubl"}, {"hopping", "hop"}, {"tanned", "tan"}, {"falling", "fall"}, {"hissing", "hiss"},
		{"add", "add"}, {"egg", "egg"}, {"off", "off"},
		{"dying", "die"}, {"lying", "lie"}, {"tying", "tie"}, {"vying", "vie"},
		{"inning", "inning"}, {"innings", "inning"}, {"outing", "outing"}, {"herring", "herring"}, {"evening", "evening"},
		// Step 1c.
		{"cry", "cri"}, {"by", "by"}, {"say", "say"}, {"happy", "happi"},
		// R1's own beginnings: the stems are the vocabulary's.
		{"generate", "generat"}, {"generates", "generat"}, {"general", "general"}, {"generically", "generic"},
		{"generous", "generous"}, {"paste", "paste"}, {"pastes", "paste"}, {"pasted", "paste"}, {"pasting", "paste"},
		{"universe", "univers"}, {"university", "universiti"},
		// Step 2.
		{"relational", "relat"}, {"conditional", "condit"}, {"rational", "ration"}, {"valenci", "valenc"},
		{"hesitanci", "hesit"}, {"digitizer", "digit"}, {"conformabli", "conform"}, {"radicalli", "radic"},
		{"differentli", "differ"}, {"vileli", "vile"}, {"analogousli", "analog"}, {"vietnamization", "vietnam"},
		{"predication", "predic"}, {"feudalism", "feudal"}, {"decisiveness", "decis"}, {"hopefulness", "hope"},
		{"callousness", "callous"}, {"formaliti", "formal"}, {"sensitiviti", "sensit"}, {"sensibiliti", "sensibl"},
		{"geologist", "geolog"}, {"geology", "geolog"}, {"literate", "liter"},
		// Step 3.
		{"triplicate", "triplic"}, {"formative", "format"}, {"formalize", "formal"}, {"electriciti", "electr"},
		{"electrical", "electr"}, {"hopeful", "hope"}, {"goodness", "good"},
		// Step 4.
		{"revival", "reviv"}, {"allowance", "allow"}, {"inference", "infer"}, {"airliner", "airlin"},
		{"gyroscopic", "gyroscop"}, {"adjustable", "adjust"}, {"defensible", "defens"}, {"irritant", "irrit"},
		{"replacement", "replac"}, {"adjustment", "adjust"}, {"dependent", "depend"}, {"adoption", "adopt"},
		{"communism", "communism"}, {"activate", "activ"}, {"effective", "effect"}, {"bowdlerize", "bowdler"},
		{"section", "section"}, {"liquid", "liquid"},
		// Step 5.
		{"probate", "probat"}, {"rate", "rate"}, {"cease", "ceas"}, {"controll", "control"}, //nolint:misspell // the stem the page publishes
		{"roll", "roll"},
		{"same", "same"}, {"ohme", "ohm"}, {"love", "love"}, {"move", "move"}, {"home", "home"},
		// The order of the steps: what one gives, a later one takes.
		{"operator", "oper"}, {"rationalism", "ration"}, {"organization", "organiz"},
	}
	for _, c := range cases {
		require.Equal(t, c.stem, stemEN(c.word), c.word)
	}
}

// TestStemENReady is what reaches the stemmer: lower-case letters a to z alone, and never an empty term.
func TestStemENReady(t *testing.T) {
	for _, c := range []struct {
		term  string
		ready bool
	}{
		{"running", true}, {"run", true}, {"a", true},
		{"bge3", false}, {"e4021", false}, {"memorylist", true}, {"", false}, {"настройка", false},
		{"tablet ", false}, {"café", false}, {"i̇", false},
	} {
		require.Equal(t, c.ready, stemENReady(c.term), "%q", c.term)
	}
}

// TestNormWordsStemEN is the stemmer in the normaliser: under the store's rule an English word is reduced to its
// stem, as a Russian one is; under the rule before it nothing of English changed; a mixed term is as it was.
func TestNormWordsStemEN(t *testing.T) {
	cases := []struct{ text, stem, before string }{
		{"Running services", "run servic", "running services"},
		{"running Run runs", "run run run", "running run runs"}, //nolint:dupword // three words, one stem
		{"The caches were replicated", "the cach were replic", "the caches were replicated"},
		{"настройка Настройки", "настройк настройк", "настройк настройк"},
		{"memoryList 404Error bge3", "memori list 404 error bge 3", "memory list 404 error bge 3"},
		{"v2running running2", "v 2 run run 2", "v 2 running running 2"}, //nolint:dupword // two words, one stem
		{"café Café", "café café", "café café"},
		{"ёжики ЁЖИКИ", "ежик ежик", "ежик ежик"},
	}
	for _, c := range cases {
		require.Equal(t, c.stem, normWordsBy(c.text, NormRuleStem), "stem: %q", c.text)
		require.Equal(t, c.before, normWordsBy(c.text, NormRuleDigit), "before: %q", c.text)
	}
}
