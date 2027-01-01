package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// digestPattern is the pattern of the digest `capsa backup` answers: 64 lower-case hex characters.
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// newBackupCmd is `capsa backup`: one file with every database the configuration names and every base's database
// the registry names.
func newBackupCmd(c *cli) *cobra.Command {
	var out string
	var yes bool
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Write a backup of the installation and every base to one file",
		Long: `Write a backup to one file: the home database, every database the configuration names and every base's
database the registry names.

The file holds everything the databases hold — the concepts and their chunks with the vectors, the hashes of the
tokens and of the users, the audit log and the query log — and is written with mode 0600: whoever reads the file
reads the store, so keep it as the database's own disk is kept. Every table's bytes stand in the file in gzip: the
manifest says so for each, and a capsa made before this one refuses the file as of a newer format. ` + "`capsa restore`" + ` loads it into empty databases.

The answer's ` + "`sha256`" + ` field is the digest of the file over its bytes, as the operator holds it — not the digest
the manifest carries inside the archive, which anyone who holds the file can make again. Take it from the machine
that made the archive, keep it apart from the file, and name it at ` + "`capsa restore --sha256`" + `.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return c.backup(cmd, out, yes)
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "the file to write (default capsa-<UTC stamp>.bak in the working directory)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "replace the file named by --out when one stands")
	return cmd
}

// backup writes the archive and prints its manifest: the capsa that made it, the count of every table of every
// database, and the digest of the file. No address and no text of the store is in it.
func (c *cli) backup(cmd *cobra.Command, path string, yes bool) error {
	if path == "" {
		path = "capsa-" + time.Now().UTC().Format("20060102T150405Z") + ".bak"
	}
	_, statErr := os.Lstat(path)
	switch {
	case statErr == nil && !yes:
		return fmt.Errorf("%s stands: --yes replaces it, and without it nothing is written", path)
	case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
		return fmt.Errorf("%s: %w", path, statErr)
	}
	about := postgres.About{Build: build(), Model: c.cfg.EmbeddingsModel, Width: int(c.cfg.VectorWidth())}
	m, err := c.writeBackup(cmd, path, about, c.sources())
	if err != nil {
		return fmt.Errorf("the backup of %s: %w", path, err)
	}
	// The answer's sha256 is the digest of the file as the operator holds it, over the file's bytes — not the
	// digest the manifest carries inside the archive: that one anyone who holds the file can make again. The
	// archive is whole here, so its bytes are the file's.
	digest, err := fileDigest(path)
	if err != nil {
		return err
	}
	m.SHA256 = digest
	printJSON(m)
	return nil
}

// writeBackup writes the archive to a file beside path and moves it there when it is whole: a backup that fails
// leaves neither a half-written file nor a damaged earlier one. The file is made with mode 0600 and stays so.
func (c *cli) writeBackup(cmd *cobra.Command, path string, about postgres.About, sources []postgres.Source) (postgres.Manifest, error) {
	// The file store of the installation, where the bytes of the blobs a pass moved stand: the archive carries them.
	files, err := c.cfg.OpenFileStore()
	if err != nil {
		return postgres.Manifest{}, fmt.Errorf("the file store: %w", err)
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+"-*.part")
	if err != nil {
		return postgres.Manifest{}, fmt.Errorf("%s: %w", path, err)
	}
	whole := false
	defer func() {
		if !whole {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	m, err := postgres.BackupWith(cmd.Context(), tmp, about, sources, files)
	if err != nil {
		return postgres.Manifest{}, fmt.Errorf("the archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return postgres.Manifest{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return postgres.Manifest{}, fmt.Errorf("%s: %w", path, err)
	}
	whole = true
	return m, nil
}

// newRestoreCmd is `capsa restore`: a backup into the empty databases the configuration names, and into every
// base's database the archive holds — made where the server lacks it.
func newRestoreCmd(c *cli) *cobra.Command {
	var sha string
	cmd := &cobra.Command{
		Use:   "restore FILE",
		Short: "Load a backup into the empty databases the configuration names",
		Long: `Load a backup into the empty databases the configuration names, one for each database of the archive.

A base's database the archive holds is brought back on the home's server under its name; one the server lacks
is made from the template before anything is loaded, by a role that may. An archive of the format before, its
tables not compressed, is loaded as it always was.

With --sha256 the archive's bytes are summed before anything is read: a file whose digest differs from the one
backup answered is refused with nothing written. Without the flag the archive is taken as it stands, and the
answer says so once.

The schema is made as the backup's ledger had it, the data is loaded in one transaction per database, and the
rows of every table are counted against the backup's manifest before anything is committed. A database that holds
a table is refused with nothing written; so is an archive a byte of which changed. A backup of an older capsa
loads as it stands, and the next start brings its schema to today's.`,
		Args: cobra.ExactArgs(1),
		// The flag is answered before any configuration is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("sha256") && !digestPattern.MatchString(sha) {
				return usagef("--sha256 is the 64 lower-case hex characters backup answered, got %q", sha)
			}
			return cmd.Parent().PersistentPreRunE(cmd, nil)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.restore(cmd, args[0], sha)
		},
	}
	cmd.Flags().StringVarP(&sha, "sha256", "s", "", "the digest backup answered: refuse the file whose bytes differ, before anything is read")
	return cmd
}

// restore sums the archive's bytes against the digest the operator names, loads the archive and prints its
// manifest. The file is opened once: the bytes the digest names are the bytes the restore reads.
func (c *cli) restore(cmd *cobra.Command, path, want string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	if want == "" {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "no digest was given: the archive is taken as it stands")
	} else {
		got, err := digestOf(file)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return fmt.Errorf("the archive at %s does not match --sha256: the file's digest starts %s, the flag names %s",
				path, got[:8], want[:8])
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	files, err := c.cfg.OpenFileStore()
	if err != nil {
		return fmt.Errorf("the file store: %w", err)
	}
	opt := postgres.RestoreOptions{PerBase: c.cfg.DatabasePerBase, Width: c.cfg.VectorWidth(), FileStore: files}
	m, err := postgres.Restore(cmd.Context(), file, c.sources(), opt)
	if err != nil {
		return fmt.Errorf("the restore: %w", err)
	}
	printJSON(m)
	return nil
}

// fileDigest is the SHA-256 of a file's bytes: the digest of the archive as the operator holds it.
func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return digestOf(f)
}

// digestOf is the SHA-256 of what stands in a reader, from where it stands.
func digestOf(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", fmt.Errorf("reading the file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sources is every database the configuration names, under the name an archive gives it: the home database, then
// each of CAPSA_DATABASES.
func (c *cli) sources() []postgres.Source {
	out := make([]postgres.Source, 0, 1+len(c.cfg.Databases))
	out = append(out, postgres.Source{Name: postgres.HomeName, URL: c.cfg.DatabaseURL})
	for _, db := range c.cfg.Databases {
		out = append(out, postgres.Source{Name: db.Name, URL: db.URL})
	}
	return out
}

// build is the capsa that runs, for a backup's manifest: its version and, from the build info, the commit it was
// built from — with `-dirty` when the tree was not clean —, or neither when the binary carries none.
func build() postgres.Build {
	bi := readBuildInfo()
	b := postgres.Build{Version: bi.version, Commit: bi.commit}
	if bi.dirty {
		b.Commit += "-dirty"
	}
	return b
}
