// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// oldTasks do on an old server what a switch needs (ADR-0064), one account at a time.
type oldTasks struct {
	old *oldServers
	// here returns what our own web server answers to a question, if a visitor gets to it.
	here func(ctx context.Context, host, question string) (string, error)
	// ours is our own web server, which shows us closed sites, too.
	ours func(ctx context.Context) (s comparison.Server, has func(host string) bool, err error)
	// web has the ports of the old web server, with and without encryption, and ports those
	// of ours.
	web   [2]string
	ports [2]uint16
	// settle is how long requests may take that are under way when a pause begins, patience how long the old web
	// server may take to do as it was told, and soon how long its answer to one that it would answer itself.
	settle, patience, soon time.Duration

	mu  sync.Mutex
	ctx context.Context // of the background; nil before it
	all []*oldTask      // the latest last
	// restarts are for the old servers, by their IDs: each reads its settings again for one account at a time.
	restarts map[string]*sync.Mutex
}

const (
	maxOldTasks    = 100
	oldTaskTimeout = 15 * time.Minute
	// maxPause is the longest pause that can be asked for: until the end of the switch, or
	// for good.
	maxPause = 10 * 365 * 24 * time.Hour
	// pauseAfter is how long an account stays paused if it cannot be led on. Its project is
	// open here by then, so nobody may write over there any more.
	pauseAfter = maxPause
)

type oldTask struct {
	id, account string
	done        bool
	err         error
	result      []byte
}

func newOldTasks(old *oldServers) *oldTasks {
	return &oldTasks{old: old, here: edgeapi.NewClient(edgeapi.DefaultSocket).Here, web: [2]string{"443", "80"}, ports: [2]uint16{443, 80}, settle: 10 * time.Second, patience: 15 * time.Second, soon: 3 * time.Second}
}

// begin lets tasks begin.
func (o *oldTasks) begin(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ctx = ctx
}

func (o *oldTasks) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetStartOldTask() != nil:
		return o.start(req.GetStartOldTask()), true
	case req.GetReadOldTask() != nil:
		return o.read(req.GetReadOldTask().GetId()), true
	}
	return nil, false
}

func (o *oldTasks) check(q *agentv1.StartOldTaskRequest) error {
	s, err := serverOf(q.GetFrom().GetServer())
	if err == nil && s.Key == "" {
		err = errors.New("nobody has compared the old server's key")
	}
	if err := errors.Join(err, checkID(q.GetId()), oldserver.CheckAccount(q.GetFrom().GetUser())); err != nil {
		return err
	}
	if len(q.GetHosts()) > maxCompared {
		return fmt.Errorf("at most %d sites are looked at", maxCompared)
	}
	for _, h := range append(slices.Clone(q.GetHosts()), q.GetPause().GetAnswer()...) {
		if d, err := site.CleanDomain(h); err != nil || d != h {
			return fmt.Errorf("%q is no domain", h)
		}
	}
	if n := time.Duration(q.GetPause().GetSeconds()) * time.Second; q.GetPause() != nil && (n < time.Minute || n > maxPause) {
		return errors.New("a pause is a minute long at least")
	}
	if q.GetTask() == nil {
		return errors.New("there is nothing to do")
	}
	return nil
}

func (o *oldTasks) start(q *agentv1.StartOldTaskRequest) *agentv1.AgentResponse {
	if err := o.check(q); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartOldTask{StartOldTask: &agentv1.StartOldTaskResponse{}}}
	account := packedName(q.GetFrom())
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.ctx == nil || o.ctx.Err() != nil:
		return refusal(agentv1.AgentError_CODE_BUSY, "the agent is starting: try again")
	case slices.ContainsFunc(o.all, func(t *oldTask) bool { return t.id == q.GetId() }):
		return started
	case slices.ContainsFunc(o.all, func(t *oldTask) bool { return t.account == account && !t.done }):
		return refusal(agentv1.AgentError_CODE_BUSY, "something else is being done with this account on the old server")
	}
	if len(o.all) == maxOldTasks {
		i := slices.IndexFunc(o.all, func(t *oldTask) bool { return t.done })
		if i < 0 {
			return refusal(agentv1.AgentError_CODE_BUSY, "the agent has much to do on old servers already")
		}
		o.all = slices.Delete(o.all, i, i+1)
	}
	t := &oldTask{id: q.GetId(), account: account}
	o.all = append(o.all, t)
	ctx, cancel := context.WithTimeout(o.ctx, oldTaskTimeout)
	go func() {
		defer cancel()
		b, err := o.run(ctx, q)
		o.mu.Lock()
		defer o.mu.Unlock()
		t.done, t.result, t.err = true, b, err
	}()
	return started
}

func (o *oldTasks) read(id string) *agentv1.AgentResponse {
	o.mu.Lock()
	defer o.mu.Unlock()
	i := slices.IndexFunc(o.all, func(t *oldTask) bool { return t.id == id })
	if i < 0 {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this task: ask for it again")
	}
	t := o.all[i]
	out := &agentv1.ReadOldTaskResponse{Done: t.done, Result: t.result, Trouble: troubleOf(t.err)}
	if t.err != nil {
		out.Problem = sentences(oneLine(t.err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadOldTask{ReadOldTask: out}}
}

// OldZones is what ReadOldZones returns.
type OldZones struct {
	Names oldserver.Names
	Zones []oldserver.Zone
}

func (o *oldTasks) run(ctx context.Context, q *agentv1.StartOldTaskRequest) ([]byte, error) {
	c, err := o.old.connect(ctx, q.GetFrom().GetServer())
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	name, panel := q.GetFrom().GetUser(), o.old.panel
	at := oldserver.Beside(q.GetOldAddress(), c.Address())
	return o.runOn(ctx, inTurn{c, o.restartOf(q.GetFrom().GetServer().GetId())}, panel, name, at, q)
}

// inTurn has only one command at a time restart something on an old server. Several accounts are switched over at once.
type inTurn struct {
	oldserver.Runner
	mu *sync.Mutex
}

func (t inTurn) Run(ctx context.Context, c oldserver.Command, in io.Reader, out io.Writer) error {
	if c.Plain {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	return t.Runner.Run(ctx, c, in, out)
}

func (o *oldTasks) restartOf(server string) *sync.Mutex {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.restarts == nil {
		o.restarts = map[string]*sync.Mutex{}
	}
	if o.restarts[server] == nil {
		o.restarts[server] = &sync.Mutex{}
	}
	return o.restarts[server]
}

func (o *oldTasks) runOn(ctx context.Context, c oldserver.Runner, panel oldserver.Panel, name string, at netip.Addr, q *agentv1.StartOldTaskRequest) ([]byte, error) {
	var err error
	switch {
	case q.GetReadZones() != nil:
		var out OldZones
		if out.Names, err = panel.Names(ctx, c); err != nil {
			return nil, err
		}
		if !slices.Contains(out.Names.Addresses, at) {
			out.Names.Addresses = append(out.Names.Addresses, at)
		}
		if out.Zones, err = panel.Zones(ctx, c, q.GetReadZones().GetDomains()); err != nil {
			return nil, err
		}
		return packed(out)
	case q.GetChangeZones() != nil:
		var changes []oldserver.Change
		if err := unpacked(q.GetChangeZones().GetChanges(), &changes); err != nil {
			return nil, errors.New("the changes cannot be read")
		}
		problems, err := panel.ChangeZones(ctx, c, changes)
		if err != nil {
			return nil, err
		}
		return packed(problems)
	case q.GetPause() != nil:
		return nil, o.pause(ctx, c, name, at, q)
	case q.GetLead() != nil:
		return o.lead(ctx, c, name, at, q)
	}
	var led oldserver.Led
	if b := q.GetFree().GetLed(); len(b) > 0 {
		if err := unpacked(b, &led); err != nil {
			return nil, errors.New("what was led on cannot be read")
		}
	}
	return nil, panel.Free(ctx, c, name, led)
}

// pause has the account's sites show a page, and looks whether they do. Then it waits for
// requests that were under way.
func (o *oldTasks) pause(ctx context.Context, c oldserver.Runner, name string, at netip.Addr, q *agentv1.StartOldTaskRequest) error {
	panel, last := o.old.panel, time.Duration(q.GetPause().GetSeconds())*time.Second
	still := q.GetPause().GetStill()
	closed, err := panel.Suspended(ctx, c, name)
	if err != nil {
		return err
	}
	if closed {
		// Visitors read that it is suspended, whatever rules the account has, and nobody signs in.
		if err := panel.StopJobs(ctx, c, name); err != nil {
			return err
		}
		return o.awaitAnswers(ctx, q)
	}
	was := (still || len(q.GetHosts()) > 0) && o.paused(ctx, at, q.GetHosts()) == nil
	if still && !was {
		// Its sites are back already. The jobs have to be, too.
		return errors.Join(errors.New("the pause on the old server had ended, so visitors may have changed something there since"), panel.Free(context.WithoutCancel(ctx), c, name, oldserver.Led{}))
	}
	if err := panel.Pause(ctx, c, name, last); err != nil {
		return err
	}
	err = o.wait(ctx, func() error { return o.paused(ctx, at, q.GetHosts()) })
	if err == nil {
		err = panel.StopJobs(ctx, c, name)
	}
	if err != nil && !was {
		// Nothing is worse than a pause that nobody knows of.
		return errors.Join(err, panel.Free(context.WithoutCancel(ctx), c, name, oldserver.Led{}))
	}
	if err != nil {
		return err
	}
	if !was {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(o.settle):
		}
	}
	return o.awaitAnswers(ctx, q)
}

// awaitAnswers waits until the sites that have to answer here do.
func (o *oldTasks) awaitAnswers(ctx context.Context, q *agentv1.StartOldTaskRequest) error {
	if len(q.GetPause().GetAnswer()) == 0 {
		return nil
	}
	return o.wait(ctx, func() error { return o.answers(ctx, q.GetPause().GetAnswer()) })
}

// answers reports whether sites answer on this server, without an error of its own.
func (o *oldTasks) answers(ctx context.Context, hosts []string) error {
	s, _, err := o.ours(ctx)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		resp, err := s.Get(ctx, h, "/")
		if err != nil {
			return fmt.Errorf("%s does not answer on this server: %w", h, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 500 {
			return fmt.Errorf("%s has an error on this server: it answers with %d", h, resp.StatusCode)
		}
	}
	return nil
}

// wait tries until something is as it should be, for a while.
func (o *oldTasks) wait(ctx context.Context, is func() error) error {
	var err error
	for end := time.Now().Add(o.patience); ; {
		if err = is(); err == nil || time.Now().After(end) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// ask asks the old web server for a page of a site, as a visitor would.
func (o *oldTasks) ask(ctx context.Context, at netip.Addr, host, path string) (int, string, error) {
	return o.askBy(ctx, at, host, path, comparison.Server.Get)
}

func (o *oldTasks) askBy(ctx context.Context, at netip.Addr, host, path string, get func(s comparison.Server, ctx context.Context, host, at string) (*http.Response, error)) (int, string, error) {
	resp, err := get(comparison.Server{HTTPS: net.JoinHostPort(at.String(), o.web[0]), HTTP: net.JoinHostPort(at.String(), o.web[1])}, ctx, host, path)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, string(b), err
}

// paused reports whether all sites show the page of a pause.
func (o *oldTasks) paused(ctx context.Context, at netip.Addr, hosts []string) error {
	for _, h := range hosts {
		status, body, err := o.ask(ctx, at, h, "/?innkeeper="+randomHex(8))
		if err != nil {
			return fmt.Errorf("%s does not answer on the old server: %w", h, err)
		}
		if status != http.StatusServiceUnavailable || !strings.Contains(body, oldserver.PausedMark) {
			return fmt.Errorf("the old server does not pause %s: visitors still get its pages", h)
		}
	}
	return nil
}

// there reports whether visitors of all sites get to this server by way of the old one. A name without a certificate here
// gets one once somebody asks for it, or not at all. Until then, those with encryption see an error of the old server, and
// all others get here. Such names are returned: for them, the account's other sites do not stay closed.
func (o *oldTasks) there(ctx context.Context, at netip.Addr, hosts []string) (without []string, err error) {
	_, has, err := o.ours(ctx)
	if err != nil {
		return nil, err
	}
	for _, h := range hosts {
		question := randomHex(16)
		want, err := o.here(ctx, h, question)
		if err != nil {
			return nil, fmt.Errorf("this server's web server does not answer: %w", err)
		}
		path := edgeapi.HerePath + "?" + edgeapi.HereQuestion + "=" + question
		if has == nil || has(h) {
			if _, body, err := o.ask(ctx, at, h, path); err == nil && body == want {
				continue
			}
			return nil, fmt.Errorf("the old server does not lead visitors of %s to this one", h)
		}
		// Our server does not answer such a visitor while it tries to get a certificate. The old site would, at once, and
		// nobody may get to that.
		short, cancel := context.WithTimeout(ctx, o.soon)
		status, body, err := o.ask(short, at, h, path)
		cancel()
		if err == nil && body == want {
			continue // it has one by now
		}
		if err != nil || status >= http.StatusInternalServerError && !strings.Contains(body, oldserver.PausedMark) {
			if _, body, err := o.askBy(ctx, at, h, path, comparison.Server.GetPlain); err == nil && body == want {
				without = append(without, h)
				continue
			}
		}
		return nil, fmt.Errorf("the old server does not lead visitors of %s to this one", h)
	}
	return without, nil
}

func (o *oldTasks) lead(ctx context.Context, c oldserver.Runner, name string, at netip.Addr, q *agentv1.StartOldTaskRequest) ([]byte, error) {
	to, err := netip.ParseAddr(q.GetLead().GetTo())
	if err != nil {
		return nil, errors.New("this server's address is not valid")
	}
	var out oldserver.Led
	var without []string
	there := func(ctx context.Context) error {
		return o.wait(ctx, func() (err error) {
			without, err = o.there(ctx, at, q.GetHosts())
			return err
		})
	}
	here := oldserver.Here{Address: to, HTTPS: o.ports[0], HTTP: o.ports[1]}
	closed, err := o.old.panel.Suspended(ctx, c, name)
	if err != nil {
		return nil, err
	}
	switch {
	case len(q.GetHosts()) == 0:
	case closed:
		// cPanel shows its own page first. If the account goes on there one day, nobody may see the old site.
		if out.Web, err = o.old.panel.LeadWeb(ctx, c, name, here, pauseAfter, nil); err != nil {
			return nil, err
		}
		out.Problems = append(out.Problems, "The account is suspended on the old server, so whoever still comes there reads that, and is not led here.")
	default:
		// The project is open here by now. Whatever becomes of what follows, nobody may write
		// over there any more.
		if err := o.old.panel.Pause(ctx, c, name, pauseAfter); err != nil {
			return nil, err
		}
		out.Web, err = o.old.panel.LeadWeb(ctx, c, name, here, pauseAfter, there)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out.Problems = append(out.Problems, "Visitors are not led on, and still see that the site is moving: "+sentences(oneLine(err)))
		} else if len(without) > 0 {
			out.Problems = append(out.Problems, "There is no certificate here yet for "+strings.Join(without, ", ")+". Until it comes, whoever asks for that with https:// by way of the old server sees an error.")
		}
	}
	led, problems, err := o.old.panel.LeadMail(ctx, c, q.GetLead().GetMailDomains(), to)
	if err != nil {
		problems = append(problems, "Mail is not led on: "+sentences(oneLine(err)))
	}
	out.Mail, out.Problems = led, append(out.Problems, problems...)
	return packed(out)
}

// unpacked reads what packed wrote.
func unpacked(b []byte, v any) error {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(z, 64<<20)).Decode(v)
}
