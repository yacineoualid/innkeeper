// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// checkEvery is how many minutes lie between two checks of a site that
	// answers: each makes WordPress work for a moment.
	checkEvery = 5
	// goodChecks is how many good answers in a row end an alert (see
	// internal/monitor): until then, a site is asked each minute.
	goodChecks = 2
	// checkTimeout is how long a site may take to answer.
	checkTimeout = 10 * time.Second
	// maxAnswerHeader is how large the header of an answer may be.
	maxAnswerHeader = 1 << 20
	// maxChecks is how many sites are asked at once.
	maxChecks = 8
	// edgeAddress is where the node's edge answers.
	edgeAddress = "127.0.0.1:443"
)

// errNoEdge means that the edge cannot be reached at all, which says nothing
// about a site.
var errNoEdge = errors.New("the edge does not answer")

// siteChecks asks the node's own edge for the first page of each site, as a
// visitor would (ADR-0029, decision 6).
type siteChecks struct {
	objects func(kind string) []*agentv1.DesiredObject
	// certificates returns the hosts that the edge has one for.
	certificates func(ctx context.Context) ([]edgeapi.Certificate, error)
	// ask returns what is wrong with a host's first page, or empty.
	ask func(ctx context.Context, host string) (problem string, err error)

	mu   sync.Mutex
	busy bool
	// left is how many good answers each site still has to give in a row. A site
	// that was not asked since the agent started is not in it.
	left map[string]int
}

func newSiteChecks(objects func(kind string) []*agentv1.DesiredObject) *siteChecks {
	return &siteChecks{
		objects: objects, certificates: edgeapi.NewClient(edgeapi.DefaultSocket).Certificates,
		ask:  func(ctx context.Context, host string) (string, error) { return askSite(ctx, edgeAddress, host) },
		left: map[string]int{},
	}
}

// check asks the sites whose turn it is in this minute: every fifth minute,
// and each minute while one does not answer or its visitors get errors, until
// it is surely well. It returns nothing while an earlier call still runs.
func (c *siteChecks) check(ctx context.Context, now time.Time, failing map[string]bool) []*agentv1.SiteCheck {
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return nil
	}
	c.busy = true
	due := c.due(now, failing)
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()
	if len(due) == 0 {
		return nil
	}
	certs, err := c.certificates(ctx)
	if err != nil {
		return nil
	}
	has := make(map[string]bool, len(certs))
	for _, cert := range certs {
		has[cert.Host] = true
	}

	var (
		wg   sync.WaitGroup
		out  []*agentv1.SiteCheck
		slot = make(chan struct{}, maxChecks)
	)
	for id, hosts := range due {
		// The main domain, or the preview while that has no certificate yet.
		host := ""
		for _, h := range hosts {
			if has[h] {
				host = h
				break
			}
		}
		if host == "" {
			continue
		}
		slot <- struct{}{}
		wg.Go(func() {
			defer func() { <-slot }()
			began := time.Now()
			problem, err := c.ask(ctx, host)
			if err != nil || ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			c.answered(id, problem == "")
			out = append(out, &agentv1.SiteCheck{
				SiteId: id, At: timestamppb.New(now), Took: durationpb.New(time.Since(began)), Problem: problem,
			})
		})
	}
	wg.Wait()
	return out
}

// answered notes how a site's check went. The agent forgets at each start which
// sites were down, so the first good answer is not enough then either. The
// caller holds c.mu.
func (c *siteChecks) answered(id string, well bool) {
	left, known := c.left[id]
	if !well || !known {
		left = goodChecks
	}
	if well {
		left = max(left-1, 0)
	}
	c.left[id] = left
}

// due returns the sites to ask now, by ID, with the hosts that serve them. The
// caller holds c.mu.
func (c *siteChecks) due(now time.Time, failing map[string]bool) map[string][]string {
	out, there := map[string][]string{}, map[string]bool{}
	held := heldAccounts(c.objects)
	for _, o := range c.objects(site.Kind) {
		s := o.GetSite()
		if o.GetDeleted() || s.GetUnwatched() || len(s.GetLockSha256()) > 0 || held[s.GetAccount()] {
			continue
		}
		id := o.GetId()
		there[id] = true
		h := fnv.New32a()
		_, _ = h.Write([]byte(id))
		if c.left[id] == 0 && !failing[id] && (now.Unix()/60+int64(h.Sum32()))%checkEvery != 0 {
			continue
		}
		for _, d := range s.GetDomains() {
			if d.GetRedirectTo() == "" {
				out[id] = append(out[id], d.GetName())
			}
		}
	}
	for id := range c.left {
		if !there[id] {
			delete(c.left, id)
		}
	}
	return out
}

// failing returns the sites of which half of the visitors or more got errors.
func failing(sites []*agentv1.SiteSample) map[string]bool {
	out := map[string]bool{}
	for _, s := range sites {
		if s.GetFailed() >= 5 && s.GetFailed() >= s.GetAnswered()+s.GetRedirected()+s.GetRefused() {
			out[s.GetSiteId()] = true
		}
	}
	return out
}

// askSite asks for a host's first page over HTTPS at address. It returns what
// is wrong, or errNoEdge if nothing listens there.
func askSite(ctx context.Context, address, host string) (string, error) {
	var refused bool
	client := &http.Client{
		Timeout:       checkTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true,
			// What a project's program answers must not fill the memory.
			MaxResponseHeaderBytes: maxAnswerHeader,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				conn, err := d.DialContext(ctx, network, address)
				refused = err != nil
				return conn, err
			},
			TLSClientConfig: &tls.Config{
				ServerName: host, MinVersion: tls.VersionTLS12,
				// Whether browsers trust who issued it is not for this check to
				// say: the edge may be told to use another authority.
				InsecureSkipVerify: true, //nolint:gosec // the name and the time are checked below, and it is this server's own edge
				VerifyConnection:   func(cs tls.ConnectionState) error { return checkLeaf(cs, host, time.Now()) },
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Innkeeper-Check/1.0")
	resp, err := client.Do(req)
	if err != nil {
		var bad certificateError
		var timeout net.Error
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case refused:
			return "", errNoEdge
		case errors.As(err, &bad):
			return string(bad), nil
		case errors.As(err, &timeout) && timeout.Timeout():
			return fmt.Sprintf("it did not answer within %d seconds", int(checkTimeout.Seconds())), nil
		}
		return "the connection broke off", nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		if text := http.StatusText(resp.StatusCode); text != "" {
			return fmt.Sprintf("it answered %d (%s)", resp.StatusCode, text), nil
		}
		return fmt.Sprintf("it answered %d", resp.StatusCode), nil
	}
	return "", nil
}

// certificateError is what is wrong with a site's certificate, for people.
type certificateError string

func (e certificateError) Error() string { return string(e) }

func checkLeaf(cs tls.ConnectionState, host string, now time.Time) error {
	if len(cs.PeerCertificates) == 0 {
		return certificateError("it has no certificate")
	}
	leaf := cs.PeerCertificates[0]
	switch {
	case leaf.VerifyHostname(host) != nil:
		return certificateError("its certificate is for another name")
	case now.After(leaf.NotAfter):
		return certificateError("its certificate ran out on " + leaf.NotAfter.UTC().Format("2 January 2006"))
	}
	return nil
}
