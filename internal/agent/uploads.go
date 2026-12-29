// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
)

// Customers upload the archive of their old host in parts (ADR-0066). It lies in a folder
// of ours, where none of their programs can change it while it is read. The file itself is
// all that is known of an upload: its length says where to go on.

const (
	uploadsDir = "uploads"
	// maxPart is the longest part, so that a message has room for it.
	maxPart = 512 << 10
)

// uploads are the archives that customers uploaded.
type uploads struct {
	folder string
	// space says how much room the folder's disk has left, and how large it is.
	space func(dir string) (free, size uint64, err error)
	mu    sync.Mutex
}

func spaceOf(dir string) (free, size uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), nil //nolint:gosec // not negative
}

// path is where an upload is.
func (u *uploads) path(id string) (string, error) {
	if x, err := uuid.Parse(id); err != nil || x.String() != id {
		return "", errors.New("the archive's ID is not valid")
	}
	return filepath.Join(u.folder, id), nil
}

// whole is where an upload is that is there.
func (u *uploads) whole(id string) (string, error) {
	p, err := u.path(id)
	if err != nil {
		return "", err
	}
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("the archive is not there any more: upload it again")
	}
	return p, nil
}

func (u *uploads) take(q *agentv1.UploadArchiveRequest) *agentv1.AgentResponse {
	p, err := u.path(q.GetId())
	if err != nil || len(q.GetData()) > maxPart || q.GetSize() == 0 {
		return refusal(agentv1.AgentError_CODE_INVALID, "the part of the archive is not valid")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	have, err := u.write(p, q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_UploadArchive{UploadArchive: &agentv1.UploadArchiveResponse{Have: have}}}
}

// errNoRoom does not say how much there is: that is nobody's business.
var errNoRoom = errors.New("the server has no room for an archive of this size: ask who runs it")

func (u *uploads) write(p string, q *agentv1.UploadArchiveRequest) (have uint64, err error) {
	if err := os.MkdirAll(u.folder, 0o700); err != nil {
		return 0, err
	}
	if fi, err := os.Lstat(p); err == nil {
		have = uint64(max(fi.Size(), 0)) //nolint:gosec // not negative
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	free, size, err := u.space(u.folder)
	if err != nil {
		return 0, err
	}
	// Others need room, too: a tenth of the disk stays free, whatever comes.
	if left := q.GetSize() - min(have, q.GetSize()); free < left || free-left < max(size/10, backup.MinFree) {
		return have, errNoRoom
	}
	n := uint64(len(q.GetData()))
	if n == 0 || q.GetOffset() != have {
		return have, nil
	}
	if have+n > q.GetSize() {
		return have, errors.New("the archive is longer than was said")
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND|unix.O_NOFOLLOW, 0o600) //nolint:gosec // its name was checked
	if err != nil {
		return have, err
	}
	_, err = f.Write(q.GetData())
	if err == nil && have+n == q.GetSize() {
		err = f.Sync() // from now on, somebody counts on it
	}
	if err != nil {
		// Without a half part at its end.
		return have, errors.Join(fmt.Errorf("the archive could not be written: %w", err), f.Truncate(int64(have)), f.Close()) //nolint:gosec // a file's size
	}
	return have + n, f.Close()
}

// remove deletes an upload, if it is there.
func (u *uploads) remove(id string) error {
	p, err := u.path(id)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
