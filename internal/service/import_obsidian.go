package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/svetlovtech/capsa/internal/obsidian"
	"github.com/svetlovtech/capsa/okf"
)

// FromObsidian is ImportOptions.From for an Obsidian vault: the import converts it once, at the
// door — a wikilink becomes a link, a tag of the body goes into the frontmatter — and stores an
// OKF bundle. A vault is never a second format of storage.
const FromObsidian = "obsidian"

// ErrImportFrom is a --from the import does not know.
var ErrImportFrom = errors.New("unknown --from")

// vaultDir is what makes a directory an Obsidian vault. The scan leaves a dot-path out, so nothing
// of it is ever stored.
const vaultDir = ".obsidian"

// vaultNotice is what the document of a plain import of a vault says: the directory holds
// `.obsidian/` and nothing of it was converted.
const vaultNotice = "the directory holds .obsidian/: an Obsidian vault is imported by --from obsidian; nothing was converted"

// importVault is the import of an Obsidian vault: the directory is converted in memory, and what it
// became is stored as any bundle is. Nothing of the vault is kept beside its concepts.
func (s *Service) importVault(ctx context.Context, actor, dir, slug string, opts ImportOptions) (*ImportStats, error) {
	if opts.From != FromObsidian {
		return nil, fmt.Errorf("import bundle: %w: %q", ErrImportFrom, opts.From)
	}
	out, lint, secrets, vst, err := convertVault(ctx, dir, opts)
	if err != nil {
		return nil, err
	}
	// The adapter reads no clock, so no file needs the hash of its source: the same bytes are the
	// same concept, and a second import changes nothing.
	src := &importSource{bundle: out, manifest: indexManifest(out), lint: lint, secrets: secrets}
	st, err := s.runImport(ctx, actor, src, slug, opts)
	if st != nil {
		st.Obsidian = &vst
	}
	return st, err
}

// convertVault is a directory as the adapter makes it an OKF bundle: the scan reads the directory as
// it is, the adapter converts it, and the lint and the secrets gate stand over the bytes that would
// be stored — the same gate as for any bundle, since a vault is untrusted text.
func convertVault(ctx context.Context, dir string, opts ImportOptions) (*okf.Bundle, ImportLint, int, obsidian.Stats, error) {
	// Lenient: a frontmatter that does not parse is the adapter's to count, not the scan's to stop on.
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: opts.Exclude, Lenient: true})
	if err != nil {
		return nil, ImportLint{}, 0, obsidian.Stats{}, fmt.Errorf("import bundle: %w", err)
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ImportLint{}, 0, obsidian.Stats{}, fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = src.Close() }()
	v, err := ReadVault(src, b)
	if err != nil {
		return nil, ImportLint{}, 0, obsidian.Stats{}, err
	}
	converted, vst := obsidian.Convert(v)
	out := *b
	out.Concepts, out.Reserved, out.FileErrors, out.Assets = converted.Concepts, converted.Reserved, converted.FileErrors, converted.Assets
	out.NonConcepts = nil // every plain file is a concept now, wrapped by the adapter
	lint, secrets, err := lintDirectory(ctx, &out, opts.AllowSecrets)
	if err != nil {
		return nil, ImportLint{}, 0, vst, err
	}
	return &out, lint, secrets, vst, nil
}

// ReadVault is a directory as the adapter reads it: every Markdown file with its content, in path
// order — the concepts, the plain files, the reserved names and those a lenient scan could not
// read — and the other files by path alone. Every read goes through the root the scan went through.
// It is exported for a client that converts a vault where the folder is — `capsa watch --from obsidian`
// sends what the folder became to a server — so the adapter reads one vault one way, on either side of
// the door.
func ReadVault(src *os.Root, b *okf.Bundle) (obsidian.Vault, error) {
	v := obsidian.Vault{
		Notes:  make([]obsidian.File, 0, len(b.Concepts)+len(b.NonConcepts)+len(b.Reserved)+len(b.FileErrors)),
		Assets: b.Assets,
	}
	bom := make(map[string]bool, len(b.ByteOrderMark))
	for _, rel := range b.ByteOrderMark {
		bom[rel] = true
	}
	for _, c := range b.Concepts {
		rel := c.ID + ".md"
		content := c.Content // the parse strips a byte order mark; the adapter is given the file as it was
		if bom[rel] {
			content = "\ufeff" + content
		}
		v.Notes = append(v.Notes, obsidian.File{Path: rel, Content: []byte(content)})
	}
	for _, rel := range b.NonConcepts {
		raw, err := src.ReadFile(rel) // confined to the bundle root, like the scan
		if err != nil {
			return v, fmt.Errorf("import bundle: %w", err)
		}
		v.Notes = append(v.Notes, obsidian.File{Path: rel, Content: raw})
	}
	for _, r := range b.Reserved {
		v.Notes = append(v.Notes, obsidian.File{Path: r.Path, Content: r.Content})
	}
	for _, f := range b.FileErrors {
		v.Notes = append(v.Notes, obsidian.File{Path: f.Path, Content: f.Content})
	}
	slices.SortFunc(v.Notes, func(a, c obsidian.File) int { return cmp.Compare(a.Path, c.Path) })
	return v, nil
}

// holdsVault reports whether the directory holds `.obsidian/`: a vault imported without --from is
// stored as the plain import reads it, and its document says so.
func holdsVault(src *os.Root) bool {
	fi, err := src.Stat(vaultDir)
	return err == nil && fi.IsDir()
}
