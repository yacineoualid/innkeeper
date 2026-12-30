// SPDX-License-Identifier: AGPL-3.0-only

package comparison

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// maxPages is how many pages of a site are compared after the first, and maxParts how
	// many of their pictures, styles and scripts.
	maxPages, maxParts = 10, 60
	// maxJumps is how many times a visitor is sent on.
	maxJumps = 5
	// timeout is how long one answer may take, and siteTimeout a whole site.
	timeout     = 20 * time.Second
	siteTimeout = 4 * time.Minute
	maxHeader   = 1 << 20
	agent       = "Mozilla/5.0 (compatible; Innkeeper-Check/1.0)"
)

// Server is one of the two, by where it answers. Nothing else is ever connected to.
type Server struct {
	// HTTPS and HTTP are its addresses with their ports. HTTP can be empty: then only
	// HTTPS is asked.
	HTTPS, HTTP string
	// Name says by which name it is greeted for a host, if not by its own; nil for that.
	Name func(host string) string
	// Header is sent with each request besides.
	Header map[string]string
}

// server asks one of the two, for one site.
type server struct {
	Server

	client *http.Client
	mine   func(host string) bool
	// plain has the hosts that have no certificate there and are asked without.
	plain map[string]bool
	// refused says that the last connection could not be made.
	refused atomic.Bool
}

func (s Server) open(mine func(string) bool) *server {
	o := &server{Server: s, mine: mine, plain: map[string]bool{}}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		to := s.HTTPS
		if strings.HasSuffix(address, ":80") {
			to = s.HTTP
		}
		if to == "" {
			return nil, errors.New("there is nobody to ask")
		}
		c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, to)
		o.refused.Store(err != nil)
		return c, err
	}
	t := &http.Transport{
		DialContext: dial, MaxResponseHeaderBytes: maxHeader, MaxConnsPerHost: 2, ResponseHeaderTimeout: timeout,
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			host, _, _ := net.SplitHostPort(address)
			as := host
			if s.Name != nil {
				as = s.Name(host)
			}
			//nolint:gosec // who issued a certificate is not what is compared, and nothing secret is sent
			t := tls.Client(c, &tls.Config{ServerName: as, InsecureSkipVerify: true, MinVersion: tls.VersionTLS10})
			hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := t.HandshakeContext(hctx); err != nil {
				_ = c.Close()
				return nil, err
			}
			// A server that has none for this name shows another one's site.
			if certs := t.ConnectionState().PeerCertificates; s.Name == nil && (len(certs) == 0 || certs[0].VerifyHostname(host) != nil) {
				_ = c.Close()
				return nil, errOther
			}
			return t, nil
		},
	}
	o.client = &http.Client{Timeout: timeout, Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return o
}

// errOther says that a server has no certificate for a name.
var errOther = errors.New("the certificate is for another name")

// get asks for one address, and follows it within the site.
func (s *server) get(ctx context.Context, host, at string) *page {
	p := &page{}
	u, err := url.Parse("https://" + host + at)
	if err != nil {
		p.Problem = "the address is not valid"
		return p
	}
	first := u
	for range maxJumps {
		resp, err := s.ask(ctx, http.MethodGet, u)
		if err != nil {
			p.Problem = said(ctx, err, s.refused.Load())
			return p
		}
		p.Status = resp.StatusCode
		if to, bad := resp.Location(); bad == nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			_ = resp.Body.Close()
			if to.Scheme != "http" && to.Scheme != "https" || !s.mine(to.Hostname()) || to.Port() != "" {
				p.To = tidy(to.Redacted(), maxLine)
				return p
			}
			to.Scheme = "https"
			u = to
			continue
		}
		if to := where(u); u.Hostname() != first.Hostname() || to != where(first) {
			p.To = tidy(u.Hostname()+to, maxLine)
		}
		p.at = u
		kind := resp.Header.Get("Content-Type")
		if low := strings.ToLower(kind); strings.HasPrefix(low, "text/html") || strings.HasPrefix(low, "application/xhtml") || low == "" {
			err = p.read(resp.Body, kind)
		}
		_ = resp.Body.Close()
		if err != nil {
			p.Status, p.Problem = 0, "the connection broke off"
		}
		return p
	}
	p.Status, p.Problem = 0, fmt.Sprintf("it sends visitors on more than %d times", maxJumps)
	return p
}

// ask sends a request, over HTTPS if the server has a certificate for the name.
func (s *server) ask(ctx context.Context, method string, u *url.URL) (*http.Response, error) {
	try := func(scheme string) (*http.Response, error) {
		at := *u
		at.Scheme, at.Fragment, at.User = scheme, "", nil
		req, err := http.NewRequestWithContext(ctx, method, at.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en")
		for k, v := range s.Header {
			req.Header.Set(k, v)
		}
		return s.client.Do(req)
	}
	if !s.plain[u.Hostname()] {
		resp, err := try("https")
		if err == nil || s.HTTP == "" || ctx.Err() != nil || !handshake(err, s.refused.Load()) {
			return resp, err
		}
		s.plain[u.Hostname()] = true
	}
	return try("http")
}

// handshake reports whether a server does not speak HTTPS, or not for this name.
func handshake(err error, refused bool) bool {
	var alert tls.AlertError
	var record tls.RecordHeaderError
	var op *net.OpError
	return refused || errors.Is(err, errOther) || errors.As(err, &alert) || errors.As(err, &record) ||
		errors.As(err, &op) && op.Op == "remote error"
}

// said is an error for people.
func said(ctx context.Context, err error, refused bool) string {
	var late net.Error
	switch {
	case ctx.Err() != nil:
		return "there was no time left for it"
	case errors.As(err, &late) && late.Timeout():
		return fmt.Sprintf("it did not answer within %d seconds", int(timeout.Seconds()))
	case refused:
		return "nobody answers there"
	}
	return "the connection broke off"
}

// Get asks a server for one page of a site, once, and returns the answer as it is.
func (s Server) Get(ctx context.Context, host, at string) (*http.Response, error) {
	return s.once(ctx, host, at, false)
}

// GetPlain is Get without encryption.
func (s Server) GetPlain(ctx context.Context, host, at string) (*http.Response, error) {
	return s.once(ctx, host, at, true)
}

func (s Server) once(ctx context.Context, host, at string, plain bool) (*http.Response, error) {
	u, err := url.Parse("https://" + host + at)
	if err != nil {
		return nil, err
	}
	o := s.open(func(string) bool { return false })
	o.plain[host] = plain
	resp, err := o.ask(ctx, http.MethodGet, u)
	if err != nil {
		o.client.CloseIdleConnections()
		return nil, errors.New(said(ctx, err, o.refused.Load()))
	}
	return resp, nil
}

// has reports whether a file is there.
func (s *server) has(ctx context.Context, host, at string) bool {
	u, err := url.Parse("https://" + host + at)
	if err != nil {
		return false
	}
	for range maxJumps {
		resp, err := s.ask(ctx, http.MethodGet, u)
		if err != nil {
			return false
		}
		_, _ = io.CopyN(io.Discard, resp.Body, 32<<10) // so that the connection can be used again for small ones
		_ = resp.Body.Close()
		if to, err := resp.Location(); err == nil && resp.StatusCode < 400 && s.mine(to.Hostname()) {
			u = to
			continue
		}
		return resp.StatusCode < 400
	}
	return false
}

// Compare compares a site. names are all names that it has, and host the one to ask for.
func Compare(ctx context.Context, old, now Server, host string, names []string) Site {
	ctx, cancel := context.WithTimeout(ctx, siteTimeout)
	defer cancel()
	mine := func(h string) bool {
		h = strings.ToLower(strings.TrimSuffix(h, "."))
		if h == host || h == "www."+host || "www."+h == host {
			return true
		}
		for _, n := range names {
			if h == n {
				return true
			}
		}
		return false
	}
	a, b := old.open(mine), now.open(mine)
	defer a.client.CloseIdleConnections()
	defer b.client.CloseIdleConnections()
	out := Site{Host: host}
	todo, seen, looked := []string{"/"}, map[string]bool{"/": true}, map[string]bool{}
	for len(todo) > 0 && len(out.Pages) <= maxPages && (ctx.Err() == nil || len(out.Pages) == 0) {
		at := todo[0]
		todo = todo[1:]
		there := make(chan *page, 1)
		go func() { there <- a.get(ctx, host, at) }()
		here := b.get(ctx, host, at)
		was := <-there
		if ctx.Err() != nil && len(out.Pages) > 0 {
			break // half a look says nothing
		}
		var missing []string
		if was.ok() && here.ok() && was.at != nil {
			for _, part := range was.within(was.parts, mine) {
				if looked[part] || len(looked) >= maxParts || ctx.Err() != nil {
					continue
				}
				looked[part] = true
				if !b.has(ctx, host, part) && a.has(ctx, host, part) && ctx.Err() == nil {
					missing = append(missing, tidy(part, maxOnlyLine))
				}
			}
		}
		p := judge(at, was, here, missing)
		out.Pages, out.Word = append(out.Pages, p), worst(orUnknown(out.Word), p.Word)
		if was.at != nil {
			for _, l := range was.within(was.links, mine) {
				if !seen[l] && harmless(l) && len(seen) <= maxPages {
					seen[l] = true
					todo = append(todo, l)
				}
			}
		}
	}
	return out
}

func orUnknown(w Word) Word {
	if w == "" {
		return Unknown
	}
	return w
}
