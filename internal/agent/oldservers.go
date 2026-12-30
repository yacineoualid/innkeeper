// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// oldServers reach running servers with accounts that come here (ADR-0063). The key for
// each lies in a folder where only root reads. It is made here, and goes nowhere: not to
// the control plane, nor into a backup.
type oldServers struct {
	dir   string
	reach oldserver.Reacher
	panel oldserver.Panel
	log   *slog.Logger

	mu    sync.Mutex
	ctx   context.Context // of the background; nil before it
	lists []*listing      // the latest last
	// work are the folders on old servers in which something of ours goes on.
	work map[string]bool
	// folders are held while one of them is made, by the servers' IDs.
	folders map[string]*sync.Mutex
	// paces are how fast what is on each of them may come.
	paces map[string]*pace
}

const (
	oldServersDir = "old-servers"
	// maxLists is how many are kept, and listTimeout how long one may take. cPanel adds up
	// what each account takes.
	maxLists    = 50
	listTimeout = 30 * time.Minute
)

// listing is a look at what an old server has.
type listing struct {
	id, server string
	cancel     context.CancelFunc
	done       bool
	err        error
	list       []byte
}

func newOldServers(stateDir string) *oldServers {
	return &oldServers{
		dir: filepath.Join(stateDir, oldServersDir), reach: oldserver.Reacher{Log: slog.Default()}, panel: oldserver.CPanel{}, log: slog.Default(), work: map[string]bool{}, folders: map[string]*sync.Mutex{}, paces: map[string]*pace{},
	}
}

// begin lets lists begin.
func (o *oldServers) begin(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ctx = ctx
}

func (o *oldServers) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetMeetOldServer() != nil:
		return o.meet(ctx, req.GetMeetOldServer().GetServer()), true
	case req.GetStartOldServerList() != nil:
		return o.start(req.GetStartOldServerList()), true //nolint:contextcheck // it outlives the request
	case req.GetReadOldServerList() != nil:
		return o.read(req.GetReadOldServerList().GetId()), true
	case req.GetForgetOldServer() != nil:
		return o.forget(req.GetForgetOldServer().GetId()), true
	}
	return nil, false
}

// serverOf is an old server as it was asked for.
func serverOf(s *agentv1.OldServer) (oldserver.Server, error) {
	if err := checkID(s.GetId()); err != nil {
		return oldserver.Server{}, err
	}
	out := oldserver.Server{Host: s.GetHost(), Port: uint16(min(s.GetPort(), 1<<16-1)), Key: s.GetHostKey()} //nolint:gosec // bounded
	return out, out.Check()
}

func checkID(id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return errors.New("the ID is not valid")
	}
	return nil
}

func (o *oldServers) keyFile(id string) string { return filepath.Join(o.dir, id+".key") }

// folder is for the accounts that were fetched from a server.
func (o *oldServers) folder(id string) string { return filepath.Join(o.dir, id) }

// workFolders returns what oldserver.Packing calls Busy, and what ends that.
func (o *oldServers) workFolders() (busy func(string) bool, done func()) {
	var mine []string
	return func(folder string) bool {
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.work[folder] {
				return true
			}
			o.work[folder] = true
			mine = append(mine, folder)
			return false
		}, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			for _, f := range mine {
				delete(o.work, f)
			}
		}
}

// makes is held while a folder of ours is made on a server.
func (o *oldServers) makes(server string) sync.Locker {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.folders[server] == nil {
		o.folders[server] = &sync.Mutex{}
	}
	return o.folders[server]
}

// key returns the private key for a server, which is made if make is set.
func (o *oldServers) key(id string, orMake bool) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b, err := readTo(o.keyFile(id), 64<<10)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return b, err
	}
	if !orMake {
		return nil, fmt.Errorf("%w: this server has no key for it any longer", oldserver.ErrNotLetIn)
	}
	if err := errors.Join(os.MkdirAll(o.dir, 0o700), os.Chmod(o.dir, 0o700)); err != nil { //nolint:gosec // root alone
		return nil, err
	}
	private, _, err := oldserver.NewKey("innkeeper")
	if err != nil {
		return nil, err
	}
	return private, writeFileAtomic(o.keyFile(id), private)
}

func (o *oldServers) meet(ctx context.Context, q *agentv1.OldServer) *agentv1.AgentResponse {
	s, err := serverOf(q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	private, err := o.key(q.GetId(), true)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "make a key: "+oneLine(err))
	}
	public, err := oldserver.Public(private)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	out := &agentv1.MeetOldServerResponse{Key: public}
	met, err := o.reach.Meet(ctx, s)
	if err != nil {
		out.Problem, out.Trouble = sentences(oneLine(err)), troubleOf(err)
	} else {
		out.HostKey, out.Software, out.From = met.Key, met.Software, met.From.String()
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_MeetOldServer{MeetOldServer: out}}
}

func troubleOf(err error) agentv1.OldServerTrouble {
	return map[oldserver.Trouble]agentv1.OldServerTrouble{
		"": agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_UNSPECIFIED, oldserver.TroubleAway: agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY,
		oldserver.TroubleOther: agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER, oldserver.TroubleNotLetIn: agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN,
		oldserver.TroubleNoPanel: agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NO_PANEL, oldserver.TroubleElse: agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE,
	}[oldserver.TroubleOf(err)]
}

// connect connects to an old server that somebody has compared.
func (o *oldServers) connect(ctx context.Context, q *agentv1.OldServer) (*oldserver.Conn, error) {
	s, err := serverOf(q)
	if err != nil {
		return nil, err
	}
	private, err := o.key(q.GetId(), false)
	if err != nil {
		return nil, err
	}
	reach := o.reach
	reach.Came = o.pace(q).came
	return reach.Connect(ctx, s, private)
}

// pace is that of an old server, with the speed that was asked for last.
func (o *oldServers) pace(q *agentv1.OldServer) *pace {
	o.mu.Lock()
	defer o.mu.Unlock()
	p := o.paces[q.GetId()]
	if p == nil {
		p = &pace{}
		o.paces[q.GetId()] = p
	}
	p.set(q.GetBytesPerSecond())
	return p
}

// pace holds all connections to a server to one speed.
type pace struct {
	mu        sync.Mutex
	perSecond uint64 // 0 for as fast as it goes
	// next is when what came so far should have come.
	next time.Time
}

func (p *pace) set(perSecond uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.perSecond = perSecond
}

// came waits after so many bytes, if they came too fast.
func (p *pace) came(n int) {
	p.mu.Lock()
	if p.perSecond == 0 || n <= 0 {
		p.mu.Unlock()
		return
	}
	now := time.Now()
	if p.next.Before(now) {
		p.next = now
	}
	p.next = p.next.Add(time.Duration(float64(n) / float64(p.perSecond) * float64(time.Second)))
	wait := p.next.Sub(now)
	p.mu.Unlock()
	time.Sleep(min(wait, 10*time.Second))
}

func (o *oldServers) start(q *agentv1.StartOldServerListRequest) *agentv1.AgentResponse {
	s, err := serverOf(q.GetServer())
	if err == nil {
		err = checkID(q.GetId())
	}
	if err == nil && strings.TrimSpace(s.Key) == "" {
		err = errors.New("nobody has compared the old server's key")
	}
	if err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartOldServerList{StartOldServerList: &agentv1.StartOldServerListResponse{}}}
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.ctx == nil || o.ctx.Err() != nil:
		return refusal(agentv1.AgentError_CODE_BUSY, "the agent is starting: try again")
	case slices.ContainsFunc(o.lists, func(l *listing) bool { return l.id == q.GetId() }):
		return started
	case slices.ContainsFunc(o.lists, func(l *listing) bool { return l.server == q.GetServer().GetId() && !l.done }):
		return refusal(agentv1.AgentError_CODE_BUSY, "somebody is looking at this server already")
	}
	if len(o.lists) == maxLists {
		old := slices.IndexFunc(o.lists, func(l *listing) bool { return l.done })
		if old < 0 {
			return refusal(agentv1.AgentError_CODE_BUSY, "the agent is looking at many servers already")
		}
		o.lists = slices.Delete(o.lists, old, old+1)
	}
	ctx, cancel := context.WithTimeout(o.ctx, listTimeout)
	l := &listing{id: q.GetId(), server: q.GetServer().GetId(), cancel: cancel}
	o.lists = append(o.lists, l)
	go func() {
		defer cancel()
		b, err := o.list(ctx, q.GetServer())
		o.mu.Lock()
		defer o.mu.Unlock()
		l.done, l.list, l.err = true, b, err
	}()
	return started
}

func (o *oldServers) list(ctx context.Context, q *agentv1.OldServer) ([]byte, error) {
	c, err := o.connect(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	l, err := o.panel.List(ctx, c)
	if err != nil {
		return nil, err
	}
	b, err := packed(l)
	if err != nil {
		// Domains are most of it. The archives say them, too.
		for i := range l.Accounts {
			l.Accounts[i].Domains = nil
		}
		l.Notes = append(l.Notes, "There are so many domains that they are not listed.")
		b, err = packed(l)
	}
	return b, err
}

func (o *oldServers) read(id string) *agentv1.AgentResponse {
	o.mu.Lock()
	defer o.mu.Unlock()
	i := slices.IndexFunc(o.lists, func(l *listing) bool { return l.id == id })
	if i < 0 {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this look: look again")
	}
	l := o.lists[i]
	out := &agentv1.ReadOldServerListResponse{Done: l.done, List: l.list, Trouble: troubleOf(l.err)}
	if l.err != nil {
		out.Problem = sentences(oneLine(l.err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadOldServerList{ReadOldServerList: out}}
}

// forget removes the key for a server, and ends what goes on with it.
func (o *oldServers) forget(id string) *agentv1.AgentResponse {
	if err := checkID(id); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.lists = slices.DeleteFunc(o.lists, func(l *listing) bool {
		if l.server == id {
			l.cancel()
		}
		return l.server == id
	})
	delete(o.paces, id)
	if err := errors.Join(os.RemoveAll(o.keyFile(id)), os.RemoveAll(o.folder(id))); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ForgetOldServer{ForgetOldServer: &agentv1.ForgetOldServerResponse{}}}
}
