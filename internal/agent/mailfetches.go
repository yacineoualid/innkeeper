// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailfetch"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// fetches bring the mail of mailboxes on other servers here (ADR-0061). They are only
// in memory: after a restart of the agent, the control plane asks anew, and Dovecot goes
// on where it was, as the image is still there.
type fetches struct {
	// fetch makes an image, and image opens the place for it.
	fetch func(ctx context.Context, t mailfetch.Task, image string, uid uint32, read func(bytes uint64)) error
	image func(box mailserver.Mailbox) (mailImage, error)
	// sweep ends what an earlier agent left.
	sweep func(ctx context.Context) error
	// objects are the node's.
	objects func(kind string) []*agentv1.DesiredObject
	// moving reports whether a project is being filled from another server; nil for never.
	moving func(acct string) bool
	log    *slog.Logger

	mu sync.Mutex
	// ctx is that of the background; nil before it.
	ctx context.Context
	all []*fetching // the latest last
}

// mailImage is a mailserver.Image.
type mailImage interface {
	Folder() string
	From(source string) error
	Bring(ctx context.Context, size uint64) (mailserver.Brought, error)
	Forget() error
	Close() error
}

const (
	// maxFetches is how many go on at once, of which one for each project. The old
	// server and this one have others to serve.
	maxFetches = 2
	// keptFetches is how many are remembered.
	keptFetches = 200
)

// fetching is a fetch.
type fetching struct {
	id   string
	box  mailserver.Mailbox
	size uint64

	cancel context.CancelFunc
	done   chan struct{}
	at     string
	bytes  uint64
	result *agentv1.FetchResult
}

const (
	atFetching = "fetching"
	atPlacing  = "placing"
)

func newFetches(server *mailserver.Server) *fetches {
	f := &mailfetch.Fetcher{Root: "/"}
	return &fetches{
		fetch: f.Fetch, sweep: f.Sweep, log: slog.Default(),
		image: func(box mailserver.Mailbox) (mailImage, error) { return server.Image(box) },
	}
}

// begin lets fetches begin, once nothing of an earlier agent's goes on.
func (f *fetches) begin(ctx context.Context) {
	if err := f.sweep(ctx); err != nil {
		f.log.Error("end the fetches of mail that an earlier agent left", "error", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ctx = ctx
}

func (f *fetches) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetStartFetch() != nil:
		return f.start(req.GetStartFetch()), true
	case req.GetReadFetch() != nil:
		return f.read(req.GetReadFetch().GetId()), true
	case req.GetEndFetch() != nil:
		return f.end(req.GetEndFetch()), true
	}
	return nil, false
}

// find returns a mailbox of the desired state.
func (f *fetches) find(acct, id string) (box mailserver.Mailbox, size uint64, ok bool) {
	for _, o := range f.objects(post.DomainKind) {
		d := o.GetMailDomain()
		if o.GetDeleted() || d.GetAccount() != acct || acct == "" {
			continue
		}
		for _, b := range d.GetMailboxes() {
			if b.GetId() == id {
				return mailserver.Mailbox{Project: acct, UID: d.GetUid(), ID: id, Address: b.GetName() + "@" + d.GetName()}, b.GetSizeBytes(), true
			}
		}
	}
	return box, 0, false
}

func (f *fetches) start(q *agentv1.StartFetchRequest) *agentv1.AgentResponse {
	if u, err := uuid.Parse(q.GetId()); err != nil || u.String() != q.GetId() {
		return refusal(agentv1.AgentError_CODE_INVALID, "the fetch's ID is not valid")
	}
	t := mailfetch.Task{Host: q.GetHost(), Port: uint16(min(q.GetPort(), 1<<16-1)), User: q.GetUser(), Password: q.GetPassword()} //nolint:gosec // bounded
	if err := t.Check(); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartFetch{StartFetch: &agentv1.StartFetchResponse{}}}
	box, size, ok := f.find(q.GetAccount(), q.GetMailbox())
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.ctx == nil || f.ctx.Err() != nil:
		return refusal(agentv1.AgentError_CODE_BUSY, "the agent is starting: try again")
	case slices.ContainsFunc(f.all, func(o *fetching) bool { return o.id == q.GetId() }):
		return started
	case !ok:
		return refusal(agentv1.AgentError_CODE_BUSY, "the mailbox is not on the server yet")
	case heldAccounts(f.objects)[q.GetAccount()], f.moving != nil && f.moving(q.GetAccount()):
		return refusal(agentv1.AgentError_CODE_BUSY, "the project is being filled")
	}
	on := 0
	for _, o := range f.all {
		if o.result != nil {
			continue
		}
		on++
		if o.box.ID == box.ID {
			// Somebody entered something else. The control plane asks again.
			o.cancel()
			return refusal(agentv1.AgentError_CODE_BUSY, "the fetch before is being ended")
		}
		if o.box.Project == box.Project {
			return refusal(agentv1.AgentError_CODE_BUSY, "mail of another mailbox of the project is being fetched")
		}
	}
	if on >= maxFetches {
		return refusal(agentv1.AgentError_CODE_BUSY, "mail of other projects is being fetched")
	}
	if len(f.all) >= keptFetches {
		i := slices.IndexFunc(f.all, func(o *fetching) bool { return o.result != nil })
		f.all = slices.Delete(f.all, i, i+1)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	o := &fetching{id: q.GetId(), box: box, size: size, cancel: cancel, done: make(chan struct{}), at: atFetching}
	f.all = append(f.all, o)
	go f.run(ctx, o, t)
	return started
}

// run does a fetch, and says what came of it.
func (f *fetches) run(ctx context.Context, o *fetching, t mailfetch.Task) {
	defer close(o.done)
	defer o.cancel()
	began := time.Now()
	res, err := f.bring(ctx, o, t)
	if err != nil {
		res.Problem = sentences(oneLine(err))
		if ctx.Err() != nil {
			res.Problem = "It was ended."
		}
	}
	f.log.Info("fetched mail from another server", "account", o.box.Project, "mailbox", o.box.ID, "problem", res.GetProblem(), "messages", res.GetMessages(), "took", time.Since(began).Round(time.Second))
	// Last of all: whoever hears of it may count on nothing going on any more.
	f.mu.Lock()
	o.result = res
	f.mu.Unlock()
}

func (f *fetches) bring(ctx context.Context, o *fetching, t mailfetch.Task) (*agentv1.FetchResult, error) {
	res := &agentv1.FetchResult{}
	image, err := f.image(o.box)
	if err != nil {
		return res, err
	}
	defer func() { _ = image.Close() }()
	uid, err := post.UserID(o.box.UID)
	if err != nil {
		return res, err
	}
	if err := image.From(t.User + " at " + t.Host); err != nil {
		return res, err
	}
	fetched := f.fetch(ctx, t, image.Folder(), uid, func(n uint64) {
		f.mu.Lock()
		o.bytes = n
		f.mu.Unlock()
	})
	if fetched != nil {
		// What came before it broke off is not looked at: it may lack folders, and marks.
		return res, fetched
	}
	f.mu.Lock()
	o.at = atPlacing
	f.mu.Unlock()
	// It may be another size by now, or gone.
	box, size, ok := f.find(o.box.Project, o.box.ID)
	if !ok {
		return res, errors.New("the mailbox is not there any more")
	}
	o.box.Address = box.Address
	b, err := image.Bring(ctx, size)
	res.There = b.There
	if err != nil {
		return res, err
	}
	res.Messages, res.Bytes, res.Same = b.Messages, b.Bytes, b.Same
	return res, nil
}

func (f *fetches) read(id string) *agentv1.AgentResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.all, func(o *fetching) bool { return o.id == id })
	if i < 0 {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this fetch")
	}
	o := f.all[i]
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadFetch{ReadFetch: &agentv1.ReadFetchResponse{At: o.at, Bytes: o.bytes, Result: o.result}}}
}

// end ends what goes on for a mailbox, and waits for that.
func (f *fetches) end(q *agentv1.EndFetchRequest) *agentv1.AgentResponse {
	f.mu.Lock()
	var on []*fetching
	for _, o := range f.all {
		if o.result == nil && o.box.Project == q.GetAccount() && o.box.ID == q.GetMailbox() {
			o.cancel()
			on = append(on, o)
		}
	}
	f.mu.Unlock()
	for _, o := range on {
		select {
		case <-o.done:
		case <-time.After(20 * time.Second):
			return refusal(agentv1.AgentError_CODE_BUSY, "it is still ending")
		}
	}
	if q.GetForget() {
		if box, _, ok := f.find(q.GetAccount(), q.GetMailbox()); ok {
			image, err := f.image(box)
			if err == nil {
				err = errors.Join(image.Forget(), image.Close())
			}
			if err != nil {
				return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
			}
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EndFetch{EndFetch: &agentv1.EndFetchResponse{}}}
}

// goesOn reports whether mail of a mailbox is being fetched.
func (f *fetches) goesOn(box string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.all, func(o *fetching) bool { return o.result == nil && o.box.ID == box })
}

// boxes are all mailboxes that there are, by their projects.
func (f *fetches) boxes() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, o := range f.objects(post.DomainKind) {
		d := o.GetMailDomain()
		if o.GetDeleted() || d == nil {
			continue
		}
		if out[d.GetAccount()] == nil {
			out[d.GetAccount()] = map[string]bool{}
		}
		for _, b := range d.GetMailboxes() {
			out[d.GetAccount()][b.GetId()] = true
		}
	}
	return out
}
