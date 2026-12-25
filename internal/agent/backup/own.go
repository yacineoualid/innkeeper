// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/ownbackup"
)

// Own stands for Innkeeper itself where projects have their account's name. No
// account can have it.
const Own = ".innkeeper"

// ownUnit backs Innkeeper itself up, from the agent's package. It sees OwnDir
// and nothing else of the server, so it needs no right to read others' files.
const ownUnit = "innkeeper-backup-own.service"

// OwnDir has what goes into a backup of Innkeeper itself, while one is made.
const OwnDir = "own"

// settingsDir has the settings of Innkeeper's services.
const settingsDir = "/etc/innkeeper"

// CheckOwn checks what the agent was asked before any of it is used.
func CheckOwn(id, repository, password string, keep Keep, checkPart uint32) error {
	return check(id, repository, password, keep, checkPart)
}

// PrepareOwn writes what the service gets for a backup of Innkeeper itself,
// but for what is backed up: that is GatherOwn's.
func (h *Host) PrepareOwn(t Task, p Place, repository, password string) error {
	if err := checkID(t.ID); err != nil {
		return err
	}
	if fi, err := os.Lstat(filepath.Join(h.Root, ownbackup.HandoverDir, t.ID)); err != nil || !fi.IsDir() {
		return errors.New("the control plane has left nothing to back up on this server")
	}
	t.Account = Own
	return h.prepare(t, p, ownbackup.Folder(repository), password)
}

// GatherOwn copies what goes into the backup with an ID: what the control plane
// left for it, the settings, and the files that are the server's identity.
func (h *Host) GatherOwn(id string, identity []string) error {
	uid, gid, err := h.Owner()
	if err != nil {
		return err
	}
	top := h.dir(Own, OwnDir)
	if err := os.RemoveAll(top); err != nil {
		return err
	}
	for _, d := range []string{"", ownbackup.IdentityDir} {
		if err := h.ownFolder(filepath.Join(top, d), uid, gid); err != nil {
			return err
		}
	}
	for _, name := range ownbackup.Files {
		if err := h.copyOwn(filepath.Join(h.Root, ownbackup.HandoverDir, id, name), filepath.Join(top, name), uid, gid); err != nil {
			return err
		}
	}
	for _, name := range identity {
		if err := h.copyOwn(filepath.Join(h.Root, name), filepath.Join(top, ownbackup.IdentityDir, filepath.Base(name)), uid, gid); err != nil {
			return err
		}
	}
	from, to := filepath.Join(h.Root, settingsDir), filepath.Join(top, ownbackup.SettingsDir)
	return filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, name)
		if err != nil {
			return err
		}
		at := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return h.ownFolder(at, uid, gid)
		case d.Type() == fs.ModeSymlink: // such as to a certificate that another program renews
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			return os.Symlink(target, at) //nolint:gosec // from one folder of root's to another
		case d.Type().IsRegular():
			return h.copyOwn(name, at, uid, gid)
		}
		return nil
	})
}

func (h *Host) ownFolder(name string, uid, gid int) error {
	if err := os.MkdirAll(name, 0o700); err != nil {
		return err
	}
	return h.Chown(name, uid, gid)
}

// copyOwn copies a file for the service to read. The folder that it is from may
// be another user's, so it is no link's target, nor a FIFO.
func (h *Host) copyOwn(from, to string, uid, gid int) error {
	fd, err := unix.Open(from, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("read %s: %w", from, err)
	}
	src := os.NewFile(uintptr(fd), from)
	defer func() { _ = src.Close() }()
	if fi, err := src.Stat(); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", from)
	}
	dst, err := h.NewFile(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close(), h.Chown(to, uid, gid))
}
