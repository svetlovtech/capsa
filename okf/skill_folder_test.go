package okf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const plainSkill = "---\nname: deploy\ndescription: How to deploy a release of the Harbor stack.\n---\n# Deploy\n\nTag, then push.\n"

func TestParseSkillDoc(t *testing.T) {
	t.Run("no type: one line added, the rest untouched", func(t *testing.T) {
		d, err := ParseSkillDoc([]byte(plainSkill))
		require.NoError(t, err)
		assert.Equal(t, "deploy", d.Name)
		assert.Equal(t, "How to deploy a release of the Harbor stack.", d.Description)
		assert.True(t, d.AddedType)
		assert.Equal(t, "---\ntype: Skill\nname: deploy\ndescription: How to deploy a release of the Harbor stack.\n---\n# Deploy\n\nTag, then push.\n",
			string(d.Content), "the line goes right after the opening delimiter")
		// And it is a concept: type Skill, the name and the description as the service reads them.
		c, err := ParseConcept("skills/deploy", "skills", d.Content)
		require.NoError(t, err)
		assert.Equal(t, SkillType, c.Type)
		assert.Equal(t, "deploy", c.SkillName())
		assert.Equal(t, d.Description, c.Description)
		assert.Equal(t, "# Deploy\n\nTag, then push.\n", c.Body)
	})
	t.Run("type Skill already: byte for byte", func(t *testing.T) {
		raw := "---\ntype: Skill\nname: deploy\ndescription: d\nlicense: Apache-2.0\ncompatibility: Requires git\nmetadata:\n  author: harbor\nallowed-tools: Bash(git:*) Read\n---\nBody\n"
		d, err := ParseSkillDoc([]byte(raw))
		require.NoError(t, err)
		assert.False(t, d.AddedType)
		assert.Equal(t, raw, string(d.Content), "every key of the format and every byte stay as written")
		assert.Equal(t, "d", d.Description)
	})
	t.Run("line endings and a byte order mark are kept", func(t *testing.T) {
		crlf, err := ParseSkillDoc([]byte("---\r\nname: a\r\ndescription: d\r\n---\r\nbody\r\n"))
		require.NoError(t, err)
		assert.Equal(t, "---\r\ntype: Skill\r\nname: a\r\ndescription: d\r\n---\r\nbody\r\n", string(crlf.Content), "the added line takes the file's own line ending")
		bom, err := ParseSkillDoc([]byte("\ufeff---\nname: a\ndescription: d\n---\nbody\n"))
		require.NoError(t, err)
		assert.Equal(t, "\ufeff---\ntype: Skill\nname: a\ndescription: d\n---\nbody\n", string(bom.Content), "the mark stays, the line follows the delimiter")
		_, err = ParseConcept("skills/a", "skills", bom.Content)
		require.NoError(t, err, "the stored file parses as a concept")
	})
	t.Run("no name: the folder's is used", func(t *testing.T) {
		d, err := ParseSkillDoc([]byte("---\ndescription: d\n---\n"))
		require.NoError(t, err)
		assert.Empty(t, d.Name)
		assert.Equal(t, "d", d.Description)
	})

	refused := map[string]struct {
		raw    string
		wanted []string
	}{
		"no frontmatter":          {"# Deploy\n\nTag.\n", []string{"SKILL.md", "no frontmatter"}},
		"not a delimiter line":    {"----\nname: a\n---\n", []string{"no frontmatter"}},
		"only an opening":         {"---\n", []string{"not closed"}},
		"unclosed":                {"---\nname: a\ndescription: d\n", []string{"not closed"}},
		"frontmatter that breaks": {"---\nname: [a\ndescription: d\n---\n", []string{"frontmatter:"}},
		"no description":          {"---\nname: deploy\n---\n", []string{"a description is required"}},
		"an empty description":    {"---\nname: deploy\ndescription: \"  \"\n---\n", []string{"a description is required"}},
		"another type":            {"---\ntype: Playbook\ndescription: d\n---\n", []string{"not a skill", "Playbook"}},
		"an empty type":           {"---\ntype:\ndescription: d\n---\n", []string{"`type` is set but empty"}},
		"delimiters only":         {"---\n---\n", []string{"a description is required"}},
		"empty file":              {"", []string{"no frontmatter"}},
	}
	for name, tc := range refused {
		t.Run(name, func(t *testing.T) {
			d, err := ParseSkillDoc([]byte(tc.raw))
			require.Error(t, err)
			assert.Nil(t, d)
			for _, want := range tc.wanted {
				assert.Contains(t, err.Error(), want)
			}
			assert.NotContains(t, err.Error(), "Tag.", "an error names the file, never its content")
		})
	}
	_, err := ParseSkillDoc([]byte("---\ntype: Playbook\ndescription: d\n---\n"))
	assert.ErrorIs(t, err, ErrNotASkill)
}

// A skill folder, loaded whole: the SKILL.md as the concept, every other
// file at any depth as a skill file, byte for byte, in path order.
func TestLoadSkillFolder(t *testing.T) {
	const script = "#!/bin/sh\nset -eu\nexec harbor rollout \"$@\"\n"
	root := writeBundle(t, map[string]string{
		"deploy/SKILL.md":                        "---\ntype: Skill\ndescription: Roll a release out.\n---\nRun the script.\n",
		"deploy/scripts/rollout.sh":              script,
		"deploy/references/rollback.md":          "# Rollback\n\nAsk the harbor keeper first.\n",
		"deploy/references/runbooks/Canary.md":   "Canary: one host at a time.\n",
		"deploy/assets/.env.example":             "HARBOR_TOKEN=\n",
		"other/SKILL.md":                         plainSkill,
		"other/references/deep/inside/notes.txt": "notes\n",
	})
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "assets", "empty.txt"), nil, 0o644)) // writeBundle maps "" to a directory
	f, err := LoadSkillFolder(filepath.Join(root, "deploy"))
	require.NoError(t, err)
	assert.Equal(t, "deploy", f.Name, "no name in the file: the folder's")
	assert.Equal(t, "Roll a release out.", f.Doc.Description)
	assert.False(t, f.Doc.AddedType)
	paths := make([]string, 0, len(f.Files))
	for _, file := range f.Files {
		paths = append(paths, file.Path)
	}
	assert.Equal(t, []string{"assets/.env.example", "assets/empty.txt", "references/rollback.md", "references/runbooks/Canary.md", "scripts/rollout.sh"}, paths,
		"path order, a dot-path included, a nested folder implied by its file")
	assert.Equal(t, script, string(f.Files[4].Content), "byte for byte")
	assert.Empty(t, f.Files[1].Content, "an empty file is a file")

	f, err = LoadSkillFolder(filepath.Join(root, "other"))
	require.NoError(t, err)
	assert.Equal(t, "deploy", f.Name, "the frontmatter name, whatever the folder is called")
	assert.True(t, f.Doc.AddedType)
	require.Len(t, f.Files, 1)
	assert.Equal(t, "references/deep/inside/notes.txt", f.Files[0].Path)

	_, err = LoadSkillFolder(filepath.Join(root, "missing"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing", "the folder is named")
	assert.Contains(t, err.Error(), "no such file")
}

// fileName pads an index into a three-digit file name, so lexical order is numeric order.
func fileName(i int) string { return fmt.Sprintf("f%03d.txt", i) }

// What a folder may not hold, each refused by path — and never by content.
// Nothing is returned with the error: what was refused is not handed on.
func TestLoadSkillFolderRefuses(t *testing.T) {
	const script = "#!/bin/sh\nexec harbor rollout\n"
	tooBig := strings.Repeat("a", MaxSkillFileSize+1)
	atLimit := strings.Repeat("a", MaxSkillFileSize)
	many := map[string]string{"s/SKILL.md": plainSkill}
	for i := range MaxSkillFiles + 1 {
		many["s/"+fileName(i)] = script
	}
	cases := map[string]struct {
		folder string // the folder to load, under the root
		files  map[string]string
		link   [2]string // oldname, newname: a symbolic link to lay over the tree
		wanted []string
	}{
		"no SKILL.md":                             {"s", map[string]string{"s/README.md": "x"}, [2]string{}, []string{"SKILL.md"}},
		"an invalid name from the folder":         {"Deploy", map[string]string{"Deploy/SKILL.md": "---\ndescription: d\n---\n"}, [2]string{}, []string{"Deploy", "not a skill name"}},
		"an invalid name from the file":           {"s", map[string]string{"s/SKILL.md": "---\nname: PDF_Process\ndescription: d\n---\n"}, [2]string{}, []string{"PDF_Process", "not a skill name"}},
		"a SKILL.md that is a link":               {"s", map[string]string{"s/real.md": plainSkill}, [2]string{"real.md", "s/SKILL.md"}, []string{"SKILL.md", "symbolic link"}},
		"a file that is a link":                   {"s", map[string]string{"s/SKILL.md": plainSkill, "s/real.txt": "real\n"}, [2]string{"real.txt", "s/link.txt"}, []string{"link.txt", "symbolic link"}},
		"a folder that is a link":                 {"s", map[string]string{"s/SKILL.md": plainSkill, "outside/x.txt": "x"}, [2]string{"../outside", "s/linked"}, []string{"linked", "symbolic link"}},
		"binary":                                  {"s", map[string]string{"s/SKILL.md": plainSkill, "s/images/diag.png": "\x89PNG\r\n\x1a\n\x00\x00"}, [2]string{}, []string{"images/diag.png", "not text"}},
		"a NUL byte":                              {"s", map[string]string{"s/SKILL.md": plainSkill, "s/a.txt": "ab\x00cd"}, [2]string{}, []string{"a.txt", "not text"}},
		"invalid UTF-8":                           {"s", map[string]string{"s/SKILL.md": plainSkill, "s/a.txt": "caf\xe9"}, [2]string{}, []string{"a.txt", "not text"}},
		"too large":                               {"s", map[string]string{"s/SKILL.md": plainSkill, "s/big.txt": tooBig}, [2]string{}, []string{"big.txt", "a skill file is at most"}},
		"too many files":                          {"s", many, [2]string{}, []string{fileName(MaxSkillFiles), "at most 64 files"}},
		"differ by case":                          {"s", map[string]string{"s/SKILL.md": plainSkill, "s/README.md": "a", "s/readme.md": "b"}, [2]string{}, []string{"readme.md", "README.md", "only by case"}},
		"the skill's own file under another case": {"s", map[string]string{"s/SKILL.md": plainSkill, "s/skill.md": "x"}, [2]string{}, []string{"skill.md", "the skill's own file"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := writeBundle(t, tc.files)
			if tc.link[0] != "" {
				require.NoError(t, os.Symlink(tc.link[0], filepath.Join(root, filepath.FromSlash(tc.link[1]))))
			}
			f, err := LoadSkillFolder(filepath.Join(root, tc.folder))
			require.Error(t, err)
			assert.Nil(t, f, "nothing is handed on with a refusal")
			for _, want := range tc.wanted {
				assert.Contains(t, err.Error(), want)
			}
			assert.NotContains(t, err.Error(), "harbor", "an error names the path, never the content")
		})
	}
	// The bounds themselves are fine: a file at the limit, and a set of exactly MaxSkillFiles.
	root := writeBundle(t, map[string]string{"s/SKILL.md": plainSkill, "s/at-limit.txt": atLimit})
	f, err := LoadSkillFolder(filepath.Join(root, "s"))
	require.NoError(t, err)
	require.Len(t, f.Files, 1)
	assert.Equal(t, atLimit, string(f.Files[0].Content))

	exactly := map[string]string{"s/SKILL.md": plainSkill}
	for i := range MaxSkillFiles {
		exactly["s/"+fileName(i)] = script
	}
	f, err = LoadSkillFolder(filepath.Join(writeBundle(t, exactly), "s"))
	require.NoError(t, err)
	assert.Len(t, f.Files, MaxSkillFiles)
}

func TestValidateSkillFilePath(t *testing.T) {
	for _, p := range []string{"a.txt", "references/deep/notes.md", "scripts/rollout.sh", ".hidden", "assets/.env.example", "a b/c d.md", "Runbooks/Canary.md", "русский/файл.txt", "a..b"} {
		assert.NoError(t, ValidateSkillFilePath(p), p)
	}
	refused := map[string]string{
		"":                                      "empty",
		"/abs/x.txt":                            "absolute",
		"\\\\server\\share":                     "backslash",
		"a\\b.txt":                              "backslash",
		"C:/x.txt":                              "drive letter",
		"c:":                                    "drive letter",
		"..":                                    "escapes",
		"../x.txt":                              "escapes",
		"a/../../x.txt":                         "escapes",
		".":                                     "escapes",
		"./a.txt":                               "normal form",
		"a/./b.txt":                             "normal form",
		"a//b.txt":                              "normal form",
		"a/":                                    "normal form",
		"a\nb.txt":                              "control character",
		"a\x7fb.txt":                            "control character",
		"a\x00b.txt":                            "control character",
		strings.Repeat("a", MaxSkillFilePath+1): "at most 500 bytes",
	}
	for p, want := range refused {
		err := ValidateSkillFilePath(p)
		require.Error(t, err, "%q", p)
		assert.Contains(t, err.Error(), want, "%q", p)
	}
	assert.NoError(t, ValidateSkillFilePath(strings.Repeat("a", MaxSkillFilePath)), "at the limit")
}

// ValidateSkillFile is deprecated and kept for an importer of the package:
// it is the one file's check of ValidateSkillFiles, its message prefixed.
func TestValidateSkillFile(t *testing.T) {
	assert.NoError(t, ValidateSkillFile("a.txt", []byte("x")))
	assert.NoError(t, ValidateSkillFile("a.txt", nil), "an empty file is a file")
	for _, c := range []struct{ path, content, want string }{
		{"../a.txt", "private body", "escapes"},
		{"a.txt", string([]byte{0xff}) + "private body", "not text"},
		{"a.txt", "private\x00body", "not text"},
	} {
		err := ValidateSkillFile(c.path, []byte(c.content))
		require.Error(t, err, c.path)
		assert.True(t, strings.HasPrefix(err.Error(), "okf: "), "prefixed once: %s", err)
		assert.Contains(t, err.Error(), c.path, "the path is named")
		assert.Contains(t, err.Error(), c.want)
		assert.NotContains(t, err.Error(), c.content, "the content is not in the message")
	}
	one := ValidateSkillFiles([]SkillFile{{Path: "../a.txt", Content: []byte("x")}})
	assert.Equal(t, one.Error(), ValidateSkillFile("../a.txt", []byte("x")).Error(), "the set of one answers the same")
}

func TestValidateSkillFiles(t *testing.T) {
	assert.NoError(t, ValidateSkillFiles(nil))
	assert.NoError(t, ValidateSkillFiles([]SkillFile{{Path: "a.txt", Content: []byte("x")}}))
	err := ValidateSkillFiles([]SkillFile{{Path: "../a.txt", Content: []byte("x")}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "../a.txt")
	err = ValidateSkillFiles([]SkillFile{{Path: "a.txt", Content: []byte{0xff}}, {Path: "b.txt", Content: []byte("x")}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a.txt", "the first bad file is named")

	files := make([]SkillFile, 0, MaxSkillFiles+1)
	for i := range MaxSkillFiles + 1 {
		files = append(files, SkillFile{Path: fileName(i)})
	}
	err = ValidateSkillFiles(files)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "f064.txt: a skill holds at most 64 files", "the one too many is named")
}

func TestSkillFileMediaType(t *testing.T) {
	for path, want := range map[string]string{
		"SKILL.md": "text/markdown", "references/REFERENCE.md": "text/markdown", "notes.markdown": "text/markdown",
		"a.txt": "text/plain", "noext": "text/plain", "unknown.xyz": "text/plain", "assets/.env.example": "text/plain",
		"scripts/rollout.sh": "text/x-sh", "scripts/Rollout.SH": "text/x-sh",
		"a.py": "text/x-python", "a.js": "text/javascript", "a.ts": "text/x-typescript",
		"a.json": "application/json", "a.YML": "application/yaml", "a.toml": "application/toml",
		"a.xml": "text/xml", "a.svg": "image/svg+xml", "a.html": "text/html", "a.css": "text/css", "a.csv": "text/csv",
	} {
		assert.Equal(t, want, SkillFileMediaType(path), path)
	}
}
