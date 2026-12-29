// SPDX-License-Identifier: AGPL-3.0-only

// Package edgeapi is what the rest of Innkeeper knows of the edge
// (ADR-0006): the messages of its control API and a client for its Unix
// socket. It does not link Caddy, so the agent and the control plane can
// use it.
package edgeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
)

// Kind is the kind of the edge's object in a node's desired state.
const Kind = "edge"

// DefaultSocket is the control API's socket on a server.
const DefaultSocket = "/run/innkeeper-edge/control.sock"

// OpenPath is where every site takes the key that lets a browser in while
// the site is closed to visitors (Route.Lock). The panel puts the key after
// the address's #, which browsers do not send, and the page there posts it.
const OpenPath = "/.innkeeper/open"

// CachePath is where a program of a site's own project, on this server, has the
// edge forget the site's kept pages (ADR-0032, decision 8): POST with a path in
// each line, or nothing for all of them.
const CachePath = "/.innkeeper/cache"

// HerePath is where every site answers a question, HereQuestion, as only this edge can. So
// one sees whether an old server leads visitors on to it (ADR-0064).
const (
	HerePath     = "/.innkeeper/here"
	HereQuestion = "q"
)

// CompareHeader is in the server's own requests for a site that may be closed.
const CompareHeader = "Innkeeper-Compare"

// Settings are the edge's settings that come from the control plane.
type Settings struct {
	// ACMEEmail is the contact email for the ACME certificate authority.
	// It may be empty.
	ACMEEmail string `json:"acme_email"`
	// Wildcards are the names for all below a domain, such as *.example.com,
	// that the edge gets certificates for, with a record in the domain's DNS
	// (Challenge). Sorted; an edge that has none does not know the field.
	Wildcards []string `json:"wildcards,omitempty"`
	// Names are the server's own, such as its mail server's, for which the edge
	// gets a certificate before anybody visits. Sorted.
	Names []string `json:"names,omitempty"`
	// StatusURL is where the host says how its servers are, for the page that
	// visitors see when a site does not answer. It may be empty.
	StatusURL string `json:"status_url,omitempty"`
	// Panels are host names of the panel besides the one in the edge's own settings file: those
	// of brands (ADR-0067). An edge that serves no panel does nothing with them. Sorted.
	Panels []string `json:"panels,omitempty"`
}

// Equal reports whether two settings are the same.
func (s Settings) Equal(o Settings) bool {
	return s.ACMEEmail == o.ACMEEmail && slices.Equal(s.Wildcards, o.Wildcards) && slices.Equal(s.Names, o.Names) && s.StatusURL == o.StatusURL && slices.Equal(s.Panels, o.Panels)
}

// maxWildcards is how many of them there can be, and maxPanels how many host names of the panel.
const (
	maxWildcards = 1000
	maxPanels    = 1000
)

// Challenge is a TXT record that the certificate authority wants to see before it
// gives out a certificate for all names below a domain.
type Challenge struct {
	// Name is whole, without a dot at its end, such as
	// _acme-challenge.example.com.
	Name  string `json:"name"`
	Value string `json:"value"`
}

// maxEmail is the longest email address (RFC 5321's path limit).
const maxEmail = 254

// Check reports what is wrong with the settings.
func (s Settings) Check() error {
	if len(s.Wildcards) > maxWildcards {
		return fmt.Errorf("edge: %d wildcards are more than %d", len(s.Wildcards), maxWildcards)
	}
	for i, w := range s.Wildcards {
		if base, ok := strings.CutPrefix(w, "*."); !ok || !strings.Contains(base, ".") || strings.ContainsAny(base, "*/ \t:") || strings.ToLower(w) != w {
			return fmt.Errorf("edge: %q is not a name such as *.example.com", w)
		}
		if i > 0 && s.Wildcards[i-1] >= w {
			return fmt.Errorf("edge: the wildcards are not sorted at %s", w)
		}
	}
	for i, n := range s.Names {
		if !strings.Contains(n, ".") || strings.ContainsAny(n, "*/ \t:") || strings.ToLower(n) != n || i > 0 && s.Names[i-1] >= n || i > 10 {
			return fmt.Errorf("edge: %q is not a name of the server, or not at its place", n)
		}
	}
	if len(s.Panels) > maxPanels {
		return fmt.Errorf("edge: %d host names of the panel are more than %d", len(s.Panels), maxPanels)
	}
	for i, n := range s.Panels {
		if !strings.Contains(n, ".") || strings.ContainsAny(n, "*/ \t:") || strings.ToLower(n) != n || i > 0 && s.Panels[i-1] >= n {
			return fmt.Errorf("edge: %q is not a host name of the panel, or not at its place", n)
		}
	}
	if u, err := url.Parse(s.StatusURL); s.StatusURL != "" && (err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "") {
		return fmt.Errorf("edge: %q is no address for a page", s.StatusURL)
	}
	e := s.ACMEEmail
	if e == "" {
		return nil
	}
	a, err := mail.ParseAddress(e)
	if err != nil || a.Name != "" || a.Address != e || len(e) > maxEmail || strings.ContainsAny(e, " \t\r\n") {
		return fmt.Errorf("edge: %q is not an email address", e)
	}
	return nil
}

// Status is what the edge reports about itself.
type Status struct {
	// Hosts is the number of hosts in the routing table.
	Hosts int `json:"hosts"`
	// Issuing reports whether the edge gets certificates.
	Issuing      bool  `json:"issuing"`
	CertsAllowed int64 `json:"certs_allowed"`
	CertsDenied  int64 `json:"certs_denied"`
	Held         int64 `json:"requests_held"`
	HoldsExpired int64 `json:"holds_expired"`
	// The page cache: how many pages it has, how much memory they take, and
	// how much they may.
	CachedPages int   `json:"cached_pages"`
	CacheBytes  int64 `json:"cache_bytes"`
	CacheLimit  int64 `json:"cache_limit"`
	// Refused counts the visitors who read that a site is busy, as they found
	// no place with Apache in time.
	Refused int64 `json:"requests_refused"`
}

// Route says what the edge does with a host's requests: one of
//
//   - Backend: proxy them to an address (host:port);
//   - Home and Root: serve the files of the document root Root, a path
//     relative to the account's home Home, opened with internal/webfs
//     (ADR-0017, ADR-0020);
//   - Redirect: redirect them to the same path on another host, with 308.
//
// Besides, a host that is not a redirect may send path prefixes to
// backends of their own (ADR-0025, decision 4).
type Route struct {
	Host    string `json:"host"`
	Backend string `json:"backend,omitempty"`
	// Owner, with Backend, is the user whose listener must have accepted
	// each connection the edge opens to it; the edge answers 502 otherwise
	// (ADR-0025, decision 3). Nil checks nothing, as for Apache.
	Owner    *uint32     `json:"owner,omitempty"`
	Home     string      `json:"home,omitempty"`
	Root     string      `json:"root,omitempty"`
	Redirect string      `json:"redirect,omitempty"`
	Paths    []PathRoute `json:"paths,omitempty"`
	// Lock closes the host, its paths included, to every browser without
	// its key: the SHA-256 of the key, in lower-case hexadecimal (ADR-0027,
	// decision 4). Empty for a host that is open. A redirect has none.
	Lock string `json:"lock,omitempty"`
	// Suspended has the host, its paths included, say that the site is not available, as
	// its project is suspended (ADR-0044). It has a Lock besides, which no key opens.
	Suspended bool `json:"suspended,omitempty"`
	// Panel, with Suspended, is the host name of the panel that its customer knows, where one can
	// report something (ADR-0067). Empty for the one in the edge's own settings file.
	Panel string `json:"panel,omitempty"`
	// Unlisted has search engines told not to list what they find at this host (ADR-0051).
	Unlisted bool `json:"unlisted,omitempty"`
	// FreeSignIns leaves out the limit on failed sign-ins to a WordPress
	// (ADR-0029, decision 17).
	FreeSignIns bool `json:"free_sign_ins,omitempty"`
	// Cache keeps the pages of a host with a Backend for its visitors
	// (ADR-0032); nil for none.
	Cache *Cache `json:"cache,omitempty"`
	// Places, with Backend, is how many requests may ask the backend at once;
	// others wait for a moment (ADR-0035, decision 11). Nil for any number, as
	// for an app, which nobody shares.
	Places *Places `json:"places,omitempty"`
	// Webmail says that people sign in to their mail there: few tries, as with a
	// WordPress (ADR-0039).
	Webmail bool `json:"webmail,omitempty"`
	// Mail has the edge itself answer with the settings of a domain's mail, in
	// place of a site (ADR-0037, decision 14).
	Mail *Mail `json:"mail,omitempty"`
	// Rules are the site's own (ADR-0040); nil for none, and for a redirect.
	Rules *Rules `json:"rules,omitempty"`
	// Via are the addresses of an old server that leads visitors on to this host
	// (ADR-0064). What it says of a visitor's address is believed.
	Via []netip.Addr `json:"via,omitempty"`
}

// MaxVia is how many addresses an old server may have.
const MaxVia = 16

// Leads reports whether an address can be that of an old server: one of another machine.
func Leads(a netip.Addr) bool {
	return a.IsValid() && a == a.Unmap().WithZone("") && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() && !a.IsLinkLocalUnicast()
}

// Rules are what the edge does before a site sees a request.
type Rules struct {
	siterules.Rules
	// Home and Root are where the site's pages for errors are, as for a site that the edge
	// serves itself.
	Home string `json:"home,omitempty"`
	Root string `json:"root,omitempty"`
	// Site is the site's ID, Project whose places in the filter for attacks it takes, and
	// WordPress says that the site is one. They are for a site with the filter.
	Site      string `json:"site,omitempty"`
	Project   string `json:"project,omitempty"`
	WordPress bool   `json:"wordpress,omitempty"`
}

// Mail are the settings of a domain's mailboxes.
type Mail struct {
	// Domain is such as example.com, and Server the name that mail programs connect
	// to.
	Domain string `json:"domain"`
	Server string `json:"server"`
}

// MaxCacheSeconds is the longest time that a page is kept.
const MaxCacheSeconds = 3600

// Cache is how a host's pages are kept.
type Cache struct {
	// Seconds is how long.
	Seconds int `json:"seconds"`
	// Site names the site that the host belongs to: the pages of all its
	// hosts are emptied together.
	Site string `json:"site"`
	// Account is the user of the site's project, whose sites have a share of
	// the memory together.
	Account uint32 `json:"account"`
}

// Places are a project's places with a backend that all projects share.
type Places struct {
	// Project names whose they are: all its hosts have them together.
	Project string `json:"project"`
	Most    int    `json:"most"`
}

// PathRoute sends the requests whose path is Prefix, or starts with Prefix
// and a slash, to Backend, with their path as it is. The longest prefix
// that matches wins, before the host's own route.
type PathRoute struct {
	Prefix  string  `json:"prefix"`
	Backend string  `json:"backend"`
	Owner   *uint32 `json:"owner,omitempty"`
}

// Equal reports whether two routes say the same, owners by their value.
func (r Route) Equal(o Route) bool {
	return r.Host == o.Host && r.Backend == o.Backend && sameOwner(r.Owner, o.Owner) && r.Home == o.Home &&
		r.Root == o.Root && r.Redirect == o.Redirect && r.Lock == o.Lock && r.Suspended == o.Suspended && r.Panel == o.Panel && r.Unlisted == o.Unlisted && r.FreeSignIns == o.FreeSignIns && r.Webmail == o.Webmail && sameCache(r.Cache, o.Cache) && samePlaces(r.Places, o.Places) && sameMail(r.Mail, o.Mail) && sameRules(r.Rules, o.Rules) && slices.Equal(r.Via, o.Via) && slices.EqualFunc(r.Paths, o.Paths, func(a, b PathRoute) bool {
		return a.Prefix == b.Prefix && a.Backend == b.Backend && sameOwner(a.Owner, b.Owner)
	})
}

func sameOwner(a, b *uint32) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameCache(a, b *Cache) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func sameRules(a, b *Rules) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Home == b.Home && a.Root == b.Root && a.Site == b.Site && a.Project == b.Project && a.WordPress == b.WordPress && a.Equal(&b.Rules))
}
func sameMail(a, b *Mail) bool     { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func samePlaces(a, b *Places) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// Certificate is a certificate the edge holds.
type Certificate struct {
	// Host is the name it is for.
	Host string `json:"host"`
	// Issuer is the common name of the CA that issued it.
	Issuer   string    `json:"issuer"`
	NotAfter time.Time `json:"not_after"`
}

// Brought is a certificate that a site had on another server (ADR-0060).
type Brought struct {
	// Owner names the project that brought it: it goes with the project.
	Owner string `json:"owner"`
	// PEM is its key, the certificate, and those of the authorities above it.
	PEM string `json:"pem"`
}

// Above is the name for all names beside a host that a certificate may have instead of the
// host's own: *.example.com for shop.example.com.
func Above(host string) string {
	_, parent, _ := strings.Cut(host, ".")
	return "*." + parent
}

// HaveCertificate tells of hosts whether the edge has a certificate for them, their own or one
// for all names beside them.
func HaveCertificate(certs []Certificate) func(host string) bool {
	has := make(map[string]bool, len(certs))
	for _, c := range certs {
		has[c.Host] = true
	}
	return func(host string) bool { return has[host] || has[Above(host)] }
}

// ErrNotRunning means nothing answers on the control socket.
var ErrNotRunning = errors.New("innkeeper-edge is not running")

// maxBody is the most of an answer the client reads.
const maxBody = 16 << 20

// Client talks to the edge's control API.
type Client struct {
	http *http.Client
}

// NewClient returns a client for the control API on socket.
func NewClient(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, "unix", socket)
			if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
				return nil, fmt.Errorf("%w (%s)", ErrNotRunning, socket)
			}
			return c, err
		},
		MaxIdleConns: 1,
	}
	// Changing settings reloads Caddy, which waits for requests in
	// progress (the edge's grace period).
	return &Client{http: &http.Client{Transport: tr, Timeout: time.Minute}}
}

// PutSettings gives the edge its settings. It returns once the edge uses
// them.
func (c *Client) PutSettings(ctx context.Context, s Settings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPut, "/settings", b, nil)
}

// Settings returns the settings the edge uses.
func (c *Client) Settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := c.do(ctx, http.MethodGet, "/settings", nil, &s)
	return s, err
}

// Status returns the edge's status.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, http.MethodGet, "/status", nil, &s)
	return s, err
}

// PutRoutes replaces the edge's routing table. The edge saves it before it
// uses it.
func (c *Client) PutRoutes(ctx context.Context, routes []Route) error {
	if routes == nil {
		routes = []Route{}
	}
	b, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPut, "/routes", b, nil)
}

// Routes returns the edge's routing table, sorted by host.
func (c *Client) Routes(ctx context.Context) ([]Route, error) {
	var out []Route
	err := c.do(ctx, http.MethodGet, "/routes", nil, &out)
	return out, err
}

// EmptyCache forgets the pages of a site (Cache.Site).
func (c *Client) EmptyCache(ctx context.Context, site string) error {
	return c.do(ctx, http.MethodPost, "/cache/empty?site="+url.QueryEscape(site), nil, nil)
}

// EmptyAccountCache forgets the pages of all sites of a project's user
// (Cache.Account).
func (c *Client) EmptyAccountCache(ctx context.Context, account uint32) error {
	return c.do(ctx, http.MethodPost, "/cache/empty?account="+strconv.FormatUint(uint64(account), 10), nil, nil)
}

// Certificates returns the edge's certificates, soonest to expire first.
func (c *Client) Certificates(ctx context.Context) ([]Certificate, error) {
	var out []Certificate
	err := c.do(ctx, http.MethodGet, "/certificates", nil, &out)
	return out, err
}

// Here returns what the edge answers at HerePath, for a site and a question.
func (c *Client) Here(ctx context.Context, host, question string) (string, error) {
	var out string
	err := c.do(ctx, http.MethodGet, "/here?host="+url.QueryEscape(host)+"&"+HereQuestion+"="+url.QueryEscape(question), nil, &out)
	return out, err
}

// Bring has the edge use a certificate from another server until a week before it
// ends, for those of its names that are sites here.
func (c *Client) Bring(ctx context.Context, b Brought) error {
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPut, "/brought", body, nil)
}

// ForgetBrought forgets the certificates that a project brought.
func (c *Client) ForgetBrought(ctx context.Context, owner string) error {
	return c.do(ctx, http.MethodDelete, "/brought?owner="+url.QueryEscape(owner), nil, nil)
}

// Challenges returns the records that the certificate authority wants to see now.
func (c *Client) Challenges(ctx context.Context) ([]Challenge, error) {
	var out []Challenge
	err := c.do(ctx, http.MethodGet, "/challenges", nil, &out)
	return out, err
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://edge"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrNotRunning) {
			return ErrNotRunning
		}
		return fmt.Errorf("edge: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("edge: %s %s: %w", method, path, err)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("edge: %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(b)))
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("edge: %s %s: %w", method, path, err)
		}
	}
	return nil
}
