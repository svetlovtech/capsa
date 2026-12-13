package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fedDisk is a mount table and a block directory of the test's own, in place
// of the host's: files is what each path under the block directory holds.
func fedDisk(t *testing.T, table string, files map[string]string) (mountTable, blockDir string) {
	t.Helper()
	dir := t.TempDir()
	mountTable, blockDir = filepath.Join(dir, "mountinfo"), filepath.Join(dir, "block")
	require.NoError(t, os.WriteFile(mountTable, []byte(table), 0o600))
	for name, text := range files {
		path := filepath.Join(blockDir, name)
		makeBlockDir(t, filepath.Dir(path))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	prevTable, prevBlock := initMountTable, initBlockDir
	initMountTable, initBlockDir = mountTable, blockDir
	t.Cleanup(func() { initMountTable, initBlockDir = prevTable, prevBlock })
	return mountTable, blockDir
}

// makeBlockDir makes a directory of the block directory's tree. /sys/block names a
// device's directory major:minor, a name NTFS refuses: where it cannot stand, the
// test skips and says why — the mount table is Linux's, and nothing is red there.
func makeBlockDir(t *testing.T, path string) {
	t.Helper()
	err := os.MkdirAll(path, 0o700)
	if err != nil {
		t.Skipf("the block directory's %s cannot be made on this filesystem: %v", filepath.Base(path), err)
	}
}

// fedRootEncrypted: the root as a mount of gocryptfs, so every directory under it says yes.
const fedRootEncrypted = "40 30 0:53 / / rw,nosuid,nodev - fuse.gocryptfs gocryptfs /enc/raw rw\n"

// The answer about a directory comes from the mount that holds it and from
// the devices under that mount: yes, no or unknown, and unknown whenever the
// table does not say.
func TestDiskEncryptionIsReadFromTheMountTable(t *testing.T) {
	// A pseudo filesystem's source is its own name: the line writes it twice.
	const luks, tmpfs, overlay = "CRYPT-LUKS2-5f8a-uuid", "tmpfs", "overlay"
	cases := []struct {
		name  string
		dir   string
		want  string
		table string
		files map[string]string
	}{
		{"plain ext4 on a partition", "/srv/data", diskNo,
			"30 2 8:1 / / rw,relatime - ext4 /dev/sda1 rw\n", map[string]string{"8:1/dev": "8:1\n"}},
		{"xfs on a LUKS volume", "/", diskYes,
			"30 2 253:0 / / rw - xfs /dev/mapper/cryptroot rw\n", map[string]string{"253:0/dm/uuid": luks}},
		{"btrfs on a volume of LVM that stands on LUKS", "/home", diskYes,
			"31 30 253:2 / /home rw - btrfs /dev/mapper/vg-home rw\n",
			map[string]string{"253:2/dm/uuid": "LVM-abc", "253:2/slaves/sda3_crypt/dev": "253:0\n", "253:0/dm/uuid": luks}},
		{"gocryptfs", "/srv/enc/notes", diskYes,
			"40 30 0:53 / /srv/enc rw,nosuid,nodev - fuse.gocryptfs gocryptfs /srv/enc.raw rw\n", nil},
		{"ecryptfs", "/home/u", diskYes, "41 30 0:54 / /home/u rw - ecryptfs /home/.ecryptfs/u/.Private rw\n", nil},
		{"tmpfs", "/run/capsa", diskNo, "42 30 0:37 / /run/capsa rw - tmpfs " + tmpfs + " rw\n", nil},
		{"an overlay", "/srv/data", diskUnknown, "43 30 0:55 / / rw - overlay " + overlay + " rw,lowerdir=/a\n", nil},
		{"a network filesystem", "/mnt/ nas", diskUnknown, "44 30 0:65 / /mnt/\\040nas rw - nfs nas:/export rw\n", nil},
		{"an encrypted ZFS dataset", "/tank/data", diskYes,
			"45 30 0:60 / /tank/data rw - zfs tank/data rw,encrypt=aes-256-gcm,xattr\n", nil},
		{"a ZFS dataset the table says nothing of", "/tank/data", diskUnknown,
			"45 30 0:60 / /tank/data rw - zfs tank/data rw,xattr,noacl\n", nil},
		{"a bcachefs volume that says it is encrypted", "/srv/data", diskYes,
			"46 30 0:61 / /srv/data rw - bcachefs /dev/sda2 rw,encrypted=yes\n", nil},
		{"a bcachefs volume that says it is not", "/srv/data", diskUnknown,
			"46 30 0:61 / /srv/data rw - bcachefs /dev/sda2 rw,encrypted=off\n", nil},
		{"a plain filesystem whose device the host does not show", "/srv/data", diskUnknown,
			"47 30 8:9 / /srv/data rw - ext4 /dev/vda1 rw\n", nil},
		{"a bind of a subdirectory of a LUKS-backed disk", "/srv/data", diskYes,
			"48 30 253:0 /srv /srv/data rw - ext4 /dev/mapper/cryptroot rw\n", map[string]string{"253:0/dm/uuid": luks}},
		{"a bind whose origin stands on a plain disk", "/srv/data", diskNo,
			"48 30 8:1 /srv /srv/data rw - ext4 /dev/sda1 rw\n", map[string]string{"8:1/dev": "8:1\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mountTable, blockDir := fedDisk(t, tc.table, tc.files)
			assert.Equal(t, tc.want, encryptionOf(tc.table, blockDir, tc.dir), "the table as text")
			assert.Equal(t, tc.want, diskEncryption(mountTable, blockDir, tc.dir), "the table as a file")
		})
	}
}

// The mount that holds the directory is the longest one, and a mount point with a space is read as written.
func TestDiskEncryptionTakesTheMountThatHoldsTheDirectory(t *testing.T) {
	_, block := fedDisk(t, "", nil)
	makeBlockDir(t, filepath.Join(block, "8:1"))
	root := "30 2 8:1 / / rw - ext4 /dev/sda1 rw\n"
	enc := "40 30 0:53 / /srv/my\\040data rw - fuse.gocryptfs gocryptfs /enc rw\n"
	table := root + enc
	assert.Equal(t, diskYes, encryptionOf(table, block, "/srv/my data/notes/a.md"))
	assert.Equal(t, diskYes, encryptionOf(table, block, "/srv/my data"), "the mount point itself")
	assert.Equal(t, diskNo, encryptionOf(table, block, "/srv/my"), "a longer name is not under the mount")
	assert.Equal(t, diskNo, encryptionOf(table, block, "/srv/other"), "held by the root mount")
	assert.Equal(t, diskUnknown, encryptionOf(enc, block, "/srv/other"), "no mount in the table holds it")
}

// A table that cannot be read, or whose lines are not mountinfo's, answers unknown.
func TestDiskEncryptionUnknownWhenTheTableDoesNotSay(t *testing.T) {
	_, block := fedDisk(t, "", nil)
	assert.Equal(t, diskUnknown, diskEncryption(filepath.Join(t.TempDir(), "nowhere"), block, "/srv"))
	assert.Equal(t, diskUnknown, encryptionOf("not a mount table\n30 2 8:1\n", block, "/srv"))
	assert.Equal(t, diskNo, encryptionOf("30 2 0:45 / / rw - ext4 /dev/root rw\n", block, "/"), "a filesystem with no device to look up is plain")
}

// --data-dir names a directory that exists and is the operator's; a link is followed.
func TestDataDirIsTheOperators(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	require.NoError(t, os.Mkdir(data, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), nil, 0o600))
	uid := os.Getuid()

	got, err := dataDirFor(data, uid)
	require.NoError(t, err)
	assert.Equal(t, resolved(t, data), got)
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(data, link))
	got, err = dataDirFor(link, uid)
	require.NoError(t, err)
	assert.Equal(t, resolved(t, data), got, "the link's target is what the env file holds")

	_, err = dataDirFor(filepath.Join(dir, "nowhere"), uid)
	assert.ErrorContains(t, err, "--data-dir must be a directory that exists")
	_, err = dataDirFor(filepath.Join(dir, "file"), uid)
	assert.ErrorContains(t, err, "is not one")
	_, err = dataDirFor("", uid)
	assert.ErrorContains(t, err, "--data-dir names no directory")
	if uid > 0 {
		// Another user's: compared with an id that is not the operator's.
		_, err = dataDirFor(data, uid+1)
		assert.ErrorContains(t, err, "--data-dir must be the operator's directory: ")
		assert.ErrorContains(t, err, "uid "+strconv.Itoa(uid+1))
	}
}

// unescapeMount is a mount point as the table writes it, and the table's four
// escapes stand for a space, a tab, a newline and a backslash. The walk
// repeats the table so that the replaced text is never read again is seen to
// hold on every order the run takes.
func TestUnescapeMountReadsOnePassLeftToRight(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"a space", `/mnt/my\040data`, "/mnt/my data"},
		{"a tab", `/mnt/my\011data`, "/mnt/my\tdata"},
		{"a newline", `/mnt/my\012data`, "/mnt/my\ndata"},
		{"a backslash", `/mnt/my\134data`, `/mnt/my\data`},
		{"a backslash followed by 040 as text", `/mnt/my\134040data`, `/mnt/my\040data`},
		{"a backslash followed by 011 as text", `/mnt/my\134011data`, `/mnt/my\011data`},
		{"a backslash followed by 012 as text", `/mnt/my\134012data`, `/mnt/my\012data`},
		{"two escapes beside each other", `/mnt/my\040\134data`, `/mnt/my \data`},
		{"two backslash escapes beside each other", `/mnt/my\134\134data`, `/mnt/my\\data`},
		{"a backslash cut by the end of the text", `/mnt/data\`, `/mnt/data\`},
		{"an escape cut by the end of the text", `/mnt/data\04`, `/mnt/data\04`},
		{"a text with no escape", "/mnt/data", "/mnt/data"},
	}
	for walk := 1; walk <= 100; walk++ {
		for _, tc := range cases {
			require.Equal(t, tc.want, unescapeMount(tc.in), "walk %d, %s", walk, tc.name)
		}
	}
}

// resolved is a path as the OS names it once every link is followed: the directory a test is given may stand
// under a link (the temporary directory of macOS is one), and the env file holds the target.
func resolved(t *testing.T, path string) string {
	t.Helper()
	target, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	return target
}
