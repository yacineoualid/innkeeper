// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/miekg/dns"
)

// Found is what a domain has at its present name servers.
type Found struct {
	Delegation
	// Records are those that were found, sorted. There may be others: DNS has no
	// question for all of them.
	Records []Record
	// LeftOut says what was found and cannot be taken over.
	LeftOut []string
	// Silent is how many questions nobody answered.
	Silent int
}

// The names that people usually have, by what is asked for at each.
var (
	usualHosts = strings.Fields(`www mail webmail email smtp imap pop pop3 mx mx1 mx2 mx3 ftp sftp autodiscover autoconfig mta-sts
		m blog shop store app apps api dev staging stage test beta demo old new admin panel cpanel whm webdisk cpcontacts cpcalendars
		cloud nextcloud owncloud files vpn remote office portal intranet login auth sso id account secure support help status docs wiki
		forum news newsletter cdn static assets img images media video git gitlab jira crm erp calendar meet chat
		ns1 ns2 ns3 sip lyncdiscover enterpriseregistration enterpriseenrollment msoid em email2 links click go`)
	usualTexts = strings.Fields(`_dmarc _mta-sts _smtp._tls _domainkey default._bimi _acme-challenge _github-pages-challenge _atproto
		default._domainkey dkim._domainkey mail._domainkey smtp._domainkey email._domainkey key1._domainkey key2._domainkey
		google._domainkey selector1._domainkey selector2._domainkey s1._domainkey s2._domainkey s1024._domainkey s2048._domainkey
		k1._domainkey k2._domainkey k3._domainkey fm1._domainkey fm2._domainkey fm3._domainkey fm4._domainkey mesmtp._domainkey
		protonmail._domainkey protonmail2._domainkey protonmail3._domainkey zoho._domainkey zmail._domainkey mandrill._domainkey
		mailjet._domainkey brevo1._domainkey brevo2._domainkey sib._domainkey pm._domainkey resend._domainkey mxvault._domainkey
		x._domainkey dk._domainkey sig1._domainkey cf2024-1._domainkey ik._domainkey send`)
	usualServices = strings.Fields(`_autodiscover._tcp _sip._tls _sip._tcp _sip._udp _sipfederationtls._tcp _imap._tcp _imaps._tcp _pop3._tcp
		_pop3s._tcp _submission._tcp _submissions._tcp _caldav._tcp _caldavs._tcp _carddav._tcp _carddavs._tcp _xmpp-client._tcp
		_xmpp-server._tcp _matrix._tcp _matrix-fed._tcp _minecraft._tcp _ts3._udp _kerberos._tcp _ldap._tcp`)
	topTypes = []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeMX, dns.TypeTXT, dns.TypeCAA, dns.TypeHTTPS}
)

const (
	// maxAsks bounds the questions about one domain, and asksAtOnce how many are
	// under way.
	maxAsks    = 600
	asksAtOnce = 16
)

// errSilent says that no name server of a domain answers.
var errSilent = errors.New("the domain's present name servers do not answer")

type question struct {
	name string // whole, without a dot at its end
	typ  uint16
}

// finder collects a domain's records.
type finder struct {
	l       *Lookup
	domain  string
	servers []string

	next    atomic.Uint32 // the server that is asked next
	mu      sync.Mutex
	asked   map[question]bool
	queue   []question
	records map[Record]bool
	left    map[string]bool
	silent  int
	// wild is what a name has that nobody made, by type.
	wild map[uint16][]Record
}

// Find asks a domain's present name servers for what it has at the names that
// people usually have, at those in names, and at those that its records lead to.
// Names are relative to the domain.
func (l *Lookup) Find(ctx context.Context, domain string, names []string) (Found, error) {
	d, err := l.Delegation(ctx, domain)
	if err != nil || len(d.Servers) == 0 {
		return Found{Delegation: d}, err
	}
	resolvers, err := l.resolvers()
	if err != nil {
		return Found{Delegation: d}, err
	}
	f := &finder{
		l: l, domain: domain, servers: l.addresses(ctx, resolvers, d.Servers[:min(len(d.Servers), maxParents)]),
		asked: map[question]bool{}, records: map[Record]bool{}, left: map[string]bool{}, wild: map[uint16][]Record{},
	}
	if len(f.servers) == 0 {
		return Found{Delegation: d}, errSilent
	}
	// A name that nobody made says whether there is one for all others.
	nobody := strings.ToLower(rand.Text())[:12]
	for _, t := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeMX, dns.TypeTXT, dns.TypeSRV} {
		got, ok := f.lookup(ctx, question{Full(domain, nobody), t})
		if !ok {
			return Found{Delegation: d}, errSilent
		}
		for _, r := range got {
			if r.Name == nobody {
				r.Name = "*"
				f.wild[t] = append(f.wild[t], r)
				f.records[r] = true
			}
		}
	}
	for _, t := range topTypes {
		f.add(Top, t)
	}
	for _, n := range slices.Concat(usualHosts, names) {
		f.add(n, dns.TypeA, dns.TypeAAAA)
	}
	for _, n := range usualTexts {
		f.add(n, dns.TypeTXT)
	}
	for _, n := range usualServices {
		f.add(n, dns.TypeSRV)
	}
	f.run(ctx)
	out := Found{Delegation: d, Silent: f.silent}
	for r := range f.records {
		if !f.elsewhere(r) {
			out.Records = append(out.Records, r)
		}
	}
	Sort(out.Records)
	for s := range f.left {
		out.LeftOut = append(out.LeftOut, s)
	}
	slices.Sort(out.LeftOut)
	return out, ctx.Err()
}

func (f *finder) add(name string, types ...uint16) {
	for _, t := range types {
		q := question{Full(f.domain, name), t}
		if !f.asked[q] && len(f.asked) < maxAsks {
			f.asked[q] = true
			f.queue = append(f.queue, q)
		}
	}
}

func (f *finder) run(ctx context.Context) {
	for len(f.queue) > 0 && ctx.Err() == nil {
		round := f.queue
		f.queue = nil
		var wg sync.WaitGroup
		places := make(chan struct{}, asksAtOnce)
		for _, q := range round {
			places <- struct{}{}
			wg.Go(func() {
				defer func() { <-places }()
				got, ok := f.lookup(ctx, q)
				f.mu.Lock()
				defer f.mu.Unlock()
				f.take(q, got, ok)
			})
		}
		wg.Wait()
	}
}

// take adds what a question brought, and asks for what it leads to.
func (f *finder) take(q question, got []Record, ok bool) {
	if !ok {
		f.silent++
		return
	}
	name, _ := Relative(f.domain, q.name)
	if name != Top && f.isWild(name, got, q.typ) {
		return
	}
	for _, r := range got {
		f.records[r] = true
		// A part of the domain can have name servers of its own, and these can be
		// the same ones: then nothing else says so.
		if r.Name != Top && r.Type != "NS" && r.Type != "CNAME" && !strings.HasPrefix(r.Name, "_") && !strings.HasPrefix(r.Name, "*") {
			f.add(r.Name, dns.TypeNS)
		}
		if to, ok := Relative(f.domain, strings.TrimSuffix(target(r), ".")); ok && to != Top {
			f.add(to, dns.TypeA, dns.TypeAAAA)
		}
	}
}

// elsewhere reports whether a record belongs to a part of the domain that has
// name servers of its own.
func (f *finder) elsewhere(r Record) bool {
	for o := range f.records {
		if o.Type == "NS" && (r.Name == o.Name && r.Type != "NS" || strings.HasSuffix(r.Name, "."+o.Name)) {
			return true
		}
	}
	return false
}

// isWild reports whether a name has only what the one for all others gives it.
func (f *finder) isWild(name string, got []Record, typ uint16) bool {
	wild := f.wild[typ]
	if len(got) == 0 || len(got) != len(wild) {
		return false
	}
	for _, r := range got {
		if r.Name != name || !slices.ContainsFunc(wild, func(w Record) bool { return w.Type == r.Type && w.Data == r.Data }) {
			return false
		}
	}
	return true
}

// lookup are the records for a question that are in the domain's zone, or false
// if nobody answers.
func (f *finder) lookup(ctx context.Context, q question) ([]Record, bool) {
	first := int(f.next.Add(1)) % len(f.servers)
	r, err := f.l.ask(ctx, slices.Concat(f.servers[first:], f.servers[:first]), q.name, q.typ, false)
	if err != nil {
		return nil, false
	}
	var out []Record
	for _, rr := range r.Answer {
		// After a CNAME come the records of what it leads to: these are asked for
		// by themselves.
		if strings.EqualFold(rr.Header().Name, dns.Fqdn(q.name)) {
			out = f.keep(out, rr)
		}
	}
	// Names that have name servers of their own.
	if len(r.Answer) == 0 && !r.Authoritative {
		for _, rr := range r.Ns {
			if rr.Header().Rrtype == dns.TypeNS && !strings.EqualFold(rr.Header().Name, dns.Fqdn(f.domain)) {
				out = f.keep(out, rr)
			}
		}
	}
	return out, true
}

func (f *finder) keep(out []Record, rr dns.RR) []Record {
	r, err := fromRR(f.domain, rr)
	if errors.Is(err, errNotHere) {
		return out
	}
	if err != nil {
		f.mu.Lock()
		f.left[leftOut(rr, err)] = true
		f.mu.Unlock()
		return out
	}
	return append(out, r)
}
