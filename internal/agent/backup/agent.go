// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/policy"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
)

// Host is the agent's half of backups: it prepares what the service gets, and
// reads what the service leaves.
type Host struct {
	// Root is where the file system starts: "/" on a server.
	Root string
	// Tool puts restic in place.
	Tool func(ctx context.Context, tool string) error
	// Owner is the service's user, and Chown gives it a folder.
	Owner func() (uid, gid int, err error)
	// Dumper is DumpUser.
	Dumper func() (uid, gid int, err error)
	Chown  func(name string, uid, gid int) error
	// Adopt gives it a folder with all that is in it, if that is another's; nil
	// leaves it alone.
	Adopt func(name string, uid, gid int) error
	// HTTP reaches buckets when a place is tried.
	HTTP *http.Client
	Now  func() time.Time
	// Free is the room that a folder's disk has left; nil asks the disk.
	Free func(dir string) (uint64, error)
	// Run does a reading, whose Task and secrets are in dir; nil has a sandbox
	// do it.
	Run func(ctx context.Context, dir, unit string, src Source, w io.Writer) error
	// Beside says that this is not the agent, which may have readings of its
	// own.
	Beside   bool
	readings chan struct{}
	once     sync.Once
	// sweep is SweepReadings.
	sweep sync.Once
}

// NewHost returns the Host of a real server.
func NewHost(tool func(ctx context.Context, tool string) error) *Host {
	return &Host{
		Root: "/", Tool: tool, Owner: lookupUser(User), Dumper: lookupUser(DumpUser), Chown: os.Chown, Adopt: adoptFolder, Now: time.Now,
		// No redirects: a signed request is for one address.
		HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func lookupUser(name string) func() (uid, gid int, err error) {
	return func() (uid, gid int, err error) {
		u, err := user.Lookup(name)
		if err != nil {
			return 0, 0, fmt.Errorf("the %s user is missing: install the innkeeper-agent package again", name)
		}
		uid, err1 := strconv.Atoi(u.Uid)
		gid, err2 := strconv.Atoi(u.Gid)
		return uid, gid, errors.Join(err1, err2)
	}
}

// DumpAs is the Linux user that the engines' programs run as; nil for the
// agent's own, if that is not root.
func (h *Host) DumpAs() (*syscall.Credential, error) {
	uid, gid, err := h.Dumper()
	if err != nil || os.Geteuid() != 0 {
		return nil, err
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil //nolint:gosec // a system user's
}

// tryLimit is how long trying a place may take. restic itself goes on trying
// a wrong address for a quarter of an hour.
const tryLimit = 25 * time.Second

// Found is what trying a place told of it.
type Found struct {
	SameDisk bool
	// KeepsOldVersions is nil for a directory, and if the storage does not say.
	KeepsOldVersions *bool
}

// Try writes, reads and deletes a small file in a place.
func (h *Host) Try(ctx context.Context, p Place) (Found, error) {
	if p.S3 == nil {
		same, err := tryDirectory(h.Root, p.Directory)
		return Found{SameDisk: same}, err
	}
	ctx, cancel := context.WithTimeout(ctx, tryLimit)
	defer cancel()
	kept, err := p.S3.try(ctx, h.HTTP, h.Now)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s did not answer within %d seconds", p.S3.Endpoint, int(tryLimit.Seconds()))
	}
	return Found{KeepsOldVersions: kept}, err
}

func (h *Host) dir(acct string, name ...string) string {
	return filepath.Join(append([]string{h.Root, Dir, acct}, name...)...)
}

// Prepare writes what the service gets for a task, in the folder of the
// account. repository is its ID, and server what a restore must know of this
// server.
func (h *Host) Prepare(t Task, p Place, repository, password string, configuration []byte, server ServerFacts) error {
	if err := h.prepare(t, p, folder(repository), password); err != nil {
		return err
	}
	server.Format = serverFormat
	facts, err := json.Marshal(server)
	if err != nil {
		return err
	}
	for _, name := range []string{DatabasesDir, PauseFile, lateFile, ConfigDir} {
		if err := os.RemoveAll(h.dir(t.Account, name)); err != nil {
			return err
		}
	}
	return h.write(t.Account, map[string][]byte{filepath.Join(ConfigDir, ConfigFile): configuration, filepath.Join(ConfigDir, ServerFile): facts})
}

// prepare writes what the service of any backup gets: the task, what opens the
// repository in a folder of the place, and a folder for its result.
func (h *Host) prepare(t Task, p Place, folder, password string) error {
	uid, gid, err := h.Owner()
	if err != nil {
		return err
	}
	s3, err := h.locate(&t, p, folder, func() (string, error) {
		at, err := prepareDirectory(h.Root, p.Directory, folder)
		if err != nil {
			return "", err
		}
		return at, errors.Join(h.adopt(at, uid, gid), h.Chown(at, uid, gid))
	}, h.dir(t.Account, RepositoryLink))
	if err != nil {
		return err
	}
	task, err := json.Marshal(t)
	if err != nil {
		return err
	}
	out := h.dir(t.Account, OutDir)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if err := h.Chown(out, uid, gid); err != nil {
		return err
	}
	return h.write(t.Account, map[string][]byte{TaskFile: task, PasswordFile: []byte(password), S3File: []byte(s3)})
}

func (h *Host) adopt(at string, uid, gid int) error {
	if h.Adopt == nil {
		return nil
	}
	return h.Adopt(at, uid, gid)
}

func (h *Host) write(acct string, files map[string][]byte) error {
	for name, body := range files {
		at := h.dir(acct, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(at, body, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// locate tells a task where the repository is, and returns the key file for a
// bucket. folder is the repository's in the place. For a directory, link leads
// to the one that find returns.
func (h *Host) locate(t *Task, p Place, folder string, find func() (string, error), link string) (s3 string, err error) {
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if p.S3 == nil {
		at, err := find()
		if err != nil {
			return "", err
		}
		t.Repository = insideRepository
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			return "", err
		}
		return "", os.Symlink(at, link)
	}
	if err := p.S3.check(); err != nil {
		return "", err
	}
	t.Repository, t.Region = p.S3.repository(folder), p.S3.Region
	// The place was tried through it.
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
		if v := os.Getenv(name); v != "" {
			t.Proxy = append(t.Proxy, name+"="+v)
		}
	}
	return p.S3.credentials(), nil
}

// ServerFacts are the numbers that the owners of files have on this server.
// Another one may give the project others.
type ServerFacts struct {
	Format int `json:"format"`
	// UID is the project's user and group.
	UID uint32 `json:"uid"`
	// IDBase is the first of the IDs that its containers' other users have; 0
	// if it has no container apps.
	IDBase uint32 `json:"id_base,omitempty"`
	// WebGID is the web servers' group, which a site's files have.
	WebGID uint32 `json:"web_gid,omitempty"`
	// Mailboxes are the addresses of its mailboxes, by the names of their folders.
	Mailboxes map[string]string `json:"mailboxes,omitempty"`
}

const serverFormat = 1

// CreateDump makes a file for a database's dump.
func (h *Host) CreateDump(acct, engine, name string) (io.WriteCloser, error) {
	return h.NewFile(h.dir(acct, DatabasesDir, engine, name))
}

// NewFile makes a file of the agent's that stops growing before the disk is
// full.
func (h *Host) NewFile(name string) (io.WriteCloser, error) {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the agent's own folder
	if err != nil {
		return nil, err
	}
	return &roomy{f: f, dir: dir, free: h.FreeSpace}, nil
}

// FreeSpace is the room that a folder's disk has left.
func (h *Host) FreeSpace(dir string) (uint64, error) {
	if h.Free != nil {
		return h.Free(dir)
	}
	return freeSpace(dir)
}

// MinFree is the room that is left for others, whatever is copied.
const MinFree = minFree

// RemoveDumps removes all of an account's dumps, such as those that an earlier
// agent did not end.
func (h *Host) RemoveDumps(acct string) error { return os.RemoveAll(h.dir(acct, DatabasesDir)) }

// RemoveDump removes a database's files, when they are not whole.
func (h *Host) RemoveDump(acct, engine, name string) {
	files, _ := filepath.Glob(h.dir(acct, DatabasesDir, engine, name) + ".*") // a database's name has no pattern in it
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// roomy is a file that stops growing before the disk is full: other programs
// need it too.
type roomy struct {
	f    *os.File
	dir  string
	free func(dir string) (uint64, error)
	// left is what may be written until the disk is looked at again.
	left int
}

const lookAfter = 16 << 20

func (r *roomy) Write(p []byte) (int, error) {
	if r.left < len(p) {
		free, err := r.free(r.dir)
		if err != nil {
			return 0, err
		}
		if free < minFree {
			return 0, errors.New("there is not enough room on the server's disk for a copy of it")
		}
		r.left = max(lookAfter, len(p))
	}
	r.left -= len(p)
	return r.f.Write(p)
}

func (r *roomy) Close() error { return r.f.Close() }

func freeSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil //nolint:gosec // positive
}

// Resume lets an account's programs go on if a backup left them standing.
func (h *Host) Resume(ctx context.Context, acct string) error {
	return h.pauser().resume(ctx, acct, false)
}

// AtRest reports whether an account's programs stood still while its files were
// read, or it had none.
func (h *Host) AtRest(acct string) bool { return h.pauser().atRest(acct) }

func (h *Host) pauser() *pauser {
	p := newPauser(io.Discard)
	p.root = h.Root
	return p
}

// Forget removes a task's secrets, and what it was made from.
func (h *Host) Forget(acct string) error {
	var errs []error
	for _, name := range []string{TaskFile, PasswordFile, S3File, ConfigDir, RepositoryLink, DatabasesDir, PauseFile, lateFile, OwnDir} {
		errs = append(errs, os.RemoveAll(h.dir(acct, name)))
	}
	return errors.Join(errs...)
}

// maxResult is more than any result is large.
const maxResult = 1 << 20

// Result reads what the service left for a task; nil if it left nothing. The
// folder is the service's, so what is in it may be anything.
func (h *Host) Result(acct, id string) (*Result, error) {
	fd, err := unix.Open(h.dir(acct, OutDir, ResultFile), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil //nolint:nilnil // see above
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), ResultFile)
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("the backup's result is not a file")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxResult))
	if err != nil {
		return nil, err
	}
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("read the backup's result: %w", err)
	}
	if r.ID != id {
		return nil, nil //nolint:nilnil // an older one's
	}
	return &r, nil
}

// EnsureTool puts restic in place, and lets its service start.
func (h *Host) EnsureTool(ctx context.Context) error {
	if err := (policy.Policy{Root: h.Root}).Ensure(ctx); err != nil {
		return err
	}
	if err := h.Tool(ctx, runtimes.Restic); err != nil {
		return fmt.Errorf("restic, which makes and reads the backups, could not be downloaded: %w", err)
	}
	return nil
}
