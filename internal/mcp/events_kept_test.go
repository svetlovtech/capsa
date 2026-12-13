package mcp

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eventsKept is what the Events extension answers over one log — a token whose every base lives in the home, the
// setting off — as the build before the extension spanned several logs gave it: it was made by that build. Over
// one log a cursor is the log's number in every frame and every page, and nothing of the position shows.
const eventsKept = "testdata/events_one_log.json"

// eventsKeptReads are the polls the kept file holds: a baseline, a page after the head, a page from the beginning,
// one cut by a limit and one of a bundle named.
var eventsKeptReads = []struct{ name, params string }{
	{"baseline", `{"name":"memory.changed","cursor":null}`},
	{"from the beginning", `{"name":"memory.changed","cursor":"0"}`},
	{"cut by a limit", `{"name":"memory.changed","cursor":"0","maxEvents":1}`},
	{"a bundle named", `{"name":"memory.changed","arguments":{"bundle":"ops"},"cursor":"0"}`},
}

// eventsKeptAnswer is an answer with what cannot be kept written as its place: a row's time is the database's
// clock, and a token's id is made when the token is. Everything else is the answer's own.
func eventsKeptAnswer(t *testing.T, raw any) any {
	t.Helper()
	switch v := raw.(type) {
	case map[string]any:
		for key, value := range v {
			switch key {
			case "at", "timestamp":
				v[key] = "<at>"
			case "token_id":
				v[key] = "<token>"
			default:
				v[key] = eventsKeptAnswer(t, value)
			}
		}
		return v
	case []any:
		for i := range v {
			v[i] = eventsKeptAnswer(t, v[i])
		}
		return v
	}
	return raw
}

// frameKept is a frame of a stream as the kept file holds it: its method and its params — the subscription's
// id is the request's, and no stream carries another.
func frameKept(t *testing.T, f *streamFrame) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"method": f.Method, "params": f.Params})
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	delete(out["params"].(map[string]any), "_meta")
	return eventsKeptAnswer(t, out).(map[string]any)
}

// Over one log events/poll and events/stream answer as they always did — integers, the same JSON as the build
// before the extension spanned several logs gave — compared whole.
func TestEventsOverOneLogAreTheKeptAnswer(t *testing.T) {
	f := newFixture(t)
	// Every stream beats at once: the reader's wait is made before a stream joins it, and a stream granted a
	// shorter interval than the ones open is beaten when theirs falls due.
	f.srv.heartbeat = testHeartbeat
	w := f.endpoint(t, f.plain[tokenWriter])
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	at := base.Result.Cursor
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-a","content":"---\ntype: Host\n---\n# Kept A\n\nA.\n"}`)
	w.must(toolMemoryEdit, `{"bundle":"ops","path":"hosts/kept-a","section":"Kept A","content":"A, edited."}`)
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-b","content":"---\ntype: Host\n---\n# Kept B\n\nB.\n"}`)
	live := map[string]any{}
	frameOf := func(f streamFrame) map[string]any { return frameKept(t, &f) }
	for _, r := range eventsKeptReads {
		status, raw := e.request(methodPoll, r.params)
		require.Equal(t, http.StatusOK, status, raw)
		var page map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &page))
		live[r.name] = eventsKeptAnswer(t, page)
	}
	s := openStream(t, e, `{"name":"memory.changed","cursor":"`+at+`"}`)
	live["the stream's replay"] = map[string]any{
		"active": frameOf(s.next(t)), "events": []any{
			frameOf(s.until(t, notifyEvent)), frameOf(s.until(t, notifyEvent)), frameOf(s.until(t, notifyEvent)),
		},
	}
	s = openStream(t, e, `{"name":"memory.changed","arguments":{"bundle":"ops"},"cursor":"`+at+`"}`)
	live["a bundle named, replayed"] = map[string]any{
		"active": frameOf(s.next(t)), "events": []any{
			frameOf(s.until(t, notifyEvent)), frameOf(s.until(t, notifyEvent)), frameOf(s.until(t, notifyEvent)),
		},
	}
	s = openStream(t, e, `{"name":"memory.changed","cursor":"`+at+`","heartbeatMs":60000}`)
	live["a baseline"] = map[string]any{"active": frameOf(s.next(t))}
	// A page a budget of six hundred bytes cannot hold: the stream is told so and starts at the head.
	f.srv.opts.MaxResultBytes = 600
	s = openStream(t, e, `{"name":"memory.changed","cursor":"`+at+`"}`)
	live["a page that cannot be held"] = map[string]any{"active": frameOf(s.next(t))}
	f.srv.opts.MaxResultBytes = 1 << 20
	s = openStream(t, e, `{"name":"memory.changed","cursor":null}`)
	_ = s.next(t)
	live["a heartbeat"] = map[string]any{"heartbeat": frameOf(s.until(t, notifyHeartbeat))}

	if os.Getenv("CAPSA_EVENTS_KEEP") != "" {
		raw, err := json.MarshalIndent(live, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(eventsKept, append(raw, '\n'), 0o644))
		t.Logf("%s is written — commit it", eventsKept)
	}
	raw, err := os.ReadFile(eventsKept)
	require.NoError(t, err)
	var kept map[string]any
	require.NoError(t, json.Unmarshal(raw, &kept))
	for name, answer := range live {
		t.Run(name, func(t *testing.T) {
			want, err := json.Marshal(kept[name])
			require.NoError(t, err)
			got, err := json.Marshal(answer)
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got))
		})
	}
	// Every cursor is the log's number, never a text.
	for name, answer := range live {
		raw, err := json.Marshal(answer)
		require.NoError(t, err)
		var fields struct {
			Result struct {
				Cursor string `json:"cursor"`
			} `json:"result"`
			Active struct {
				Cursor string `json:"cursor"`
			} `json:"active"`
			Heartbeat struct {
				Cursor string `json:"cursor"`
			} `json:"heartbeat"`
		}
		require.NoError(t, json.Unmarshal(raw, &fields))
		for _, cursor := range []string{fields.Result.Cursor, fields.Active.Cursor, fields.Heartbeat.Cursor} {
			if cursor != "" {
				assert.Regexp(t, `^[0-9]+$`, cursor, name)
			}
		}
	}
}
