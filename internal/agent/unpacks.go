// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/unpack"
)

const (
	// maxUnpacks is how many files a server unpacks at once. More wait for their turn.
	maxUnpacks = 3
	// unpackLimit is how long one may take, and unpackKept for how long its end is remembered.
	unpackLimit = 30 * time.Minute
	unpackKept  = time.Hour
	// maxUnpackLine is the longest line that is read of what it says.
	maxUnpackLine = 64 << 10
	// selfPath is this program, as a project's cage shows it.
	selfPath = "/usr/bin/innkeeperd"
)

// unpacks put what is in ZIP files into new sites (ADR-0081). A file comes from a customer, so the agent does
// not open it: it runs itself anew as the project, in its cage, and reads how far that is.
type unpacks struct {
	objects func(kind string) []*agentv1.DesiredObject
	// run unpacks as an account, and returns once it has ended. Tests replace it.
	run   func(ctx context.Context, uid uint32, args []string, out io.Writer) error
	now   func() time.Time
	log   *slog.Logger
	slots chan struct{}

	mu   sync.Mutex
	jobs map[string]*unpackJob
}

type unpackJob struct {
	progress *agentv1.UnpackProgress
	ended    time.Time // zero while it goes on
}

func newUnpacks(sd Systemd, log *slog.Logger) *unpacks {
	return &unpacks{
		run: func(ctx context.Context, uid uint32, args []string, out io.Writer) error {
			//nolint:contextcheck // it is stopped when ctx ends
			sh := inCage(sd, uid, "innkeeper-unpack-"+randomHex(6), "TERM=dumb", append([]string{"--", selfPath}, args...)...)
			return runUnpack(ctx, sh, nil, out)
		},
		now: time.Now, log: log, slots: make(chan struct{}, maxUnpacks), jobs: map[string]*unpackJob{},
	}
}

// answer answers the two requests about unpacking. A job outlives its request.
func (u *unpacks) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if q := req.GetStartUnpack(); q != nil {
		return u.start(q), true
	}
	if q := req.GetReadUnpack(); q != nil {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadUnpack{ReadUnpack: &agentv1.ReadUnpackResponse{
			Progress: u.read(q.GetAccount(), q.GetSite()),
		}}}, true
	}
	return nil, false
}

// siteFor is a site of this server's that an account has.
func (u *unpacks) siteFor(acct string, uid uint32, name string) *agentv1.SiteSpec {
	if u.objects == nil {
		return nil
	}
	for _, o := range u.objects(site.Kind) {
		if spec, bad := siteOf(o); bad == nil && !o.GetDeleted() && spec.GetAccount() == acct && spec.GetUid() == uid && spec.GetName() == name {
			return spec
		}
	}
	return nil
}

func (u *unpacks) start(q *agentv1.StartUnpackRequest) *agentv1.AgentResponse {
	acct, uid, home := q.GetAccount(), q.GetUid(), account.Home(q.GetAccount())
	switch {
	case account.CheckName(acct) != nil || account.CheckUID(uid) != nil || site.CheckName(q.GetSite()) != nil:
		return refusal(agentv1.AgentError_CODE_INVALID, "the project or the site is not valid")
	case path.Clean(q.GetFile()) != q.GetFile() || !strings.HasPrefix(q.GetFile(), home+"/") || strings.ContainsRune(q.GetFile(), 0):
		return refusal(agentv1.AgentError_CODE_INVALID, "the file is not in the project's home")
	}
	spec := u.siteFor(acct, uid, q.GetSite())
	if spec == nil {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "this server has no such site yet")
	}
	if spec.GetKind() == site.KindApp {
		return refusal(agentv1.AgentError_CODE_INVALID, "an app answers for this site, so it has no files of its own")
	}
	empty := sha256.Sum256([]byte(placeholder(spec)))
	args := []string{unpack.Verb, "-file", q.GetFile(), "-root", spec.GetDocumentRoot(), "-empty", hex.EncodeToString(empty[:])}
	// Whoever chose a folder of their own may have anything around it.
	if spec.GetDocumentRoot() == site.DocumentRoot(acct, spec.GetName(), "") {
		args = append(args, "-beside", path.Dir(spec.GetDocumentRoot()))
	}
	key := acct + "/" + q.GetSite()
	u.mu.Lock()
	defer u.mu.Unlock()
	for k, j := range u.jobs {
		if !j.ended.IsZero() && u.now().Sub(j.ended) > unpackKept {
			delete(u.jobs, k)
		}
	}
	if j := u.jobs[key]; j != nil && j.ended.IsZero() {
		return refusal(agentv1.AgentError_CODE_BUSY, "a file is being unpacked into this site already")
	}
	j := &unpackJob{progress: &agentv1.UnpackProgress{State: agentv1.UnpackProgress_STATE_RUNNING}}
	u.jobs[key] = j
	go u.work(j, acct, uid, args)
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartUnpack{StartUnpack: &agentv1.StartUnpackResponse{}}}
}

// read is how the last one of a site does; nil if there was none.
func (u *unpacks) read(acct, name string) *agentv1.UnpackProgress {
	u.mu.Lock()
	defer u.mu.Unlock()
	if j := u.jobs[acct+"/"+name]; j != nil {
		return j.progress // it is not changed, but another one takes its place
	}
	return nil
}

func (u *unpacks) work(j *unpackJob, acct string, uid uint32, args []string) {
	u.slots <- struct{}{}
	defer func() { <-u.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), unpackLimit)
	defer cancel()
	r, w := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := u.run(ctx, uid, args, w)
		ended <- errors.Join(err, w.Close())
	}()
	var last *agentv1.UnpackProgress
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, maxUnpackLine)
	for lines.Scan() {
		var p unpack.Progress
		if json.Unmarshal(lines.Bytes(), &p) != nil {
			continue
		}
		last = progressOf(p)
		if last.GetState() != agentv1.UnpackProgress_STATE_RUNNING {
			continue // it is over once the helper has ended as well
		}
		u.mu.Lock()
		j.progress = last
		u.mu.Unlock()
	}
	_ = r.CloseWithError(lines.Err())
	err := <-ended
	if last.GetState() != agentv1.UnpackProgress_STATE_DONE && last.GetState() != agentv1.UnpackProgress_STATE_FAILED {
		why := "It stopped before all of it was there. Try again."
		if ctx.Err() != nil {
			why = "It took longer than half an hour. Bring it with a program, over SFTP."
		}
		last = &agentv1.UnpackProgress{State: agentv1.UnpackProgress_STATE_FAILED, Problem: why}
		u.log.Warn("could not unpack a file into a site", "account", acct, "error", err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	j.progress, j.ended = last, u.now()
}

// progressOf is what the helper says, bounded: it runs as the project, whose programs may say anything.
func progressOf(p unpack.Progress) *agentv1.UnpackProgress {
	names := func(all []string) []string {
		var out []string
		for _, n := range all[:min(len(all), 20)] {
			out = append(out, bounded(n, 200))
		}
		return out
	}
	count := func(n int) uint32 { return uint32(max(0, min(n, 1<<30))) } //nolint:gosec // bounded
	size := func(n int64) uint64 { return uint64(max(0, n)) }            //nolint:gosec // not negative
	out := &agentv1.UnpackProgress{
		State: agentv1.UnpackProgress_STATE_RUNNING, Files: count(p.Files), AllFiles: count(p.AllFiles), Bytes: size(p.Bytes), AllBytes: size(p.AllBytes),
		FirstPage: bounded(p.FirstPage, 200), LeftOut: names(p.LeftOut), LeftOutCount: count(p.Left), Beside: names(p.Beside),
	}
	switch {
	case p.Problem != "":
		out.State, out.Problem = agentv1.UnpackProgress_STATE_FAILED, bounded(p.Problem, 500)
	case p.Done:
		out.State = agentv1.UnpackProgress_STATE_DONE
	}
	return out
}

// bounded is a text of others, in valid letters, and not too long.
func bounded(s string, most int) string {
	s = strings.ToValidUTF8(s, "?")
	if r := []rune(s); len(r) > most {
		return string(r[:most])
	}
	return s
}
