// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

const (
	// listsEvery is how often the lists are asked. They change their minds within
	// hours, and are free for those who ask little.
	listsEvery = 6 * time.Hour
	// listsAgain is how soon they are asked again if one did not answer, and
	// listsFirst how long after the agent's start.
	listsAgain = time.Hour
	listsFirst = 30 * time.Second
	// listsBelieved is for how long an answer counts if there is no newer one.
	listsBelieved = 48 * time.Hour
	// maxAsked is about how many addresses they are asked.
	maxAsked = 4
)

// finder looks up addresses; *net.Resolver is one.
type finder interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// listings asks the lists of known senders of spam whether they have the address from
// which the node's mail goes out (ADR-0038, decision 17). They answer in the DNS.
type listings struct {
	dns func(ctx context.Context) finder
	// addresses are the machine's own.
	addresses func() []netip.Addr
	now       func() time.Time
	// changed is called when there is something else to say.
	changed func()

	mu    sync.Mutex
	found []*agentv1.MailListing
}

func (l *listings) report() []*agentv1.MailListing {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.found)
}

// look asks all lists. An empty host is one from which no mail goes out directly. It
// reports whether all of them answered.
func (l *listings) look(ctx context.Context, host string) bool {
	var found []*agentv1.MailListing
	all := true
	if host != "" {
		dns := l.dns(ctx)
		for _, a := range l.sends(ctx, dns, host) {
			for _, list := range post.SenderLists {
				state := askList(ctx, dns, list.Zone, a)
				if ctx.Err() != nil {
					return false
				}
				one := &agentv1.MailListing{List: list.Zone, Address: a.String(), State: state, At: timestamppb.New(l.now())}
				if state == agentv1.MailListState_MAIL_LIST_STATE_SILENT {
					all = false
					one = l.before(one)
				}
				found = append(found, one)
			}
		}
		all = all && len(found) > 0
	}
	l.mu.Lock()
	same := slices.EqualFunc(found, l.found, func(a, b *agentv1.MailListing) bool {
		return a.GetList() == b.GetList() && a.GetAddress() == b.GetAddress() && a.GetState() == b.GetState()
	})
	l.found = found
	l.mu.Unlock()
	if !same {
		l.changed()
	}
	return all
}

// before returns what a list said when it last answered, unless that is long ago: one that
// falls silent has not taken an address off.
func (l *listings) before(now *agentv1.MailListing) *agentv1.MailListing {
	for _, was := range l.report() {
		if was.GetList() == now.GetList() && was.GetAddress() == now.GetAddress() && l.now().Sub(was.GetAt().AsTime()) < listsBelieved {
			return was
		}
	}
	return now
}

// sends returns the addresses from which mail goes out: those of the server's name, and
// the machine's own that are not private. Mail goes out over IPv4 (ADR-0037, decision
// 19).
func (l *listings) sends(ctx context.Context, dns finder, host string) []netip.Addr {
	found, _ := dns.LookupNetIP(ctx, "ip4", host)
	var out []netip.Addr
	for _, a := range append(found, l.addresses()...) {
		if a = a.Unmap(); a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !shared.Contains(a) && !slices.Contains(out, a) && len(out) < maxAsked {
			out = append(out, a)
		}
	}
	return out
}

// shared are the addresses that providers have behind one of theirs (RFC 6598).
var shared = netip.MustParsePrefix("100.64.0.0/10")

// askList asks a list about an address.
func askList(ctx context.Context, dns finder, list string, a netip.Addr) agentv1.MailListState {
	b := a.As4()
	name := netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}).String() + "." + list + "."
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	answers, err := dns.LookupNetIP(ctx, "ip4", name)
	none := (*net.DNSError)(nil)
	if errors.As(err, &none) && none.IsNotFound {
		return agentv1.MailListState_MAIL_LIST_STATE_CLEAN
	}
	state := agentv1.MailListState_MAIL_LIST_STATE_SILENT
	for _, answer := range answers {
		c := answer.Unmap().As4()
		switch {
		// Any other is not the list's: somebody on the way answers for names that do not
		// exist. 127.255.255.x says that this node may not ask.
		case c[0] != 127 || c[1] != 0:
		case list == post.Spamhaus && (c[3] == 10 || c[3] == 11):
			state = agentv1.MailListState_MAIL_LIST_STATE_NO_SENDER
		default:
			return agentv1.MailListState_MAIL_LIST_STATE_LISTED
		}
	}
	return state
}

// run asks now and then, until ctx ends. sends returns the server's name, or nothing
// if no mail goes out directly.
func (l *listings) run(ctx context.Context, sends func() string) {
	for wait := listsFirst; ; {
		if sleep(ctx, wait); ctx.Err() != nil {
			return
		}
		if wait = listsEvery; !l.look(ctx, sends()) {
			wait = listsAgain
		}
	}
}

// sendsAs is the name from which the node's mail goes to others; nothing if it goes out
// by a relay, or if no domain has mail.
func (m *mail) sendsAs() string {
	s, ok := m.settings()
	if !ok || s.Relay != nil {
		return ""
	}
	return strings.TrimSuffix(s.Host, ".")
}
