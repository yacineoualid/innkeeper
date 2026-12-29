// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// facts are what a switch needs to know of an account besides.
type facts struct {
	manifest cpmove.Manifest
	// hosts are the names of the project's sites that the account has, too, each site's first
	// one first; mail are its domains with mail here, and found where their MX records lead.
	// led are those whose mail the old server leads here, since the project was opened.
	hosts, mail, led []string
	found            map[string][]string
	// v4 and v6 are our server's addresses, and mailHost its mail server's name.
	v4, v6   netip.Addr
	mailHost string
	// keys sign the mail of its domains here: others look for them in the DNS. senders are
	// what an SPF record needs besides our address.
	keys    []oldserver.Record
	senders []string
}

func (s *Service) facts(ctx context.Context, q *db.Queries, m db.Move) (f facts, err error) {
	if err := unpack(m.Manifest, &f.manifest); err != nil {
		return f, fmt.Errorf("read what an account has: %w", err)
	}
	there := map[string]bool{}
	f.found = map[string][]string{}
	for _, d := range f.manifest.Domains {
		there[d.Name] = true
		for _, a := range d.Aliases {
			there[a] = true
		}
	}
	names, err := q.ComparedSites(ctx, m.Sites)
	if err != nil {
		return f, err
	}
	for _, n := range names {
		if there[n.Domain] && !strings.HasPrefix(n.Domain, "*.") && len(f.hosts) < maxComparedSites {
			f.hosts = append(f.hosts, n.Domain)
		}
	}
	if m.AccountID != nil {
		domains, err := q.MailDomainsLed(ctx, *m.AccountID)
		if err != nil {
			return f, err
		}
		for _, d := range domains {
			if there[d.Name] {
				f.mail = append(f.mail, d.Name)
				f.found[d.Name] = d.FoundServers
				if d.Led {
					f.led = append(f.led, d.Name)
				}
			}
		}
	}
	addresses, err := hosting.AddressesOf(ctx, q, m.NodeID)
	if err != nil {
		return f, err
	}
	for _, a := range addresses {
		switch {
		case a.Is4() && !f.v4.IsValid():
			f.v4 = a
		case a.Is6() && !f.v6.IsValid():
			f.v6 = a
		}
	}
	if f.mailHost, err = hosting.MailHost(ctx, q, m.NodeID); err != nil || m.AccountID == nil {
		return f, err
	}
	keys, senders, err := hosting.MailKeys(ctx, q, *m.AccountID)
	if err != nil {
		return f, err
	}
	for _, d := range f.mail {
		if k, ok := keys[d]; ok {
			f.keys = append(f.keys, oldserver.Record{Name: k.Name, Type: k.Type, TTL: 3600, Data: oldserver.Texts(k.Data)})
		}
	}
	f.senders = senders
	return f, nil
}

// target is where the records of its domains are to lead, if these get mail here.
func (f facts) target(old oldserver.Names, mail []string) oldserver.Target {
	t := oldserver.Target{Old: old, V4: f.v4, V6: f.v6, MailHost: f.mailHost, Mail: map[string]bool{}, Senders: f.senders}
	for _, d := range mail {
		t.Mail[d] = true
		for _, k := range f.keys {
			if strings.HasSuffix(k.Name, "._domainkey."+d) {
				t.Add = append(t.Add, k)
			}
		}
	}
	return t
}

// to is the address that the old server leads to.
func (f facts) to() netip.Addr {
	if f.v4.IsValid() {
		return f.v4
	}
	return f.v6
}

// zoned are the records of an account, as our server read them on the old one; the agent's
// OldZones.
type zoned struct {
	Names oldserver.Names
	Zones []oldserver.Zone
}

func readZones(b []byte) (z zoned, err error) {
	if len(b) == 0 {
		return z, nil
	}
	return z, unpack(b, &z)
}

func pack(v any) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	err := errors.Join(json.NewEncoder(z).Encode(v), z.Close())
	return b.Bytes(), err
}

// changes are what a switch changes in the zones.
func (z zoned) changes(f facts) []oldserver.Change {
	t := f.target(z.Names, z.mailHere(f))
	var out []oldserver.Change
	for _, one := range z.Zones {
		out = append(out, one.Changes(t)...)
	}
	return out
}

// mailHere are the domains whose mail is to come here: those whose mail comes to the old server,
// and those that it leads on already.
func (z zoned) mailHere(f facts) []string {
	out := z.mailThere(f)
	for _, d := range f.led {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// mailThere are the domains whose mail comes to the old server, as far as one can tell: not
// those whose MX record leads to a third one.
func (z zoned) mailThere(f facts) []string {
	out := []string{}
	for _, d := range f.mail {
		i := slices.IndexFunc(z.Zones, func(o oldserver.Zone) bool { return d == o.Name || strings.HasSuffix(d, "."+o.Name) })
		is := false
		if i >= 0 {
			is = z.Zones[i].MailLeads(z.Names, d)
		} else {
			// Its DNS is elsewhere. We looked it up when it came here.
			is = len(f.found[d]) == 0 || slices.ContainsFunc(f.found[d], func(h string) bool {
				h = strings.ToLower(strings.TrimSuffix(h, "."))
				return h == d || strings.HasSuffix(h, "."+d) || slices.Contains(z.Names.Hosts, h)
			})
		}
		if is {
			out = append(out, d)
		}
	}
	return out
}

// notFetched are the databases and mailboxes that did not come, or not whole, when an account
// was fetched last.
func notFetched(m db.Move) []string {
	raw := m.AgainResult
	if raw == nil {
		raw = m.Result
	}
	r := &movesv1.MoveReport{}
	out := []string{}
	if raw == nil || (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, r) != nil {
		return out
	}
	for _, d := range r.GetDatabases() {
		if d.GetProblem() != "" || d.GetFailed() > 0 || d.GetCut() {
			out = append(out, "the database "+d.GetName())
		}
	}
	for _, b := range r.GetMailboxes() {
		if b.GetProblem() != "" {
			out = append(out, "the mailbox "+b.GetAddress())
		}
	}
	return out
}

// answered are the sites whose first page was there on our server when it was compared. After
// the last copy, it has to be there, too.
func (s *Service) answered(ctx context.Context, q *db.Queries, move uuid.UUID) ([]string, error) {
	b, err := q.ComparisonResult(ctx, move)
	if store.IsNotFound(err) || err == nil && b == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r comparison.Result
	if err := unpack(b, &r); err != nil {
		return nil, fmt.Errorf("read a comparison: %w", err)
	}
	var out []string
	for _, one := range r.Sites {
		if len(one.Pages) > 0 && one.Pages[0].New.Status > 0 && one.Pages[0].New.Status < 500 {
			out = append(out, one.Host)
		}
	}
	return out, nil
}

// addressesOf are those that visitors and mail may come from, the account's own one first.
func addressesOf(own string, n oldserver.Names) []netip.Addr {
	var out []netip.Addr
	add := func(a netip.Addr) {
		if a = a.Unmap().WithZone(""); edgeapi.Leads(a) && !slices.Contains(out, a) && len(out) < edgeapi.MaxVia {
			out = append(out, a)
		}
	}
	if a, err := netip.ParseAddr(own); err == nil {
		add(a)
	}
	for _, a := range n.Addresses {
		add(a)
	}
	return out
}

func sameChange(a, b oldserver.Change) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}
