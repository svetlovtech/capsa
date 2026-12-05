package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Skill files: a skill is a folder. The SKILL.md is the Skill concept
// (skills.go: PutSkill stores it under skills/<name>); every other file of
// the folder is a skill file of that concept, stored with it as one set and
// in the same request (internal/store/concepts.go, the files lane). This
// file writes them with a skill, lists and reads them, and imports and
// exports a directory of Agent Skills. A file's content is content: it never
// reaches a log line or an error — a file's path does, it is an identifier.

// Skill file errors. The transports map ErrInvalidSkillFile to 400;
// ErrDirNotEmpty is an export's refusal (the CLI: exit 1, rerun with --yes).
var (
	ErrInvalidSkillFile = errors.New("capsa: invalid skill file")
	ErrDirNotEmpty      = errors.New("capsa: directory is not empty")
)

// SkillFileInput is a file written with a skill: a path relative to the
// skill's folder (slash-separated, in its normal form) and its content
// (UTF-8 text, at most okf.MaxSkillFileSize bytes).
type SkillFileInput struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// SkillFileInfo is one file of a skill as a listing shows it: no content.
type SkillFileInfo struct {
	Path      string    `json:"path"`
	MediaType string    `json:"media_type"`
	Size      int       `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// SkillFile is one file of a skill with its content.
type SkillFile struct {
	Path      string    `json:"path"`
	MediaType string    `json:"media_type"`
	Size      int       `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	Content   string    `json:"content"`
}

// fileView is a stored file's listing as the service returns it.
func fileView(f *store.SkillFileInfo) SkillFileInfo {
	return SkillFileInfo{Path: f.Path, MediaType: f.MediaType, Size: f.Size, SHA256: f.SHA256, CreatedAt: f.CreatedAt}
}

// SkillImportStats is what an import of a skills directory did.
type SkillImportStats struct {
	Skills    int `json:"skills"`
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	// Files is how many files the skills of the directory hold.
	Files int `json:"files"`
	// Pending is how many chunks of the bundle wait for an embedding (the
	// SKILL.md bodies; files are not chunked and not searched).
	Pending int `json:"pending_chunks"`
	// Complete is false on a run that failed after it changed something
	// (ImportStats.Complete).
	Complete bool `json:"complete"`
}

// changed is how many skills a run created, updated or removed.
func (st *SkillImportStats) changed() int { return st.Created + st.Updated + st.Removed }

// row is the import's audit document: the counts, saying whether the run is
// complete.
func (st *SkillImportStats) row(complete bool) (json.RawMessage, error) {
	st.Complete = complete
	raw, err := json.Marshal(st) //nolint:errchkjson // the error is checked below; counts and a bool
	return raw, err              //nolint:wrapcheck // worded by every caller with its action
}

// skillFileSet checks a set of files as the files of one skill and maps it
// to the store's input. It is the one gate: nothing reaches a row before
// every file has passed it, and an error names the file, never its content.
func skillFileSet(files []okf.SkillFile) ([]store.SkillFileInput, error) {
	if err := okf.ValidateSkillFiles(files); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSkillFile, err)
	}
	out := make([]store.SkillFileInput, 0, len(files))
	for i := range files {
		out = append(out, store.SkillFileInput{Path: files[i].Path, MediaType: okf.SkillFileMediaType(files[i].Path), Content: string(files[i].Content)})
	}
	return out, nil
}

// PutSkillWithFiles is PutSkill with the skill's files: the SKILL.md (name,
// description, body) and files as the whole set of the skill's files — a
// later call with files replaces them, an empty set removes them, and
// PutSkill alone never touches them. Every file is checked before anything
// is written: a bad file — a bad path, not text, too long, too many —
// refuses the whole write with the path in the error, and the concept does
// not change. expectedVersion is PutSkill's, and so are the options
// (MustNotExist). The token needs the `skills` scope.
//
// One request: the SKILL.md, its chunks, its links, the files and their
// audit rows land together or not at all. (They were two commits, in that
// order: a failure between them left the new SKILL.md with the previous
// files, and the error asked for the same call again.) The store decides
// whether the files differ from what is stored — by each file's hash — so a
// skill whose SKILL.md did not change but whose files did is no concept
// change: no new version, and the row skill.replace_files before the
// concept's own. The files lane takes the write's expected version and its
// lease rule, so a refused write leaves them as they were.
func (s *Service) PutSkillWithFiles(ctx context.Context, tok *store.Token, slug, name, description, body string, files []SkillFileInput, expectedVersion int, opts ...WriteOption) (*ConceptView, bool, error) {
	// The scope, before anything is validated at length or written.
	if err := mayPutType(tok, okf.SkillType); err != nil {
		return nil, false, err
	}
	okfFiles := make([]okf.SkillFile, 0, len(files))
	for _, f := range files {
		okfFiles = append(okfFiles, okf.SkillFile{Path: f.Path, Content: []byte(f.Content)})
	}
	inputs, err := skillFileSet(okfFiles)
	if err != nil {
		return nil, false, err
	}
	prepared, err := s.prepareSkill(ctx, tok, slug, name, description, body, expectedVersion, opts)
	if err != nil {
		return nil, false, err
	}
	c, err := parse(prepared.path, prepared.content)
	if err != nil {
		return nil, false, err
	}
	b, row, res, err := s.writeConcept(ctx, tok, slug, prepared.path, c, writeOpts(prepared.opts), &store.SkillFileSet{Files: inputs})
	if err != nil {
		return nil, false, err
	}
	v, _, err := s.written(ctx, b, row, res)
	return v, prepared.created, err
}

// ListSkillFiles lists the files of a skill — by name, or by path — without
// their content, in path order. A skill without files has an empty list.
func (s *Service) ListSkillFiles(ctx context.Context, tok *store.Token, slug, name string) ([]SkillFileInfo, error) {
	c, err := s.skillForRead(ctx, tok, slug, name)
	if err != nil {
		return nil, err
	}
	files, err := s.repo.ListSkillFiles(ctx, c.ID)
	if err != nil {
		return nil, fmt.Errorf("list the files of %s: %w", c.Path, err)
	}
	out := make([]SkillFileInfo, 0, len(files))
	for i := range files {
		out = append(out, fileView(&files[i]))
	}
	return out, nil
}

// GetSkillFile returns one file of a skill with its content; file is the
// path as listed (ListSkillFiles). A path that cannot be a skill file's is
// ErrInvalidSkillFile; a file the skill does not hold is store.ErrNotFound.
func (s *Service) GetSkillFile(ctx context.Context, tok *store.Token, slug, name, file string) (*SkillFile, error) {
	c, err := s.skillForRead(ctx, tok, slug, name)
	if err != nil {
		return nil, err
	}
	if err := okf.ValidateSkillFilePath(file); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSkillFile, err)
	}
	f, err := s.repo.GetSkillFile(ctx, c.ID, file)
	if err != nil {
		return nil, fmt.Errorf("skill file %s of %s: %w", file, c.Path, err)
	}
	return &SkillFile{Path: f.Path, MediaType: f.MediaType, Size: f.Size, SHA256: f.SHA256, CreatedAt: f.CreatedAt, Content: f.Content}, nil
}

// skillForRead resolves a skill of a bundle the token may read: a foreign
// bundle answers ErrNoBundle like an unknown one.
func (s *Service) skillForRead(ctx context.Context, tok *store.Token, slug, name string) (*store.Concept, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return s.findSkill(ctx, b, name)
}

// skillFolderOnDisk is one skill folder of a skills directory: the directory
// by its name, and what it holds.
type skillFolderOnDisk struct {
	Dir   string
	Skill *okf.SkillFolder
}

// ImportSkills stores every skill folder directly under dir — a
// subdirectory that holds a SKILL.md — in the bundle: the SKILL.md as a
// Skill concept under skills/<name> (its frontmatter's name, else the
// folder's; one line `type: Skill` added when the file declares none), and
// the folder's other files as the concept's files, stored in the same
// request as the skill. Nothing is stored before every folder is read and
// has passed: one bad file anywhere refuses the whole import by path. A
// re-import is cheap: an unchanged SKILL.md writes no version, an unchanged
// set of files writes nothing. prune removes the Skill concepts of the
// bundle whose path the directory no longer holds, with their files —
// opt-in, as for a bundle. The actor is the CLI's; the command has no token.
//
// Not atomic, as a bundle's import is not (journal 028): one request a
// skill, unawaited — its SKILL.md, chunks, links and files inside it — and
// one awaited write at the end, the import's row. A run that fails leaves what it
// stored; when it changed anything the row carries complete:false with the
// counts, the error says how many skills are stored, and the same command
// finishes the work. The prune runs only after every write succeeded. An
// import that stores nothing creates nothing — the bundle included.
func (s *Service) ImportSkills(ctx context.Context, actor, dir, slug string, prune bool) (*SkillImportStats, error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	folders, err := loadSkillsRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("import skills: %w", err)
	}
	// Every name is checked before anything is stored: a reserved one, two
	// folders of one skill, and — in a bundle that exists — a skill of that
	// name under another path.
	paths := make([]string, 0, len(folders))
	seen := make(map[string]string, len(folders)) // a skill name → the folder it came from
	for _, f := range folders {
		p := skillsDir + "/" + f.Skill.Name
		if err := ValidatePath(p); err != nil {
			return nil, fmt.Errorf("%w: skill folder %s is named %q, a reserved filename", ErrInvalidSkill, f.Dir, f.Skill.Name)
		}
		if other, dup := seen[f.Skill.Name]; dup {
			return nil, fmt.Errorf("%w: two skill folders hold a skill named %s: %s and %s", ErrInvalidSkill, f.Skill.Name, other, f.Dir)
		}
		seen[f.Skill.Name] = f.Dir
		paths = append(paths, p)
	}
	// An existing bundle keeps its title and its description — the files
	// carry no bundle metadata, and the skills import has none to write: no
	// refresh, as it always was. A bundle that is not there is a draft the
	// first skill stored creates.
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	default:
		b = store.DraftBundle(slug, slug, "", "", s.bundleSettings())
	}
	st := &SkillImportStats{Skills: len(folders)}
	if !fresh(b) {
		for i, f := range folders {
			if err := s.nameTaken(ctx, s.repo, b.Slug, f.Skill.Name, paths[i]); err != nil {
				return st, fmt.Errorf("skill folder %s: %w", f.Dir, err)
			}
		}
	}
	// A run that fails after it changed something ends here: what it wrote
	// stands, and its row — the awaited write of the sequence — says so.
	fail := func(err error) (*SkillImportStats, error) {
		return importFailed(ctx, s, actor, "bundle.import_skills", slug, b, dir, st, err)
	}
	for i, f := range folders {
		p := paths[i]
		c, err := okf.ParseConcept(p, skillsDir, f.Skill.Doc.Content)
		if err != nil {
			return st, fmt.Errorf("import %s: %w", p, err) // ParseSkillDoc promised a concept; a file that is not one is a bug worth an error
		}
		inputs, err := skillFileSet(f.Skill.Files)
		if err != nil {
			return st, fmt.Errorf("skill folder %s: %w", f.Dir, err) // LoadSkillFolder passed them already
		}
		// One request a skill: the SKILL.md, its chunks and links, and its
		// files — replaced only when the set differs, which the store reads
		// by each file's hash — and no row, as ever: the import has one.
		// Unawaited: the sequence's last request, that row, makes them durable.
		res, err := s.repo.UpsertConceptInSeq(ctx, s.conceptRow(b.ID, c), b, actor, store.WriteOptions{
			Chunks: chunkInputs(c.Body), Links: linkInputs(c), DerivedFrom: citedEpisodes(c),
			Files: &store.SkillFileSet{Files: inputs},
		}, store.Unawaited())
		if errors.Is(err, store.ErrRequestTooLarge) {
			return fail(fmt.Errorf("%w: skill folder %s: its files are too large for one request", ErrInvalidSkillFile, f.Dir))
		}
		if err != nil {
			return fail(fmt.Errorf("import %s: %w; %d of %d skills are stored — import again to finish",
				p, err, st.Created+st.Updated, len(folders)))
		}
		switch {
		case !res.Changed:
			st.Unchanged++
		case res.Version == 1:
			st.Created++
		default:
			st.Updated++
		}
		st.Files += len(inputs)
	}
	if fresh(b) {
		// A bundle this run's first stored skill created — or nobody: an
		// import that stores nothing creates nothing, and writes no row.
		if b, err = s.storedDraft(ctx, slug, b); errors.Is(err, ErrNoBundle) {
			return st, nil
		} else if err != nil {
			return nil, err
		}
	}
	if prune {
		gone, err := s.repo.DeleteSkillsNotIn(ctx, b.ID, paths, nil)
		// gone comes with an error midway: what it deleted stands, and the
		// failed run's row must speak for it.
		st.Removed = int(gone)
		if err != nil {
			return fail(fmt.Errorf("import skills: %w", err))
		}
	}
	// The pass goes unawaited, under the row that ends the run (the
	// bundle's import says why, in runImport).
	if _, err := s.relinkBundle(ctx, slug, store.Unawaited()); err != nil {
		return fail(err)
	}
	pending, err := s.repo.CountPendingChunks(ctx, b.ID, s.chunkIdentity())
	if err != nil {
		return fail(fmt.Errorf("import skills: %w", err))
	}
	st.Pending = pending
	detail, err := st.row(true)
	if err != nil {
		return nil, fmt.Errorf("import skills: %w", err)
	}
	// The import's row is the sequence's one awaited write.
	if err := s.repo.Audit(ctx, "", actor, "bundle.import_skills", b.ID, dir, detail); err != nil {
		return st, fmt.Errorf("import skills: %w", err)
	}
	s.logger.Info("capsa: skills imported", "bundle", slug, "skills", st.Skills, "created", st.Created, "updated", st.Updated,
		"removed", st.Removed, "files", st.Files, "pending", st.Pending)
	return st, nil
}

// loadSkillsRoot loads every skill folder directly under dir, in name
// order: a subdirectory that holds a SKILL.md. A dot-directory is not looked
// into; a symbolic link in its place is refused, never followed. Every
// folder is read whole — so a bad file in the last refuses the first too.
func loadSkillsRoot(dir string) ([]skillFolderOnDisk, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read skills directory: %w", err)
	}
	var out []skillFolderOnDisk
	for _, e := range entries {
		switch {
		case strings.HasPrefix(e.Name(), "."):
			continue // .git, .DS_Store: not skills
		case e.Type()&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("%s: a symbolic link is not a skill folder (it is never followed)", e.Name())
		case !e.IsDir():
			continue // a file next to the skill folders: a README, a lock file
		}
		if _, err := os.Lstat(filepath.Join(dir, e.Name(), okf.SkillFileName)); errors.Is(err, fs.ErrNotExist) {
			continue // not a skill folder
		} else if err != nil {
			return nil, fmt.Errorf("skill folder %s: %w", e.Name(), err)
		}
		f, err := okf.LoadSkillFolder(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("skill folder %s: %w", e.Name(), err)
		}
		out = append(out, skillFolderOnDisk{Dir: e.Name(), Skill: f})
	}
	return out, nil
}

// ExportSkills writes every skill of the bundle back as a folder under dir:
// <name>/SKILL.md exactly as stored, and the skill's files byte for byte. A
// skill whose name is not a skill name, or two of one name, refuse the
// export before anything is written. dir is written only when it does not
// exist yet or is empty; otherwise overwrite must be set, and then the
// files written replace those of the same name and nothing else in dir is
// touched. The files are plaintext: treat the directory like the key.
// Returns how many skills and how many files were written.
func (s *Service) ExportSkills(ctx context.Context, slug, dir string, overwrite bool) (skills, files int, err error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return 0, 0, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		if errors.Is(err, ErrDirNotEmpty) {
			return 0, 0, err // worded for the command that reports it
		}
		return 0, 0, fmt.Errorf("export skills: %w", err)
	}
	docs, err := s.repo.ListSkillConcepts(ctx, b.Slug)
	if err != nil {
		return 0, 0, fmt.Errorf("export skills: %w", err)
	}
	rows, err := s.repo.ListSkillFileContents(ctx, b.ID)
	if err != nil {
		return 0, 0, fmt.Errorf("export skills: %w", err)
	}
	names := make(map[string]string, len(docs)) // a concept path → the folder's name
	taken := make(map[string]string, len(docs)) // a name → the concept path that has it
	for _, d := range docs {
		c, err := okf.ParseConcept(d.Path, path.Dir(d.Path), []byte(d.Content))
		if err != nil {
			return 0, 0, fmt.Errorf("export skill %s: %w", d.Path, err)
		}
		name := folderName(c, d.Path)
		if !okf.ValidSkillName(name) {
			return 0, 0, fmt.Errorf("%w: %s cannot be written as a folder: %q is not a skill name", ErrInvalidSkill, d.Path, name)
		}
		if other, dup := taken[name]; dup {
			return 0, 0, fmt.Errorf("%w: two skills are named %s: %s and %s", ErrExists, name, other, d.Path)
		}
		taken[name] = d.Path
		names[d.Path] = name
	}
	bySkill := make(map[string][]store.SkillFileContent, len(docs))
	for i := range rows {
		bySkill[rows[i].ConceptPath] = append(bySkill[rows[i].ConceptPath], rows[i])
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, 0, fmt.Errorf("create export directory: %w", err)
	}
	// Everything is written through an os.Root: no name from the database
	// and no symbolic link left in the directory can direct a write outside.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, 0, fmt.Errorf("export skills: %w", err)
	}
	defer func() { _ = root.Close() }()
	written := 0
	for _, d := range docs {
		name := names[d.Path]
		if err := root.MkdirAll(name, 0o750); err != nil {
			return 0, 0, fmt.Errorf("export %s: %w", d.Path, err)
		}
		if err := root.WriteFile(name+"/"+okf.SkillFileName, []byte(d.Content), 0o600); err != nil {
			return 0, 0, fmt.Errorf("export %s: %w", d.Path, err)
		}
		for i := range bySkill[d.Path] {
			f := &bySkill[d.Path][i]
			if err := root.MkdirAll(path.Dir(name+"/"+f.Path), 0o750); err != nil {
				return 0, 0, fmt.Errorf("export %s/%s: %w", d.Path, f.Path, err)
			}
			if err := root.WriteFile(name+"/"+f.Path, []byte(f.Content), 0o600); err != nil {
				return 0, 0, fmt.Errorf("export %s/%s: %w", d.Path, f.Path, err)
			}
			written++
		}
	}
	return len(docs), written, nil
}

// exportDirState reports whether dir can take an export: it does not exist
// yet, or it is empty; otherwise overwrite must be set. Nothing on disk is
// overwritten silently.
// exportDirState is the directory rule of every export: dir is written
// only when it does not exist yet or is empty, unless overwrite is set.
// Its refusal (ErrDirNotEmpty) is worded for the command that reports it.
func exportDirState(dir string, overwrite bool) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w", err) // the caller names the export
	case len(entries) == 0:
		return nil
	case !overwrite:
		return fmt.Errorf("%w: %s holds %d entries and nothing was written", ErrDirNotEmpty, dir, len(entries))
	}
	return nil
}

// folderName is the name of the folder a skill is written back as: the
// frontmatter `name`, else the last segment of its path.
func folderName(c *okf.Concept, conceptPath string) string {
	if name := strings.TrimSpace(c.SkillName()); name != "" {
		return name
	}
	return path.Base(conceptPath)
}
