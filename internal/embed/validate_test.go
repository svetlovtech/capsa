package embed

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Validate answers every refusal it finds, each a sentinel of the package, in order: the address's presence, its
// form, the model, the data collection. It mutates nothing, names no setting and quotes no address.
func TestValidateAnswersEachFindingByItsSentinel(t *testing.T) {
	tests := []struct {
		name string
		cfg  OpenAIConfig
		want []error // the findings, in order; none for a configuration that validates
	}{
		{"a whole configuration", OpenAIConfig{BaseURL: "https://x/v1", Model: "m"}, nil},
		{"a slash at the end, a model of space around", OpenAIConfig{BaseURL: "https://x/v1/", Model: " m "}, nil},
		{"no address", OpenAIConfig{Model: "m"}, []error{ErrBaseURLRequired}},
		{"an address of space alone", OpenAIConfig{BaseURL: "  ", Model: "m"}, []error{ErrBaseURLRequired, ErrBaseURLShape}},
		{"an address of one slash", OpenAIConfig{BaseURL: "/"}, []error{ErrBaseURLRequired, ErrBaseURLShape, ErrModelRequired}},
		{"an address padded", OpenAIConfig{BaseURL: " https://x/v1 ", Model: "m"}, []error{ErrBaseURLShape}},
		{"an address that is not http(s)", OpenAIConfig{BaseURL: "tei:8080", Model: "m"}, []error{ErrBaseURLShape}},
		{"an address without a host", OpenAIConfig{BaseURL: "http://", Model: "m"}, []error{ErrBaseURLShape}},
		{"a model of space alone", OpenAIConfig{BaseURL: "https://x/v1", Model: " "}, []error{ErrModelRequired}},
		{"the data collection denied, no address", OpenAIConfig{DataCollection: DenyDataCollection}, []error{ErrBaseURLRequired}},
		{"a data collection that is not deny, no address", OpenAIConfig{DataCollection: "allow"}, []error{ErrBaseURLRequired, ErrDataCollection}},
		{"a data collection that is not deny", OpenAIConfig{BaseURL: "https://x/v1", Model: "m", DataCollection: "allow"}, []error{ErrDataCollection}},
		{"everything refused, in the root's order", OpenAIConfig{BaseURL: "tei:8080", DataCollection: "allow"}, []error{ErrBaseURLShape, ErrModelRequired, ErrDataCollection}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := tt.cfg
			err := tt.cfg.Validate()
			assert.Equal(t, before, tt.cfg, "Validate mutates nothing")
			if len(tt.want) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			said := make([]string, 0, len(tt.want))
			for _, finding := range tt.want {
				assert.ErrorIs(t, err, finding)
				said = append(said, finding.Error())
			}
			assert.Equal(t, strings.Join(said, "\n"), err.Error(), "every finding, in order, and nothing else")
			assert.NotContains(t, err.Error(), "CAPSA_", "no setting is named")
			if tt.cfg.BaseURL != "" {
				assert.NotContains(t, err.Error(), tt.cfg.BaseURL, "no address is quoted")
			}
		})
	}
}

// The constructor asks the same predicates, the form's alone excepted, and its four answers are the package's
// name over the sentinel.
func TestTheConstructorAsksTheSamePredicates(t *testing.T) {
	tests := []struct {
		name string
		cfg  OpenAIConfig
		want string
	}{
		{"no address", OpenAIConfig{Model: "m", Dim: 3}, "embed: embeddings base URL is required"},
		{"an address of one slash", OpenAIConfig{BaseURL: "/", Model: "m", Dim: 3}, "embed: embeddings base URL is required"},
		{"no model", OpenAIConfig{BaseURL: urlX, Dim: 3}, "embed: embeddings model is required"},
		{"a model of space alone", OpenAIConfig{BaseURL: urlX, Model: " ", Dim: 3}, "embed: embeddings model is required"},
		{"no width", OpenAIConfig{BaseURL: urlX, Model: "m"}, "embed: embeddings dimension must be positive"},
		{"a data collection that is not deny", OpenAIConfig{BaseURL: urlX, Model: "m", Dim: 3, DataCollection: "allow"}, `embed: embeddings data collection must be "deny" or empty, got "allow"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewOpenAI(&tt.cfg)
			require.Error(t, err)
			assert.EqualError(t, err, tt.want)
			assert.NotContains(t, err.Error(), "CAPSA_", "no setting is named")
		})
	}
	_, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://x y", Model: "m", Dim: 3})
	require.NoError(t, err, "the base URL is not validated at construction")
}

// The four are sentinels of the package, distinct one from another, and the data collection's names the constant.
func TestTheSentinelsAreDistinct(t *testing.T) {
	all := []error{ErrBaseURLRequired, ErrBaseURLShape, ErrModelRequired, ErrDataCollection}
	for i, a := range all {
		for j, b := range all {
			if i != j {
				assert.NotErrorIs(t, a, b)
			}
		}
	}
	assert.Contains(t, ErrDataCollection.Error(), DenyDataCollection)
	assert.True(t, strings.HasPrefix(ErrBaseURLRequired.Error(), "embeddings "), "the package's name is the constructor's to add")
}

// The constructor trims once: the predicates read the address and the model as written, and its two trims stand after
// them on every path. An address of two slashes is one slash once trimmed - present: the model's rule answers where the
// model is empty, and a whole configuration is built, as before the predicates were the package's shared ones.
func TestTheConstructorTrimsOnce(t *testing.T) {
	refused := &OpenAIConfig{BaseURL: "//", Dim: 3}
	_, err := NewOpenAI(refused)
	require.EqualError(t, err, "embed: embeddings model is required")
	assert.Equal(t, "/", refused.BaseURL, "the trims stand on the refused path as they stood")

	built := &OpenAIConfig{BaseURL: "//", Model: "m", Dim: 3}
	p, err := NewOpenAI(built)
	require.NoError(t, err)
	assert.Equal(t, "/", built.BaseURL)
	assert.Equal(t, "/", p.cfg.BaseURL)
}
