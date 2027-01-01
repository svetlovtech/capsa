package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The keys the questions of a provider write to the env file. An API key's name is split, so no line reads
// as a credential.
const (
	initKeyEmbedURL    = initFromEnv + "BASE_URL"
	initKeyEmbedModel  = initFromEnv + "MODEL"
	initKeyEmbedKey    = initFromEnv + "API_" + "KEY"
	initKeyEmbedDim    = initFromEnv + "DIM"
	initKeyEmbedInput  = initFromEnv + "INPUT_TYPE"
	initKeyRerankURL   = initRerankFromEnv + "BASE_URL"
	initKeyRerankModel = initRerankFromEnv + "MODEL"
	initKeyRerankKey   = initRerankFromEnv + "API_" + "KEY"
	initKeyRerankAPI   = initRerankFromEnv + "API"

	// initEmbedModel is the model capsa names when none is: a hosted provider is asked with it.
	initEmbedModel = "perplexity/pplx-embed-v2-context-0.6b"
	// initLocalEmbedModel is the model the local profile serves (docker-compose.yml), asked of a server
	// that already runs on this machine.
	initLocalEmbedModel = "BAAI/bge-m3"

	// initTryTimeout bounds the one call a provider chosen gets.
	initTryTimeout = 10 * time.Second
)

// initEmbedKeys and initRerankKeys are what one question decides: an answer replaces what the env file held
// and what the environment holds of them.
var (
	initEmbedKeys         = []string{initKeyEmbedURL, initKeyEmbedModel, initKeyEmbedKey}
	initEmbedFallbackKeys = []string{initFromEnv + "FALLBACK_URL", initFromEnv + "FALLBACK_API_" + "KEY"}
	initRerankKeys        = []string{initKeyRerankURL, initKeyRerankModel, initKeyRerankKey}
)

// decide records an answer: the keys are the question's, and the lines their values — a key among them
// with no line is set to nothing, and the file's and the environment's value of it is not written.
func (in *initOptions) decide(lines []envLine, keys []string) {
	if in.decided == nil {
		in.decided = map[string]bool{}
	}
	for _, k := range keys {
		in.decided[k] = true
	}
	for _, l := range lines {
		if l.value != "" {
			in.answers = append(in.answers, l)
		}
	}
	slices.SortFunc(in.answers, func(a, b envLine) int { return strings.Compare(a.key, b.key) })
}

// saved answers what the saved configuration holds for a key: savedSetting over the environment
// and the env file of the home. The keys the questions do not decide — the width, the input type,
// the reranker's shape — stand as the configuration the service will read them from.
func (in *initOptions) saved(key string) string {
	return savedSetting(os.Environ(), in.oldFile(), key)
}

// savedSetting is the one reading of a saved setting, for the probe and for the env file: the
// environment's value when it is not blank, else the env file's — trimmed, as the service reads
// it. A blank value is no value, and the next source stands.
func savedSetting(environ []string, old []envLine, key string) string {
	if v := strings.TrimSpace(envSetting(environ, key)); v != "" {
		return v
	}
	return strings.TrimSpace(oldValue(old, key))
}

// envSetting is a key's value in an environment as a list of KEY=value: the first one's, as written,
// and none when the list names it not.
func envSetting(environ []string, key string) string {
	v, _ := envNamed(environ, key)
	return v
}

// envNamed is envSetting, and says whether the environment names the key at all. A value it holds
// blank is named: the service reads it as no value, and under the default home it stands over the
// file's line all the same.
func envNamed(environ []string, key string) (string, bool) {
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// savedDim is the width the env file saves and the probe asks with: the saved setting's when the
// service takes it, else the product's — a width the service refuses is never saved. The second
// answer is the width refused, as saved, and none when the one saved stands. The bounds are the
// service's own (capsa.EmbeddingsDimBounds): the wizard refuses what Validate refuses.
func savedDim(environ []string, old []envLine) (dim int, refused string) {
	least, most := capsa.EmbeddingsDimBounds()
	raw := savedSetting(environ, old, initKeyEmbedDim)
	if n, err := strconv.Atoi(raw); err == nil && n >= least && n <= most {
		return n, ""
	}
	if raw == "" {
		return capsa.VectorDim, ""
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return capsa.VectorDim, strconv.Itoa(n)
	}
	return capsa.VectorDim, "a value that is not a number"
}

// savedRaw is a saved setting as it stands, for one the service reads with no space taken off: the
// environment's value when it is not blank, else the env file's.
func savedRaw(environ []string, old []envLine, key string) string {
	if fromTheShell(environ, key) {
		return envSetting(environ, key)
	}
	return oldValue(old, key)
}

// fromTheShell says a saved value is the environment's, which the wizard cannot write: it names one that is
// not blank, and so stands over the env file's.
func fromTheShell(environ []string, key string) bool {
	return strings.TrimSpace(envSetting(environ, key)) != ""
}

// savedInputType is what the probe sends for input_type and the service reads for the value saved:
// the value as it stands, parsed as the service parses it (capsa.ParseEmbeddingsInputType). The
// second answer names a value the service refuses; the probe sends the default for it.
func savedInputType(environ []string, old []envLine) (on bool, refused string) {
	raw := savedRaw(environ, old, initKeyEmbedInput)
	on, err := capsa.ParseEmbeddingsInputType(raw)
	if err != nil {
		return true, raw
	}
	return on, ""
}

// initStopInputType is the stop over a saved CAPSA_EMBEDDINGS_INPUT_TYPE the service refuses, when no answer
// can be written in its place: one that comes from the environment, or any when there is no terminal to ask
// on. It is raised where nothing is written, and names the variable, its value as it stands and the shell or
// the file it stands in. A value the service takes answers nil.
func initStopInputType(environ []string, old []envLine, envPath string) error {
	raw := savedRaw(environ, old, initKeyEmbedInput)
	if _, err := capsa.ParseEmbeddingsInputType(raw); err == nil {
		return nil
	}
	if fromTheShell(environ, initKeyEmbedInput) {
		return usagef("%s is %q in this shell: the service takes true or false, as written, and refuses any other — "+
			"unset it in the shell, or set it to true or false", initKeyEmbedInput, raw)
	}
	return usagef("%s is %q in %s: the service takes true or false, as written, and refuses any other — set it to "+
		"true or false in the file, or unset it", initKeyEmbedInput, raw, envPath)
}

// askInputType asks over a saved CAPSA_EMBEDDINGS_INPUT_TYPE the service refuses — on, the default, or off —
// and the answer is written in its place. It is asked on every way, since none of them writes the setting. One
// that comes from the environment cannot be written over: the setup stops (initStopInputType), nothing written.
func (in *initOptions) askInputType(ask initAsker, envPath string) error {
	raw := savedRaw(os.Environ(), in.oldFile(), initKeyEmbedInput)
	if _, err := capsa.ParseEmbeddingsInputType(raw); err == nil {
		return nil
	}
	if fromTheShell(os.Environ(), initKeyEmbedInput) {
		return initStopInputType(os.Environ(), in.oldFile(), envPath)
	}
	ask.say(initKeyEmbedInput + " in the env file is " + strconv.Quote(raw) + ": the service takes true or false, as written.")
	i, err := ask.choose("Send the input type on each request?", []string{"On", "Off"}, 1)
	if err != nil {
		return err
	}
	in.decide([]envLine{{initKeyEmbedInput, strconv.FormatBool(i == 0)}}, []string{initKeyEmbedInput})
	return nil
}

// inputType is what the probe sends for input_type: the answer over a value the service refuses, when one was
// given (askInputType), else savedInputType.
func (in *initOptions) inputType() bool {
	for _, l := range in.answers {
		if l.key == initKeyEmbedInput {
			on, _ := capsa.ParseEmbeddingsInputType(l.value)
			return on
		}
	}
	on, _ := savedInputType(os.Environ(), in.oldFile())
	return on
}

// oldFile reads the env file the home holds; a file that is not there or does not parse answers none
// of it, as the run would keep it.
func (in *initOptions) oldFile() []envLine {
	home, err := in.homePath()
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, initEnvName))
	if err != nil {
		return nil
	}
	return oldEnv(raw)
}

// initTryEmbed and initTryRerank are the tries of a provider chosen: one text embedded, two texts reranked,
// one call each, through the clients the service uses. A test replaces them.
var (
	initTryEmbed  = tryEmbed
	initTryRerank = tryRerank
)

func tryEmbed(ctx context.Context, cfg *embed.OpenAIConfig) error {
	p, err := embed.NewOpenAI(cfg)
	if err != nil {
		return fmt.Errorf("the embeddings provider: %w", err)
	}
	if _, err := p.Embed(ctx, []string{"a text of one line"}, embed.Document); err != nil {
		return fmt.Errorf("the embeddings provider: %w", err)
	}
	return nil
}

func tryRerank(ctx context.Context, cfg *rerank.Config) error {
	p, err := rerank.New(cfg)
	if err != nil {
		return fmt.Errorf("the reranker: %w", err)
	}
	scores, err := p.Rerank(ctx, "a query", []string{"the first text", "the second text"})
	if err != nil {
		return fmt.Errorf("the reranker: %w", err)
	}
	// The service drops a score whose index is outside the texts: an answer without a usable score for
	// each of the two is a provider the searches cannot use, not one to save.
	scored := make([]bool, 2)
	for _, s := range scores {
		if s.Index == 0 || s.Index == 1 {
			scored[s.Index] = true
		}
	}
	if !scored[0] || !scored[1] {
		return errors.New("the reranker: no usable score for each of the two texts")
	}
	return nil
}

// askProviders asks the embeddings and then the reranker, after the database's answer: a flag or the
// environment answers its question — what --local-embeddings or a base URL of the environment sets is not
// asked. First the input type, when the one saved is one the service refuses.
func (in *initOptions) askProviders(ctx context.Context, ask initAsker, envPath string) error {
	if err := in.askInputType(ask, envPath); err != nil {
		return err
	}
	if err := in.askEmbeddings(ctx, ask); err != nil {
		return err
	}
	return in.askReranker(ctx, ask)
}

// The ways of the embeddings, as a person is asked them.
const (
	initEmbedHosted = "A hosted provider: its base URL, its key and its model"
	initEmbedLocal  = "The local model through Docker here: a 240 MB image to pull, 4.1 GB of memory while it runs; " +
		"the import of 898 concepts took 2 h 12 min on a 4-vCPU host's CPU, against 4.5 min hosted"
	initEmbedEndpoint = "An embeddings server that already runs on this machine (OpenAI-compatible /embeddings)"
	initEmbedNone     = "None for now: the words alone, a lesser search: by words the answer was among the first five " +
		"hits for 58.6 % of 70 questions (docs/benchmark.md)"
)

// askEmbeddings asks how this home embeds its texts. The local model is offered on the Compose way alone: it
// is that Compose's profile. None for now is the default: it needs no more answers.
func (in *initOptions) askEmbeddings(ctx context.Context, ask initAsker) error {
	if in.localEmbeddings || strings.TrimSpace(os.Getenv(initKeyEmbedURL)) != "" {
		return nil
	}
	ways := []string{initEmbedHosted, initEmbedEndpoint, initEmbedNone}
	if in.docker {
		ways = []string{initEmbedHosted, initEmbedLocal, initEmbedEndpoint, initEmbedNone}
	}
	for {
		i, err := ask.choose("How does this home embed its texts? (search by meaning needs a model)", ways, len(ways))
		if err != nil {
			return err
		}
		switch ways[i] {
		case initEmbedNone:
			// None for now clears the endpoint and, with it, a fallback: the server refuses a fallback
			// whose first endpoint is gone.
			in.decide(nil, slices.Concat(initEmbedKeys, initEmbedFallbackKeys))
			return nil
		case initEmbedLocal:
			in.localEmbeddings = true
			in.decide(nil, slices.Concat(initEmbedKeys, initEmbedFallbackKeys))
			return nil
		}
		keep, err := in.askEmbeddingsEndpoint(ctx, ask, ways[i] == initEmbedHosted)
		if err != nil || keep {
			return err
		}
	}
}

// askEmbeddingsEndpoint asks an embeddings endpoint and tries it once. It answers whether the answer stands:
// a provider that does not answer is said so, and asked to keep it anyway, to choose again, or none for now.
func (in *initOptions) askEmbeddingsEndpoint(ctx context.Context, ask initAsker, hosted bool) (bool, error) {
	ask.say("Every text of a bundle reaches this provider, and it embeds each query; a hosted one bills both. " +
		"A key is read hidden and goes to the env file alone.")
	base, err := initAskURL(ask, "The base URL of its embeddings API")
	if err != nil {
		return false, err
	}
	var key, def string
	if hosted {
		def = initEmbedModel
		if key, err = ask.secret("The API key"); err != nil {
			return false, err
		}
	} else {
		def = initLocalEmbedModel
	}
	model, err := ask.ask("The model", def)
	if err != nil {
		return false, err
	}
	// The probe asks what the saved configuration will: the width the env file saves — the one that
	// stands when the service takes it, the product's when none does or the one named is refused.
	dim, _ := savedDim(os.Environ(), in.oldFile())
	// input_type as the service reads what is saved: the value as it stands, no space taken off — or the answer
	// over a value the service refuses, when one was given.
	inputType := in.inputType()
	err = initTryEmbed(ctx, &embed.OpenAIConfig{BaseURL: base, APIKey: key, Model: model, Dim: dim,
		InputType: inputType, Timeout: initTryTimeout, Attempts: 1})
	if err == nil {
		ask.say("embeddings: " + usage.HostOf(base) + " answered: one text embedded.")
		in.decide([]envLine{{initKeyEmbedURL, base}, {initKeyEmbedModel, model}, {initKeyEmbedKey, key}}, initEmbedKeys)
		return true, nil
	}
	return in.askKept(ask, "the embeddings provider at "+usage.HostOf(base)+" did not answer: check the address, "+
		"the key and the model, or that the server runs", func() {
		in.decide([]envLine{{initKeyEmbedURL, base}, {initKeyEmbedModel, model}, {initKeyEmbedKey, key}}, initEmbedKeys)
	}, func() { in.decide(nil, slices.Concat(initEmbedKeys, initEmbedFallbackKeys)) })
}

// askReranker asks the reranker: off unless chosen, a hosted one by its address, its key and its model. The
// prompt promises nothing about what it is worth.
func (in *initOptions) askReranker(ctx context.Context, ask initAsker) error {
	if strings.TrimSpace(os.Getenv(initKeyRerankURL)) != "" {
		return nil
	}
	ways := []string{"Not now", "A hosted reranker: its base URL, its key and its model"}
	for {
		i, err := ask.choose("A reranker orders the best hits of a search once more; no figure of what it is worth "+
			"stands here, and none is promised. Add one?", ways, 1)
		if err != nil {
			return err
		}
		if i == 0 {
			in.decide(nil, initRerankKeys)
			return nil
		}
		keep, err := in.askRerankerEndpoint(ctx, ask)
		if err != nil || keep {
			return err
		}
	}
}

func (in *initOptions) askRerankerEndpoint(ctx context.Context, ask initAsker) (bool, error) {
	base, err := initAskURL(ask, "The base URL of its rerank API")
	if err != nil {
		return false, err
	}
	ask.say("Its request shape, by its host: " + string(rerank.APIForHost(base)))
	key, err := ask.secret("The API key")
	if err != nil {
		return false, err
	}
	model, err := initAskName(ask, "The model")
	if err != nil {
		return false, err
	}
	lines := []envLine{{initKeyRerankURL, base}, {initKeyRerankModel, model}, {initKeyRerankKey, key}}
	// The shape the saved configuration names: an explicit CAPSA_RERANK_API wins over the host's guess,
	// which stands when none is named.
	err = initTryRerank(ctx, &rerank.Config{BaseURL: base, APIKey: key, Model: model, API: rerank.API(in.saved(initKeyRerankAPI)),
		Timeout: initTryTimeout})
	if err == nil {
		ask.say("reranker: " + usage.HostOf(base) + " answered: two texts reranked.")
		in.decide(lines, initRerankKeys)
		return true, nil
	}
	return in.askKept(ask, "the reranker at "+usage.HostOf(base)+" did not answer: check the address, the key and "+
		"the model", func() { in.decide(lines, initRerankKeys) }, func() { in.decide(nil, initRerankKeys) })
}

// initAskURL asks an http(s) URL until it is one, without the slash at its end.
func initAskURL(ask initAsker, question string) (string, error) {
	for {
		raw, err := ask.ask(question, "")
		if err != nil {
			return "", err
		}
		u, perr := url.Parse(strings.TrimSpace(raw))
		if perr == nil && (u.Scheme == httpScheme || u.Scheme == httpsScheme) && u.Host != "" {
			return strings.TrimRight(u.String(), "/"), nil
		}
		ask.say("an http(s) URL, as http://127.0.0.1:11434/v1 or https://api.example.com/v1")
	}
}

// initAskName asks a name until it is one: no default stands in for it.
func initAskName(ask initAsker, question string) (string, error) {
	for {
		name, err := ask.ask(question, "")
		if err != nil {
			return "", err
		}
		if name != "" {
			return name, nil
		}
		ask.say("a name is needed: the model the provider serves")
	}
}

// askKept asks what to do with a provider that did not answer: keep is what keeping it anyway records, none
// what none for now does. It answers whether the question is settled; choosing again answers false, and the
// ways are asked anew.
func (in *initOptions) askKept(ask initAsker, said string, keep, none func()) (bool, error) {
	ask.say(said + ".")
	i, err := ask.choose("Keep it anyway?", []string{"Choose again", "Keep it anyway", "None for now"}, 1)
	if err != nil {
		return false, err
	}
	switch i {
	case 1:
		keep()
		return true, nil
	case 2:
		none()
		return true, nil
	}
	return false, nil
}
