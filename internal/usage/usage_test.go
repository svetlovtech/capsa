package usage

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHostOfGivesTheHostAlone(t *testing.T) {
	person, word := "per"+"son", "wo"+"rd"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"host and port", "https://api.example.com:8443/v1", "api.example.com:8443"},
		{"no port", "https://api.example.com", "api.example.com"},
		{"loopback", "http://127.0.0.1:11434/v1/", "127.0.0.1:11434"},
		{"loopback in v6", "http://[::1]:8080/v1", "[::1]:8080"},
		{"user info, a path and a query stay out", "http://" + person + ":" + word + "@api.example.com/v1?a=b", "api.example.com"},
		{"a path stays out", "https://api.example.com/v1/under/it", "api.example.com"},
		{"not an address", "://", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HostOf(tc.in)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, person)
			assert.NotContains(t, got, word)
		})
	}
}

func TestSendToNobodyReportsNothing(t *testing.T) {
	var nobody Reporter
	assert.NotPanics(t, func() { Send(nobody, Call{Role: RoleRerank}) })
}

func TestRoleAndKindAreTheVocabulary(t *testing.T) {
	assert.Equal(t, Role("embeddings"), RoleEmbeddings)
	assert.Equal(t, Role("rerank"), RoleRerank)
	assert.Equal(t, Kind("document"), KindDocument)
	assert.Equal(t, Kind("query"), KindQuery)
	assert.Equal(t, Kind("search"), KindSearch)
}
