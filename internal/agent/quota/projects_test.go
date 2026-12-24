// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

const gib = 1 << 30

// fakeKernel has what the kernel would know of a file system.
type fakeKernel struct {
	*testing.T
	uses  map[uint32]Use
	marks map[string]uint32
	// adds is what marking a folder adds to its project.
	adds  map[string]uint64
	fails error
	// free of size bytes, and files.
	size, free, files, freeFiles uint64
	did                          []string
}

func (k *fakeKernel) Use(dev string, id uint32) (Use, error) {
	if dev != "/dev/block/252:1" {
		k.Errorf("asked about %s", dev)
	}
	return k.uses[id], nil
}

func (k *fakeKernel) Limit(_ string, id uint32, bytes, files uint64) error {
	k.did = append(k.did, fmt.Sprintf("limit %d", id))
	u := k.uses[id]
	u.BytesLimit, u.FilesLimit = bytes, files
	k.uses[id] = u
	return nil
}

func (k *fakeKernel) Marked(dir string, id uint32) (bool, error) { return k.marks[dir] == id, nil }

func (k *fakeKernel) Mark(_ context.Context, dir string, id uint32) error {
	k.did = append(k.did, "mark "+filepath.Base(dir))
	k.marks[dir] = id // the folder itself comes first
	if k.fails != nil {
		return k.fails
	}
	u := k.uses[id]
	u.Bytes += k.adds[dir]
	k.uses[id] = u
	return nil
}

func (k *fakeKernel) Space(string) (unix.Statfs_t, error) {
	return unix.Statfs_t{Bsize: 4096, Blocks: k.size / 4096, Bavail: k.free / 4096, Files: k.files, Ffree: k.freeFiles}, nil
}

func (k *fakeKernel) ran() []string {
	defer func() { k.did = nil }()
	return k.did
}

func newProjects(t *testing.T) (*Projects, *fakeKernel, *server) {
	s := newServer(t, "22 1 252:1 / / rw - xfs /dev/vda1 rw,prjquota\n")
	k := &fakeKernel{T: t, uses: map[uint32]Use{}, marks: map[string]uint32{}, adds: map[string]uint64{}, size: 100 * gib, free: 65 * gib, files: 1000_000, freeFiles: 900_000}
	return &Projects{Host: s.Host, Kernel: k, Now: time.Now}, k, s
}

func hold(t *testing.T, p *Projects, list ...Project) []string {
	t.Helper()
	todo, err := p.Hold(list)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, pr := range todo {
		names = append(names, pr.Name)
	}
	return names
}

// A project's files are marked once and to the end before it has limits. One
// without a limit of its own may have what the disk has left above the reserve.
func TestProjects(t *testing.T) {
	p, k, s := newProjects(t)
	shop := Project{Name: "shop", ID: 100001, Folders: []string{"/home/shop", "/home/.innkeeper/containers/shop"}}
	blog := Project{Name: "blog", ID: 100002, Folders: []string{"/home/blog", "/home/.innkeeper/containers/blog"}, Limit: 10 * gib}
	if todo := hold(t, p, shop, blog); len(todo) != 0 || len(k.ran()) != 0 {
		t.Errorf("homes that are not made yet: %v", todo)
	}
	s.file("home/shop/index.html", "")
	s.file("home/blog/index.html", "")
	k.adds[s.path("/home/shop")] = 30 * gib
	if todo := hold(t, p, shop, blog); !slices.Equal(todo, []string{"shop", "blog"}) || len(k.ran()) != 0 || len(p.Uses()) != 0 {
		t.Errorf("to mark: %v", todo)
	}
	if err := errors.Join(p.Mark(t.Context(), shop), p.Mark(t.Context(), blog)); err != nil {
		t.Fatal(err)
	}
	if did := k.ran(); !slices.Equal(did, []string{"mark shop", "mark blog"}) {
		t.Errorf("it did %v", did)
	}
	if todo := hold(t, p, shop, blog); len(todo) != 0 {
		t.Errorf("to mark: %v", todo)
	}
	// 65 GiB are free, and 5 of them are the reserve.
	uses := p.Uses()
	if u := uses[shop.ID]; u.Bytes != 30*gib || u.BytesLimit != 90*gib || u.FilesLimit != 850_000 {
		t.Errorf("shop: %+v", u)
	}
	if u := uses[blog.ID]; u.BytesLimit != 10*gib || u.FilesLimit != 10*gib/account.BytesPerFile {
		t.Errorf("blog: %+v", u)
	}

	// Small changes of the free space change nothing.
	k.ran()
	k.free -= gib
	if hold(t, p, shop, blog); len(k.ran()) != 0 {
		t.Error("it set limits anew for little")
	}
	// The disk has less than the reserve: nobody can write more, not even up to
	// a limit of their own.
	k.free = 4 * gib
	hold(t, p, shop, blog)
	if u := p.Uses(); u[shop.ID].BytesLimit != 30*gib || u[blog.ID].BytesLimit != 1024 {
		t.Errorf("a full disk: %+v", u)
	}
	k.free = 65 * gib
	blog.Limit = 0
	hold(t, p, shop, blog)
	if u := p.Uses(); u[blog.ID].BytesLimit != 60*gib {
		t.Errorf("without its limit: %+v", u)
	}
	// Its own limit is exact, however little it changes.
	for _, l := range []uint64{60 * gib, 60*gib - 1<<20} {
		blog.Limit = l
		if hold(t, p, shop, blog); p.Uses()[blog.ID].BytesLimit != l {
			t.Errorf("a limit of %d: %+v", l, p.Uses()[blog.ID])
		}
	}

	// Its first containers.
	s.file("home/.innkeeper/containers/blog/x", "")
	k.ran()
	if todo := hold(t, p, shop, blog); !slices.Equal(todo, []string{"blog"}) || len(p.Uses()) != 2 {
		t.Errorf("containers to mark: %v, %v", todo, p.Uses())
	}
	if err := p.Mark(t.Context(), blog); err != nil || !slices.Equal(k.ran(), []string{"mark blog"}) {
		t.Errorf("%v", err)
	}

	// After a start of the agent, nothing is marked again.
	p = &Projects{Host: s.Host, Kernel: k, Now: time.Now}
	if todo := hold(t, p, shop, blog); len(todo) != 0 {
		t.Errorf("again: %v", todo)
	}
	// A home that was made anew is.
	k.marks[s.path("/home/shop")] = 0
	if todo := hold(t, p, shop, blog); !slices.Equal(todo, []string{"shop"}) {
		t.Errorf("a new home: %v", todo)
	}
	// Gone: no limit is left, and a later home of this name is marked.
	k.ran()
	if hold(t, p, shop); k.uses[blog.ID].BytesLimit != 0 || !slices.Equal(k.ran(), []string{"limit 100002"}) {
		t.Errorf("removed: %+v", k.uses[blog.ID])
	}
	if text := s.text("etc/innkeeper/quota/marked.json"); text != "{\"/home/shop\":100001}\n" {
		t.Errorf("it keeps %s", text)
	}

	// Without quotas.
	s.file("proc/self/mountinfo", "22 1 252:1 / / rw - xfs /dev/vda1 rw,noquota\n")
	if hold(t, p, shop); len(k.ran()) != 0 || len(p.Uses()) != 0 {
		t.Errorf("no quotas: %v", p.Uses())
	}
}

// A project whose files cannot all be marked is not taken for one that is, and
// is tried again after a while.
func TestProjectsNotMarked(t *testing.T) {
	p, k, s := newProjects(t)
	now := time.Unix(1_800_000_000, 0)
	p.Now = func() time.Time { return now }
	s.file("home/shop/index.html", "")
	shop := Project{Name: "shop", ID: 100001, Folders: []string{"/home/shop"}}
	k.fails = errors.New("mark /home/shop/x: input/output error")
	hold(t, p, shop)
	if err := p.Mark(t.Context(), shop); err == nil {
		t.Error("no error")
	}
	if got := p.Problem(); got != "Not all files of shop are counted: mark /home/shop/x: input/output error." {
		t.Error(got)
	}
	if todo := hold(t, p, shop); len(todo) != 0 || len(p.Uses()) != 0 {
		t.Errorf("at once: %v, %v", todo, p.Uses())
	}
	now, k.fails = now.Add(again), nil
	if todo := hold(t, p, shop); !slices.Equal(todo, []string{"shop"}) {
		t.Errorf("later: %v", todo)
	}
	if err := p.Mark(t.Context(), shop); err != nil || p.Problem() != "" {
		t.Errorf("%v, %s", err, p.Problem())
	}
	if hold(t, p, shop); len(p.Uses()) != 1 {
		t.Error("it is not held")
	}
	// Cut short: it is not done, though its folder has the mark.
	delete(p.done, "/home/shop")
	ctx, stop := context.WithCancel(t.Context())
	stop()
	k.fails = ctx.Err()
	if err := p.Mark(ctx, shop); !errors.Is(err, context.Canceled) || p.Problem() != "" {
		t.Errorf("%v, %s", err, p.Problem())
	}
	if todo := hold(t, p, shop); !slices.Equal(todo, []string{"shop"}) {
		t.Errorf("cut short: %v", todo)
	}
}

func TestReserve(t *testing.T) {
	for size, want := range map[uint64]uint64{10 * gib: 2 * gib, 100 * gib: 5 * gib, 4000 * gib: 20 * gib} {
		if got := reserve(size); got != want {
			t.Errorf("of %d GiB: %d GiB", size/gib, got/gib)
		}
	}
	// A disk that is smaller than the reserve, and one that does not count its
	// files.
	if r := left(&unix.Statfs_t{Bsize: 4096, Blocks: 1000, Bavail: 900}); r.bytes != 0 || r.files == 0 {
		t.Errorf("%+v", r)
	}
}

// The walk through a project's files, on a file system that has marks.
func TestMarkTree(t *testing.T) {
	dir := marking(t)
	const id = 100001
	home, outside := filepath.Join(dir, "home"), filepath.Join(dir, "outside")
	must := func(errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(home, "a/b/c"), 0o700), os.MkdirAll(outside, 0o700),
		os.WriteFile(filepath.Join(home, "a/b/c/old"), []byte("x"), 0o000), os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600),
		os.Symlink(outside, filepath.Join(home, "a/link")), os.Symlink("../outside/secret", filepath.Join(home, "file")),
		unix.Mkfifo(filepath.Join(home, "pipe"), 0o600))
	for i := range 1500 { // more than one reading of the folder
		must(os.WriteFile(filepath.Join(home, "a", fmt.Sprint(i)), nil, 0o600))
	}
	if ok, err := kernelMarked(home, id); ok || err != nil {
		t.Errorf("before: %v, %v", ok, err)
	}
	must(markTree(t.Context(), home, id))
	project := func(name string) uint32 {
		t.Helper()
		fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		must(err)
		defer func() { _ = unix.Close(fd) }()
		var a attributes
		must(ioctl(fd, getAttributes, &a))
		return a.project
	}
	must(os.WriteFile(filepath.Join(home, "a/b/new"), nil, 0o600), os.Mkdir(filepath.Join(home, "a/b/d"), 0o700), os.WriteFile(filepath.Join(home, "a/b/d/new"), nil, 0o600))
	for _, name := range []string{"", "a", "a/b/c", "a/b/c/old", "a/0", "a/1499", "a/b/new", "a/b/d/new"} {
		if got := project(filepath.Join(home, name)); got != id {
			t.Errorf("%s counts for %d", name, got)
		}
	}
	if ok, err := kernelMarked(home, id); !ok || err != nil {
		t.Errorf("after: %v, %v", ok, err)
	}
	if project(outside) != 0 || project(filepath.Join(outside, "secret")) != 0 {
		t.Error("it followed a link")
	}
	// What the walk relies on: nothing without the mark can move in.
	if err := os.Rename(filepath.Join(outside, "secret"), filepath.Join(home, "secret")); !errors.Is(err, unix.EXDEV) {
		t.Errorf("a file from outside moved in: %v", err)
	}
	must(os.Rename(filepath.Join(home, "a/b/new"), filepath.Join(home, "moved")))

	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := markTree(ctx, home, id); !errors.Is(err, context.Canceled) {
		t.Errorf("cut short: %v", err)
	}
	if err := markTree(t.Context(), filepath.Join(home, "a/link"), id); err == nil {
		t.Error("it took a link for a folder")
	}
}

// marking mounts a small file system that knows marks. A kernel that is built
// without quotas, as in some containers, knows them on XFS only.
func marking(t *testing.T) string {
	if os.Geteuid() != 0 {
		t.Skip("only root can mount a file system")
	}
	image, dir := filepath.Join(t.TempDir(), "image"), t.TempDir()
	if err := errors.Join(os.WriteFile(image, nil, 0o600), os.Truncate(image, 320<<20)); err != nil {
		t.Fatal(err)
	}
	said := ""
	run := func(name string, args ...string) bool {
		out, err := exec.Command(name, args...).CombinedOutput() //nolint:gosec // the test's own
		if err != nil {
			said += fmt.Sprintf("%s: %v: %s", name, err, out)
		}
		return err == nil
	}
	for _, format := range [][]string{{"mkfs.ext4", "-q", "-F", "-I", "256", "-O", "project"}, {"mkfs.xfs", "-q", "-f"}} {
		if run(format[0], append(format[1:], image)...) && run("mount", "-o", "loop", image, dir) {
			t.Cleanup(func() {
				if !run("umount", dir) {
					t.Error(said)
				}
			})
			return dir
		}
	}
	if os.Getenv("INNKEEPER_TEST_SYSTEM") != "" {
		t.Fatal(said)
	}
	t.Skip("no file system here knows marks: " + said)
	return ""
}
