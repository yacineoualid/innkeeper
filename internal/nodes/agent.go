// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/netip"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// helloTimeout is how long an agent has to say hello after opening its
// stream.
const helloTimeout = 30 * time.Second

type enrollHandler struct{ s *Service }

var errBadJoinToken = connect.NewError(connect.CodeNotFound,
	"this join token is invalid, expired, cancelled or already used; make a new one in Servers")

// Enroll uses up a join token and returns the new node's certificate.
func (h enrollHandler) Enroll(ctx context.Context, req *agentv1.EnrollRequest) (*agentv1.EnrollResponse, error) {
	res, err := h.enroll(ctx, req)
	if errors.Is(err, errBadJoinToken) && h.s.wrongToken != nil {
		h.s.wrongToken(ctx, auth.PeerAddr(ctx))
	}
	return res, err
}

func (h enrollHandler) enroll(ctx context.Context, req *agentv1.EnrollRequest) (*agentv1.EnrollResponse, error) {
	s := h.s
	secret, err := base64.RawURLEncoding.DecodeString(req.GetSecret())
	if err != nil || len(secret) != pki.SecretSize {
		return nil, errBadJoinToken
	}
	hash := sha256.Sum256(secret)
	now := s.cfg.Now()
	id := uuid.New()
	cert, err := s.ca.SignNode(req.GetCertificateRequest(), id, now, s.cfg.NodeLifetime)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	facts, err := factsJSON(req.GetFacts())
	if err != nil {
		return nil, s.fail(ctx, "encode facts", err)
	}
	name := nodeName(req.GetFacts())
	ip := auth.PeerAddr(ctx)
	var addr *netip.Addr
	if ip.IsValid() {
		addr = &ip
	}

	err = s.store.Tx(ctx, func(q *db.Queries) error {
		tok, err := q.TakeJoinToken(ctx, db.TakeJoinTokenParams{TokenHash: hash[:], Now: now})
		if store.IsNotFound(err) {
			return errBadJoinToken
		}
		if err != nil {
			return err
		}
		if _, err := q.InsertNode(ctx, db.InsertNodeParams{
			ID:            id,
			Name:          name,
			Roles:         tok.Roles,
			Now:           now,
			CertSerial:    pki.Serial(cert),
			CertExpiresAt: cert.NotAfter,
			AgentVersion:  truncate(req.GetAgentVersion(), maxFactString),
			Facts:         facts,
			Address:       addr,
		}); err != nil {
			return err
		}
		if err := q.SetJoinTokenNode(ctx, db.SetJoinTokenNodeParams{NodeID: &id, ID: tok.ID}); err != nil {
			return err
		}
		createdBy := "server"
		if tok.CreatedBy != nil {
			createdBy = tok.CreatedBy.String()
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:     audit.ActionNodeEnrolled,
			ActorIP:    addr,
			TargetType: "node",
			TargetID:   id.String(),
			Details:    map[string]string{"name": name, "join_token": tok.ID.String(), "token_created_by": createdBy},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "enrol node", err)
	}
	s.log.InfoContext(ctx, "node enrolled", "node", id, "name", name, "address", ip)
	return &agentv1.EnrollResponse{NodeId: id.String(), Certificate: cert.Raw, CaCertificate: s.ca.Cert.Raw}, nil
}

type agentHandler struct{ s *Service }

var _ agentv1connect.AgentServiceHandler = agentHandler{}

// RenewCertificate signs a new certificate for the calling node. Only the
// node's current certificate may renew, so a replaced one cannot.
func (h agentHandler) RenewCertificate(ctx context.Context, req *agentv1.RenewCertificateRequest) (*agentv1.RenewCertificateResponse, error) {
	s := h.s
	c, ok := callerFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "this method needs the node's certificate")
	}
	now := s.cfg.Now()
	cert, err := s.ca.SignNode(req.GetCertificateRequest(), c.node.ID, now, s.cfg.NodeLifetime)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	n, err := s.store.Queries().RenewNodeCertificate(ctx, db.RenewNodeCertificateParams{
		ID:            c.node.ID,
		CertSerial:    pki.Serial(cert),
		CertExpiresAt: cert.NotAfter,
		CurrentSerial: pki.Serial(c.cert),
	})
	if err != nil {
		return nil, s.fail(ctx, "renew node certificate", err)
	}
	if n == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "renew with the node's current certificate")
	}
	s.log.InfoContext(ctx, "renewed node certificate", "node", c.node.ID, "until", cert.NotAfter)
	return &agentv1.RenewCertificateResponse{Certificate: cert.Raw}, nil
}

// Connect runs a node's stream: hello and welcome, then heartbeats until
// the agent hangs up, goes quiet, or the node is removed.
func (h agentHandler) Connect(ctx context.Context, stream agentv1connect.AgentServiceConnectServerStream) error {
	s := h.s
	c, ok := callerFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "this method needs the node's certificate")
	}
	id := c.node.ID
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	wake, requests, release := s.conns.add(id, cancel)
	defer release()

	// A server with hundreds of projects has much to report at times, and each report is written down. Somebody who
	// waits for an answer does not wait for that.
	msgs := make(chan *agentv1.ConnectRequest, waitingMessages)
	var ended error // why there are no more messages, once msgs is closed
	go func() {
		defer close(msgs)
		for {
			m, err := stream.Receive()
			if err != nil {
				ended = err
				return
			}
			if a := m.GetResponse(); a != nil {
				s.conns.answer(id, a)
				continue
			}
			select {
			case msgs <- m:
			case <-ctx.Done():
				ended = context.Cause(ctx)
				return
			}
		}
	}()

	var hello *agentv1.Hello
	timer := time.NewTimer(helloTimeout)
	defer timer.Stop()
	select {
	case m, ok := <-msgs:
		if !ok {
			return endOfStream(ended)
		}
		if hello = m.GetHello(); hello == nil {
			return connect.NewError(connect.CodeInvalidArgument, "the stream must start with a hello")
		}
	case <-timer.C:
		return connect.NewError(connect.CodeDeadlineExceeded, "no hello within 30 seconds")
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if err := version.CheckAgent(hello.GetAgentVersion(), version.Version); err != nil {
		s.log.WarnContext(ctx, "agent version refused", "node", id, "error", err)
		return connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	facts, err := factsJSON(hello.GetFacts())
	if err != nil {
		return s.fail(ctx, "encode facts", err)
	}
	ip := auth.PeerAddr(ctx)
	var addr *netip.Addr
	if ip.IsValid() {
		addr = &ip
	}
	q := s.store.Queries()
	n, err := q.NodeConnected(ctx, db.NodeConnectedParams{
		ID:           id,
		AgentVersion: truncate(hello.GetAgentVersion(), maxFactString),
		Facts:        facts,
		Now:          s.cfg.Now(),
		Address:      addr,
	})
	if err != nil {
		return s.fail(ctx, "record node connection", err)
	}
	if n == 0 {
		return errNodeRemoved
	}
	if err := stream.Send(&agentv1.ConnectResponse{Message: &agentv1.ConnectResponse_Welcome{Welcome: &agentv1.Welcome{
		NodeId:              id.String(),
		ControlPlaneVersion: version.Version,
		HeartbeatInterval:   durationpb.New(s.cfg.HeartbeatInterval),
	}}}); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "node connected", "node", id, "name", c.node.Name, "agent_version", hello.GetAgentVersion(),
		"address", ip, "desired_revision", hello.GetDesiredRevision())

	for _, fn := range s.onConnect {
		// A failure leaves the object as it was; the next change or
		// connection tries again.
		if err := fn(ctx, id); err != nil {
			s.log.WarnContext(ctx, "could not bring the node's desired state up to date", "node", id, "error", err)
		}
	}
	out := &oneSender{to: stream}
	sync := &syncer{s: s, node: id}
	if err := sync.catchUp(ctx, out, hello.GetDesiredRevision()); err != nil {
		return s.streamFail(ctx, "send desired state", err)
	}
	// Requests do not wait either. The stream is not used any more once this returns.
	unsent, over := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(over)
		if err := sendRequests(ctx, out, requests); err != nil {
			unsent <- err
		}
	}()
	defer func() {
		cancel(nil)
		<-over
	}()

	quiet := 3 * s.cfg.HeartbeatInterval
	idle := time.NewTimer(quiet)
	defer idle.Stop()
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				s.log.InfoContext(ctx, "node disconnected", "node", id)
				return endOfStream(ended)
			}
			n := int64(1)
			switch msg := m.GetMessage().(type) {
			case *agentv1.ConnectRequest_Heartbeat:
				// A heartbeat is also when the stream looks for changes it
				// was not woken for.
				if n, err = q.NodeSeen(ctx, db.NodeSeenParams{ID: id, Now: s.cfg.Now()}); err == nil && n > 0 {
					if err := sync.update(ctx, out); err != nil {
						return s.streamFail(ctx, "send desired state", err)
					}
				}
			case *agentv1.ConnectRequest_DesiredAck:
				n, err = sync.ack(ctx, msg.DesiredAck.GetRevision())
			case *agentv1.ConnectRequest_ObjectStatus:
				if err := sync.status(ctx, msg.ObjectStatus); err != nil {
					return s.streamFail(ctx, "record object status", err)
				}
			case *agentv1.ConnectRequest_FactsChanged:
				var f []byte
				if f, err = factsJSON(msg.FactsChanged.GetFacts()); err == nil {
					n, err = q.SetNodeFacts(ctx, db.SetNodeFactsParams{ID: id, Facts: f, Now: s.cfg.Now()})
				}
			case *agentv1.ConnectRequest_Metrics:
				// The numbers are not worth the stream.
				if s.metrics == nil {
					break
				}
				if err := s.metrics(ctx, id, msg.Metrics); err != nil && ctx.Err() == nil {
					s.log.ErrorContext(ctx, "could not keep a node's numbers", "node", id, "error", err)
				}
			case *agentv1.ConnectRequest_SignIns:
				if s.signIns == nil {
					break
				}
				if err := s.signIns(ctx, id, msg.SignIns); err != nil && ctx.Err() == nil {
					s.log.ErrorContext(ctx, "could not count a node's failed sign-ins", "node", id, "error", err)
				}
			case *agentv1.ConnectRequest_Hello:
				return connect.NewError(connect.CodeInvalidArgument, "only the first message is a hello")
			}
			if err != nil {
				return s.fail(ctx, "record node message", err)
			}
			if n == 0 {
				return errNodeRemoved
			}
			idle.Reset(quiet)
		case <-wake:
			if err := sync.update(ctx, out); err != nil {
				return s.streamFail(ctx, "send desired state", err)
			}
		case err := <-unsent:
			return s.streamFail(ctx, "send a request", err)
		case <-idle.C:
			s.log.WarnContext(ctx, "node went quiet", "node", id)
			return connect.NewError(connect.CodeDeadlineExceeded, "no heartbeat for too long")
		case <-ctx.Done():
			cause := context.Cause(ctx)
			s.log.InfoContext(ctx, "closed node stream", "node", id, "reason", cause)
			var ce *connect.Error
			if errors.As(cause, &ce) {
				return ce
			}
			return connect.NewError(connect.CodeCanceled, "the stream was closed")
		}
	}
}

// waitingMessages is how many messages of a node may wait. Each is small.
const waitingMessages = 4096

// oneSender lets several send on a stream, one after the other.
type oneSender struct {
	mu sync.Mutex
	to sender
}

func (o *oneSender) Send(m *agentv1.ConnectResponse) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.to.Send(m)
}

// sendRequests sends requests until ctx ends, or the stream does, which is an error.
func sendRequests(ctx context.Context, out sender, requests <-chan *agentv1.AgentRequest) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case req := <-requests:
			if err := out.Send(&agentv1.ConnectResponse{Message: &agentv1.ConnectResponse_Request{Request: req}}); err != nil {
				return err
			}
		}
	}
}

// streamFail ends a stream after an error: a connect error (such as a bad
// message) as it is, a failed send as it is (the agent is gone), and any
// other error as an internal one.
func (s *Service) streamFail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return s.fail(ctx, what, err)
}

// endOfStream turns the end of the agent's side of the stream into the
// handler's result.
func endOfStream(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// registry tracks the open streams of this process, so removing a node can
// close its stream and a change can wake it.
type registry struct {
	mu    sync.Mutex
	conns map[uuid.UUID]*conn
}

type conn struct {
	cancel context.CancelCauseFunc
	// wake holds at most one pending wake-up.
	wake chan struct{}
	// requests are the agent requests to send (ADR-0022); pending are the
	// ones sent or queued that wait for an answer, by ID. pending is nil
	// once the stream ended.
	requests chan *agentv1.AgentRequest
	pending  map[string]chan *agentv1.AgentResponse
	// tunnels are the requests that wait for their tunnel, by ID.
	tunnels map[string]chan *Tunnel
}

func newRegistry() *registry { return &registry{conns: map[uuid.UUID]*conn{}} }

var errReplaced = connect.NewError(connect.CodeAborted, "the node opened a newer stream")

// add records a node's stream and returns the channel that wakes it, the
// requests to send on it, and the function that forgets it. A node has one
// stream: an older one is closed. Forgetting a stream fails the requests
// that wait on it.
func (r *registry) add(id uuid.UUID, cancel context.CancelCauseFunc) (wake <-chan struct{}, requests <-chan *agentv1.AgentRequest, release func()) {
	c := &conn{
		cancel: cancel, wake: make(chan struct{}, 1),
		requests: make(chan *agentv1.AgentRequest, maxPending), pending: map[string]chan *agentv1.AgentResponse{},
		tunnels: map[string]chan *Tunnel{},
	}
	r.mu.Lock()
	if old, ok := r.conns[id]; ok {
		old.cancel(errReplaced)
	}
	r.conns[id] = c
	r.mu.Unlock()
	return c.wake, c.requests, func() {
		r.mu.Lock()
		if r.conns[id] == c {
			delete(r.conns, id)
		}
		for _, answer := range c.pending {
			close(answer)
		}
		c.pending = nil
		r.mu.Unlock()
	}
}

// wake tells a node's stream to look for changes. It never blocks: one
// pending wake-up is enough.
func (r *registry) wake(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.conns[id]; ok {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
}

func (r *registry) disconnect(id uuid.UUID, cause error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.conns[id]; ok {
		c.cancel(cause)
		delete(r.conns, id)
	}
}

func (r *registry) disconnectAll(cause error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, c := range r.conns {
		c.cancel(cause)
		delete(r.conns, id)
	}
}

// Connected returns how many nodes have a stream open to this process.
func (s *Service) Connected() int {
	s.conns.mu.Lock()
	defer s.conns.mu.Unlock()
	return len(s.conns.conns)
}

// IsConnected reports whether the agent of a server is connected now.
func (s *Service) IsConnected(node uuid.UUID) bool {
	s.conns.mu.Lock()
	defer s.conns.mu.Unlock()
	_, there := s.conns.conns[node]
	return there
}
