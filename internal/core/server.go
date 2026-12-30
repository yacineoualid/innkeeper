// SPDX-License-Identifier: AGPL-3.0-only

// Package core is the Innkeeper control plane: it serves the API and the web
// app, and (in later milestones) runs the reconcilers that drive the nodes.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1/systemv1connect"
	"github.com/yacineoualid/innkeeper/gen/openapi"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/rest"
)

// DefaultListen is the address of the web UI and API listener (ADR-0004).
const DefaultListen = "127.0.0.1:8443"

// RPCPrefix is the path under which Connect services are served, for example
// /rpc/innkeeper.system.v1.SystemService/GetVersion.
const RPCPrefix = "/rpc"

// Config configures the control plane.
type Config struct {
	// Listen is the host:port of the web UI and API listener.
	Listen string
	// TLSCertFile and TLSKeyFile enable HTTPS. Both or neither must be set.
	// Without TLS the listener must be on a loopback address.
	TLSCertFile string
	TLSKeyFile  string
	// Edge is the door for the edge, which serves the panel to visitors
	// (ADR-0030); without a Socket there is none.
	Edge EdgeDoor
	// WebAssets holds the built web app, or nil when the binary has none.
	WebAssets fs.FS
	// Pay is what the browser may load on the page for paying, from the payment service.
	Pay pay.Sources
	// Authenticator finds the signed-in user of each call. With nil, nobody
	// is signed in and only public methods work.
	Authenticator auth.Authenticator
	// Access knows whose project is whose. With nil, only staff have projects.
	Access auth.Access
	// At returns the context for a request that came to an address of the panel, as the header Host
	// says: with the brand whose it is (ADR-0067). Nil if there is only one.
	At func(ctx context.Context, host string) context.Context
	// Page has the pages of the web app look as they do at the address where somebody asks for them;
	// nil if they are the same everywhere.
	Page Page
	// Looks finds a look at a customer's panel; nil if nobody can look.
	Looks func(ctx context.Context, p *auth.Principal, id string) (*auth.Look, error)
	// Register adds more Connect services, such as sign-in, to the server.
	Register func(*connect.Server)
	// PublicLimiter caps anonymous calls to public methods per client
	// address. With nil, New uses auth.DefaultPublicBurst and
	// auth.DefaultPublicRefill.
	PublicLimiter *auth.Limiter
	// ShopLimiter caps those to the shop, which are not counted with the others. With nil, New uses
	// auth.DefaultShopBurst and auth.DefaultShopRefill.
	ShopLimiter *auth.Limiter
	// PeopleLimiter caps the calls of each person who is not on the staff.
	// With nil, New uses auth.DefaultPeopleBurst and auth.DefaultPeopleRefill.
	PeopleLimiter *auth.Limiter
	// ProgramLimiter caps the calls of each program that comes with a key. With nil, it has the
	// same defaults as people.
	ProgramLimiter *auth.Limiter
	// Once has a call of a program done once that comes twice. With nil, programs cannot ask for that.
	Once rest.Once
	// Interceptors see each call after its access rule was checked, with the
	// principal of whoever is signed in.
	Interceptors []connect.ServerInterceptor
	// Routes are plain HTTP handlers outside /rpc/, such as file downloads,
	// by ServeMux pattern. Their requests carry the signed-in user's
	// principal, if any (auth.PrincipalFrom); each handler decides who may
	// use it. Responses are not cached.
	Routes map[string]http.Handler
	// Inside, if set, calls the API from within.
	Inside *Inside
	// Formers, if set, knows what the products of a WHMCS became whose addresses lead here now.
	Formers Formers
}

// Server is the control plane's HTTP server.
type Server struct {
	cfg     Config
	log     *slog.Logger
	handler http.Handler
}

// New checks cfg and builds a Server.
func New(cfg Config, log *slog.Logger) (*Server, error) {
	if cfg.Listen == "" {
		cfg.Listen = DefaultListen
	}
	if (cfg.TLSCertFile == "") != (cfg.TLSKeyFile == "") {
		return nil, errors.New("set both the TLS certificate and the TLS key, or neither")
	}
	// Session cookies and setup tokens must not cross the network in clear
	// text: refuse plain HTTP anywhere but loopback.
	if cfg.TLSCertFile == "" && !isLoopback(cfg.Listen) {
		return nil, fmt.Errorf("listen address %q is not a loopback address: TLS is required", cfg.Listen)
	}
	if cfg.PublicLimiter == nil {
		cfg.PublicLimiter = auth.NewLimiter(auth.DefaultPublicBurst, auth.DefaultPublicRefill, nil)
	}
	if cfg.ShopLimiter == nil {
		cfg.ShopLimiter = auth.NewLimiter(auth.DefaultShopBurst, auth.DefaultShopRefill, nil)
	}
	if cfg.PeopleLimiter == nil {
		cfg.PeopleLimiter = auth.NewLimiter(auth.DefaultPeopleBurst, auth.DefaultPeopleRefill, nil)
	}
	if cfg.ProgramLimiter == nil {
		cfg.ProgramLimiter = auth.NewLimiter(auth.DefaultPeopleBurst, auth.DefaultPeopleRefill, nil)
	}
	// Every method linked into the binary must say who may call it.
	if err := auth.CheckRules(protoregistry.GlobalFiles); err != nil {
		return nil, fmt.Errorf("API access rules: %w", err)
	}
	handler, err := newHandler(cfg, log)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, log: log, handler: handler}, nil
}

// Handler returns the server's HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

// Run listens on the configured address, and at the door for the edge, and
// serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	if s.cfg.Edge.Socket == "" {
		return s.Serve(ctx, ln)
	}
	door, err := s.openDoor(ctx)
	if err != nil {
		_ = ln.Close()
		return err
	}
	// The two stop together: if one fails, the other shuts down.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	doorErr := make(chan error, 1)
	go func() {
		err := s.serveDoor(ctx, door)
		stop()
		doorErr <- err
	}()
	err = s.Serve(ctx, ln)
	stop()
	return errors.Join(err, <-doorErr)
}

// Serve serves on ln until ctx is cancelled, then shuts down gracefully.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	tls := s.cfg.TLSCertFile != ""
	if tls {
		protocols.SetHTTP2(true)
	} else {
		// Agents and the CLI use HTTP/2 without TLS on loopback.
		protocols.SetUnencryptedHTTP2(true)
	}
	srv := s.httpServer(s.handler, &protocols)

	scheme := "http"
	if tls {
		scheme = "https"
	}
	s.log.Info("control plane listening", "url", scheme+"://"+ln.Addr().String(), "web_app", s.cfg.WebAssets != nil)

	return s.serveUntil(ctx, srv, func() error {
		if tls {
			return srv.ServeTLS(ln, s.cfg.TLSCertFile, s.cfg.TLSKeyFile)
		}
		return srv.Serve(ln)
	})
}

func (s *Server) httpServer(h http.Handler, protocols *http.Protocols) *http.Server {
	return &http.Server{
		Handler:           h,
		Protocols:         protocols,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
}

// serveUntil runs serve until ctx is cancelled, then shuts srv down gracefully.
func (s *Server) serveUntil(ctx context.Context, srv *http.Server, serve func() error) error {
	errc := make(chan error, 1)
	go func() { errc <- serve() }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	s.log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if serveErr := <-errc; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}

func newHandler(cfg Config, log *slog.Logger) (http.Handler, error) {
	rpc := connect.NewServer(append([]connect.ServerInterceptor{auth.NewInterceptor(auth.Checks{
		Authenticator: cfg.Authenticator, Access: cfg.Access, Looks: cfg.Looks, Public: cfg.PublicLimiter, People: cfg.PeopleLimiter, Programs: cfg.ProgramLimiter, Log: log,
		Own: map[string]*auth.Limiter{shopv1connect.ShopServiceName: cfg.ShopLimiter},
	})}, cfg.Interceptors...)...)
	systemv1connect.RegisterSystemServiceHandler(rpc, systemService{})
	if cfg.Register != nil {
		cfg.Register(rpc)
	}
	rpcMux := http.NewServeMux()
	connecthttp.Mount(rpcMux, rpc)
	if cfg.Inside != nil {
		var h http.Handler = rpcMux
		cfg.Inside.api.Store(&h)
	}

	paths, err := rest.New(rest.Config{API: rpcMux, Once: cfg.Once, Description: openapi.Document, Log: log})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle(RPCPrefix+"/", noStore(limitStrangers(cfg.Authenticator, http.StripPrefix(RPCPrefix, rpcMux))))
	for pattern, h := range cfg.Routes {
		mux.Handle(pattern, noStore(withPrincipal(cfg.Authenticator, log, h)))
	}
	if cfg.WebAssets != nil {
		mux.Handle("GET /pay/{token}", newPayPage(cfg.WebAssets, cfg.Pay, cfg.Page))
		shop := newShopPage(cfg.WebAssets, cfg.Pay, cfg.Page)
		mux.Handle("GET /store", shop)
		mux.Handle("GET /store/{rest...}", shop)
	}
	mux.Handle("/", formerly(cfg.Formers, newWebHandler(cfg.WebAssets, cfg.Page)))

	programs := noStore(limitStrangers(cfg.Authenticator, paths))
	all := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Not by way of mux, which tidies a path up and sends whoever called there.
		if strings.HasPrefix(r.URL.Path, rest.Prefix+"/") {
			programs.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return securityHeaders(http.NewCrossOriginProtection().Handler(logRequests(log, atAddress(cfg.At, all)))), nil
}

// atAddress has everything that comes after it know at which address of the panel it is.
func atAddress(at func(ctx context.Context, host string) context.Context, next http.Handler) http.Handler {
	if at == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(at(r.Context(), r.Host)))
	})
}

func isLoopback(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}
