package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Manifest is what the bundle slug names says of itself: the mapping of a frontmatter field to the
// kind of the edge it makes, and whether the bundle is read-only. A bundle that was never imported
// with a manifest answers the defaults: no mapping, writable.
func (s *Service) Manifest(ctx context.Context, slug string) (okf.Manifest, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return okf.Manifest{}, err
	}
	return bundleManifest(b), nil
}

// bundleManifest reads a bundle's manifest out of its settings; the defaults when it has none, or
// when what is there does not read as one.
func bundleManifest(b *store.Bundle) okf.Manifest {
	var m okf.Manifest
	if raw := manifestOf(b); raw != nil {
		_ = json.Unmarshal(raw, &m)
	}
	if m.Write != okf.WriteReadOnly {
		m.Write = "" // any other policy is writable
	}
	return m
}

// manifestOf is the `manifest` of a bundle's settings as stored; nil when the bundle has none.
func manifestOf(b *store.Bundle) json.RawMessage {
	fields := map[string]json.RawMessage{}
	if json.Unmarshal(b.Settings, &fields) != nil {
		return nil
	}
	return fields["manifest"]
}

// storedManifest is a manifest as the settings hold it; nil for the defaults.
func storedManifest(m *okf.Manifest) json.RawMessage {
	if m == nil || m.IsDefault() {
		return nil
	}
	raw, _ := json.Marshal(m) // a map of strings and a string: it cannot fail
	return raw
}

// withManifest is settings with that under `manifest`: nil takes the key out. Settings with nothing to
// change are answered as they are.
func withManifest(settings, manifest json.RawMessage) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(settings, &fields); err != nil {
		return nil, fmt.Errorf("bundle settings: %w", err)
	}
	if manifest == nil {
		if _, has := fields["manifest"]; !has {
			return settings, nil
		}
		delete(fields, "manifest")
	} else {
		fields["manifest"] = manifest
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("bundle settings: %w", err)
	}
	return raw, nil
}

// importManifest is the mapping an import links its concepts under: what the index.md states, and when it
// states none readably what the bundle keeps — the same manifest the import stores.
func importManifest(stated *okf.Manifest, b *store.Bundle) okf.Manifest {
	if stated != nil {
		return *stated
	}
	return bundleManifest(b)
}

// indexManifest is the manifest an import stores: what the bundle root's index.md states, the defaults
// when it states none. Nil when a key has the wrong shape or the block does not parse: the bundle then
// keeps what it had, and the lint names the key (CAPSA-W008).
func indexManifest(b *okf.Bundle) *okf.Manifest {
	var content []byte
	for _, r := range b.Reserved {
		if r.Path == "index.md" {
			content = r.Content
		}
	}
	m, problems, err := okf.ParseManifest(content)
	if err != nil {
		return nil
	}
	for _, p := range problems {
		if !p.Unknown {
			return nil
		}
	}
	return &m
}
