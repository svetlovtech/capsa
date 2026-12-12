package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
)

// askKey is the key the tests type, built in pieces: no line reads as a credential.
var askKey = strings.Join([]string{"ask-", "k#ey ", "/% ", "x"}, "")

// initTries is what the tests saw of the tries: the configurations and how many calls.
type initTries struct {
	embed  *embed.OpenAIConfig
	rerank *rerank.Config
	calls  int
}

// useTries replaces the tries of a provider: one that answers through embed.NewFake, or one that does not.
func useTries(t *testing.T, answers bool) *initTries {
	t.Helper()
	prevEmbed, prevRerank := initTryEmbed, initTryRerank
	t.Cleanup(func() { initTryEmbed, initTryRerank = prevEmbed, prevRerank })
	seen := &initTries{}
	initTryEmbed = func(ctx context.Context, cfg *embed.OpenAIConfig) error {
		seen.calls++
		seen.embed = cfg
		if !answers {
			return errors.New("no answer")
		}
		_, err := embed.NewFake(cfg.Dim).Embed(ctx, []string{"a text"}, embed.Document)
		return err
	}
	initTryRerank = func(_ context.Context, cfg *rerank.Config) error {
		seen.calls++
		seen.rerank = cfg
		if !answers {
			return errors.New("no answer")
		}
		return nil
	}
	return seen
}

func envMap(lines []envLine) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		out[l.key] = l.value
	}
	return out
}

// The questions of the providers: the local model is offered on the Compose way alone and carries the measured
// price; a hosted provider is asked its address, a key (hidden) and the model, with the product's own default in
// brackets, and is tried once before it is kept; one that does not answer is asked about; the reranker is off
// unless chosen. A flag or a base URL of the environment answers its question.
func TestInitSetupAsksTheProviders(t *testing.T) {
	clearSettings(t)
	t.Setenv("PATH", clientsPath(t))
	t.Setenv(initKeyDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa")
	cfg, err := capsa.LoadConfig("")
	require.NoError(t, err)
	require.Equal(t, cfg.EmbeddingsModel, initEmbedModel, "the model the question offers is the product's default")

	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDockerPath(t, true)
	port := freePort(t)
	var out bytes.Buffer
	prev := initAsk
	t.Cleanup(func() { initAsk = prev })
	askWith := func(script string) *initOptions {
		out.Reset()
		in := &initOptions{httpPort: port, databasePort: initDatabasePort}
		// The last empty line is the clients': none chosen.
		ask := scripted(script+"\n", &out)
		initAsk = func(<-chan os.Signal) initAsker { return ask }
		require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
		return in
	}
	hosted := "1\n1\nhttps://api.example.com/v1\n" + askKey + "\n\n"

	// The Compose way: the local model, among four; the reranker is not asked for by Enter.
	tries := useTries(t, true)
	in := askWith("1\n2\n\n")
	assert.True(t, in.localEmbeddings, "the local model is --local-embeddings, as the flag sets it")
	assert.Empty(t, in.answers, "the profile is the flag's line: no setting of a provider")
	assert.Equal(t, map[string]bool{initKeyEmbedURL: true, initKeyEmbedModel: true, initKeyEmbedKey: true,
		initFromEnv + "FALLBACK_URL": true, initFromEnv + "FALLBACK_API_" + "KEY": true,
		initKeyRerankURL: true, initKeyRerankModel: true, initKeyRerankKey: true}, in.decided,
		"the local model clears the endpoint and a fallback with it: the old file's and the environment's give way to the answers")
	assert.Contains(t, out.String(), "  2) The local model through Docker here: a 5 GB image to pull, 4.1 GB of memory while it runs; the import of 898 concepts took 2 h 12 min on a 4-vCPU host's CPU, against 4.5 min hosted\n")
	assert.Contains(t, out.String(), "Choose 1-4 [4]: ")
	assert.Contains(t, out.String(), "None for now: the words alone, a lesser search: by words the answer was among the first five hits for 58.6 % of 70 questions")
	assert.Contains(t, out.String(), "Add one?\n  1) Not now\n  2) A hosted reranker")
	assert.Zero(t, tries.calls, "no provider was chosen: no call")

	// A hosted provider: tried once, with the width of the product's vectors, and kept.
	in = askWith(hosted + "\n")
	require.NotNil(t, tries.embed)
	assert.Equal(t, "https://api.example.com/v1", tries.embed.BaseURL)
	assert.Equal(t, askKey, tries.embed.APIKey, "the key reaches the client")
	assert.Equal(t, initEmbedModel, tries.embed.Model)
	assert.Equal(t, capsa.VectorDim, tries.embed.Dim)
	assert.Equal(t, 1, tries.embed.Attempts, "one call: no retry")
	assert.Equal(t, 1, tries.calls)
	assert.Equal(t, map[string]string{initKeyEmbedURL: "https://api.example.com/v1", initKeyEmbedModel: initEmbedModel, initKeyEmbedKey: askKey},
		envMap(in.answers))
	assert.False(t, in.localEmbeddings)
	assert.Contains(t, out.String(), "Every text of a bundle reaches this provider, and it embeds each query; a hosted one bills both. A key is read hidden and goes to the env file alone.\n")
	assert.Contains(t, out.String(), "The model ["+initEmbedModel+"]: ")
	assert.Contains(t, out.String(), "The API key: \n")
	assert.Contains(t, out.String(), "embeddings: api.example.com answered: one text embedded.\n")
	assert.NotContains(t, out.String(), askKey, "the key is on no line printed")

	// A server that already runs on this machine: no key, and the model the local profile serves.
	in = askWith("2\n\n\n\n\n" + askSecret + "\n2\nhttp://127.0.0.1:11434/v1\n\n\n")
	assert.Contains(t, out.String(), "Choose 1-3 [3]: ", "an existing server: the local model is not offered, it is Compose's")
	assert.NotContains(t, out.String(), "The local model through Docker")
	assert.Equal(t, "http://127.0.0.1:11434/v1", tries.embed.BaseURL)
	assert.Empty(t, tries.embed.APIKey)
	assert.Equal(t, initLocalEmbedModel, tries.embed.Model)
	assert.Equal(t, map[string]string{initKeyEmbedURL: "http://127.0.0.1:11434/v1", initKeyEmbedModel: initLocalEmbedModel}, envMap(in.answers),
		"a key that is nothing is not written")

	// One that does not answer: said so, and kept anyway, chosen again, or none for now.
	_ = useTries(t, false)
	in = askWith(hosted + "2\n\n")
	assert.Contains(t, out.String(), "the embeddings provider at api.example.com did not answer: check the address, the key and the model, or that the server runs.\n"+
		"Keep it anyway?\n  1) Choose again\n  2) Keep it anyway\n  3) None for now\nChoose 1-3 [1]: ")
	assert.Equal(t, askKey, envMap(in.answers)[initKeyEmbedKey], "kept anyway: the key reaches the env file")
	assert.NotContains(t, out.String(), askKey)
	in = askWith(hosted + "1\n4\n\n")
	assert.Empty(t, in.answers, "chosen again, then none for now")
	assert.Len(t, in.decided, 8, "chosen again, then none for now: both questions decided, the embeddings' with the fallback")
	in = askWith(hosted + "3\n\n")
	assert.Empty(t, in.answers, "none for now: the words alone")
	assert.Zero(t, in.localEmbeddings)

	// The reranker: its address, a key and its model, its shape named for its host; tried once.
	tries = useTries(t, true)
	in = askWith("1\n4\n2\nhttps://api.voyageai.com/v1\n" + askKey + "\nvoyage-rerank-2\n")
	require.NotNil(t, tries.rerank)
	assert.Equal(t, askKey, tries.rerank.APIKey)
	assert.Equal(t, "voyage-rerank-2", tries.rerank.Model)
	assert.Equal(t, rerank.APIVoyage, rerank.APIForHost(tries.rerank.BaseURL), "the shape is the host's, as the service names it")
	assert.Equal(t, map[string]string{initKeyRerankURL: "https://api.voyageai.com/v1", initKeyRerankModel: "voyage-rerank-2", initKeyRerankKey: askKey},
		envMap(in.answers))
	assert.Contains(t, out.String(), "Its request shape, by its host: voyage\nThe API key: \nThe model []: ")
	assert.Contains(t, out.String(), "reranker: api.voyageai.com answered: two texts reranked.\n")
	assert.NotContains(t, out.String(), askKey)

	// A flag or the environment answers the question: nothing is asked.
	in = &initOptions{httpPort: port, databasePort: initDatabasePort, localEmbeddings: true}
	out.Reset()
	initAsk = func(<-chan os.Signal) initAsker { return scripted("1\n\n\n", &out) }
	require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
	assert.True(t, in.localEmbeddings)
	assert.NotContains(t, out.String(), "How does this home embed")
	t.Setenv(initKeyEmbedURL, "https://env.example/v1")
	t.Setenv(initKeyRerankURL, "https://env.example/v1")
	out.Reset()
	initAsk = func(<-chan os.Signal) initAsker { return scripted("1\n\n", &out) }
	in = &initOptions{httpPort: port, databasePort: initDatabasePort}
	require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
	assert.NotContains(t, out.String(), "How does this home embed")
	assert.NotContains(t, out.String(), "A reranker")
}

// The probe asks what the saved configuration will use: the width and the input type the env file or the
// environment keeps when one stands, the product's defaults when none does or the one named is not one.
func TestInitProbeAsksAsTheSavedConfigurationWill(t *testing.T) {
	clearSettings(t)
	t.Setenv("PATH", clientsPath(t))
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	useDockerPath(t, true)
	docker := &fakeDocker{}
	port := freePort(t)
	var out bytes.Buffer
	prev := initAsk
	t.Cleanup(func() { initAsk = prev })
	hosterScript := "\n1\n1\nhttps://api.example.com/v1\n" + askKey + "\n\n\n\n"
	for name, tc := range map[string]struct {
		line   string // the case's line of the env file written before the run, beside CAPSA_LOG_LEVEL
		envKey string // the case's setting of the environment, and its value
		envVal string
		dim    int
		input  bool
		saved  string // what the env file holds for the width; a line that is not there is none
		note   string // the line the document adds, and none
	}{
		"shipped width":                     {dim: capsa.VectorDim, input: true},
		"the file's width":                  {line: "CAPSA_EMBEDDINGS_DIM=768\n", dim: 768, input: true, saved: "768"},
		"the environment's":                 {envKey: initKeyEmbedDim, envVal: "768", dim: 768, input: true, saved: "768"},
		"the environment over":              {line: "CAPSA_EMBEDDINGS_DIM=768\n", envKey: initKeyEmbedDim, envVal: "512", dim: 512, input: true, saved: "512"},
		"a blank width of the environment":  {line: "CAPSA_EMBEDDINGS_DIM=768\n", envKey: initKeyEmbedDim, envVal: "  ", dim: 768, input: true, saved: "768"},
		"a blank width of the file":         {line: "CAPSA_EMBEDDINGS_DIM='  '\n", dim: capsa.VectorDim, input: true, saved: "1024"},
		"a width with blanks around it":     {line: "CAPSA_EMBEDDINGS_DIM=' 768 '\n", dim: 768, input: true, saved: "768"},
		"the least width taken":             {line: "CAPSA_EMBEDDINGS_DIM=64\n", dim: 64, input: true, saved: "64"},
		"the greatest width taken":          {line: "CAPSA_EMBEDDINGS_DIM=2000\n", dim: 2000, input: true, saved: "2000"},
		"out of range":                      {line: "CAPSA_EMBEDDINGS_DIM=3000\n", dim: capsa.VectorDim, input: true, saved: "1024", note: dimNote("3000")},
		"out of range, of the environment":  {line: "CAPSA_EMBEDDINGS_DIM=768\n", envKey: initKeyEmbedDim, envVal: "3000", dim: capsa.VectorDim, input: true, saved: "1024", note: dimNote("3000")},
		"under the least":                   {line: "CAPSA_EMBEDDINGS_DIM=63\n", dim: capsa.VectorDim, input: true, saved: "1024", note: dimNote("63")},
		"a value that is not a number":      {line: "CAPSA_EMBEDDINGS_DIM=many\n", dim: capsa.VectorDim, input: true, saved: "1024", note: dimNote("a value that is not a number")},
		"input type off of the file":        {line: "CAPSA_EMBEDDINGS_INPUT_TYPE=false\n", dim: capsa.VectorDim, input: false},
		"input type off of the environment": {envKey: initKeyEmbedInput, envVal: "false", dim: capsa.VectorDim, input: false},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.envKey != "" {
				t.Setenv(tc.envKey, tc.envVal)
			}
			require.NoError(t, os.WriteFile(filepath.Join(home, initEnvName), []byte("CAPSA_LOG_LEVEL=info\n"+tc.line), 0o600))
			tries := useTries(t, true)
			in := &initOptions{httpPort: port, databasePort: initDatabasePort, home: home}
			initAsk = func(<-chan os.Signal) initAsker { return scripted(hosterScript, &out) }
			require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
			require.NotNil(t, tries.embed)
			assert.Equal(t, tc.dim, tries.embed.Dim, "the probe asks the width the saved configuration will use")
			assert.Equal(t, tc.input, tries.embed.InputType, "the probe sends the input type the service will send")
			cfg := savedLoad(t, in, initKeyEmbedDim, tc.saved, tc.note)
			assert.Equal(t, uint(tc.dim), cfg.VectorWidth(), "the service reads from the file the width the probe asked with")
		})
	}

	// The reranker's probe takes the shape the saved configuration names: an explicit CAPSA_RERANK_API
	// wins over the host's guess, which stands when none is named. The env file stands in every case,
	// so the script answers the confirm first. A shape with blanks around it is the service's, trimmed,
	// and a blank one is none: the file's stands.
	rerankerScript := "\n1\n4\n2\nhttps://api.example.com/v1\n" + askKey + "\nr-model\n\n"
	for name, tc := range map[string]struct {
		line   string // the case's line of the env file written before the run
		envKey string // the case's setting of the environment, and its value
		envVal string
		want   rerank.API
		saved  string // what the env file holds for the shape; a line that is not there is none
	}{
		"the host's guess":                        {},
		"the environment's shape":                 {envKey: initKeyRerankAPI, envVal: "cohere", want: rerank.APICohere, saved: "cohere"},
		"the environment's shape, with blanks":    {envKey: initKeyRerankAPI, envVal: " cohere ", want: rerank.APICohere, saved: "cohere"},
		"a blank shape of the environment":        {line: "CAPSA_RERANK_API=voyage\n", envKey: initKeyRerankAPI, envVal: "  ", want: rerank.APIVoyage, saved: "voyage"},
		"the file's shape":                        {line: "CAPSA_RERANK_API=voyage\n", want: rerank.APIVoyage, saved: "voyage"},
		"the file's shape, with blanks around it": {line: "CAPSA_RERANK_API=' voyage '\n", want: rerank.APIVoyage, saved: "voyage"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.envKey != "" {
				t.Setenv(tc.envKey, tc.envVal)
			}
			require.NoError(t, os.WriteFile(filepath.Join(home, initEnvName), []byte("CAPSA_LOG_LEVEL=info\n"+tc.line), 0o600))
			tries := useTries(t, true)
			in := &initOptions{httpPort: port, databasePort: initDatabasePort, home: home}
			initAsk = func(<-chan os.Signal) initAsker { return scripted(rerankerScript, &out) }
			require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
			require.NotNil(t, tries.rerank)
			assert.Equal(t, tc.want, tries.rerank.API, "the probe sends the shape the saved configuration names, the host's guess when none")
			cfg := savedLoad(t, in, initKeyRerankAPI, tc.saved, "")
			assert.Equal(t, tc.saved, cfg.RerankAPI, "the service reads from the file the shape the probe asked with")
		})
	}
}

// dimNote is the line the document adds when a width the service refuses was replaced.
func dimNote(refused string) string {
	least, most := capsa.EmbeddingsDimBounds()
	return initKeyEmbedDim + ": " + refused + " is not a width the service takes (" + strconv.Itoa(least) + " to " +
		strconv.Itoa(most) + "); the env file holds " + strconv.Itoa(capsa.VectorDim)
}

// The wizard and Validate read one pair of bounds: at both ends the width saved is the one the
// service takes, and one past either end is the product's — refused as Validate refuses it.
func TestInitWidthBoundsAreTheServiceOnes(t *testing.T) {
	least, most := capsa.EmbeddingsDimBounds()
	for _, n := range []int{least - 1, least, most, most + 1} {
		cfg := &capsa.Config{DatabaseURL: "postgres://capsa@127.0.0.1:5432/capsa", EmbeddingsDim: n}
		serviceErr := cfg.Validate()
		dim, refused := savedDim(nil, []envLine{{initKeyEmbedDim, strconv.Itoa(n)}})
		if serviceErr != nil {
			require.ErrorContains(t, serviceErr, "CAPSA_EMBEDDINGS_DIM must be from", "a width of %d", n)
			assert.Equal(t, capsa.VectorDim, dim, "a width of %d: the product's is saved", n)
			assert.Equal(t, strconv.Itoa(n), refused)
			continue
		}
		assert.Equal(t, n, dim, "a width of %d stands as saved", n)
		assert.Empty(t, refused)
	}
}

// input_type: the wizard reads the saved value as the service does — the same spellings, no space taken
// off, empty unset. What the probe sends is what the service reads from the file, and a value the service
// refuses is the one the wizard names.
func TestInitInputTypeReadAsTheServiceReadsIt(t *testing.T) {
	clearSettings(t)
	for name, line := range map[string]string{
		"true, a space before it":       "CAPSA_EMBEDDINGS_INPUT_TYPE=' true'\n",
		"true, a space inside it":       "CAPSA_EMBEDDINGS_INPUT_TYPE='tr ue'\n",
		"1":                             "CAPSA_EMBEDDINGS_INPUT_TYPE=1\n",
		"on, which the service refuses": "CAPSA_EMBEDDINGS_INPUT_TYPE=on\n",
		"TRUE":                          "CAPSA_EMBEDDINGS_INPUT_TYPE=TRUE\n",
		"empty, which is unset":         "",
		"false":                         "CAPSA_EMBEDDINGS_INPUT_TYPE=false\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), initEnvName)
			require.NoError(t, os.WriteFile(file, []byte(initKeyDatabaseURL+"=postgres://capsa@127.0.0.1:5432/capsa\n"+line), 0o600))
			t.Setenv("ENV_FILE", file)
			cfg, _, err := capsa.LoadConfigFrom(file)
			old := oldEnv([]byte(line))
			raw := ""
			if len(old) == 1 {
				raw = old[0].value
			}
			on, refused := savedInputType(nil, old)
			if err != nil {
				require.ErrorContains(t, err, initKeyEmbedInput+" must be a boolean")
				assert.Equal(t, raw, refused, "the wizard names the value the service refuses")
				return
			}
			assert.Empty(t, refused)
			assert.Equal(t, cfg.EmbeddingsInputType, on, "the probe sends what the service reads")
		})
	}
}

// A saved input_type the service refuses, in the env file of the home: the setup asks on or off before the
// embeddings' question — on every way, since none of them writes the setting — and the answer is written in the
// place of the value. The probe sends it, and the service reads it from the file written.
func TestInitAsksOverAnInputTypeTheServiceRefuses(t *testing.T) {
	clearSettings(t)
	t.Setenv("PATH", clientsPath(t))
	useDockerPath(t, true)
	docker := &fakeDocker{}
	port := freePort(t)
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	hosted := "1\n1\nhttps://api.example.com/v1\n" + askKey + "\n\n\n"
	for name, tc := range map[string]struct {
		line   string // the env file's value, as it stands
		way    string // the answers after the question of the input type: the way, then the rest
		answer string // the answer to the question of the input type
		on     bool
		probed bool // whether the way tries a provider
		envURL bool // the environment names the base URL: the question of the embeddings is not asked
	}{
		"a value that is not a boolean, the default": {line: "x", way: hosted, answer: "\n", on: true, probed: true},
		"true with a space before it, off chosen":    {line: "' true'", way: hosted, answer: "2\n", on: false, probed: true},
		"on, which the service refuses":              {line: "on", way: "2\n\n\n", answer: "\n", on: true},
		"none for now, off":                          {line: "yes", way: "4\n\n\n", answer: "2\n", on: false},
		"the environment's base URL, off":            {line: "x", way: "\n", answer: "2\n", on: false, envURL: true},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.envURL {
				t.Setenv(initKeyEmbedURL, "https://env.example/v1")
			}
			require.NoError(t, os.WriteFile(filepath.Join(home, initEnvName),
				[]byte("CAPSA_LOG_LEVEL=info\n"+initKeyEmbedInput+"="+tc.line+"\n"), 0o600))
			tries := useTries(t, true)
			var out bytes.Buffer
			prev := initAsk
			t.Cleanup(func() { initAsk = prev })
			// The script answers first the confirm over the env file that stands, then the way of the database; the
			// question of the input type comes next, and the last empty line is the clients'.
			in := &initOptions{httpPort: port, databasePort: initDatabasePort, home: home}
			raw := oldValue(in.oldFile(), initKeyEmbedInput)
			initAsk = func(<-chan os.Signal) initAsker { return scripted("\n1\n"+tc.answer+tc.way+"\n", &out) }
			require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), func(string) bool { return false }))
			question := initKeyEmbedInput + " in the env file is " + strconv.Quote(raw) + ": the service takes true or false, as written.\n" +
				"Send the input type on each request?\n  1) On\n  2) Off\nChoose 1-2 [1]: "
			assert.Contains(t, out.String(), question, "the value is named as it stands, and on is the default")
			assert.Less(t, strings.Index(out.String(), "How does this home get its database?"), strings.Index(out.String(), "Send the input type"),
				"asked after the way of the database, before the providers'")
			if tc.probed {
				require.NotNil(t, tries.embed)
				assert.Equal(t, tc.on, tries.embed.InputType, "the probe sends the answer, as the service will read it")
			}
			cfg := savedLoad(t, in, initKeyEmbedInput, strconv.FormatBool(tc.on), "")
			assert.Equal(t, tc.on, cfg.EmbeddingsInputType, "the service reads the answer from the file written")
		})
	}
}

// At the command, a saved input_type the service refuses is never left standing by a run that ends well: one of
// the environment's stops the setup with a usage error that names the variable, its value as it stands and the
// shell it stands in — nothing is written; without a terminal the one of the env file stops the same way, naming
// the file, before an existing server is reached.
func TestInitStopsOverAnInputTypeTheServiceRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		terminal bool
		inShell  bool   // the value stands in the shell; else in the env file of the home
		server   bool   // --database names a server that does not answer
		script   string // the answers before the stop, at a terminal
		where    string // where the error says the value stands: a prefix, the file's path after it
	}{
		"the shell's, at a terminal":        {terminal: true, inShell: true, script: "1\n", where: "in this shell"},
		"the file's, without a terminal":    {where: "in "},
		"the shell's, without a terminal":   {inShell: true, where: "in this shell"},
		"the file's, on an existing server": {server: true, where: "in "},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			useDocker(t, &fakeDocker{})
			useDockerPath(t, true)
			useTerminal(t, tc.terminal)
			home := filepath.Join(t.TempDir(), "home")
			envFile := filepath.Join(home, initEnvName)
			args := []string{"init", "--home", home, "--http-port", freePort(t)}
			switch {
			case tc.inShell:
				t.Setenv(initKeyEmbedInput, " true")
				if tc.terminal {
					useAsk(t, tc.script)
				}
			default:
				require.NoError(t, os.MkdirAll(home, 0o700))
				if tc.server {
					args = append(args, "--database", "postgres://u@"+closedPort(t)+"/capsa")
				}
				require.NoError(t, os.WriteFile(envFile, []byte(initKeyEmbedInput+"=' true'\n"), 0o600))
				args = append(args, "--yes")
			}
			code, out := runArgs(t, args...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Empty(t, out.stdout, "no document: the run wrote nothing")
			assert.Contains(t, out.stderr, "error: "+initKeyEmbedInput+` is " true" `+tc.where, "the variable and its value as it stands, with a space before it")
			assert.True(t, strings.HasSuffix(out.stderr, "run `capsa --help` for usage\n"), "the stop is the last line: no question follows it")
			if tc.inShell {
				assert.NoDirExists(t, home, "nothing is written")
				return
			}
			got, err := os.ReadFile(envFile)
			require.NoError(t, err)
			assert.Equal(t, initKeyEmbedInput+"=' true'\n", string(got), "the env file stands as it was")
			assert.NoFileExists(t, filepath.Join(home, initComposeName))
		})
	}
}

// At the command, with the default home: the end names a .env of the working directory, which every command run
// from there with no ENV_FILE reads before the file the wizard wrote — and names none without one, or when
// ENV_FILE names a file.
func TestInitEndNamesTheDotEnvOfTheWorkingDirectory(t *testing.T) {
	for name, tc := range map[string]struct {
		dotEnv bool // a .env stands in the working directory
		named  bool // ENV_FILE names a file
		note   bool // the end names the .env
	}{
		"a .env here":                  {dotEnv: true, note: true},
		"no .env here":                 {},
		"a .env here, ENV_FILE naming": {dotEnv: true, named: true},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			home := t.TempDir()
			previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
			t.Cleanup(func() { capsa.SetHomeLookup(previous) })
			defaultHome, err := capsa.DefaultHome()
			require.NoError(t, err)
			useDocker(t, &fakeDocker{})
			useDockerPath(t, true)
			useProbe(t, refused)
			useTerminal(t, false)
			dir := t.TempDir()
			t.Chdir(dir)
			if tc.dotEnv {
				require.NoError(t, os.WriteFile(filepath.Join(dir, initEnvName), []byte("CAPSA_LOG_LEVEL=info\n"), 0o600))
			}
			if tc.named {
				named := filepath.Join(dir, "named.env")
				require.NoError(t, os.WriteFile(named, []byte("CAPSA_LOG_LEVEL=info\n"), 0o600))
				t.Setenv("ENV_FILE", named)
			}
			prev := os.Args
			os.Args = []string{"capsa", "init", "--http-port", freePort(t)}
			t.Cleanup(func() { os.Args = prev })
			read := capsys(t)
			code := run()
			out := read()
			var doc initDoc
			require.NoError(t, json.Unmarshal([]byte(out.stdout), &doc), out.stdout)
			assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
			assert.Equal(t, filepath.Join(defaultHome, initEnvName), doc.EnvFile)
			note := "a " + initEnvName + " stands in the working directory and is read first by every capsa command run from it " +
				"with no ENV_FILE — not the env file written here; name ENV_FILE=" + shQuote(doc.EnvFile) + " on each command, or move that file"
			if tc.note {
				assert.Equal(t, []string{note}, doc.Notes)
				assert.Contains(t, out.stderr, note+"\n")
			} else {
				assert.Empty(t, doc.Notes)
				assert.NotContains(t, out.stderr, "stands in the working directory")
			}
		})
	}
}

// exportedNote is the line the default home's document adds for a setting the shell holds over the file's line.
func exportedNote(key string) string {
	return key + " is exported in this shell and wins over the default home's env file: every later capsa " +
		"command reads it — unset it in the shell"
}

// savedLoad pins the three readings of a saved setting: the env file holds what the probe asked with
// (saved, for key), the document says note and nothing else, and the service loads the file.
func savedLoad(t *testing.T, in *initOptions, key, saved, note string) capsa.Config {
	t.Helper()
	lines := initEnv(in, initModeDatabase, "postgres://capsa@127.0.0.1:5432/capsa", os.Environ(), in.oldFile())
	assert.Equal(t, saved, envMap(lines)[key], "the env file saves the value the probe asked with")
	assert.Equal(t, note, strings.Join(in.notes, "\n"), "the document says what was replaced, and nothing else")
	text, err := renderInitEnv(lines, false)
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "saved.env")
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
	// The load sets the file's settings in the process: they are unset first, and so they stand at the end.
	clearSettings(t)
	cfg, _, err := capsa.LoadConfigFrom(file)
	require.NoError(t, err, "the file written loads")
	return cfg
}

// At the command, against two servers of the test's own — an embeddings one and a reranker's: the keys
// typed reach the env file alone, in the mode 0600; the document on stdout names each provider by its host
// and says that its key is set; the questions, the error and every other line on stderr carry neither key;
// and a quit after a key leaves nothing behind.
func TestInitSetupAtTheCommandKeepsTheKeys(t *testing.T) {
	clearSettings(t)
	useDocker(t, &fakeDocker{})
	useDockerPath(t, true)
	useProbe(t, refused)
	useTerminal(t, true)
	embedKey := strings.Join([]string{"ask-", "e#mbed ", "/% ", "key"}, "")
	rerankKey := strings.Join([]string{"ask-", "r#erank ", "/% ", "key"}, "")
	embeddings := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[` + strings.Repeat("0.1,", capsa.VectorDim-1) + `0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
	}))
	t.Cleanup(embeddings.Close)
	reranker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rerank" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`))
	}))
	t.Cleanup(reranker.Close)

	home := filepath.Join(t.TempDir(), "home")
	useAsk(t, strings.Join([]string{"1", "1", embeddings.URL + "/v1", embedKey, "", "2", reranker.URL + "/v1", rerankKey, "rerank-model", "", ""}, "\n"))
	code, out, doc := initRun(t, "init", "--home", home, "--http-port", freePort(t))
	assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
	assert.Equal(t, initModeDocker, doc.Server.Mode)
	require.NotNil(t, doc.EmbeddingsProvider)
	// A provider is named by the host of its address — with its port, without the scheme and never a user info.
	assert.Equal(t, strings.TrimPrefix(embeddings.URL, "http://"), doc.EmbeddingsProvider.Host, "a provider is named by its host")
	assert.True(t, doc.EmbeddingsProvider.Key, "and said to hold a key")
	require.NotNil(t, doc.Reranker)
	assert.Equal(t, strings.TrimPrefix(reranker.URL, "http://"), doc.Reranker.Host)
	assert.True(t, doc.Reranker.Key)
	assert.Contains(t, out.stderr, "init stopped at", "the error is on stderr")
	assert.NotContains(t, out.stdout+out.stderr, embedKey, "the key is on no output: not the document, not the error")
	assert.NotContains(t, out.stdout+out.stderr, rerankKey)

	// The env file alone: both keys and both addresses, as they were typed, and its mode 0600 where the filesystem keeps one.
	envFile := filepath.Join(home, initEnvName)
	got, err := godotenv.Read(envFile)
	require.NoError(t, err)
	of := func(keys ...string) map[string]string {
		m := map[string]string{}
		for _, k := range keys {
			m[k] = got[k]
		}
		return m
	}
	providerKeys := []string{initKeyEmbedURL, initKeyEmbedModel, initKeyEmbedKey, initKeyRerankURL, initKeyRerankModel, initKeyRerankKey}
	assert.Equal(t, map[string]string{initKeyEmbedURL: embeddings.URL + "/v1", initKeyEmbedModel: initEmbedModel, initKeyEmbedKey: embedKey,
		initKeyRerankURL: reranker.URL + "/v1", initKeyRerankModel: "rerank-model", initKeyRerankKey: rerankKey}, of(providerKeys...))
	stat, err := os.Stat(envFile)
	require.NoError(t, err)
	privateMode(t, "the env file", stat)

	// A quit after a key — the embeddings one's, the reranker's one's: nothing is written, and the key
	// typed is on no output. The run before left its env file as ENV_FILE, and capsa loads it: the settings
	// are cleared again, or the environment answers the questions and no key is asked.
	for name, script := range map[string]string{
		"the embeddings": strings.Join([]string{"1", "1", embeddings.URL + "/v1", embedKey, "q"}, "\n"),
		"the reranker":   strings.Join([]string{"1", "1", embeddings.URL + "/v1", embedKey, "", "2", reranker.URL + "/v1", rerankKey, "q"}, "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			home := filepath.Join(t.TempDir(), "home")
			useAsk(t, script)
			code, out := runArgs(t, "init", "--home", home, "--http-port", freePort(t))
			assert.Equal(t, exitFail, code, out.stderr)
			assert.Contains(t, out.stderr, "nothing was written")
			assert.Empty(t, out.stdout)
			assert.NoDirExists(t, home)
			assert.NotContains(t, out.stdout+out.stderr, embedKey)
			assert.NotContains(t, out.stdout+out.stderr, rerankKey)
		})
	}
}

// watchTheWait is a diagnostic of a command that does not end, out with its cause: after a minute the stack
// of every goroutine goes to the binary's own stderr — not the standard error a run captures — after the
// mark `go test -json` reads as the end of a test's lines, so a job's count prints it. A run that ends
// stops it.
func watchTheWait() func() {
	real := os.Stderr
	timer := time.AfterFunc(time.Minute, func() {
		stack := make([]byte, 1<<20)
		n := runtime.Stack(stack, true)
		_, _ = fmt.Fprintf(real, "\x16=== NAME  \nstill running after a minute:\n%s", stack[:n])
	})
	return func() { timer.Stop() }
}

// At the command, over an env file whose width the service refuses: the file written holds the
// product's width, the document says so, and the service loads it.
func TestInitSavesAWidthTheServiceTakes(t *testing.T) {
	defer watchTheWait()()
	clearSettings(t)
	useDocker(t, &fakeDocker{})
	useDockerPath(t, true)
	useProbe(t, refused)
	useTerminal(t, true)
	useTries(t, true)
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	envFile := filepath.Join(home, initEnvName)
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_EMBEDDINGS_DIM=3000\n"), 0o600))
	// The script answers first the confirm over the env file that stands, then the way, the provider, the
	// reranker and the clients.
	useAsk(t, "\n1\n1\nhttps://api.example.com/v1\n"+askKey+"\n\n\n\n")
	code, out, doc := initRun(t, "init", "--home", home, "--http-port", freePort(t))
	assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
	assert.Equal(t, []string{dimNote("3000")}, doc.Notes)
	assert.Contains(t, out.stderr, dimNote("3000")+"\n")
	got, err := godotenv.Read(envFile)
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(capsa.VectorDim), got[initKeyEmbedDim], "the width the service refuses is replaced")
	cfg, _, err := capsa.LoadConfigFrom(envFile)
	require.NoError(t, err, "the file written loads")
	assert.Equal(t, uint(capsa.VectorDim), cfg.VectorWidth())
}

// At the command, a fallback exported in the process and «None for now»: the env file holds the key
// empty, and loads clean while the variable stands. With the default home the environment wins over
// the file: the wizard cannot change a shell, the document names each exported setting a later
// command would read, and such a command refuses until the variable is unset.
func TestInitNoneForNowWithAFallbackExported(t *testing.T) {
	fallback := initFromEnv + "FALLBACK_URL"
	fallbackNote := fallback + " is exported in this shell and wins over the default home's env file: every later capsa " +
		"command reads it — unset it in the shell, or name the first endpoint (" + initKeyEmbedURL + ") in the env file"
	for name, defaultHome := range map[string]bool{"a home made with --home": false, "the default home": true} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			home := filepath.Join(t.TempDir(), "home")
			if defaultHome {
				home = t.TempDir()
				previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
				t.Cleanup(func() { capsa.SetHomeLookup(previous) })
			}
			useDocker(t, &fakeDocker{})
			useDockerPath(t, true)
			useProbe(t, refused)
			useTerminal(t, true)
			t.Setenv(fallback, "https://fb.example/v1")
			t.Setenv(initKeyRerankKey, "x")
			useAsk(t, "1\n4\n\n\n")
			args := []string{"init", "--http-port", freePort(t)}
			if !defaultHome {
				args = append(args, "--home", home)
			}
			code, out, doc := initRun(t, args...)
			assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
			assert.Contains(t, out.stderr, "init stopped at ready", "the configuration loads: the fallback is gone from the file's settings")
			envFile := doc.EnvFile
			got, err := godotenv.Read(envFile)
			require.NoError(t, err)
			_, held := got[fallback]
			assert.True(t, held, "the cleared key is written")
			assert.Empty(t, got[fallback], "and written empty: an empty value is no fallback")
			assert.Empty(t, got[initKeyRerankKey], "the reranker's key, exported and cleared with it, is written empty too")
			assert.NotContains(t, got, initKeyEmbedKey, "a key that was named nowhere is written nowhere")
			_, _, err = capsa.LoadConfigFrom(envFile)
			require.NoError(t, err, "the file written loads clean while the variable stands")

			want := []string(nil)
			if defaultHome {
				want = []string{fallbackNote, initKeyRerankKey + " is exported in this shell and wins over the default home's env file: " +
					"every later capsa command reads it — unset it in the shell"}
			}
			assert.Equal(t, want, doc.Notes)
			if defaultHome {
				assert.Contains(t, out.stderr, fallbackNote+"\n")
				assert.NotContains(t, out.stdout+out.stderr, "https://fb.example", "the value of the variable is on no output")
				assert.NotContains(t, out.stdout+out.stderr, initKeyRerankKey+"=x", "and neither is the key's")
				// A later command reads the default home's file with no ENV_FILE: the environment wins over it.
				// The variable is exported again: the load of the named file above set it empty in the process.
				t.Setenv(fallback, "https://fb.example/v1")
				require.NoError(t, os.Unsetenv("ENV_FILE"))
				_, err = capsa.LoadConfig("")
				require.ErrorContains(t, err, fallback+" is set but "+initKeyEmbedURL+" is not")
				require.NoError(t, os.Unsetenv(fallback))
				_, err = capsa.LoadConfig("")
				require.NoError(t, err, "unset, as the document says: the later command runs")
			} else {
				assert.NotContains(t, out.stderr, "is exported in this shell", "a home made with --home: its file wins over the environment")
			}
		})
	}
}

// With the default home the environment wins over its file, a value it holds blank too, and the wizard cannot
// change a shell: the document names each setting of a provider the shell holds over a line of the file that
// reads otherwise, and none where the two read the same.
func TestInitDefaultHomeNamesWhatTheShellHoldsOverTheFile(t *testing.T) {
	clearSettings(t)
	typed := "typ" + "ed-" + "key"
	fallback := initFromEnv + "FALLBACK_URL"
	old := []envLine{{initKeyEmbedDim, "768"}, {initKeyRerankAPI, "cohere"}}
	for name, tc := range map[string]struct {
		environ []string   // what the shell holds
		answers []envLine  // what the questions answered
		decided [][]string // the keys the questions decided
		key     string     // the line looked at, and what the env file holds for it
		line    string
		notes   []string
	}{
		"nothing in the shell":                       {key: initKeyEmbedDim, line: "768"},
		"the shell's width, one the service takes":   {environ: []string{initKeyEmbedDim + "=768"}, key: initKeyEmbedDim, line: "768"},
		"the shell's shape, with blanks around it":   {environ: []string{initKeyRerankAPI + "= cohere "}, key: initKeyRerankAPI, line: "cohere"},
		"a blank width of the shell over the file's": {environ: []string{initKeyEmbedDim + "=  "}, key: initKeyEmbedDim, line: "768", notes: []string{exportedNote(initKeyEmbedDim)}},
		"a width the shell holds, refused":           {environ: []string{initKeyEmbedDim + "=3000"}, key: initKeyEmbedDim, line: "1024", notes: []string{dimNote("3000"), exportedNote(initKeyEmbedDim)}},
		"a blank key of the shell, an answer typed":  {environ: []string{initKeyEmbedKey + "= "}, answers: []envLine{{initKeyEmbedKey, typed}}, decided: [][]string{initEmbedKeys}, key: initKeyEmbedKey, line: typed, notes: []string{exportedNote(initKeyEmbedKey)}},
		"the shell's key, the answer the same":       {environ: []string{initKeyEmbedKey + "=" + typed}, answers: []envLine{{initKeyEmbedKey, typed}}, decided: [][]string{initEmbedKeys}, key: initKeyEmbedKey, line: typed},
		"the shell's fallback over a cleared one":    {environ: []string{fallback + "=https://fb.example/v1"}, decided: [][]string{initEmbedFallbackKeys}, key: fallback, line: "", notes: []string{exportedNote(fallback) + ", or name the first endpoint (" + initKeyEmbedURL + ") in the env file"}},
	} {
		t.Run(name, func(t *testing.T) {
			in := &initOptions{httpPort: "8116", defaultHome: true}
			for _, keys := range tc.decided {
				in.decide(tc.answers, keys)
			}
			got := envMap(initEnv(in, initModeDatabase, "postgres://x", tc.environ, old))
			assert.Equal(t, tc.line, got[tc.key], "the env file saves the file's own reading")
			assert.Equal(t, tc.notes, in.notes, "the document names what the shell holds over the file, and nothing else")
		})
	}
}

// At the command, a blank width exported in the process over the env file's, with the default home: the file
// saves the file's width, the document names the variable, and a later command reads the product's width while
// the variable stands — unset, as the document says, it reads the file's.
func TestInitBlankWidthExportedWithTheDefaultHome(t *testing.T) {
	clearSettings(t)
	home := t.TempDir()
	previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
	t.Cleanup(func() { capsa.SetHomeLookup(previous) })
	defaultHome, err := capsa.DefaultHome()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(defaultHome, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(defaultHome, initEnvName), []byte("CAPSA_EMBEDDINGS_DIM=768\n"), 0o600))
	useDocker(t, &fakeDocker{})
	useDockerPath(t, true)
	useProbe(t, refused)
	useTerminal(t, true)
	useTries(t, true)
	t.Setenv(initKeyEmbedDim, " ")
	// The script answers first the confirm over the env file that stands, then the way, the provider, the
	// reranker and the clients.
	useAsk(t, "\n1\n1\nhttps://api.example.com/v1\n"+askKey+"\n\n\n\n")
	code, out, doc := initRun(t, "init", "--http-port", freePort(t))
	assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
	assert.Equal(t, filepath.Join(defaultHome, initEnvName), doc.EnvFile)
	assert.Equal(t, []string{exportedNote(initKeyEmbedDim)}, doc.Notes)
	assert.Contains(t, out.stderr, exportedNote(initKeyEmbedDim)+"\n")
	got, err := godotenv.Read(doc.EnvFile)
	require.NoError(t, err)
	assert.Equal(t, "768", got[initKeyEmbedDim], "the file saves the file's width: the shell's blank one is no value")

	// A later command reads the default home's file with no ENV_FILE: the environment wins over it, and the
	// blank width is read as none — the product's. The variable is exported again: the run above set the
	// file's settings in the process.
	require.NoError(t, os.Unsetenv("ENV_FILE"))
	t.Setenv(initKeyEmbedDim, " ")
	cfg, err := capsa.LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, uint(capsa.VectorDim), cfg.VectorWidth(), "while the variable stands, the service reads the product's width")
	require.NoError(t, os.Unsetenv(initKeyEmbedDim))
	cfg, err = capsa.LoadConfig("")
	require.NoError(t, err, "unset, as the document says: the later command runs")
	assert.Equal(t, uint(768), cfg.VectorWidth(), "and reads the file's width")
}

// The env file holds what the answers made of their keys: what the file held and the environment holds of
// them gives way, a key that is nothing is not written, and the rest of the family is written again as it stood.
// None for now, embeddings or reranker, clears what the questions decide: the endpoint, a fallback kept without
// its first endpoint is refused by the server, the reranker's three.
func TestInitEnvTakesTheAnswers(t *testing.T) {
	old := []envLine{{initKeyEmbedURL, "https://old.example/v1"}, {initKeyEmbedModel, "old/model"}, {initFromEnv + "DIM", "768"},
		{initFromEnv + "FALLBACK_URL", "https://old-fb.example/v1"}, {initFromEnv + "FALLBACK_API_" + "KEY", "old-fb"},
		{initKeyRerankURL, "https://old.example/v1"}, {initKeyRerankModel, "old/rerank"}}
	environ := []string{"CAPSA_EMBEDDINGS_MODEL=env/model", "CAPSA_EMBEDDINGS_API_" + "KEY=env-key"}
	base := initOptions{httpPort: "8116"}
	none := base
	none.decide(nil, slices.Concat(initEmbedKeys, initEmbedFallbackKeys))
	none.decide(nil, initRerankKeys)
	got := envMap(initEnv(&none, initModeDatabase, "postgres://x", environ, old))
	assert.Equal(t, map[string]string{initFromEnv + "DIM": "768", initKeyDatabaseURL: "postgres://x", initKeyHTTPAddr: "127.0.0.1:8116",
		initKeyEmbedURL: "", initKeyEmbedModel: "", initKeyEmbedKey: "", initFromEnv + "FALLBACK_URL": "", initFromEnv + "FALLBACK_API_" + "KEY": "",
		initKeyRerankURL: "", initKeyRerankModel: ""}, got,
		"none for now: no value of a provider from anywhere; a key the questions cleared that the file or the environment names is written empty")
	assert.Empty(t, none.notes, "a home made with --home names no exported setting: its file wins over the environment")
	defaultHome := none
	defaultHome.defaultHome = true
	initEnv(&defaultHome, initModeDatabase, "postgres://x", environ, old)
	assert.Equal(t, []string{
		"CAPSA_EMBEDDINGS_API_" + "KEY is exported in this shell and wins over the default home's env file: every later capsa command reads it — unset it in the shell",
		initKeyEmbedModel + " is exported in this shell and wins over the default home's env file: every later capsa command reads it — unset it in the shell"},
		defaultHome.notes, "the default home's document names an exported setting a later command would read over its file")

	untouched := envMap(initEnv(&base, initModeDatabase, "postgres://x", environ, old))
	assert.Equal(t, "env/model", untouched[initKeyEmbedModel], "without the setup: the environment's value wins")
	assert.Equal(t, "old/model", oldValue(old, initKeyEmbedModel))
	assert.Equal(t, "https://old.example/v1", untouched[initKeyEmbedURL])
	assert.Equal(t, "env-key", untouched[initKeyEmbedKey])
	assert.Equal(t, "https://old-fb.example/v1", untouched[initFromEnv+"FALLBACK_URL"], "the fallback of the file stands")
	assert.Equal(t, "https://old.example/v1", untouched[initKeyRerankURL], "the reranker's lines of the file stand")

	hosted := base
	hosted.decide([]envLine{{initKeyEmbedURL, "https://api.example.com/v1"}, {initKeyEmbedModel, "chosen/model"}, {initKeyEmbedKey, askKey}}, initEmbedKeys)
	got = envMap(initEnv(&hosted, initModeDatabase, "postgres://x", environ, old))
	assert.Equal(t, map[string]string{initFromEnv + "DIM": "768", initKeyEmbedURL: "https://api.example.com/v1", initKeyEmbedModel: "chosen/model",
		initKeyEmbedKey: askKey, initFromEnv + "FALLBACK_URL": "https://old-fb.example/v1", initFromEnv + "FALLBACK_API_" + "KEY": "old-fb",
		initKeyRerankURL: "https://old.example/v1", initKeyRerankModel: "old/rerank",
		initKeyDatabaseURL: "postgres://x", initKeyHTTPAddr: "127.0.0.1:8116"}, got,
		"the answer over the environment and the file; a chosen endpoint keeps the fallback and the reranker's lines")
}

// providerView names a provider by the host of its address, never by its user info, and says whether a key is set.
func TestInitProviderView(t *testing.T) {
	inURL := strings.Join([]string{"k", "ey-", "in-", "url"}, "")
	view := providerView([]envLine{{initKeyEmbedURL, "https://user:" + inURL + "@api.example.com/v1"}, {initKeyEmbedKey, askKey}}, initKeyEmbedURL, initKeyEmbedKey)
	require.NotNil(t, view)
	assert.Equal(t, "api.example.com", view.Host)
	assert.True(t, view.Key)
	assert.NotContains(t, view.Host, inURL, "the user info of an address is never said")
	assert.Nil(t, providerView([]envLine{{initKeyEmbedKey, askKey}}, initKeyEmbedURL, initKeyEmbedKey), "no address: no provider")
}

// The try of a chosen provider is one call, to the service's own route, with the key in its header and the
// width of the product's vectors asked; a server of another width, or one that fails, is a provider that did not
// answer.
func TestInitTryIsOneCall(t *testing.T) {
	var embedCalls, rerankCalls int
	var embedKey, rerankKey, embedPath, rerankAnswer string
	var body struct {
		Model      string   `json:"model"`
		Input      []string `json:"input"`
		Dimensions int      `json:"dimensions"`
		Documents  []any    `json:"documents"`
	}
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/v1/embeddings":
			embedCalls++
			embedPath = r.URL.Path
			embedKey = r.Header.Get("Authorization")
			if status != http.StatusOK || body.Dimensions != capsa.VectorDim {
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"embedding":[` + strings.Repeat("0.1,", capsa.VectorDim-1) + `0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
		case "/v1/rerank":
			rerankCalls++
			rerankKey = r.Header.Get("Authorization")
			if rerankAnswer == "" {
				rerankAnswer = `{"results":[{"index":0,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`
			}
			_, _ = w.Write([]byte(rerankAnswer))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := &embed.OpenAIConfig{BaseURL: srv.URL + "/v1", APIKey: askKey, Model: "m", Dim: capsa.VectorDim, Timeout: initTryTimeout, Attempts: 1}
	require.NoError(t, tryEmbed(context.Background(), cfg))
	assert.Equal(t, "/v1/embeddings", embedPath)
	assert.Equal(t, "Bearer "+askKey, embedKey)
	assert.Equal(t, 1, len(body.Input), "one text")
	assert.Equal(t, "m", body.Model)
	other := *cfg
	other.Dim = capsa.VectorDim + 1
	require.Error(t, tryEmbed(context.Background(), &other), "a server of another width did not answer")
	status = http.StatusInternalServerError
	require.Error(t, tryEmbed(context.Background(), cfg))
	assert.Equal(t, 3, embedCalls, "three tries, three calls: none is retried")

	rcfg := &rerank.Config{BaseURL: srv.URL + "/v1", APIKey: askKey, Model: "r", Timeout: initTryTimeout}
	err := tryRerank(context.Background(), rcfg)
	require.NoError(t, err)
	assert.Equal(t, "Bearer "+askKey, rerankKey)
	assert.Equal(t, 2, len(body.Documents), "two texts")
	assert.Equal(t, 1, rerankCalls)

	// An answer that names no usable score for each of the two texts — an index outside them, or none
	// for one — is a provider that did not answer, not one to save.
	for name, answer := range map[string]string{
		"an index outside": `{"results":[{"index":5,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`,
		"an index short":   `{"results":[{"index":-1,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`,
		"no index":         `{"results":[{"relevance_score":0.9}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			rerankAnswer = answer
			require.Error(t, tryRerank(context.Background(), rcfg), "%s: the answer is not one to save", name)
		})
	}
	before := rerankCalls
	rcfg.BaseURL = "not a url"
	require.Error(t, tryRerank(context.Background(), rcfg))
	err = tryRerank(context.Background(), &rerank.Config{BaseURL: srv.URL + "/v1", APIKey: askKey, Model: "r", API: rerank.API("other")})
	require.Error(t, err)
	assert.Equal(t, before, rerankCalls, "an address or a shape that is not one is refused before any call")
}

// The end names the file that wins: a .env of the working directory is read before the default home's file by
// every command run from there with no ENV_FILE. No line without one, and none when ENV_FILE names a file.
func TestInitReadFirstNamesTheFileThatWins(t *testing.T) {
	clearSettings(t)
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ENV_FILE", "")
	envPath := filepath.Join(dir, "home", initEnvName)
	dotEnv := filepath.Join(dir, initEnvName)
	require.NoError(t, os.WriteFile(dotEnv, []byte("CAPSA_LOG_LEVEL=info\n"), 0o600))
	note := initReadFirst(capsa.EnvFileOf(os.Getenv("ENV_FILE")), envPath)
	assert.Contains(t, note, "a .env stands in the working directory and is read first", "the file is named as EnvFileOf names it, for the directory it stands in")
	assert.Contains(t, note, "ENV_FILE="+shQuote(envPath))

	require.NoError(t, os.Remove(dotEnv))
	assert.Empty(t, initReadFirst(capsa.EnvFileOf(os.Getenv("ENV_FILE")), envPath), "no .env here: nothing to name")

	named := filepath.Join(dir, "named.env")
	require.NoError(t, os.WriteFile(named, []byte("CAPSA_LOG_LEVEL=info\n"), 0o600))
	t.Setenv("ENV_FILE", named)
	assert.Empty(t, initReadFirst(capsa.EnvFileOf(os.Getenv("ENV_FILE")), envPath), "a file ENV_FILE names wins: nothing to name")
}
