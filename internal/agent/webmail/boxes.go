// SPDX-License-Identifier: AGPL-3.0-only

package webmail

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// A mailbox's settings and contacts are an SQLite file, which a backup has to have whole.
// SQLite keeps others from writing to a file with locks on some of its bytes far behind
// its end (https://www.sqlite.org/lockingv3.html). Whoever holds a shared one reads what
// belongs together, as long as the file is not one with a write-ahead log: see
// rcube_db_innkeeper.php.
const (
	lockPending  = 0x40000000
	lockReserved = lockPending + 1
	lockShared   = lockPending + 2
	lockSize     = 510
	// lockWait is for how long somebody may write.
	lockWait = 5 * time.Second
	// maxBox bounds such a file. A few hundred contacts take less than one MiB.
	maxBox = 200 << 20
)

var errBusy = errors.New("somebody writes to it all the time")

func (i *Installer) boxes(acct string) (*os.Root, error) {
	if err := account.CheckName(acct); err != nil {
		return nil, err
	}
	return os.OpenRoot(i.Path(DataDir + "/" + acct + "/boxes"))
}

// Save writes a mailbox's settings and contacts for a backup. There is an fs.ErrNotExist
// for one that nobody opened in webmail yet.
func (i *Installer) Save(acct, id string, to io.Writer) error {
	root, err := i.boxes(acct)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := id + ".sqlite"
	if !boxFile.MatchString(name) {
		return fmt.Errorf("%q is no mailbox", id)
	}
	// Its user's, who might put anything there.
	if fi, err := root.Lstat(name); err != nil {
		return err
	} else if !fi.Mode().IsRegular() || fi.Size() > maxBox {
		return errors.New("the mailbox's settings are not a file that can be kept")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // which ends the locks
	if err := share(f); err != nil {
		return err
	}
	// One that was cut short while it was written is mended by whoever opens it next.
	if fi, err := root.Lstat(name + "-journal"); err == nil && fi.Size() > 0 {
		if free, err := isFree(f, lockReserved, 1); err != nil {
			return err
		} else if free {
			return errors.New("the mailbox's settings were not written to their end")
		}
	}
	_, err = io.Copy(to, io.LimitReader(f, maxBox))
	return err
}

// share takes the lock that keeps others from changing the file.
func share(f *os.File) error {
	for end := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		err := lock(f, unix.F_RDLCK, lockPending, 1)
		if err == nil {
			err = lock(f, unix.F_RDLCK, lockShared, lockSize)
			if free := lock(f, unix.F_UNLCK, lockPending, 1); err == nil {
				return free
			}
		}
		if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EACCES) {
			return err
		}
		if time.Now().After(end) {
			return errBusy
		}
	}
}

func lock(f *os.File, kind int16, at, size int64) error {
	return unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: kind, Whence: io.SeekStart, Start: at, Len: size})
}

func isFree(f *os.File, at, size int64) (bool, error) {
	l := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: at, Len: size}
	err := unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &l)
	return l.Type == unix.F_UNLCK, err
}

// Restore gives a mailbox its settings and contacts back, unless it has some.
func (i *Installer) Restore(acct string, uid uint32, id string, from io.Reader) error {
	// A project that was just made has no webmail yet.
	owner, err := i.folders(acct, uid)
	if err != nil {
		return err
	}
	root, err := i.boxes(acct)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := id + ".sqlite"
	if !boxFile.MatchString(name) {
		return fmt.Errorf("%q is no mailbox", id)
	}
	if _, err := root.Lstat(name); err == nil {
		return nil // what is there now is newer
	}
	made := ".restore-" + id
	_ = root.Remove(made)
	f, err := root.OpenFile(made, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(from, maxBox))
	if err == nil && os.Geteuid() == 0 {
		err = f.Chown(owner, owner)
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = root.Link(made, name) // not in the place of one that came meanwhile
		if errors.Is(err, fs.ErrExist) {
			err = nil
		}
	}
	return errors.Join(err, root.Remove(made))
}
