// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// beneath is how the names in a project's home are resolved: no link at
// all, and nothing outside the folder it starts from. The project owns
// every folder on the way and may swap any of them at any time.
const beneath = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV

var errLink = errors.New("it is a link, which a container cannot have as a folder: put the files themselves there")

// mountFolder mounts a file or folder of an app's own folder,
// ~/containers/<app>, at target, which only root can change. Podman gets
// target: given a path in the home, it would follow a link there to
// anywhere that the account can read, such as another container's storage.
// What is mounted is what was opened, whatever the project puts in its place
// later. A folder that is missing is made, as Docker does.
func mountFolder(root, acct string, uid uint32, app, folder, target string) error {
	home, err := openat2(unix.AT_FDCWD, filepath.Join(root, account.Home(acct)), unix.O_PATH|unix.O_DIRECTORY,
		unix.RESOLVE_NO_SYMLINKS|unix.RESOLVE_NO_MAGICLINKS)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(home) }()
	fd := home
	parts := append([]string{"containers", app}, strings.Split(folder, "/")...)
	for i, part := range parts {
		if part == "" {
			continue // the app's folder itself
		}
		next, err := openPart(fd, part, uid, i == len(parts)-1)
		if fd != home {
			_ = unix.Close(fd)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", part, err)
		}
		fd = next
	}
	defer func() {
		if fd != home {
			_ = unix.Close(fd)
		}
	}()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	// A mount needs a target of the same kind.
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		err = os.Mkdir(target, 0o700)
	case unix.S_IFREG:
		err = os.WriteFile(target, nil, 0o600)
	case unix.S_IFLNK:
		err = errLink
	default:
		err = errors.New("it is neither a file nor a folder")
	}
	if err != nil {
		return err
	}
	source := "/proc/self/fd/" + strconv.Itoa(fd)
	if err := unix.Mount(source, target, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("mount it: %w", err)
	}
	// Nothing in it gives rights, and it is not shared further.
	if err := unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		_ = unix.Unmount(target, unix.MNT_DETACH)
		return fmt.Errorf("mount it: %w", err)
	}
	return nil
}

// openPart opens one name in a folder, and makes it as a folder of the
// account's if it is missing. All but the last must be folders.
func openPart(dir int, name string, uid uint32, last bool) (int, error) {
	flags := uint64(unix.O_PATH | unix.O_NOFOLLOW)
	if !last {
		flags |= unix.O_DIRECTORY
	}
	fd, err := openat2(dir, name, flags, beneath)
	if !errors.Is(err, unix.ENOENT) {
		return fd, err
	}
	if err := unix.Mkdirat(dir, name, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, err
	}
	fd, err = openat2(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, beneath)
	if err != nil {
		return -1, err
	}
	// Only a folder that is root's was made here, just now.
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err == nil && st.Uid == 0 && os.Geteuid() == 0 {
		err = errors.Join(unix.Fchown(fd, int(uid), int(uid)), unix.Fchmod(fd, 0o755))
		if err != nil {
			_ = unix.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

// openat2 opens a name with O_CLOEXEC. The kernel answers EAGAIN when a
// rename elsewhere races with the lookup, which is then tried again.
func openat2(dir int, name string, flags, resolve uint64) (int, error) {
	how := &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Resolve: resolve}
	for i := 0; ; i++ {
		fd, err := unix.Openat2(dir, name, how)
		if (errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR)) && i < 16 {
			continue
		}
		if errors.Is(err, unix.ELOOP) {
			return -1, errLink
		}
		return fd, err
	}
}
