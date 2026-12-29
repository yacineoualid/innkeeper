// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

const (
	// gone begins the names of folders of mailboxes that were removed. When is in
	// the name.
	gone = ".gone-"
	// goneFor is for how long they stay, for the case that it was a mistake.
	goneFor = 7 * 24 * time.Hour
)

// folders makes the projects' folders, and puts away those of mailboxes that are
// not there any more.
func (s *Server) folders(ctx context.Context, want Settings) error {
	// The folder for the sockets: ik-mail makes them, and Postfix's group finds them.
	if err := s.folder(ctx, maild.Dir, 0o750|fs.ModeSetgid, ownUser+":postfix"); err != nil {
		return err
	}
	if err := s.folder(ctx, filepath.Dir(maild.File), 0o750, "root:"+ownUser); err != nil {
		return err
	}
	if err := s.folder(ctx, accountsDir, 0o750, "root:dovecot"); err != nil {
		return err
	}
	if err := s.folder(ctx, tlsDir, 0o700, ""); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(StoreDir), StoreDir} {
		if err := s.folder(ctx, dir, 0o711, ""); err != nil {
			return err
		}
	}
	if err := s.label(ctx); err != nil {
		return err
	}
	boxes := map[string]map[string]bool{}
	for _, d := range want.Domains {
		if boxes[d.Account] == nil {
			boxes[d.Account] = map[string]bool{}
			id, err := post.UserID(d.UID)
			if err != nil {
				return err
			}
			owner := strconv.Itoa(int(id))
			if err := s.folder(ctx, Folder(d.Account), 0o700, owner+":"+owner); err != nil {
				return err
			}
		}
		for _, b := range d.Boxes {
			boxes[d.Account][b.ID] = true
		}
	}
	return s.putAway(boxes)
}

// folder makes a folder with a mode and an owner, or puts them right.
func (s *Server) folder(ctx context.Context, dir string, mode fs.FileMode, owner string) error {
	p := s.path(dir)
	if err := sysfile.MkdirAll(filepath.Dir(p)); err != nil {
		return err
	}
	if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if owner != "" {
		// First whose it is, as that takes the special bits away.
		if err := s.chown(ctx, owner, dir); err != nil {
			return err
		}
	}
	return os.Chmod(p, mode)
}

// label has SELinux know the store as one of mail, which Dovecot may use.
func (s *Server) label(ctx context.Context) error {
	if s.labelled || !s.exists("/sys/fs/selinux/enforce") {
		return nil
	}
	err := s.Run.Run(ctx, nil, "semanage", "fcontext", "-a", "-t", "dovecot_spool_t", strings.ReplaceAll(StoreDir, ".", `\.`)+"(/.*)?")
	if err != nil && !strings.Contains(err.Error(), "already") {
		return err
	}
	if err := s.Run.Run(ctx, nil, "restorecon", "-R", StoreDir); err != nil {
		return err
	}
	s.labelled = true
	return nil
}

// putAway renames the folders of mailboxes that nobody has. Dovecot does not find
// them any more, and Purge deletes them later.
func (s *Server) putAway(boxes map[string]map[string]bool) error {
	for project, live := range boxes {
		dir := s.path(Folder(project))
		list, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range list {
			if live[e.Name()] || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			to := gone + strconv.FormatInt(s.now().Unix(), 10) + "-" + e.Name()
			if err := os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, to)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Empty puts away the mail of a project that has no domain with mail any more.
func (s *Server) Empty(project string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.putAway(map[string]map[string]bool{project: {}})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Purge deletes the mail of mailboxes that were removed a while ago.
func (s *Server) Purge() error {
	list, err := filepath.Glob(filepath.Join(s.path(StoreDir), "*", gone+"*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, dir := range list {
		at, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(dir), gone), "-")
		when, err := strconv.ParseInt(at, 10, 64)
		if err != nil || s.now().Sub(time.Unix(when, 0)) < goneFor {
			continue
		}
		errs = append(errs, os.RemoveAll(dir))
	}
	return errors.Join(errs...)
}

// Forget deletes all mail of a project that was removed. What it had is in its
// backups.
func (s *Server) Forget(project string) error {
	if project == "" || strings.ContainsAny(project, "/\x00") || strings.HasPrefix(project, ".") {
		return errors.New("this is no project's user")
	}
	return os.RemoveAll(s.path(Folder(project)))
}

// Use is how much mail a mailbox has.
type Use struct {
	Bytes    uint64
	Messages uint32
}

// Count returns how much mail a mailbox has. Dovecot writes a message's size into
// the name of its file, so that no file has to be looked at.
func (s *Server) Count(project, box string) (Use, error) {
	return s.count(project, box, time.Time{})
}

// CountSince returns how many messages were put into a mailbox since then. The name of a
// message's file begins with the time of that.
func (s *Server) CountSince(project, box string, since time.Time) (uint64, error) {
	u, err := s.count(project, box, since)
	return uint64(u.Messages), err
}

func (s *Server) count(project, box string, since time.Time) (Use, error) {
	var u Use
	root := s.path(folder(project, box) + "/Maildir")
	folders, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil // nobody wrote yet
	}
	if err != nil {
		return u, err
	}
	count := func(dir string) error {
		for _, part := range []string{"cur", "new"} {
			f, err := os.Open(filepath.Join(dir, part)) //nolint:gosec // below the store
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			names, err := f.Readdirnames(-1)
			_ = f.Close()
			if err != nil {
				return err
			}
			for _, n := range names {
				if !since.IsZero() && !putSince(n, since) {
					continue
				}
				size, ok := sizeOf(n)
				if !ok {
					// One that another program put there.
					var st syscall.Stat_t
					if syscall.Lstat(filepath.Join(dir, part, n), &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
						continue
					}
					size = uint64(max(st.Size, 0)) //nolint:gosec // not negative
				}
				u.Bytes += size
				u.Messages++
			}
		}
		return nil
	}
	if err := count(root); err != nil {
		return u, err
	}
	for _, f := range folders {
		// Folders are beside the first one, each with a dot before its name.
		if f.IsDir() && strings.HasPrefix(f.Name(), ".") {
			if err := count(filepath.Join(root, f.Name())); err != nil {
				return u, err
			}
		}
	}
	return u, nil
}

// putSince reads from a message's file name when it was put there.
func putSince(name string, since time.Time) bool {
	at, _, _ := strings.Cut(name, ".")
	n, err := strconv.ParseInt(at, 10, 64)
	return err == nil && n > since.Unix()
}

// sizeOf reads a message's size from its file's name, such as
// 1766620800.M1P2.host1,S=5120,W=5230:2,S.
func sizeOf(name string) (uint64, bool) {
	name, _, _ = strings.Cut(name, ":")
	for part := range strings.SplitSeq(name, ",") {
		if v, ok := strings.CutPrefix(part, "S="); ok {
			n, err := strconv.ParseUint(v, 10, 63)
			return n, err == nil
		}
	}
	return 0, false
}
