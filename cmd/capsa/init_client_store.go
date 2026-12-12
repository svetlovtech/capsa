package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// The store of a client the setup hands capsa to: where its entry's token is kept, so that a written
// entry leaves nothing to set.

// claudeSettingsFile is the settings of Claude Code — strict JSON — in its configuration directory:
// CLAUDE_CONFIG_DIR, else .claude in the home (code.claude.com/docs/en/settings, read 2026-12-12). The
// test binary answers a file only under CLAUDE_CONFIG_DIR: no test touches the settings of a client
// that stands on the machine the tests run on.
var claudeSettingsFile = claudeSettingsAt

// claudeSettingsAt is where Claude Code keeps its settings on this machine.
func claudeSettingsAt() (string, error) {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("the home directory: %w", err)
		}
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, "settings.json"), nil
}

// storeClaudeToken ends what Claude Code's written entry leaves: the entry reads CAPSA_TOKEN from the
// client's environment, and the `env` of its settings sets it for every session the client starts
// (code.claude.com/docs/en/settings-reference, read 2026-12-12). A file that cannot be read or written is
// said with its path — never the token — and the run goes on: the line the entry leaves stands then.
func storeClaudeToken(w io.Writer, agentToken string, doc *initDoc) {
	path, err := claudeSettingsFile()
	if err == nil {
		err = putClaudeToken(path, agentToken)
	}
	if err != nil {
		_, _ = fmt.Fprintf(w, "claude-code: CAPSA_TOKEN is not in Claude Code's settings (%v) — set it in the client's environment by hand\n", err)
		return
	}
	doc.stored = true
	if doc.Applied != nil {
		doc.Applied.Env = nil
		doc.Applied.Note = "CAPSA_TOKEN is in Claude Code's settings, for every session: " + path
	}
}

// putClaudeToken writes CAPSA_TOKEN into the `env` of the settings file at path, through a link to the
// file it names. The file's other keys stand as they were written, and the file ends mode 0600: it holds
// a token now. The new text goes to a temporary file first, so a write that fails leaves what stood.
func putClaudeToken(path, token string) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	old, err := os.ReadFile(path) // #nosec G703 G304 -- the client's settings, read to keep its other keys
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s: %w", path, err)
	}
	text, err := settingsWithEnv(old, token)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".capsa-settings-")
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	_, werr := tmp.Write(text)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("%s: %w", path, errors.Join(werr, cerr))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// jsonMember is a key of a JSON object and its value as the value was written — so that a file written
// again keeps what it held.
type jsonMember struct {
	name  string
	key   []byte
	value json.RawMessage
}

// settingsWithEnv is a settings file with CAPSA_TOKEN set to token under its `env` key: the file as it
// stood — every key where it stood, each value as written, the indentation and the last line's end kept —
// with the one variable added or changed; nothing stood, and it is the file alone. Strict JSON: what does
// not parse, or an `env` that is no object, is an error, and nothing is written over it.
func settingsWithEnv(old []byte, token string) ([]byte, error) {
	indent, tail := "  ", "\n"
	var top []jsonMember
	if len(bytes.TrimSpace(old)) > 0 {
		var err error
		if top, err = readObject(old); err != nil {
			return nil, err
		}
		indent, tail = layoutOf(old)
	}
	quoted, err := jsonString(token)
	if err != nil {
		return nil, err
	}
	pair := jsonMember{name: tokenEnv, key: []byte(`"` + tokenEnv + `"`), value: quoted}
	withToken := jsonMember{name: "env", key: []byte(`"env"`), value: writeObject([]jsonMember{pair})}
	switch i := lastMember(top, "env"); {
	case i < 0:
		top = append(top, withToken)
	case string(top[i].value) == "null":
		top[i] = withToken
	default:
		env, err := readObject(top[i].value)
		if err != nil {
			return nil, fmt.Errorf("env is not an object: %w", err)
		}
		if j := lastMember(env, tokenEnv); j >= 0 {
			env[j] = pair
		} else {
			env = append(env, pair)
		}
		top[i].value = writeObject(env)
	}
	var out bytes.Buffer
	if indent == "" {
		// A file on one line stays on one line.
		err = json.Compact(&out, writeObject(top))
	} else {
		err = json.Indent(&out, writeObject(top), "", indent)
	}
	if err != nil {
		return nil, fmt.Errorf("lay the file out: %w", err)
	}
	out.WriteString(tail)
	return out.Bytes(), nil
}

// readObject reads a JSON object as the members it holds, in their order, each value as it was written.
func readObject(raw []byte) ([]jsonMember, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := expectDelimiter(dec, '{'); err != nil {
		return nil, err
	}
	var out []jsonMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, notJSON(err)
		}
		name, isKey := tok.(string)
		if !isKey {
			return nil, errors.New("not a JSON object")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, notJSON(err)
		}
		key, err := jsonString(name)
		if err != nil {
			return nil, fmt.Errorf("write a key as it stood: %w", err)
		}
		// The decoder gives a value as it stands after the colon, the spaces before it included.
		out = append(out, jsonMember{name: name, key: key, value: bytes.TrimSpace(value)})
	}
	// After the closing brace nothing stands: a file is one object.
	return out, expectDelimiter(dec, '}')
}

// notJSON is what the decoder refuses in a settings file: its text says what stood — a comment, a
// trailing comma, a value cut short — and the line the person reads names the file before it.
func notJSON(err error) error {
	return fmt.Errorf("not strict JSON: %w", err)
}

func expectDelimiter(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return notJSON(err)
	}
	if tok != want {
		return errors.New("not a JSON object")
	}
	if want == '}' && dec.More() {
		return errors.New("not one JSON object: something stands after it")
	}
	return nil
}

// lastMember is where an object holds a key for the last time — the value a reader keeps when a key stands
// twice — or -1.
func lastMember(members []jsonMember, name string) int {
	for i, m := range slices.Backward(members) {
		if m.name == name {
			return i
		}
	}
	return -1
}

// writeObject is an object as one line, each member as it was written.
func writeObject(members []jsonMember) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(m.key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// layoutOf is how a file was laid out: the indentation of its lines, empty when it stood on one, and
// whether its last line ends with a newline.
func layoutOf(raw []byte) (indent, tail string) {
	if bytes.HasSuffix(bytes.TrimRight(raw, " \t\r"), []byte("\n")) {
		tail = "\n"
	}
	for i := 0; ; {
		k := bytes.IndexByte(raw[i:], '\n')
		if k < 0 {
			return "", tail
		}
		i += k + 1
		j := i
		for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t') {
			j++
		}
		if j == len(raw) || raw[j] != '\n' {
			return string(raw[i:j]), tail // an empty line says nothing: the next one's indentation does
		}
	}
}

// jsonString is s as a JSON string, `<`, `>` and `&` left as they are.
func jsonString(s string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("write a JSON string: %w", err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
