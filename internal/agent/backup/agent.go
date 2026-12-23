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
	"time"

	"golang.org/x/sys/unix"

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
	Chown func(name string, uid, gid int) error
	// HTTP reaches buckets when a place is tried.
	HTTP *http.Client
	Now  func() time.Time
}

// NewHost returns the Host of a real server.
func NewHost(tool func(ctx context.Context, tool string) error) *Host {
	return &Host{
		Root: "/", Tool: tool, Owner: lookupUser, Chown: os.Chown, Now: time.Now,
		// No redirects: a signed request is for one address.
		HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func lookupUser() (uid, gid int, err error) {
	u, err := user.Lookup(User)
	if err != nil {
		return 0, 0, fmt.Errorf("the %s user is missing: install the innkeeper-agent package again", User)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	return uid, gid, errors.Join(err1, err2)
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
// account. repository is the project's ID.
func (h *Host) Prepare(t Task, p Place, repository, password string, configuration []byte) error {
	uid, gid, err := h.Owner()
	if err != nil {
		return err
	}
	link := ""
	s3 := ""
	if p.S3 != nil {
		if err := p.S3.check(); err != nil {
			return err
		}
		t.Repository, t.Region, s3 = p.S3.repository(repository), p.S3.Region, p.S3.credentials()
		// The place was tried through it.
		for _, name := range []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
			if v := os.Getenv(name); v != "" {
				t.Proxy = append(t.Proxy, name+"="+v)
			}
		}
	} else {
		if link, err = prepareDirectory(h.Root, p.Directory, repository, uid, gid, h.Chown); err != nil {
			return err
		}
		t.Repository = insideRepository
	}
	task, err := json.Marshal(t)
	if err != nil {
		return err
	}
	for _, d := range []string{ConfigDir, OutDir} {
		if err := os.RemoveAll(h.dir(t.Account, d)); err != nil {
			return err
		}
		if err := os.MkdirAll(h.dir(t.Account, d), 0o700); err != nil {
			return err
		}
	}
	if err := h.Chown(h.dir(t.Account, OutDir), uid, gid); err != nil {
		return err
	}
	if err := os.Remove(h.dir(t.Account, RepositoryLink)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if link != "" {
		if err := os.Symlink(link, h.dir(t.Account, RepositoryLink)); err != nil {
			return err
		}
	}
	for name, body := range map[string][]byte{
		filepath.Join(ConfigDir, ConfigFile): configuration,
		TaskFile:                             task, PasswordFile: []byte(password), S3File: []byte(s3),
	} {
		if err := os.WriteFile(h.dir(t.Account, name), body, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Forget removes a task's secrets, and what it was made from.
func (h *Host) Forget(acct string) error {
	var errs []error
	for _, name := range []string{TaskFile, PasswordFile, S3File, ConfigDir, RepositoryLink} {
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

// EnsureTool puts restic in place.
func (h *Host) EnsureTool(ctx context.Context) error { return h.Tool(ctx, runtimes.Restic) }
