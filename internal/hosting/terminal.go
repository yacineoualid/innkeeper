// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"maps"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The panel's terminal (ADR-0024, decision 5): a shell as the project's
// user, in its cage, on its server. What it shows reaches the browser as a
// stream; what is typed comes in small calls. Opening and closing are
// audited; what passes through is not kept (Q5).

const (
	// maxTerminalsPerUser is how many terminals a person may have open.
	maxTerminalsPerUser = 4
	// maxTerminalInput is the most one call may type.
	maxTerminalInput = 64 << 10
	// terminalOpenTimeout is how long the server has to start the shell.
	terminalOpenTimeout = 30 * time.Second
)

var (
	// terminalIdle closes a terminal without input for that long, and
	// terminalMaxAge one open for that long. Tests shorten them.
	terminalIdle   = 30 * time.Minute
	terminalMaxAge = 12 * time.Hour
	// watchEvery is how often an open terminal looks whether its person may
	// still manage the project. Tests shorten it.
	watchEvery = auth.WatchEvery
)

var errNoTerminal = connect.NewError(connect.CodeNotFound, "no terminal of yours has this ID; it may have closed")

// terminalTunnel is the control plane's side of a terminal's tunnel;
// *nodes.Tunnel is one.
type terminalTunnel interface {
	Send(*agentv1.TunnelResponse) error
	Receive() (*agentv1.TunnelRequest, error)
	Close()
}

// tunnelOpener opens a tunnel to a node's agent; tests replace it.
type tunnelOpener func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (terminalTunnel, *agentv1.AgentResponse, error)

// nodeTunnels opens tunnels through the nodes service.
func nodeTunnels(n *nodes.Service) tunnelOpener {
	return func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		t, resp, err := n.OpenTunnel(ctx, node, req, timeout)
		if t == nil {
			return nil, resp, err
		}
		return t, resp, err
	}
}

// terminalSession is an open terminal.
type terminalSession struct {
	id   string
	user uuid.UUID
	// project is where the shell runs.
	project uuid.UUID
	tunnel  terminalTunnel
	// typed nudges the session's idle timer.
	typed chan struct{}
}

// terminalSessions are the terminals open through this process.
type terminalSessions struct {
	mu      sync.Mutex
	byID    map[string]*terminalSession
	perUser map[uuid.UUID]int
}

func newTerminalSessions() *terminalSessions {
	return &terminalSessions{byID: map[string]*terminalSession{}, perUser: map[uuid.UUID]int{}}
}

// reserve takes one of a person's places, and reports false when they have
// none left.
func (t *terminalSessions) reserve(user uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.perUser[user] >= maxTerminalsPerUser {
		return false
	}
	t.perUser[user]++
	return true
}

func (t *terminalSessions) release(user uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.perUser[user]--; t.perUser[user] <= 0 {
		delete(t.perUser, user)
	}
}

func (t *terminalSessions) add(s *terminalSession) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byID[s.id] = s
}

func (t *terminalSessions) remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.byID, id)
}

// mine returns one of a person's open terminals.
func (t *terminalSessions) mine(id string, user uuid.UUID) (*terminalSession, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.byID[id]
	if !ok || s.user != user {
		return nil, false
	}
	return s, true
}

// mayManage reports whether p may manage a project now, in which they have
// something open since before.
func (s *Service) mayManage(ctx context.Context, p *auth.Principal, project uuid.UUID) bool {
	ok, err := s.cfg.Access.May(ctx, p, auth.InProject(project), auth.PermHostingManage)
	if err != nil {
		s.log.WarnContext(ctx, "could not find out whether somebody may go on in a project", "error", err)
	}
	return ok
}

type terminalHandler struct{ s *Service }

var _ hostingv1connect.TerminalServiceHandler = terminalHandler{}

func checkTerminalSize(cols, rows uint32) error {
	if cols < 10 || cols > 500 || rows < 2 || rows > 200 {
		return connect.NewError(connect.CodeInvalidArgument, "a terminal has 10 to 500 columns and 2 to 200 rows")
	}
	return nil
}

func (h terminalHandler) OpenTerminal(ctx context.Context, req *hostingv1.OpenTerminalRequest, stream hostingv1connect.TerminalServiceOpenTerminalServerStream) error {
	return h.open(ctx, req, stream.Send)
}

// open is OpenTerminal, sending with send.
func (h terminalHandler) open(ctx context.Context, req *hostingv1.OpenTerminalRequest, send func(*hostingv1.OpenTerminalResponse) error) error {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	if err := checkTerminalSize(req.GetCols(), req.GetRows()); err != nil {
		return err
	}
	a, err := s.store.Queries().GetHostingAccount(ctx, accountID)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return errNoProject
	}
	if err != nil {
		return s.fail(ctx, "read the project", err)
	}
	if err := plans.Allow(ctx, s.store.Queries(), a.ID, plans.SSH); err != nil {
		return s.fail(ctx, "read what the project may have", err)
	}
	if !s.terms.reserve(p.UserID) {
		return connect.NewError(connect.CodeResourceExhausted,
			"you have "+strconv.Itoa(maxTerminalsPerUser)+" terminals open; close one first")
	}
	defer s.terms.release(p.UserID)

	tun, resp, err := s.tunnels(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenTerminal{
		OpenTerminal: &agentv1.OpenTerminalRequest{
			Account: a.Name, Uid: uint32(a.Uid), //nolint:gosec // from the reserved range
			Size: &agentv1.TerminalSize{Cols: req.GetCols(), Rows: req.GetRows()},
		},
	}}, terminalOpenTimeout)
	if errors.Is(err, nodes.ErrNoTunnel) {
		return connect.NewError(connect.CodeUnavailable, "the project's server started the shell but opened no tunnel for it")
	}
	if err := s.askError(ctx, "open a terminal", resp, err); err != nil {
		return err
	}
	defer tun.Close()

	sess := &terminalSession{id: newSessionID(), user: p.UserID, project: a.ID, tunnel: tun, typed: make(chan struct{}, 1)}
	s.terms.add(sess)
	defer s.terms.remove(sess.id)
	ip := auth.PeerAddr(ctx)
	opened := s.cfg.Now()
	if err := s.auditTerminal(ctx, audit.ActionTerminalOpened, p.UserID, ip, a, sess.id, nil); err != nil {
		return err
	}
	watch, done := context.WithCancel(ctx)
	defer done()
	gone := auth.Watch(watch, allowedSSH{s.cfg.Access, s.store, a.ID}, watchEvery, p, auth.InProject(a.ID), auth.PermHostingManage)
	reason := h.relay(ctx, send, sess, gone)
	// The record of the end is written even though the caller has gone.
	_ = s.auditTerminal(context.WithoutCancel(ctx), audit.ActionTerminalClosed, p.UserID, ip, a, sess.id, map[string]string{
		"seconds": strconv.Itoa(int(s.cfg.Now().Sub(opened).Seconds())), "reason": reason,
	})
	return nil
}

// allowedSSH is an Access that ends once the project may not have SSH any
// more: a limit takes away nothing but this (ADR-0035, decision 4).
type allowedSSH struct {
	auth.Access
	store   *store.Store
	project uuid.UUID
}

// Still implements auth.Access.
func (a allowedSSH) Still(ctx context.Context, p *auth.Principal, in auth.Scope, permission string) (bool, error) {
	if ok, err := a.Access.Still(ctx, p, in, permission); err != nil || !ok {
		return ok, err
	}
	l, err := plans.OfProject(ctx, a.store.Queries(), a.project)
	return err == nil && l.Allows(plans.SSH), err
}

// relay carries what the terminal shows to the browser until it ends, or gone
// is closed, and returns why it ended.
func (h terminalHandler) relay(ctx context.Context, send func(*hostingv1.OpenTerminalResponse) error, sess *terminalSession, gone <-chan struct{}) string {
	idleAfter, maxAgeAfter := terminalIdle, terminalMaxAge
	if err := send(&hostingv1.OpenTerminalResponse{SessionId: sess.id}); err != nil {
		return "the browser went"
	}
	type frame struct {
		r   *agentv1.TunnelRequest
		err error
	}
	frames := make(chan frame)
	go func() {
		for {
			r, err := sess.tunnel.Receive()
			select {
			case frames <- frame{r, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	idle := time.NewTimer(idleAfter)
	defer idle.Stop()
	maxAge := time.NewTimer(maxAgeAfter)
	defer maxAge.Stop()
	end := func(reason string) string {
		_ = send(&hostingv1.OpenTerminalResponse{Ended: true, Reason: reason})
		return reason
	}
	for {
		select {
		case f := <-frames:
			switch {
			case f.err != nil:
				return end("the server closed the terminal")
			case f.r.GetEnd() != nil:
				return end(f.r.GetEnd().GetReason())
			case len(f.r.GetData()) > 0:
				if err := send(&hostingv1.OpenTerminalResponse{Data: f.r.GetData()}); err != nil {
					return "the browser went"
				}
			}
		case <-sess.typed:
			idle.Reset(idleAfter)
		case <-idle.C:
			return end("no input for 30 minutes")
		case <-gone:
			return end("you cannot manage this project any longer, it may not have a terminal, or you signed out")
		case <-maxAge.C:
			return end("open for 12 hours")
		case <-ctx.Done():
			return "the browser closed the terminal"
		}
	}
}

func (h terminalHandler) SendTerminalInput(ctx context.Context, req *hostingv1.SendTerminalInputRequest) (*hostingv1.SendTerminalInputResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if len(req.GetData()) > maxTerminalInput {
		return nil, connect.NewError(connect.CodeInvalidArgument, "send at most 64 KiB at a time")
	}
	sess, ok := h.s.terms.mine(req.GetSessionId(), p.UserID)
	if !ok || !h.s.mayManage(ctx, p, sess.project) {
		return nil, errNoTerminal
	}
	if len(req.GetData()) > 0 {
		if err := sess.tunnel.Send(&agentv1.TunnelResponse{Data: req.GetData()}); err != nil {
			return nil, errNoTerminal
		}
	}
	select {
	case sess.typed <- struct{}{}:
	default:
	}
	return &hostingv1.SendTerminalInputResponse{}, nil
}

func (h terminalHandler) ResizeTerminal(ctx context.Context, req *hostingv1.ResizeTerminalRequest) (*hostingv1.ResizeTerminalResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if err := checkTerminalSize(req.GetCols(), req.GetRows()); err != nil {
		return nil, err
	}
	sess, ok := h.s.terms.mine(req.GetSessionId(), p.UserID)
	if !ok || !h.s.mayManage(ctx, p, sess.project) {
		return nil, errNoTerminal
	}
	if err := sess.tunnel.Send(&agentv1.TunnelResponse{Size: &agentv1.TerminalSize{Cols: req.GetCols(), Rows: req.GetRows()}}); err != nil {
		return nil, errNoTerminal
	}
	return &hostingv1.ResizeTerminalResponse{}, nil
}

// auditTerminal records a terminal's opening or closing.
func (s *Service) auditTerminal(ctx context.Context, action string, user uuid.UUID, ip netip.Addr, a db.HostingAccount, session string, more map[string]string) error {
	details := map[string]string{"project": a.Name, "session": session}
	maps.Copy(details, more)
	return s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &user, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: details,
		})
		return err
	})
}

// newSessionID returns 128 random bits, URL-safe.
func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return base64.RawURLEncoding.EncodeToString(b)
}
