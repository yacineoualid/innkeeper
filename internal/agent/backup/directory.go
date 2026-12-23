// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// A directory for backups is the administrator's to name, and root writes in
// it. So it must be root's all the way, or somebody else could lead root
// elsewhere, or read and change the backups.

// notHere are the folders of the system and of the projects, in which and in
// whose folders backups cannot go.
var notHere = []string{
	"/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib64", "/proc", "/run", "/sbin", "/sys", "/tmp", "/usr", "/var/cache", "/var/lib", "/var/run", "/var/tmp",
}

// marker is in every directory that was tried. Without it, the disk that the
// directory is on is probably not mounted.
const marker = ".innkeeper-backups"

const markerText = "Innkeeper keeps the backups of its projects here (docs/admin/backups.md).\n" +
	"Without this file it makes none: the disk may be another one, or not be mounted.\n"

// minFree is the room that must be left where backups go.
const minFree = 1 << 30

// openDirectory resolves a directory for backups, and checks that every folder
// on the way is root's own. Those that are missing are made.
func openDirectory(root, dir string) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return "", errors.New("the directory must be an absolute path, such as /var/backups/innkeeper")
	}
	at := filepath.Clean(root)
	parts := strings.Split(strings.TrimPrefix(dir, "/"), "/")
	for i, part := range parts {
		next := filepath.Join(at, part)
		fi, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(next, 0o755); err != nil { //nolint:gosec // what is in it has its own mode
				return "", err
			}
			if err := os.Chmod(next, 0o755); err != nil { //nolint:gosec // whatever the umask
				return "", err
			}
			fi, err = os.Lstat(next)
		}
		if err != nil {
			return "", err
		}
		shown := "/" + strings.Join(parts[:i+1], "/")
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a link: name the directory itself", shown)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s is not a directory", shown)
		}
		if uid, known := ownerOf(fi); known && uid != uint32(os.Geteuid()) || fi.Mode().Perm()&0o022 != 0 { //nolint:gosec // an ID
			return "", fmt.Errorf("%s can be changed by others than root: choose a directory that is root's, with all the folders above it", shown)
		}
		at = next
	}
	return at, nil
}

func ownerOf(fi fs.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// checkDirectory refuses the folders of the system and the projects.
func checkDirectory(dir string) error {
	if i := slices.IndexFunc(notHere, func(p string) bool { return dir == p || strings.HasPrefix(dir, p+"/") }); i >= 0 {
		return fmt.Errorf("backups cannot go in %s: choose a directory such as /var/backups/innkeeper, or one on another disk", notHere[i])
	}
	return nil
}

// tryDirectory makes a directory for backups if it is not there, and writes,
// reads and deletes a file in it. It reports whether the projects are on the
// same file system.
func tryDirectory(root, dir string) (sameDisk bool, err error) {
	if err := checkDirectory(dir); err != nil {
		return false, err
	}
	at, err := openDirectory(root, dir)
	if err != nil {
		return false, err
	}
	want := make([]byte, 64)
	_, _ = rand.Read(want) // never fails (crypto/rand)
	f, err := os.CreateTemp(at, ".innkeeper-try-*")
	if err != nil {
		return false, fmt.Errorf("a file cannot be written there: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(want)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return false, fmt.Errorf("a file cannot be written there: %w", err)
	}
	if got, err := os.ReadFile(f.Name()); err != nil || string(got) != string(want) {
		return false, errors.New("a file that was written there cannot be read back")
	}
	if err := os.Remove(f.Name()); err != nil {
		return false, fmt.Errorf("a file cannot be deleted there: %w", err)
	}
	if err := sysfile.Write(filepath.Join(at, marker), []byte(markerText), 0o644); err != nil {
		return false, err
	}
	var here, homes unix.Stat_t
	if err := errors.Join(unix.Stat(at, &here), unix.Stat(filepath.Join(root, "home"), &homes)); err != nil {
		return false, err
	}
	return here.Dev == homes.Dev, nil
}

// prepareDirectory makes a project's folder in a directory for backups, the
// service's own, and returns it.
func prepareDirectory(root, dir, repository string, uid, gid int, chown func(name string, uid, gid int) error) (string, error) {
	if err := checkDirectory(dir); err != nil {
		return "", err
	}
	if _, err := os.Lstat(filepath.Join(root, dir, marker)); err != nil {
		return "", fmt.Errorf("%s is not as it was when it was tried: if it is on a disk of its own, that is not mounted. Otherwise save the place again in Settings", dir)
	}
	at, err := openDirectory(root, filepath.Join(dir, filepath.Dir(folder(repository))))
	if err != nil {
		return "", err
	}
	if free, err := freeSpace(at); err != nil {
		return "", err
	} else if free < minFree {
		return "", fmt.Errorf("the disk of %s is nearly full: less than 1 GB is left", dir)
	}
	at = filepath.Join(at, repository)
	if err := os.Mkdir(at, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if fi, err := os.Lstat(at); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", at)
	}
	return at, chown(at, uid, gid)
}

// existingDirectory returns a project's folder in a directory that has one.
func existingDirectory(root, dir, repository string) (string, error) {
	if err := checkDirectory(dir); err != nil {
		return "", err
	}
	at := filepath.Join(root, dir, folder(repository))
	if fi, err := os.Lstat(at); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the backups are not in %s any longer: if it is on a disk of its own, that is not mounted", dir)
	}
	return at, nil
}
