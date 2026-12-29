// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// comparisons compare projects with the accounts that they came from (ADR-0064). Both
// servers are only read.
type comparisons struct {
	old *oldServers
	// certificates returns the hosts that the edge has one for.
	certificates func(ctx context.Context) ([]edgeapi.Certificate, error)
	// count says how much mail a mailbox has; nil without a mail server.
	count func(project, box string) (mailserver.Use, error)
	// edge is where our own sites answer, and web has the ports of the old server's.
	edge string
	web  [2]string
	// private lets in addresses that are not public, for tests.
	private bool

	slots chan struct{}
	mu    sync.Mutex
	ctx   context.Context // of the background; nil before it
	all   []*comparing    // the latest last
}

const (
	// maxComparisons is how many are kept, and maxComparing how many go on at once.
	maxComparisons, maxComparing = 100, 3
	// maxCompared is how many sites of a project are compared.
	maxCompared       = 50
	comparisonTimeout = time.Hour
)

type comparing struct {
	id     string
	done   bool
	err    error
	sites  uint32
	result []byte
}

func newComparisons(old *oldServers) *comparisons {
	return &comparisons{
		old: old, certificates: edgeapi.NewClient(edgeapi.DefaultSocket).Certificates, edge: visit.Address, web: [2]string{"443", "80"},
		slots: make(chan struct{}, maxComparing),
	}
}

// begin lets comparisons begin.
func (c *comparisons) begin(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ctx = ctx
}

func (c *comparisons) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetStartComparison() != nil:
		return c.start(req.GetStartComparison()), true
	case req.GetReadComparison() != nil:
		return c.read(req.GetReadComparison().GetId()), true
	}
	return nil, false
}

// check checks what is asked for.
func (c *comparisons) check(q *agentv1.StartComparisonRequest) error {
	if err := checkID(q.GetId()); err != nil {
		return err
	}
	if len(q.GetSites()) > maxCompared {
		return fmt.Errorf("at most %d sites are compared", maxCompared)
	}
	for _, s := range q.GetSites() {
		for _, n := range append([]string{s.GetHost()}, s.GetNames()...) {
			if d, err := site.CleanDomain(n); err != nil || d != n {
				return fmt.Errorf("%q is no domain", n)
			}
		}
	}
	if from := q.GetFrom(); from != nil {
		s, err := serverOf(from.GetServer())
		if err == nil && s.Key == "" {
			err = errors.New("nobody has compared the old server's key")
		}
		return errors.Join(err, oldserver.CheckAccount(from.GetUser()))
	}
	if a, err := netip.ParseAddr(q.GetOldAddress()); err != nil || !zone.Public(a) && !c.private {
		return errors.New("nobody knows where the old server is: the archive has no public address of it")
	}
	return nil
}

func (c *comparisons) start(q *agentv1.StartComparisonRequest) *agentv1.AgentResponse {
	if err := c.check(q); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartComparison{StartComparison: &agentv1.StartComparisonResponse{}}}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.ctx == nil || c.ctx.Err() != nil:
		return refusal(agentv1.AgentError_CODE_BUSY, "the agent is starting: try again")
	case slices.ContainsFunc(c.all, func(o *comparing) bool { return o.id == q.GetId() }):
		return started
	}
	if len(c.all) == maxComparisons {
		i := slices.IndexFunc(c.all, func(o *comparing) bool { return o.done })
		if i < 0 {
			return refusal(agentv1.AgentError_CODE_BUSY, "the agent compares many projects already")
		}
		c.all = slices.Delete(c.all, i, i+1)
	}
	o := &comparing{id: q.GetId()}
	c.all = append(c.all, o)
	ctx, cancel := context.WithTimeout(c.ctx, comparisonTimeout)
	go func() {
		defer cancel()
		b, err := c.run(ctx, q, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			o.sites++
		})
		c.mu.Lock()
		defer c.mu.Unlock()
		o.done, o.result, o.err = true, b, err
	}()
	return started
}

// ours is our own web server, as somebody who may see closed sites asks it. has reports
// whether it has a certificate for a name.
func (c *comparisons) ours(ctx context.Context) (s comparison.Server, has func(host string) bool, err error) {
	certs, err := c.certificates(ctx)
	if err != nil {
		return s, nil, fmt.Errorf("this server's web server does not answer: %w", err)
	}
	has = edgeapi.HaveCertificate(certs)
	// A site without one is greeted by another name that has one, and asked for all the same.
	other := ""
	for _, k := range certs {
		if !strings.HasPrefix(k.Host, "*") {
			other = k.Host
			break
		}
	}
	return comparison.Server{HTTPS: c.edge, Header: map[string]string{edgeapi.CompareHeader: "1"}, Name: func(host string) string {
		if !has(host) && other != "" {
			return other
		}
		return host
	}}, has, nil
}

func (c *comparisons) read(id string) *agentv1.AgentResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.all, func(o *comparing) bool { return o.id == id })
	if i < 0 {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this comparison: compare again")
	}
	o := c.all[i]
	out := &agentv1.ReadComparisonResponse{Done: o.done, Sites: o.sites, Result: o.result, Trouble: troubleOf(o.err)}
	if o.err != nil {
		out.Problem = sentences(oneLine(o.err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadComparison{ReadComparison: out}}
}

func (c *comparisons) run(ctx context.Context, q *agentv1.StartComparisonRequest, next func()) ([]byte, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var (
		out     comparison.Result
		at      netip.Addr
		counted map[string]int64
	)
	if q.GetFrom() != nil {
		conn, err := c.old.connect(ctx, q.GetFrom().GetServer())
		if err != nil {
			return nil, err
		}
		if at = oldserver.Beside(q.GetOldAddress(), conn.Address()); len(q.GetMailboxes()) > 0 {
			if counted, err = c.old.panel.CountMail(ctx, conn, q.GetFrom().GetUser()); err != nil {
				out.MailProblem = sentences(oneLine(err))
			}
		}
		_ = conn.Close()
	} else {
		at, _ = netip.ParseAddr(q.GetOldAddress()) // it was checked
	}
	if out.MailProblem == "" && q.GetFrom() != nil {
		out.Mailboxes = c.mailboxes(q, counted)
	}
	now, has, err := c.ours(ctx)
	if err != nil {
		return nil, err
	}
	old := comparison.Server{HTTPS: net.JoinHostPort(at.String(), c.web[0]), HTTP: net.JoinHostPort(at.String(), c.web[1])}
	for _, s := range q.GetSites() {
		one := comparison.Compare(ctx, old, now, s.GetHost(), s.GetNames())
		if ctx.Err() != nil {
			return nil, errors.New("it took too long, and was ended")
		}
		one.NoCertificate = !has(s.GetHost())
		out.Sites = append(out.Sites, one)
		next()
	}
	return packed(out)
}

// mailboxes compares how many messages there are.
func (c *comparisons) mailboxes(q *agentv1.StartComparisonRequest, there map[string]int64) []comparison.Mailbox {
	var out []comparison.Mailbox
	for _, m := range q.GetMailboxes() {
		b := comparison.Mailbox{Address: m.GetAddress()}
		name, domain, _ := strings.Cut(m.GetAddress(), "@")
		n, ok := there[domain+"/"+name]
		if !ok && name == q.GetFrom().GetUser() {
			n = there[cpmove.OwnMailbox]
		}
		b.Old = n
		use, err := mailserver.Use{}, errors.New("this agent has no mail server")
		if c.count != nil {
			use, err = c.count(q.GetAccount(), m.GetTo())
		}
		if err != nil {
			b.Problem = sentences(oneLine(err))
		}
		b.New = int64(use.Messages)
		out = append(out, b)
	}
	return out
}
