// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/auth"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; " +
	"base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// hsts has browsers use HTTPS only, for two years.
const hsts = "max-age=63072000"

// securityHeaders sets the browser security headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// No page of another site, and not that for paying, has a hold on this one's window.
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", hsts)
		}
		next.ServeHTTP(w, r)
	})
}

// noStore stops browsers and proxies from caching API responses, which can
// hold personal data even when they come from GET requests.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// logRequests logs each request at debug level.
func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.LogAttrs(r.Context(), slog.LevelDebug, "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", sw.status),
			slog.Duration("duration", time.Since(start)),
		)
	})
}

// statusWriter records the response status. It implements http.Flusher,
// which Connect needs for streaming, and Unwrap for http.ResponseController.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wroteHeader && code >= http.StatusOK { // ignore 1xx informational responses
		w.status, w.wroteHeader = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	w.wroteHeader = true
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// strangersMax is how large an API request may be from somebody who is not
// signed in. The largest that they need has a passkey's answer, a few KiB.
const strangersMax = 64 << 10

// limitStrangers lets only somebody who is signed in send a large request. A
// message is read before the API knows whether its sender may call the method,
// and is held in memory: without this, a few hundred requests of the largest
// size would use up a small server's.
func limitStrangers(a auth.Authenticator, next http.Handler) http.Handler {
	small := http.MaxBytesHandler(next, strangersMax)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Small ones, nearly all, cost no look at the session here.
		if r.ContentLength < 0 || r.ContentLength > strangersMax {
			if p, err := principalOf(a, r); err != nil || p == nil {
				small.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// principalOf is the signed-in user of a plain HTTP request, as the API finds
// it from the same headers, or nil.
func principalOf(a auth.Authenticator, r *http.Request) (*auth.Principal, error) {
	if a == nil {
		return nil, nil
	}
	var h connect.Header
	for k, vs := range r.Header {
		h.SetValues(k, vs)
	}
	return a.Authenticate(r.Context(), &h)
}

// withPrincipal gives the signed-in user of a plain HTTP request to next, in
// the request's context. Without credentials, next gets the request as it is.
func withPrincipal(a auth.Authenticator, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a != nil {
			p, err := principalOf(a, r)
			if errors.Is(err, auth.ErrBadKey) || p != nil && p.Program != nil {
				p, err = nil, nil // programs have the API, and nothing beside it
			}
			if err != nil {
				log.ErrorContext(r.Context(), "cannot check a request's session", "path", r.URL.Path, "error", err)
				http.Error(w, "The control plane could not check your session. Try again.", http.StatusServiceUnavailable)
				return
			}
			if p != nil {
				r = r.WithContext(auth.WithPrincipal(r.Context(), p))
			}
		}
		next.ServeHTTP(w, r)
	})
}
