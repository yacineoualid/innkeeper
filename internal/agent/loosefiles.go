// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/scan"
)

const (
	// looseDir has files that are in no project, while ClamAV looks at them.
	looseDir     = "var/lib/innkeeper/loose"
	looseService = "innkeeper-virus-loose.service"
	// mostLoose and mostLooseBytes bound what is looked at in one go.
	mostLoose      = 100
	mostLooseBytes = 64 << 20
	// looseFor is how long that may take: the unit ends it before.
	looseFor = 11 * time.Minute
)

// looseFiles has ClamAV look at files that are in no project (ADR-0054, decision 20).
type looseFiles struct {
	checks *fileChecks
	// start runs ClamAV over them, and waits for its end.
	start func(ctx context.Context) error
	log   *slog.Logger

	mu sync.Mutex
	// id is the look's. Its files are those that came for it, with their sizes.
	id      string
	files   map[uint32]int
	running bool
	// done has what it found.
	done *agentv1.CheckFilesResponse
}

func (l *looseFiles) dir(names ...string) string {
	return filepath.Join(append([]string{l.checks.host.Root, looseDir}, names...)...)
}

func (l *looseFiles) answer(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	r := req.GetCheckFiles()
	l.checks.mu.Lock()
	there := l.checks.clamav != nil
	l.checks.mu.Unlock()
	if !there || !l.checks.works() {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "ClamAV is not on this server")
	}
	out, err := l.step(ctx, r)
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CheckFiles{CheckFiles: out}}
}

func (l *looseFiles) step(ctx context.Context, r *agentv1.CheckFilesRequest) (*agentv1.CheckFilesResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.GetLookId() == "" {
		return nil, errors.New("this look has no name")
	}
	if l.id != r.GetLookId() {
		if l.running {
			return nil, errors.New("ClamAV looks at other files now")
		}
		if r.GetAdd() == nil {
			return nil, errors.New("this look is not there: the agent has started again, or another one began")
		}
		if err := l.begin(); err != nil {
			return nil, err
		}
		l.id, l.files, l.done = r.GetLookId(), map[uint32]int{}, nil
	}
	switch {
	case l.running:
		return &agentv1.CheckFilesResponse{Running: true}, nil
	case l.done != nil:
		return l.done, nil
	case r.GetAdd() != nil:
		return &agentv1.CheckFilesResponse{}, l.add(r.GetAdd())
	case r.GetRun():
		if len(l.files) == 0 {
			return nil, errors.New("there are no files to look at")
		}
		l.running = true
		go l.run(context.WithoutCancel(ctx), maps.Clone(l.files))
		return &agentv1.CheckFilesResponse{Running: true}, nil
	}
	return nil, errors.New("this look has not begun")
}

// begin makes the folders anew: ClamAV reads the one, and writes into the other.
func (l *looseFiles) begin() error {
	if err := os.RemoveAll(l.dir()); err != nil {
		return err
	}
	_, gid, err := l.checks.host.Owner()
	if err != nil {
		return err
	}
	for name, mode := range map[string]os.FileMode{"": 0o710, "in": 0o750, "out": 0o770} {
		dir := l.dir(name)
		if err := os.MkdirAll(dir, mode); err != nil {
			return err
		}
		if err := errors.Join(l.checks.host.Chown(dir, 0, gid), os.Chmod(dir, mode)); err != nil {
			return err
		}
	}
	return nil
}

func (l *looseFiles) add(p *agentv1.FilePart) error {
	size := len(p.GetContent())
	for _, n := range l.files {
		size += n
	}
	if _, ok := l.files[p.GetFile()]; !ok && len(l.files) >= mostLoose || size > mostLooseBytes {
		return errors.New("that is too much for one look")
	}
	_, gid, err := l.checks.host.Owner()
	if err != nil {
		return err
	}
	name := l.dir("in", strconv.FormatUint(uint64(p.GetFile()), 10))
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640) //nolint:gosec // for ClamAV's group
	if err != nil {
		return err
	}
	_, err = f.Write(p.GetContent())
	if err := errors.Join(err, f.Close(), l.checks.host.Chown(name, 0, gid), os.Chmod(name, 0o640)); err != nil { //nolint:gosec // as above
		return err
	}
	l.files[p.GetFile()] += len(p.GetContent())
	return nil
}

// run has ClamAV look, and deletes the files afterwards.
func (l *looseFiles) run(ctx context.Context, files map[uint32]int) {
	ctx, cancel := context.WithTimeout(ctx, looseFor)
	defer cancel()
	out := &agentv1.CheckFilesResponse{}
	found, err := l.look(ctx, files)
	if err != nil {
		l.log.WarnContext(ctx, "ClamAV could not look at files that somebody has sent", "error", err)
		out.Problem = oneLine(err)
	}
	for _, n := range slices.Sorted(maps.Keys(found)) {
		out.Found = append(out.Found, &agentv1.FoundVirus{File: n, Name: found[n]})
	}
	if err := os.RemoveAll(l.dir()); err != nil {
		l.log.WarnContext(ctx, "cannot delete files that ClamAV has looked at", "error", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.running, l.done = false, out
}

func (l *looseFiles) look(ctx context.Context, files map[uint32]int) (map[uint32]string, error) {
	if err := l.start(ctx); err != nil {
		return nil, fmt.Errorf("start ClamAV: %w", err)
	}
	log, err := os.Open(l.dir("out", scan.LogFile))
	if err != nil {
		return nil, err
	}
	defer func() { _ = log.Close() }()
	names, read, err := scan.Infected(log)
	if err != nil {
		return nil, err
	}
	// ClamAV leaves out what is empty.
	want := 0
	for _, size := range files {
		if size > 0 {
			want++
		}
	}
	if read < want {
		return nil, fmt.Errorf("ClamAV has read %d of %d files", read, want)
	}
	found := map[uint32]string{}
	for name, virus := range names {
		n, err := strconv.ParseUint(name, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("ClamAV names a file that is not there: %q", name)
		}
		found[uint32(n)] = virus
	}
	return found, nil
}
