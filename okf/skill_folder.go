package okf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// A skill in the Agent Skills format is a folder: a SKILL.md — metadata in a
// YAML frontmatter (`name`, `description`) and the instruction in the body —
// and whatever the instruction needs next to it: scripts, references,
// templates. This file reads such a folder the way capsa stores it: the
// SKILL.md as a Skill concept (type Skill), every other file as one of the
// skill's files.
//
// The format: https://agentskills.io/specification (read on 2026-12-03).
// What capsa adds is the OKF `type`, the bound on a file (text, 64 KiB) and
// on the set (64 files), and the rule that a file is a path relative to the
// folder.

// SkillFileName is the file that makes a directory a skill folder.
const SkillFileName = "SKILL.md"

// Limits of a skill folder's files. A skill loads whole — the instruction
// and everything it needs — so the set is bounded in bytes and in count.
const (
	// MaxSkillFileSize is the longest a file of a skill may be, in bytes.
	MaxSkillFileSize = 64 << 10
	// MaxSkillFiles is how many files a skill may hold, SKILL.md not counted.
	MaxSkillFiles = 64
	// MaxSkillFilePath is the longest a file's path may be, in bytes.
	MaxSkillFilePath = 500
)

// ErrNotASkill marks a SKILL.md whose frontmatter declares a type that is
// not Skill: the file claims to be another kind of concept.
var ErrNotASkill = errors.New("okf: not a skill")

// SkillDoc is the SKILL.md of a skill folder, as capsa stores it.
type SkillDoc struct {
	// Name is the frontmatter `name`: "" when the file has none, and then
	// the folder's name is the skill's.
	Name string
	// Description is the frontmatter `description`, which the format requires.
	Description string
	// Content is the file as stored: byte for byte as read — a byte order
	// mark included — with one line `type: Skill` added to the frontmatter
	// when it declared no type (AddedType says so). A file that already
	// declares the type is stored exactly as it is.
	Content   []byte
	AddedType bool
}

// ParseSkillDoc reads a SKILL.md. The file must open with a frontmatter that
// has a description (the format requires both); when it declares a `type`,
// it must be Skill (ErrNotASkill). Everything else in the frontmatter —
// `license`, `compatibility`, `metadata`, `allowed-tools`, OKF keys — is
// kept as written: capsa adds one line and changes none.
func ParseSkillDoc(raw []byte) (*SkillDoc, error) {
	open, body, ok := splitSkillDoc(raw)
	if !ok {
		return nil, fmt.Errorf("okf: %s: no frontmatter (it must open with a `---` block that has a description)", SkillFileName)
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	end, _ := closingDelimiter(text)
	if end < 0 {
		return nil, fmt.Errorf("okf: %s: the frontmatter is not closed", SkillFileName)
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(text[:end]), &fm); err != nil {
		return nil, fmt.Errorf("okf: %s: frontmatter: %w", SkillFileName, err)
	}
	if typ, hasType := fm["type"]; hasType {
		// A declared type must be Skill; an empty one would leave two `type`
		// keys once the line below is added.
		switch declared := str(typ); {
		case declared == "":
			return nil, fmt.Errorf("okf: %s: `type` is set but empty (remove the key, or make it %s)", SkillFileName, SkillType)
		case declared != SkillType:
			return nil, fmt.Errorf("%w: %s declares type %q", ErrNotASkill, SkillFileName, declared)
		}
		return &SkillDoc{Name: str(fm[SkillNameKey]), Description: str(fm["description"]), Content: raw}, nil
	}
	if description := str(fm["description"]); description == "" {
		return nil, fmt.Errorf("okf: %s: a description is required (one sentence: what the skill does and when to use it)", SkillFileName)
	}
	// One line, right after the opening delimiter, in the file's own line
	// ending: the rest of the file is untouched.
	nl := []byte("\n")
	if bytes.HasSuffix(open, []byte("\r\n")) {
		nl = []byte("\r\n")
	}
	line := append([]byte("type: "+SkillType), nl...)
	return &SkillDoc{
		Name:        str(fm[SkillNameKey]),
		Description: str(fm["description"]),
		Content:     bytes.Join([][]byte{raw[:len(open)], line, raw[len(open):]}, nil),
		AddedType:   true,
	}, nil
}

// splitSkillDoc splits a SKILL.md into its opening delimiter line (a byte
// order mark included) and what follows it. ok is false when the file does
// not open with a line that is exactly `---`.
func splitSkillDoc(raw []byte) (open, body []byte, ok bool) {
	rest := bytes.TrimPrefix(raw, []byte("\ufeff"))
	if !bytes.HasPrefix(rest, []byte("---")) {
		return nil, nil, false
	}
	nl := bytes.IndexByte(rest, '\n')
	if nl < 0 {
		return nil, nil, false
	}
	line := rest[3:nl] // between the dashes and the newline: "" or "\r"
	if len(line) > 0 && string(line) != "\r" {
		return nil, nil, false
	}
	at := len(raw) - len(rest) + nl + 1
	return raw[:at], raw[at:], true
}

// SkillFile is one file of a skill folder: a path relative to the folder,
// slash-separated, and its content.
type SkillFile struct {
	Path    string
	Content []byte
}

// SkillFolder is a skill's folder, loaded whole: its SKILL.md and its files
// in path order.
type SkillFolder struct {
	// Name is the skill's name: the SKILL.md's, else the folder's.
	Name string
	// Doc is the SKILL.md.
	Doc *SkillDoc
	// Files are the other files of the folder, in path order. A directory
	// is implied by a file's path and is nothing on its own.
	Files []SkillFile
}

// LoadSkillFolder reads the skill folder under dir: its SKILL.md and every
// other file in it, at any depth. The skill's name is the SKILL.md's, else
// the folder's, and it must be a valid skill name. A symbolic link is
// refused by path and never followed; so is anything that is not a regular
// file; a file that is not text, or too long, and a set that is too large or
// whose paths differ only by case. Nothing is read outside the folder: every
// read goes through an os.Root. An error names the file, relative to the
// folder, never its content; nothing is returned with it.
func LoadSkillFolder(dir string) (*SkillFolder, error) {
	rt, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("okf: open skill folder: %w", err)
	}
	defer func() { _ = rt.Close() }()
	info, err := rt.Lstat(SkillFileName)
	if err != nil {
		return nil, fmt.Errorf("okf: %s: %w", SkillFileName, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("okf: %s: not a regular file (a symbolic link is not followed)", SkillFileName)
	}
	raw, err := rt.ReadFile(SkillFileName)
	if err != nil {
		return nil, fmt.Errorf("okf: read %s: %w", SkillFileName, err)
	}
	doc, err := ParseSkillDoc(raw)
	if err != nil {
		return nil, err
	}
	f := &SkillFolder{Name: doc.Name, Doc: doc}
	if f.Name == "" {
		if f.Name = filepath.Base(dir); f.Name == "." || f.Name == string(filepath.Separator) {
			f.Name = "" // a root named "." has no name to give
		}
	}
	if !ValidSkillName(f.Name) {
		return nil, fmt.Errorf("okf: skill folder %s: %q is not a skill name (1..64 characters of [a-z0-9-])", filepath.Base(dir), f.Name)
	}
	// The walk's messages carry no prefix: one is added below, once.
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return fmt.Errorf("relative path of %s: %w", p, err)
		}
		rel = filepath.ToSlash(rel)
		if rel == SkillFileName {
			return nil
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s: a symbolic link is not a skill file (it is never followed)", rel)
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s: not a regular file", rel)
		case len(f.Files) >= MaxSkillFiles:
			return fmt.Errorf("%s: a skill holds at most %d files", rel, MaxSkillFiles)
		}
		content, err := rt.ReadFile(rel)
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		if err := checkSkillFile(rel, content); err != nil {
			return err
		}
		f.Files = append(f.Files, SkillFile{Path: rel, Content: content})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("okf: skill folder: %w", err)
	}
	if err := checkSkillFiles(f.Files); err != nil {
		return nil, fmt.Errorf("okf: %w", err)
	}
	return f, nil
}

// ValidateSkillFile reports whether one file can be stored with a skill:
// a path in its normal form, at most MaxSkillFileSize bytes, and text —
// UTF-8 (a byte order mark tolerated), with no NUL byte. An error names the
// path, never the content.
func ValidateSkillFile(filePath string, content []byte) error {
	if err := checkSkillFile(filePath, content); err != nil {
		return fmt.Errorf("okf: %w", err)
	}
	return nil
}

// checkSkillFile is ValidateSkillFile with its messages unprefixed: the
// prefix is added once, by the exported function or by LoadSkillFolder.
func checkSkillFile(filePath string, content []byte) error {
	if err := checkSkillFilePath(filePath); err != nil {
		return err
	}
	if len(content) > MaxSkillFileSize {
		return fmt.Errorf("%s: %d bytes, a skill file is at most %d", filePath, len(content), MaxSkillFileSize)
	}
	if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return fmt.Errorf("%s: not text (UTF-8, no NUL byte); a binary file cannot be a skill file in this release", filePath)
	}
	return nil
}

// ValidateSkillFilePath reports whether p can be a skill file's path:
// relative to the skill's folder, slash-separated, in its normal form — no
// `..`, no absolute path, no backslash, no empty or `.` segment, no drive
// letter, no control character, at most MaxSkillFilePath bytes.
func ValidateSkillFilePath(p string) error {
	if err := checkSkillFilePath(p); err != nil {
		return fmt.Errorf("okf: %w", err)
	}
	return nil
}

// checkSkillFilePath is ValidateSkillFilePath with its messages unprefixed.
func checkSkillFilePath(p string) error {
	cleaned := path.Clean(p)
	switch {
	case p == "":
		return errors.New("a skill file path is empty")
	case strings.ContainsRune(p, '\\'):
		return fmt.Errorf("%s: a backslash (paths are slash-separated)", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("%s: an absolute path (paths are relative to the skill's folder)", p)
	case len(p) >= 2 && p[1] == ':' && isASCIILetter(p[0]):
		return fmt.Errorf("%s: a drive letter (paths are relative to the skill's folder)", p)
	case cleaned == ".." || strings.HasPrefix(cleaned, "../") || p == ".":
		return fmt.Errorf("%s: escapes the skill's folder", p)
	case cleaned != p:
		return fmt.Errorf("%s: not in normal form (no empty or `.` segment, no trailing slash)", p)
	case len(p) > MaxSkillFilePath:
		return fmt.Errorf("%s: a skill file path is at most %d bytes", p, MaxSkillFilePath)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s: a control character in the path", p)
		}
	}
	return nil
}

// ValidateSkillFiles reports whether a set of files can be the files of one
// skill: every file (ValidateSkillFile), at most MaxSkillFiles of them — the
// one too many is named — no path that is the skill's own file, and no two
// that differ only by case: they would be one file on a case-insensitive
// disk, and the export writes real folders.
func ValidateSkillFiles(files []SkillFile) error {
	if err := checkSkillFiles(files); err != nil {
		return fmt.Errorf("okf: %w", err)
	}
	return nil
}

// checkSkillFiles is ValidateSkillFiles with its messages unprefixed.
func checkSkillFiles(files []SkillFile) error {
	seen := make(map[string]string, len(files))
	for i, f := range files {
		if i >= MaxSkillFiles {
			return fmt.Errorf("%s: a skill holds at most %d files", f.Path, MaxSkillFiles)
		}
		if err := checkSkillFile(f.Path, f.Content); err != nil {
			return err
		}
		key := strings.ToLower(f.Path)
		switch {
		case strings.EqualFold(f.Path, SkillFileName):
			return fmt.Errorf("%s: the skill's own file, not one of its files", f.Path)
		case seen[key] != "":
			return fmt.Errorf("%s: differs from %s only by case", f.Path, seen[key])
		}
		seen[key] = f.Path
	}
	return nil
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// skillMediaTypes maps a file's extension (lower-case, with the dot) to the
// media type capsa records for it. It is capsa's own table — fixed, so it
// reads the same on every host — and deliberately small: an extension it
// does not know is `text/plain`, which every skill file is.
var skillMediaTypes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown",
	".txt": "text/plain",
	".sh":  "text/x-sh", ".bash": "text/x-sh", ".zsh": "text/x-sh",
	".py": "text/x-python",
	".js": "text/javascript", ".mjs": "text/javascript", ".cjs": "text/javascript",
	".ts":   "text/x-typescript",
	".json": "application/json",
	".yaml": "application/yaml", ".yml": "application/yaml",
	".toml": "application/toml",
	".xml":  "text/xml", ".svg": "image/svg+xml",
	".html": "text/html", ".htm": "text/html",
	".css": "text/css",
	".csv": "text/csv",
	".sql": "application/sql",
	".go":  "text/x-go",
}

// SkillFileMediaType is the media type recorded for a skill file: from its
// extension, `text/plain` for one the table does not know.
func SkillFileMediaType(filePath string) string {
	if mt, ok := skillMediaTypes[strings.ToLower(path.Ext(filePath))]; ok {
		return mt
	}
	return "text/plain"
}
