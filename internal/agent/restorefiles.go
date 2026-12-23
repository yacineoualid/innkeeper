// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// The files of a restore (ADR-0028, decision 7). The agent makes hidden folders
// and has things take their places, as root, in a home that belongs to the
// project. So it works on open folders and follows no link, and what it makes
// is the project's. It writes no file: a program that runs as the project, in
// its cage, unpacks them.

// gather is the hidden folder in which a part of a restore is gathered: next to
// what it takes the place of, so on the same file system; or in the home, for
// all that goes into a new folder.
func (j *restoreJob) gather(n int) string {
	id, _, _ := strings.Cut(j.st.ID, "-")
	if !j.st.InPlace {
		return backup.RestoreFolder + id
	}
	return fmt.Sprintf("%s%s-%d", backup.RestoreFolder, id, n)
}

func (j *restoreJob) home() string { return filepath.Join(j.sites.root, account.Home(j.acct)) }

// openFolder opens a folder in an open one, and closes that.
func openFolder(dir int, name string) (int, error) {
	fd, err := unix.Openat(dir, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	_ = unix.Close(dir)
	if err != nil {
		return -1, fmt.Errorf("open %s (it must be a folder, not a link): %w", name, err)
	}
	return fd, nil
}

func (j *restoreJob) openHome() (int, error) {
	fd, err := unix.Open(j.home(), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return -1, fmt.Errorf("open the home: %w", err)
	}
	return fd, nil
}

// makeFolder makes a folder in an open one, or takes the one that is there, and
// opens it. As the project's own would, it gets the group of the folder that it
// is in if that has the set-group-ID bit, as a site's document root does.
func (j *restoreJob) makeFolder(dir int, name string, mode uint32) (int, error) {
	var st unix.Stat_t
	if err := unix.Fstat(dir, &st); err != nil {
		return -1, err
	}
	gid := j.uid
	if st.Mode&unix.S_ISGID != 0 && st.Gid == j.web {
		gid, mode = j.web, mode|unix.S_ISGID
	}
	return j.sites.ensureDir(dir, name, mode, int(j.uid), int(gid))
}

// enter opens the folder at a path from an open one, and closes that. Folders
// that are missing are made.
func (j *restoreJob) enter(dir int, name string) (int, error) {
	if name == "." || name == "" {
		return dir, nil
	}
	for part := range strings.SplitSeq(name, "/") {
		var st unix.Stat_t
		if err := unix.Fstatat(dir, part, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
			fd, err := j.makeFolder(dir, part, 0o755)
			_ = unix.Close(dir)
			if err != nil {
				return -1, err
			}
			dir = fd
			continue
		}
		fd, err := openFolder(dir, part)
		if err != nil {
			return -1, err
		}
		dir = fd
	}
	return dir, nil
}

// webFolder is a folder that the web servers may enter, in one that does not
// hand down their group: such as sites/, sites/<name>/ and its document root.
type webFolder struct {
	path string // from the folder that is put back; "." for itself
	mode uint32
}

// maxWebFolders is more than any project has.
const maxWebFolders = 1000

// found is what a backup has at a path.
type found struct {
	backup.Node
	size uint64
	web  []webFolder
	// skip are names in the folder that are not put back.
	skip []string
}

func (j *restoreJob) look(ctx context.Context, name string) (found, error) {
	var out found
	top := path.Join(backup.InFiles, name)
	handsDown := map[string]bool{}
	err := j.reader.List(ctx, top, true, func(n backup.Node) error {
		if n.Path == top {
			out.Node = n
		}
		out.size += n.Size
		switch n.Type {
		case backup.TypeFile, backup.TypeLink:
		case backup.TypeFolder:
			handsDown[n.Path] = n.GID == j.webBefore && n.Mode&fs.ModeSetgid != 0
			if n.GID != j.webBefore || handsDown[path.Dir(n.Path)] {
				return nil
			}
			rel, err := filepath.Rel(top, n.Path)
			if err != nil || len(out.web) == maxWebFolders {
				return errors.New("the backup has too many folders of the web servers'")
			}
			mode := uint32(n.Mode.Perm()) | 0o700
			if handsDown[n.Path] {
				mode |= unix.S_ISGID
			}
			out.web = append(out.web, webFolder{rel, mode})
		default:
			if path.Dir(n.Path) == top {
				out.skip = append(out.skip, path.Base(n.Path))
			}
		}
		return nil
	})
	switch {
	case err != nil:
		return out, err
	case out.Path == "":
		return out, errors.New("it is not in the backup")
	case out.Type != backup.TypeFile && out.Type != backup.TypeFolder:
		return out, errors.New("a link is put back only with the folder that it is in")
	}
	free, err := j.host.FreeSpace(j.home())
	if err != nil {
		return out, err
	}
	if out.size+backup.MinFree > free {
		return out, fmt.Errorf("there is not enough room for it on the server's disk: it takes %d MB", out.size>>20)
	}
	return out, nil
}

// fetchFile gathers a file or a folder from the backup, and returns its inode.
func (j *restoreJob) fetchFile(ctx context.Context, n int, name string) (uint64, error) {
	f, err := j.look(ctx, name)
	if err != nil {
		return 0, err
	}
	dir, base := path.Split(name)
	dir = path.Clean(dir)
	at, err := j.openHome()
	if err != nil {
		return 0, err
	}
	defer func() { _ = unix.Close(at) }()
	step := func(fd int, err error) error {
		if err == nil {
			_ = unix.Close(at)
			at = fd
		}
		return err
	}
	enter := func(name string) error { // enter closes at in any case
		fd, err := j.enter(dupFD(at), name)
		return step(fd, err)
	}
	// Nobody but the project sees it until it is whole: not the web servers
	// either, if it is in a site.
	gather := j.gather(n)
	where := path.Join(gather, dir)
	if j.st.InPlace {
		where = path.Join(dir, gather)
		if err := enter(dir); err != nil {
			return 0, err
		}
	}
	if err := step(j.makeFolder(at, gather, 0o700)); err != nil {
		return 0, err
	}
	if !j.st.InPlace {
		if err := enter(dir); err != nil {
			return 0, err
		}
	}
	into := path.Join(account.Home(j.acct), where)
	if f.Type == backup.TypeFile {
		if err := j.unpackFile(ctx, f, base, into); err != nil {
			return 0, err
		}
	} else if err := j.unpackFolder(ctx, f, at, base, into); err != nil {
		return 0, err
	}
	if base == "" {
		base = "."
	}
	var st unix.Stat_t
	if err := unix.Fstatat(at, base, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return 0, fmt.Errorf("look at what was unpacked: %w", err)
	}
	if kind := st.Mode & unix.S_IFMT; kind != unix.S_IFREG && kind != unix.S_IFDIR {
		return 0, errors.New("it is not what was unpacked any longer")
	}
	return st.Ino, nil
}

// unpackFolder unpacks a folder into one of its name in at, which is into for
// the project.
func (j *restoreJob) unpackFolder(ctx context.Context, f found, at int, base, into string) error {
	top := dupFD(at)
	if base != "" {
		_ = unix.Close(top)
		var err error
		if top, err = j.makeFolder(at, base, uint32(f.Mode.Perm())|0o700); err != nil {
			return err
		}
	}
	defer func() { _ = unix.Close(top) }()
	if j.st.InPlace {
		// Only root can give a folder the web servers' group. The program that
		// unpacks finds these there, and what it puts into them inherits it.
		for _, w := range f.web {
			if w.path == "." {
				if err := errors.Join(j.sites.fchown(top, int(j.uid), int(j.web)), unix.Fchmod(top, w.mode)); err != nil {
					return fmt.Errorf("give %s to the web servers' group: %w", base, err)
				}
				continue
			}
			dir, err := j.enter(dupFD(top), path.Dir(w.path))
			if err != nil {
				return err
			}
			fd, err := j.sites.ensureDir(dir, path.Base(w.path), w.mode, int(j.uid), int(j.web))
			_ = unix.Close(dir)
			if err != nil {
				return err
			}
			_ = unix.Close(fd)
		}
	}
	if err := j.unpackFrom(ctx, path.Join(into, base), f.skip, func(w io.Writer) error {
		return j.reader.Copy(ctx, f.Path, true, w)
	}); err != nil {
		return err
	}
	if base != "" { // a home has the time of its own changes
		ts := unix.NsecToTimespec(f.Time.UnixNano())
		_ = unix.UtimesNanoAt(at, base, []unix.Timespec{ts, ts}, unix.AT_SYMLINK_NOFOLLOW)
	}
	return nil
}

// unpackFile unpacks one file into a folder.
func (j *restoreJob) unpackFile(ctx context.Context, f found, base, into string) error {
	return j.unpackFrom(ctx, into, nil, func(w io.Writer) error {
		t := tar.NewWriter(w)
		err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: base, Size: int64(f.Size), Mode: int64(f.Mode.Perm()), ModTime: f.Time}) //nolint:gosec // a file's size
		if err == nil {
			err = j.reader.Copy(ctx, f.Path, false, t)
		}
		if err == nil {
			err = t.Close()
		}
		return err
	})
}

// unpackFrom has the project unpack what read writes.
func (j *restoreJob) unpackFrom(ctx context.Context, into string, skip []string, read func(io.Writer) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out, in := io.Pipe()
	w := &watched{w: in}
	done := make(chan error, 1)
	go func() {
		err := read(w)
		_ = in.CloseWithError(err)
		done <- err
	}()
	unpackErr := j.unpack(ctx, j.uid, into, skip, out)
	_ = out.Close()
	if err := <-done; err != nil && !w.refused {
		return err // the archive ended too early for that reason
	}
	return unpackErr
}

// watched remembers that nobody took what was written: then the unpacking ended
// first, and knows why.
type watched struct {
	w       io.Writer
	refused bool
}

func (w *watched) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.refused = w.refused || err != nil
	return n, err
}

// unpackInCage runs `innkeeperd backup unpack` as an account, in its cage and
// its slice.
func unpackInCage(sd Systemd) func(ctx context.Context, uid uint32, dir string, skip []string, archive io.Reader) error {
	return func(ctx context.Context, uid uint32, dir string, skip []string, archive io.Reader) error {
		//nolint:contextcheck // it is stopped below when ctx ends
		sh := inCage(sd, uid, "innkeeper-restore-"+randomHex(6), "TERM=dumb", append([]string{"--", "/usr/bin/innkeeperd", "backup", "unpack", dir}, skip...)...)
		stderr := &dump.Tail{}
		sh.cmd.Stdin, sh.cmd.Stderr, sh.cmd.WaitDelay = archive, stderr, 10*time.Second
		if err := sh.cmd.Start(); err != nil {
			return fmt.Errorf("start the unpacking: %w", err)
		}
		ended := context.AfterFunc(ctx, func() {
			sh.stop()
			_ = sh.cmd.Process.Kill()
		})
		err := sh.cmd.Wait()
		ended()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && stderr.String() != "":
			return errors.New(strings.TrimPrefix(stderr.String(), "innkeeperd: "))
		}
		return err
	}
}

// putFiles has what was gathered take its place.
func (j *restoreJob) putFiles(ctx context.Context) error {
	if !j.st.InPlace {
		return j.nameFolder()
	}
	for n, i := range j.req.GetItems() {
		if _, ok := i.GetItem().(*agentv1.RestoreItem_File); !ok || j.st.Items[n].Stage == itemDone {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := j.swap(n, i.GetFile()); err != nil {
			return fmt.Errorf("%s could not be put in place: %w. The databases and what comes before it in your choice are back already", i.GetFile(), err)
		}
		if err := j.change(j.acct, j.st, func() { j.st.Items[n].Stage = itemDone }); err != nil {
			return err
		}
	}
	return nil
}

// swap has a file or folder take the place of the one that is there, in one
// step. Done again after it was cut short, it does not swap them back.
func (j *restoreJob) swap(n int, name string) error {
	home, err := j.openHome()
	if err != nil {
		return err
	}
	dir, base := path.Split(name)
	parent, err := j.enter(home, path.Clean(dir))
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(parent) }()
	gathered, err := openFolder(dupFD(parent), j.gather(n))
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(gathered) }()
	var st unix.Stat_t
	err = unix.Fstatat(gathered, base, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) || err == nil && st.Ino != j.st.Items[n].Inode {
		// It is in place already, and what is here was there before.
		if err := unix.Fstatat(parent, base, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || st.Ino != j.st.Items[n].Inode {
			return errors.New("the project changed it meanwhile")
		}
		return nil
	}
	if err != nil {
		return err
	}
	err = unix.Renameat2(gathered, base, parent, base, unix.RENAME_EXCHANGE)
	if errors.Is(err, unix.ENOENT) { // nothing is there
		err = unix.Renameat2(gathered, base, parent, base, unix.RENAME_NOREPLACE)
	}
	return err
}

// nameFolder gives the gathered files' folder its name in the home.
func (j *restoreJob) nameFolder() error {
	if !slices.ContainsFunc(j.req.GetItems(), func(i *agentv1.RestoreItem) bool { _, ok := i.GetItem().(*agentv1.RestoreItem_File); return ok }) {
		return nil
	}
	home, err := j.openHome()
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(home) }()
	for try := 1; try < 100; try++ {
		name := j.req.GetFolder()
		if try > 1 {
			name = fmt.Sprintf("%s-%d", name, try)
		}
		if j.st.Folder != "" {
			// It was cut short after this was kept: the folder may have its name.
			var st unix.Stat_t
			if err := unix.Fstatat(home, j.gather(0), &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
				return nil
			}
		}
		if err := j.change(j.acct, j.st, func() { j.st.Folder = name }); err != nil {
			return err
		}
		err := unix.Renameat2(home, j.gather(0), home, name, unix.RENAME_NOREPLACE)
		if !errors.Is(err, unix.EEXIST) {
			return err
		}
	}
	return fmt.Errorf("the home has too many folders named %s", j.req.GetFolder())
}

// removeFetched removes what was gathered, and what it took the place of.
func (j *restoreJob) removeFetched() error {
	var errs []error
	for n, i := range j.req.GetItems() {
		if f, ok := i.GetItem().(*agentv1.RestoreItem_File); ok {
			errs = append(errs, j.removeGathered(n, f.File))
		}
	}
	return errors.Join(errs...)
}

func (j *restoreJob) removeGathered(n int, name string) error {
	at, err := j.openHome()
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the account went
	}
	if err != nil {
		return err
	}
	if dir := path.Dir(name); j.st.InPlace && dir != "." {
		for part := range strings.SplitSeq(dir, "/") {
			// Without the folder, or with a link in its place, nothing was
			// gathered there.
			if at, err = openFolder(at, part); err != nil {
				return nil //nolint:nilerr // see above
			}
		}
	}
	defer func() { _ = unix.Close(at) }()
	// The project can put links into it at any moment; none is followed out of
	// it.
	parent, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", at))
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	if err := parent.RemoveAll(j.gather(n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// restart restarts the programs that work in what was put back: they are still
// in the folders that were there before. It returns what could not be
// restarted.
func (j *restoreJob) restart(ctx context.Context) (failed []string) {
	touched := func(folder string) bool {
		for _, i := range j.req.GetItems() {
			if f, ok := i.GetItem().(*agentv1.RestoreItem_File); ok && overlap(path.Join(account.Home(j.acct), f.File), folder) {
				return true
			}
		}
		return false
	}
	note := func(what string, resp *agentv1.AgentResponse) {
		if e := resp.GetError(); e != nil {
			failed = append(failed, fmt.Sprintf("Restart %s yourself: %s", what, e.GetMessage()))
		}
	}
	if j.procs != nil {
		for _, p := range j.procs.live() {
			if p.GetAccount() == j.acct && !p.GetStopped() && p.GetKind() != process.KindScheduled && touched(cmp.Or(p.GetFolder(), account.Home(j.acct))) {
				note("the process "+p.GetName(), j.procs.restart(ctx, &agentv1.RestartProcessRequest{Account: j.acct, Name: p.GetName()}))
			}
		}
	}
	if j.containers != nil {
		for _, c := range j.containers.live() {
			if c.GetAccount() == j.acct && !c.GetStopped() && touchedMounts(j.acct, c, touched) {
				note("the container app "+c.GetName(), j.containers.restart(ctx, &agentv1.RestartContainerAppRequest{Account: j.acct, App: c.GetName()}))
			}
		}
	}
	return failed
}

// touchedMounts reports whether a container app shows its containers a folder
// that was put back.
func touchedMounts(acct string, c *agentv1.ContainerAppSpec, touched func(folder string) bool) bool {
	for _, s := range c.GetServices() {
		for _, m := range s.GetMounts() {
			if m.GetKind() == "folder" && touched(path.Join(account.Home(acct), "containers", c.GetName(), m.GetSource())) {
				return true
			}
		}
	}
	return false
}
