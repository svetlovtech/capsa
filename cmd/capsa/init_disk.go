package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The three answers about the disk a directory stands on.
const (
	diskYes     = "yes"
	diskNo      = "no"
	diskUnknown = "unknown"

	// initLuksPrefix is how dm-crypt names a LUKS volume.
	initLuksPrefix = "CRYPT-LUKS"
)

// The mount table, and where a block device's dm volume and the devices under
// it are read; a test points both at its own.
var (
	initMountTable = "/proc/self/mountinfo"
	initBlockDir   = "/sys/dev/block"
)

// plainFilesystems are mounted without encryption of their own.
var plainFilesystems = []string{"ext2", "ext3", "ext4", "xfs", "btrfs", "tmpfs", "f2fs", "vfat", "exfat", "ntfs", "ntfs3"}

// encryptedFilesystems are encrypted by what they are.
var encryptedFilesystems = []string{"fuse.gocryptfs", "ecryptfs"}

// dataDirOf answers the directory --data-dir names as the env file holds it:
// absolute, its links followed. It must exist and be the operator's.
func dataDirOf(dir string) (string, error) {
	return dataDirFor(dir, os.Getuid())
}

func dataDirFor(dir string, uid int) (string, error) {
	if dir == "" {
		return "", errors.New("--data-dir names no directory")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("--data-dir must be a directory that exists: %q does not", dir)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("--data-dir must be a directory: %q is not one", dir)
	}
	if !ownedBy(info, uid) {
		return "", fmt.Errorf("--data-dir must be the operator's directory: %q belongs to another user (this one is uid %d)", dir, uid)
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("--data-dir: %w", err)
	}
	return abs, nil
}

// diskEncryption answers whether the directory stands on an encrypted
// filesystem: yes, no or unknown — unknown whenever the table does not say.
func diskEncryption(mountTable, blockDir, dir string) string {
	raw, err := os.ReadFile(mountTable)
	if err != nil {
		return diskUnknown
	}
	return encryptionOf(string(raw), blockDir, dir)
}

// mountEntry is one line of a mount table, as Linux writes it (mountinfo(5)).
type mountEntry struct {
	target, device, fstype, options string
}

// encryptionOf is diskEncryption over a mount table as text: the mount that
// holds the directory decides.
func encryptionOf(table, blockDir, dir string) string {
	mounts := mountsOf(table)
	i := slices.IndexFunc(mounts, func(m mountEntry) bool { return holds(m.target, dir) })
	if i < 0 {
		return diskUnknown
	}
	mount := mounts[i]
	if slices.Contains(encryptedFilesystems, mount.fstype) || encryptionOption(mount.fstype, mount.options) {
		return diskYes
	}
	if slices.Contains(plainFilesystems, mount.fstype) {
		return plainAnswer(blockDir, mount)
	}
	return diskUnknown
}

// mountsOf answers the table's mounts, the one that holds the most first.
func mountsOf(table string) []mountEntry {
	var out []mountEntry
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		sep := slices.Index(f[5:], "-")
		if sep < 0 || len(f) < 5+sep+3 {
			continue
		}
		m := mountEntry{target: unescapeMount(f[4]), device: f[2], fstype: f[5+sep+1]}
		if len(f) > 5+sep+3 {
			m.options = f[5+sep+3]
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b mountEntry) int { return len(b.target) - len(a.target) })
	return out
}

// holds: the directory is under the mount point.
func holds(mountPoint, dir string) bool {
	return mountPoint == "/" || dir == mountPoint || strings.HasPrefix(dir, mountPoint+"/")
}

// unescapeMount is a mount point as the table writes it: read in one pass,
// left to right — an escape is three octal digits after a backslash, replaced
// by its character, and what a pass writes it never reads again.
func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// encryptionOption: an encrypted ZFS dataset or a bcachefs volume says so in
// its options; one that says nothing is not decided here.
func encryptionOption(fstype, options string) bool {
	if fstype != "zfs" && fstype != "bcachefs" {
		return false
	}
	for opt := range strings.SplitSeq(options, ",") {
		name, value, _ := strings.Cut(opt, "=")
		if !strings.HasPrefix(name, "encrypt") || value == "" || slices.Contains([]string{"off", "no", "false", "none", "0"}, strings.ToLower(value)) {
			continue
		}
		return true
	}
	return false
}

// plainAnswer: a filesystem without encryption of its own is plain unless a
// LUKS volume is under its device; a device the host does not show is unknown.
func plainAnswer(blockDir string, mount mountEntry) string {
	major, _, _ := strings.Cut(mount.device, ":")
	if mount.fstype == "tmpfs" || major == "0" {
		return diskNo
	}
	if luksUnder(blockDir, mount.device, map[string]bool{}) {
		return diskYes
	}
	if _, err := os.Stat(filepath.Join(blockDir, mount.device)); err != nil {
		return diskUnknown
	}
	return diskNo
}

// luksUnder reports a LUKS volume among the devices a mount's device is
// built on: a volume of LVM stands on one.
func luksUnder(blockDir, device string, seen map[string]bool) bool {
	if seen[device] {
		return false
	}
	seen[device] = true
	base := filepath.Join(blockDir, device)
	uuid, err := sysFile(blockDir, device, "dm", "uuid")
	if err == nil && strings.HasPrefix(string(uuid), initLuksPrefix) {
		return true
	}
	slaves, err := os.ReadDir(filepath.Join(base, "slaves"))
	if err != nil {
		return false
	}
	for _, s := range slaves {
		dev, err := sysFile(blockDir, device, "slaves", s.Name(), "dev")
		if err == nil && luksUnder(blockDir, strings.TrimSpace(string(dev)), seen) {
			return true
		}
	}
	return false
}

// sysFile reads one file under the block directory. A part is a device's
// numbers or a directory entry's name: one with a path separator, or none, is
// refused before it reaches a path.
func sysFile(blockDir string, parts ...string) ([]byte, error) {
	if slices.ContainsFunc(parts, func(p string) bool { return p == "" || strings.ContainsAny(p, `/\`) }) {
		return nil, errors.New("not a name under the block directory")
	}
	data, err := os.ReadFile(filepath.Join(append([]string{blockDir}, parts...)...)) // #nosec G703 -- every part is checked against a path separator
	if err != nil {
		return nil, fmt.Errorf("read under %s: %w", blockDir, err)
	}
	return data, nil
}
