// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// maxAgentMessage caps each message an agent sends.
const maxAgentMessage = 1 << 20

// All that an agent sends comes in one connection: its stream, with the
// heartbeats, and a tunnel for each terminal, file and download. What nobody
// takes stays in the connection's buffer, such as when somebody pauses a
// download. Go gives the whole connection as much room as one stream by
// default, so that a single one like that would hold up the server's
// heartbeats too, until it counts as offline. This has room for more streams
// than an agent has tunnels (32 files, 16 terminals and 3 downloads from
// backups). A buffer takes memory only as it fills.
const (
	streamBuffer     = 1 << 20
	connectionBuffer = 64 * streamBuffer
)

// RunAgentListener listens on addr and serves agents until ctx is
// cancelled.
func (s *Service) RunAgentListener(ctx context.Context, addr string) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return s.ServeAgents(ctx, ln)
}

// ServeAgents serves the agent listener on ln until ctx is cancelled: TLS
// 1.3 with a certificate from the internal CA, node certificates checked
// when given (ADR-0012).
func (s *Service) ServeAgents(ctx context.Context, ln net.Listener) error {
	if _, err := s.serverCertificate(); err != nil {
		return err
	}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	srv := &http.Server{
		Handler:           s.AgentHandler(),
		Protocols:         &protocols,
		TLSConfig:         s.TLSConfig(),
		ReadHeaderTimeout: 10 * time.Second,
		HTTP2:             &http.HTTP2Config{MaxReceiveBufferPerStream: streamBuffer, MaxReceiveBufferPerConnection: connectionBuffer},
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	s.log.Info("agent listener ready", "listen", ln.Addr().String(), "agent_address", s.cfg.AgentAddress)

	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	// Streams last as long as the agents are connected, so do not wait for
	// them: closing them makes the agents reconnect after the restart.
	s.conns.disconnectAll(errShuttingDown)
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if errors.Is(err, context.DeadlineExceeded) {
		err = srv.Close()
	}
	if serveErr := <-errc; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}

var errShuttingDown = connect.NewError(connect.CodeUnavailable, "the control plane is restarting; reconnect in a moment")

// TLSConfig is the agent listener's TLS configuration.
func (s *Service) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Enrollment comes without a certificate; node methods check for one.
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  s.ca.Pool(),
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return s.serverCertificate()
		},
	}
}

// AgentHandler serves the enrollment and agent services under /rpc/. It
// serves nothing else: the user API stays on its own listener.
func (s *Service) AgentHandler() http.Handler {
	rpc := connect.NewServer(s.interceptor())
	agentv1connect.RegisterEnrollmentServiceHandler(rpc, enrollHandler{s})
	agentv1connect.RegisterAgentServiceHandler(rpc, agentHandler{s})
	rpcMux := http.NewServeMux()
	connecthttp.Mount(rpcMux, rpc, connecthttp.WithReadMaxBytes(maxAgentMessage))
	mux := http.NewServeMux()
	mux.Handle("/rpc/", http.StripPrefix("/rpc", rpcMux))
	return withPeerCertificate(mux)
}

type peerCertKey struct{}

// withPeerCertificate passes the client certificate that TLS verified
// against the internal CA to the handlers.
func withPeerCertificate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
			r = r.WithContext(context.WithValue(r.Context(), peerCertKey{}, r.TLS.VerifiedChains[0][0]))
		}
		next.ServeHTTP(w, r)
	})
}

type nodeKey struct{}

// caller is the node behind a call, and the certificate it used.
type caller struct {
	node db.Node
	cert *x509.Certificate
}

func callerFrom(ctx context.Context) (caller, bool) {
	c, ok := ctx.Value(nodeKey{}).(caller)
	return c, ok
}

// interceptor enforces the access rules on the agent listener: public
// methods are rate limited, node methods need the certificate of a node
// that is still enrolled, and anything else is refused.
func (s *Service) interceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			var rule auth.Rule
			if md, ok := spec.Schema.(protoreflect.MethodDescriptor); ok {
				rule = auth.RuleOf(md)
			}
			if err := rule.Check(); err != nil {
				return connect.NewError(connect.CodePermissionDenied, "this method is not available")
			}
			switch rule.Access {
			case optionsv1.Access_ACCESS_PUBLIC:
				if ok, wait := s.cfg.EnrollLimiter.Allow(auth.PeerAddr(ctx)); !ok {
					s.log.WarnContext(ctx, "rate limit reached", "procedure", spec.Procedure, "peer", auth.PeerAddr(ctx))
					return auth.RateLimitError(ctx, wait)
				}
			case optionsv1.Access_ACCESS_NODE:
				c, err := s.identify(ctx)
				if err != nil {
					return err
				}
				ctx = context.WithValue(ctx, nodeKey{}, c)
			default:
				return connect.NewError(connect.CodePermissionDenied, "this method is not available on the agent listener")
			}
			return next(ctx, spec, stream)
		}
	}
}

// identify finds the node behind a call from its certificate, and checks
// that the node is enrolled and the certificate is current.
func (s *Service) identify(ctx context.Context) (caller, error) {
	cert, ok := ctx.Value(peerCertKey{}).(*x509.Certificate)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "this method needs the node's certificate")
	}
	id, ok := pki.NodeID(cert)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "this certificate does not name a node")
	}
	n, err := s.store.Queries().GetNode(ctx, id)
	switch {
	case store.IsNotFound(err):
		return caller{}, connect.NewError(connect.CodePermissionDenied, "this server is not enrolled; join it again with innkeeperd join")
	case err != nil:
		s.log.ErrorContext(ctx, "look up node", "node", id, "error", err)
		return caller{}, connect.NewError(connect.CodeUnavailable, "the node could not be checked; try again")
	case n.RemovedAt != nil:
		return caller{}, errNodeRemoved
	}
	serial := pki.Serial(cert)
	if serial != n.CertSerial && (n.PrevCertSerial == nil || serial != *n.PrevCertSerial) {
		adopted, err := s.adopt(ctx, n, cert)
		if err != nil {
			s.log.ErrorContext(ctx, "adopt a node's certificate", "node", id, "error", err)
			return caller{}, connect.NewError(connect.CodeUnavailable, "the node could not be checked; try again")
		}
		if !adopted {
			return caller{}, connect.NewError(connect.CodePermissionDenied,
				"this certificate was replaced by a newer one; join the server again with innkeeperd join")
		}
	}
	return caller{node: n, cert: cert}, nil
}
