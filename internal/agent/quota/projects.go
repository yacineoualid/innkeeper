// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Project is one whose files count together. Its user's ID is their mark.
type Project struct {
	Name string
	ID   uint32
	// Folders have its files: its home first, then those of its containers.
	Folders []string
	// Limit is the space that it may use, in bytes; 0 has no limit of its own.
	Limit uint64
}

const (
	// perFile is the space for which a project may have one file, as ext4 has
	// them: whoever has a limit cannot use up the disk's files instead.
	perFile = 16 << 10
	// markedFile has the folders that were looked through to the end.
	markedFile = stateDir + "/marked.json"
	// Every is how often projects are held to what the disk has left.
	Every = 10 * time.Second
	// again is how long a project waits whose files could not all be marked.
	again = 10 * time.Minute
)

// The reserve is the last part of the disk, which projects cannot use: the
// databases and the system need it (ADR-0031, decision 9).
const (
	reservePart  = 20 // one of so many parts
	leastReserve = 2 << 30
	mostReserve  = 20 << 30
)

func reserve(size uint64) uint64 { return min(max(size/reservePart, leastReserve), mostReserve) }

// room is what all projects together may still use.
type room struct{ bytes, files uint64 }

// left is what a file system has for projects.
func left(st *unix.Statfs_t) room {
	block := uint64(st.Bsize) //nolint:gosec // positive
	less := func(free, kept uint64) uint64 { return free - min(free, kept) }
	r := room{bytes: less(st.Bavail*block, reserve(st.Blocks*block)), files: less(st.Ffree, st.Files/reservePart)}
	if st.Files == 0 {
		r.files = 1 << 40 // it does not count them
	}
	return r
}

// limits are what a project may use: its own limit, but not more than it has
// and the disk has left. None of them is 0, which would be no limit.
func limits(own uint64, u Use, r room) (bytes, files uint64) {
	bytes, files = u.Bytes+r.bytes, u.Files+r.files
	if own > 0 {
		bytes, files = min(bytes, own), min(files, own/perFile)
	}
	return max((bytes+1023)>>10<<10, 1024), max(files, 1)
}

// near says whether the kernel's limit is close enough to the one wanted. What
// the disk has left changes all the time; a project's own limit is exact.
func near(have, want, own, slack uint64) bool {
	if have == want {
		return true
	}
	return have != 0 && want != own && max(have, want)-min(have, want) <= slack/32
}

// Kernel has the calls that Projects makes; tests use a fake.
type Kernel interface {
	Use(dev string, id uint32) (Use, error)
	Limit(dev string, id uint32, bytes, files uint64) error
	Marked(dir string, id uint32) (bool, error)
	Mark(ctx context.Context, dir string, id uint32) error
	Space(dir string) (unix.Statfs_t, error)
}

type realKernel struct{}

func (realKernel) Use(dev string, id uint32) (Use, error) { return kernelUse(dev, id) }
func (realKernel) Limit(dev string, id uint32, bytes, files uint64) error {
	return kernelLimit(dev, id, bytes, files)
}
func (realKernel) Marked(dir string, id uint32) (bool, error) { return kernelMarked(dir, id) }
func (realKernel) Mark(ctx context.Context, dir string, id uint32) error {
	return markTree(ctx, dir, id)
}

func (realKernel) Space(dir string) (st unix.Statfs_t, err error) {
	err = unix.Statfs(dir, &st)
	return st, err
}

// Projects holds a server's projects to their disk space.
type Projects struct {
	Host   *Host
	Kernel Kernel
	Now    func() time.Time

	mu sync.Mutex
	// use is what each project has, as of the last time. Those whose files are
	// not all marked are not in it.
	use map[uint32]Use
	// wrong is why files of projects have no mark, and since when.
	wrong map[uint32]problem

	// done are the folders in markedFile, and what they count for; nil until
	// it is read.
	done map[string]uint32
}

type problem struct {
	at   time.Time
	name string
	err  error
}

// NewProjects returns the Projects of a real server.
func NewProjects(h *Host) *Projects {
	return &Projects{Host: h, Kernel: realKernel{}, Now: time.Now}
}

// Uses returns what each project has on the disk. It is empty on a server
// without quotas.
func (p *Projects) Uses() map[uint32]Use {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.use)
}

// Problem says which projects' files could not all be marked, as sentences.
func (p *Projects) Problem() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	text := ""
	for _, w := range slices.SortedFunc(maps.Values(p.wrong), func(a, b problem) int { return cmp.Compare(a.name, b.name) }) {
		text += fmt.Sprintf(" Not all files of %s are counted: %v.", w.name, w.err)
	}
	if text == "" {
		return ""
	}
	return text[1:]
}

// Hold gives projects their limits, for what the disk has left now, and returns
// those whose files must be marked first. On a server without quotas it does
// nothing.
func (p *Projects) Hold(list []Project) ([]Project, error) {
	m, err := p.Host.homes()
	if err != nil {
		return nil, err
	}
	on, err := p.Host.on(m)
	if err != nil || !on {
		p.mu.Lock()
		p.use = nil
		p.mu.Unlock()
		return nil, err
	}
	if err := p.known(list); err != nil {
		return nil, err
	}
	st, err := p.Kernel.Space(p.Host.path(Homes))
	if err != nil {
		return nil, fmt.Errorf("read the free disk space: %w", err)
	}
	r, dev, use := left(&st), m.block(), map[uint32]Use{}
	var todo []Project
	var errs []error
	for _, pr := range list {
		home, all, err := p.marks(pr)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !all {
			todo = append(todo, pr)
		}
		if !home {
			continue // what it has is not known
		}
		u, err := p.Kernel.Use(dev, pr.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		bytes, files := limits(pr.Limit, u, r)
		if !near(u.BytesLimit, bytes, pr.Limit, r.bytes) || !near(u.FilesLimit, files, pr.Limit/perFile, r.files) {
			if err := p.Kernel.Limit(dev, pr.ID, bytes, files); err != nil {
				errs = append(errs, err)
				continue
			}
			u.BytesLimit, u.FilesLimit = bytes, files
		}
		use[pr.ID] = u
	}
	p.mu.Lock()
	was := p.use
	p.use = use
	p.mu.Unlock()
	for id := range was {
		if !slices.ContainsFunc(list, func(pr Project) bool { return pr.ID == id }) {
			// It is gone, or about to be.
			errs = append(errs, p.Kernel.Limit(dev, id, 0, 0))
		}
	}
	return p.waited(todo), errors.Join(errs...)
}

// waited leaves out the projects whose files could not be marked a short while
// ago.
func (p *Projects) waited(todo []Project) []Project {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(todo, func(pr Project) bool {
		w, failed := p.wrong[pr.ID]
		return failed && p.Now().Sub(w.at) < again
	})
}

// marks says whether a project's home was marked to the end, and whether all
// its folders were. One that is not there needs no mark.
func (p *Projects) marks(pr Project) (home, all bool, err error) {
	all = true
	for i, dir := range pr.Folders {
		if _, err := os.Lstat(p.Host.path(dir)); errors.Is(err, fs.ErrNotExist) {
			if i == 0 {
				return false, true, nil // it is not made yet
			}
			continue
		}
		// It may be another folder than the one that was marked.
		ok, err := p.Kernel.Marked(p.Host.path(dir), pr.ID)
		if err != nil {
			return false, false, err
		}
		ok = ok && p.isDone(dir, pr.ID)
		if i == 0 {
			home = ok
		}
		all = all && ok
	}
	return home, all, nil
}

func (p *Projects) isDone(dir string, id uint32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done[dir] == id
}

// Mark has all files of a project count for it.
func (p *Projects) Mark(ctx context.Context, pr Project) error {
	for _, dir := range pr.Folders {
		if _, err := os.Lstat(p.Host.path(dir)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if ok, err := p.Kernel.Marked(p.Host.path(dir), pr.ID); err == nil && ok && p.isDone(dir, pr.ID) {
			continue
		}
		err := p.Kernel.Mark(ctx, p.Host.path(dir), pr.ID)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.mu.Lock()
		if err != nil {
			if p.wrong == nil {
				p.wrong = map[uint32]problem{}
			}
			p.wrong[pr.ID] = problem{at: p.Now(), name: pr.Name, err: err}
			p.mu.Unlock()
			return err
		}
		delete(p.wrong, pr.ID)
		if p.done == nil {
			p.done = map[string]uint32{}
		}
		p.done[dir] = pr.ID
		err = p.save()
		p.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// known reads which folders were marked to the end, the first time, and forgets
// those of projects that are gone.
func (p *Projects) known(list []Project) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done == nil {
		p.done = map[string]uint32{}
		b, err := os.ReadFile(p.Host.path(markedFile))
		if err == nil {
			err = json.Unmarshal(b, &p.done)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			p.done = map[string]uint32{} // they are looked through again
		}
	}
	stay := map[string]uint32{}
	for _, pr := range list {
		for _, dir := range pr.Folders {
			stay[dir] = pr.ID
		}
	}
	n := len(p.done)
	maps.DeleteFunc(p.done, func(dir string, id uint32) bool { return stay[dir] != id })
	maps.DeleteFunc(p.wrong, func(id uint32, _ problem) bool {
		return !slices.ContainsFunc(list, func(pr Project) bool { return pr.ID == id })
	})
	if len(p.done) == n {
		return nil
	}
	return p.save()
}

// save writes markedFile; the caller holds the lock.
func (p *Projects) save() error {
	b, err := json.Marshal(p.done)
	if err != nil {
		return err
	}
	return sysfile.Write(p.Host.path(markedFile), append(b, '\n'), 0o644)
}
