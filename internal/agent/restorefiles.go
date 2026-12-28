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
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// The files of a restore (ADR-0028, decision 7). The agent makes hidden folders
// and has things take their places, as root, in a home that belongs to the
// project. So it works on open folders and follows no link, and what it makes
// is the project's. It writes no file: a program that runs as the project, in
// its cage, unpacks them. A container app's volumes are in the storage of the
// project's Podman, which belongs to the project too; there, the program that
// unpacks runs as root of the project's containers.

// spot is where a part of a restore goes.
type spot struct {
	// top is the home, or the storage of the project's Podman; dir the folder
	// in it that the part is in, and base the part's name there.
	top, dir, base string
	// make has folders that are missing in dir made.
	make bool
}

func (j *restoreJob) inHome(name string) spot {
	dir, base := path.Split(name)
	return spot{top: j.home(), dir: path.Clean(dir), base: base, make: true}
}

func (j *restoreJob) inVolume(app, volume string) spot {
	top, dir := j.containers.host.VolumeFolder(j.acct, app, volume)
	return spot{top: top, dir: dir, base: podman.VolumeData}
}

// openSpot opens the folder that a part goes into.
func (j *restoreJob) openSpot(s spot) (int, error) {
	fd, err := openTop(s.top)
	if err != nil || s.make {
		if err != nil {
			return -1, err
		}
		return j.enter(fd, s.dir)
	}
	for part := range strings.SplitSeq(s.dir, "/") {
		if fd, err = openFolder(fd, part); err != nil {
			return -1, err
		}
	}
	return fd, nil
}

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

// openTop opens a home, or a storage of Podman's.
func openTop(name string) (int, error) {
	fd, err := unix.Open(name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return -1, fmt.Errorf("open %s: %w", name, err)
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

// look finds what the backup has at a path, and whether there is room for it on
// the server's disk, and in the project's part of it that a folder is in.
func (j *restoreJob) look(ctx context.Context, top, disk string) (found, error) {
	var out found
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
		return out, errNotInBackup
	case out.Type != backup.TypeFile && out.Type != backup.TypeFolder:
		return out, errors.New("a link is put back only with the folder that it is in")
	}
	free, err := j.host.FreeSpace(filepath.Join(j.sites.root, account.HomeBase))
	if err != nil {
		return out, err
	}
	if out.size+backup.MinFree > free {
		return out, fmt.Errorf("there is not enough room for it on the server's disk: it takes %d MB", out.size>>20)
	}
	// With a limit on the project's disk space, its folders show that as their
	// disk (ADR-0031). What is there now stays until this can take its place.
	if free, err = j.host.FreeSpace(disk); err != nil {
		return out, err
	}
	if out.size > free {
		return out, fmt.Errorf("the project has not enough disk space for it: it takes %d MB, and %d MB are left", out.size>>20, free>>20)
	}
	return out, nil
}

// readyApp waits until a container app of a whole project is in the desired
// state, and makes what its volumes need: the app itself is not set up before
// they are there.
func (j *restoreJob) readyApp(ctx context.Context, app string) error {
	for end := time.Now().Add(j.waitDatabase); ; {
		if spec, _, bad := j.containers.find(j.acct, app, ""); bad == nil {
			return j.preparePodman(ctx, podmanAccount(spec))
		}
		if time.Now().After(end) {
			return errors.New("it is not on this server")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// preparePodman installs Podman if need be, and sets it up for an account.
func (c *containerApps) preparePodman(ctx context.Context, a podman.Account) error {
	if err := c.host.Ensure(ctx); err != nil {
		return fmt.Errorf("podman could not be installed: %w", err)
	}
	_, err := c.host.EnsureAccount(ctx, a)
	return err
}

// fetchApp gathers the volumes of a container app.
func (j *restoreJob) fetchApp(ctx context.Context, n int, app string) error {
	var names []string
	if err := j.reader.List(ctx, backup.InVolumes, false, func(f backup.Node) error {
		if v, ok := strings.CutPrefix(path.Base(f.Path), podman.VolumeName(app, "")); ok && f.Type == backup.TypeFolder && v != "" {
			names = append(names, v)
		}
		return nil
	}); err != nil {
		return err
	}
	from := func(volume string) string {
		return path.Join(backup.InVolumes, podman.VolumeName(app, volume), podman.VolumeData)
	}
	if !j.st.InPlace {
		for _, v := range names {
			if _, err := j.fetchFile(ctx, n, from(v), path.Join(containerData, app, v)); err != nil {
				return fmt.Errorf("the volume %s: %w", v, err)
			}
		}
		if len(names) == 0 {
			return errors.New("the backup has none")
		}
		return nil
	}
	if len(names) == 0 {
		return errNotInBackup
	}
	spec, _, bad := j.containers.find(j.acct, app, "")
	if bad != nil {
		return errors.New(bad.GetError().GetMessage())
	}
	var volumes []restoreVolume
	var missing []string
	for _, v := range names {
		if slices.Contains(spec.GetVolumes(), v) {
			volumes = append(volumes, restoreVolume{Name: v})
		} else {
			missing = append(missing, fmt.Sprintf("The container app %s no longer has the volume %s, which was left out", app, v))
		}
	}
	for _, v := range spec.GetVolumes() {
		if !slices.Contains(names, v) {
			missing = append(missing, fmt.Sprintf("The backup does not have the volume %s of %s, which stays as it is", v, app))
		}
	}
	if len(volumes) == 0 {
		return errors.New("the backup has none of the volumes that the app has now")
	}
	// First, so that what is gathered is found again if this is cut short.
	item := &j.st.Items[n]
	if err := j.change(j.acct, j.st, func() { item.Volumes, item.Missing = volumes, sentences(missing...) }); err != nil {
		return err
	}
	for i, v := range volumes {
		inode, err := j.fetchVolume(ctx, n, spec, v.Name, from(v.Name))
		if err != nil {
			return fmt.Errorf("the volume %s: %w", v.Name, err)
		}
		if err := j.change(j.acct, j.st, func() { item.Volumes[i].Inode = inode }); err != nil {
			return err
		}
	}
	return nil
}

// containerData is the folder that container apps' data goes into, in the new
// folder of a restore.
const containerData = "container-data"

// fetchVolume gathers a volume next to the present one, and returns the inode
// of its folder. The app runs on: its containers see the present one only.
func (j *restoreJob) fetchVolume(ctx context.Context, n int, spec *agentv1.ContainerAppSpec, volume, from string) (uint64, error) {
	a, host := podmanAccount(spec), j.containers.host
	if err := host.EnsureVolume(ctx, j.containers.podman, a, spec.GetName(), volume); err != nil {
		return 0, err
	}
	s := j.inVolume(spec.GetName(), volume)
	f, err := j.look(ctx, from, s.top)
	if err != nil {
		return 0, err
	}
	if f.Type != backup.TypeFolder {
		return 0, errors.New("it is not a folder")
	}
	at, err := j.openSpot(s)
	if err != nil {
		return 0, err
	}
	defer func() { _ = unix.Close(at) }()
	gathered, err := j.makeFolder(at, j.gather(n), 0o700)
	if err != nil {
		return 0, err
	}
	defer func() { _ = unix.Close(gathered) }()
	into := filepath.Join(s.top, s.dir, j.gather(n))
	if err := host.Label(ctx, into); err != nil {
		return 0, err
	}
	data, err := j.makeFolder(gathered, s.base, 0o700)
	if err != nil {
		return 0, err
	}
	defer func() { _ = unix.Close(data) }()
	how := backup.Unpacking{Skip: f.skip, Owners: &j.owners}
	if err := dump.Pipe(func(w io.Writer) error {
		// restic's archive does not have the folder itself.
		t := tar.NewWriter(w)
		h, err := tar.FileInfoHeader(nodeInfo{f.Node}, "")
		if err != nil {
			return err
		}
		h.Name, h.Uid, h.Gid = "./", int(f.UID), int(f.GID)
		if err := errors.Join(t.WriteHeader(h), t.Flush()); err != nil {
			return err
		}
		return j.reader.CopyFolder(ctx, f.Path, backup.Tar, w)
	}, func(r io.Reader) error {
		return j.unpackVolume(ctx, a, filepath.Join(into, s.base), how, r)
	}); err != nil {
		return 0, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(data, &st); err != nil {
		return 0, err
	}
	return st.Ino, nil
}

// nodeInfo is a file of a backup as the tar package wants it.
type nodeInfo struct{ backup.Node }

func (n nodeInfo) Name() string       { return path.Base(n.Path) }
func (n nodeInfo) Size() int64        { return int64(n.Node.Size) } //nolint:gosec // a file's size
func (n nodeInfo) Mode() fs.FileMode  { return n.Node.Mode }
func (n nodeInfo) ModTime() time.Time { return n.Time }
func (n nodeInfo) IsDir() bool        { return n.Type == backup.TypeFolder }
func (n nodeInfo) Sys() any           { return nil }

// unpackInNamespace runs `innkeeperd backup unpack` as root of an account's
// containers.
func unpackInNamespace(ctx context.Context, a podman.Account, dir string, how backup.Unpacking, archive io.Reader) error {
	// The reading has a limit of its own, and ends this.
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	err := podman.Systemd{}.Unshare(ctx, a, archive, backup.UnpackCommand(dir, how)...)
	var said *podman.Error
	if errors.As(err, &said) {
		return errors.New(strings.TrimPrefix(said.Text, "innkeeperd: "))
	}
	return err
}

// fetchFile gathers a file or a folder of the backup for a path in the home,
// and returns its inode.
func (j *restoreJob) fetchFile(ctx context.Context, n int, from, name string) (uint64, error) {
	f, err := j.look(ctx, from, j.home())
	if err != nil {
		return 0, err
	}
	dir, base := path.Split(name)
	dir = path.Clean(dir)
	at, err := openTop(j.home())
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
			if w.path == "." && base == "" {
				continue // the home, which has its owner already
			}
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
	if err := dump.Pipe(func(w io.Writer) error {
		return j.reader.CopyFolder(ctx, f.Path, backup.Tar, w)
	}, func(r io.Reader) error {
		return j.unpack(ctx, j.uid, path.Join(into, base), backup.Unpacking{Skip: f.skip}, r)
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
	return dump.Pipe(func(w io.Writer) error {
		t := tar.NewWriter(w)
		err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: base, Size: int64(f.Size), Mode: int64(f.Mode.Perm()), ModTime: f.Time}) //nolint:gosec // a file's size
		if err == nil {
			err = j.reader.Copy(ctx, f.Path, t)
		}
		if err == nil {
			err = t.Close()
		}
		return err
	}, func(r io.Reader) error {
		return j.unpack(ctx, j.uid, into, backup.Unpacking{}, r)
	})
}

// unpackInCage runs `innkeeperd backup unpack` as an account, in its cage and
// its slice.
func unpackInCage(sd Systemd) func(ctx context.Context, uid uint32, dir string, how backup.Unpacking, archive io.Reader) error {
	return func(ctx context.Context, uid uint32, dir string, how backup.Unpacking, archive io.Reader) error {
		//nolint:contextcheck // it is stopped below when ctx ends
		sh := inCage(sd, uid, "innkeeper-restore-"+randomHex(6), "TERM=dumb", append([]string{"--"}, backup.UnpackCommand(dir, how)...)...)
		return runUnpack(ctx, sh, archive, nil)
	}
}

// runUnpack runs a program that unpacks an archive, until it or ctx ends, and
// keeps what it writes in said, if that is given.
func runUnpack(ctx context.Context, sh shell, archive io.Reader, said io.Writer) error {
	stderr := &dump.Tail{}
	sh.cmd.Stdin, sh.cmd.Stdout, sh.cmd.Stderr, sh.cmd.WaitDelay = archive, said, stderr, 10*time.Second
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

// putFiles has what was gathered take its place.
func (j *restoreJob) putFiles(ctx context.Context) error {
	if !j.st.InPlace {
		return j.nameFolder()
	}
	others := "The databases and what comes before it in your choice are back already"
	if j.st.Whole {
		others = "Its databases and the data of its container apps are back already"
	}
	for n, i := range j.req.GetItems() {
		item := &j.st.Items[n]
		if i.GetDatabase() != nil || i.GetMailbox() != nil || item.Stage == itemDone {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		for v := range item.Volumes {
			volume := &item.Volumes[v]
			if volume.Done {
				continue
			}
			if err := j.swap(n, j.inVolume(item.App, volume.Name), volume.Inode); err != nil {
				return fmt.Errorf("the volume %s of %s could not be put in place: %w. %s", volume.Name, item.App, err, others)
			}
			if err := j.change(j.acct, j.st, func() { item.Stage, volume.Done = itemChanging, true }); err != nil {
				return err
			}
		}
		if item.App == "" && j.st.Whole {
			if err := j.moveHome(n); err != nil {
				return fmt.Errorf("the project's files could not be put in place: %w. %s", err, others)
			}
		} else if item.App == "" {
			if err := j.swap(n, j.inHome(i.GetFile()), item.Inode); err != nil {
				return fmt.Errorf("%s could not be put in place: %w. %s", i.GetFile(), err, others)
			}
		}
		if err := j.change(j.acct, j.st, func() { item.Stage = itemDone }); err != nil {
			return err
		}
	}
	return nil
}

// swap has the file or folder with an inode take the place of the one that is
// there, in one step. Done again after it was cut short, it does not swap them
// back.
func (j *restoreJob) swap(n int, s spot, inode uint64) error {
	parent, err := j.openSpot(s)
	if err != nil {
		return err
	}
	base := s.base
	defer func() { _ = unix.Close(parent) }()
	gathered, err := openFolder(dupFD(parent), j.gather(n))
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(gathered) }()
	var st unix.Stat_t
	err = unix.Fstatat(gathered, base, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) || err == nil && st.Ino != inode {
		// It is in place already, and what is here was there before.
		if err := unix.Fstatat(parent, base, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || st.Ino != inode {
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

// moveHome has all that was gathered for a home take its place there. What has
// the name of such a file or folder already, such as the folder of a site that
// was set up again, goes into a hidden folder first, and with that later. Done
// again after it was cut short, it goes on with what is left.
func (j *restoreJob) moveHome(n int) error {
	home, err := openTop(j.home())
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(home) }()
	gathered, err := openFolder(dupFD(home), j.gather(n))
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(gathered) }()
	before, err := j.makeFolder(home, j.gather(n)+replaced, 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(before) }()
	dir := os.NewFile(uintptr(dupFD(gathered)), "gathered") //nolint:gosec // a descriptor
	names, err := dir.Readdirnames(-1)
	if err := errors.Join(err, dir.Close()); err != nil {
		return err
	}
	for _, name := range names {
		if strings.HasPrefix(name, backup.RestoreFolder) {
			continue
		}
		err := unix.Renameat2(gathered, name, home, name, unix.RENAME_NOREPLACE)
		for try := 0; errors.Is(err, unix.EEXIST) && try < 100; try++ {
			if err = unix.Renameat2(home, name, before, fmt.Sprintf("%s-%d", name[:min(len(name), 200)], try), unix.RENAME_NOREPLACE); err == nil || errors.Is(err, unix.ENOENT) {
				err = unix.Renameat2(gathered, name, home, name, unix.RENAME_NOREPLACE)
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// replaced ends the name of the folder with what was in the home before a whole
// project came back.
const replaced = "-before"

// nameFolder gives the gathered files' folder its name in the home.
func (j *restoreJob) nameFolder() error {
	if !slices.ContainsFunc(j.req.GetItems(), func(i *agentv1.RestoreItem) bool { return i.GetDatabase() == nil && i.GetMailbox() == nil }) {
		return nil
	}
	home, err := openTop(j.home())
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
		if i.GetDatabase() != nil || i.GetMailbox() != nil {
			continue
		}
		if j.st.Items[n].App == "" {
			errs = append(errs, j.removeGathered(j.gather(n), j.inHome(i.GetFile())))
			if j.st.Whole {
				errs = append(errs, j.removeGathered(j.gather(n)+replaced, j.inHome(i.GetFile())))
			}
		}
		for _, v := range j.st.Items[n].Volumes {
			errs = append(errs, j.removeGathered(j.gather(n), j.inVolume(j.st.Items[n].App, v.Name)))
		}
	}
	return errors.Join(errs...)
}

func (j *restoreJob) removeGathered(name string, s spot) error {
	at, err := openTop(s.top)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the account went
	}
	if err != nil {
		return err
	}
	if j.st.InPlace && s.dir != "." {
		for part := range strings.SplitSeq(s.dir, "/") {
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
	if err := parent.RemoveAll(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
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
			// Those whose data came back start again by themselves.
			own := slices.ContainsFunc(j.st.Items, func(i restoreItem) bool { return i.App == c.GetName() })
			if c.GetAccount() == j.acct && !c.GetStopped() && !own && touchedMounts(j.acct, c, touched) {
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
