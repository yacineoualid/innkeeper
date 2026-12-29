// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// nameServers is what all zones say of the installation's name servers, and who
// answers for them.
type nameServers struct {
	// names are the installation's own, from the setup answers, or those of a brand.
	names []string
	// of are the names by which the customers of brands know the same servers (ADR-0067), and
	// theirs says that names are such ones. They stand for the servers elsewhere, too.
	of      map[uuid.UUID][]string
	theirs  bool
	servers []dnsServer
	// copies are name servers elsewhere that copy the zones.
	copies []db.NameServerCopy
	// addresses are the main server's, where the sites are.
	addresses []netip.Addr
}

// dnsServer is a server here that answers for zones.
type dnsServer struct {
	id     uuid.UUID
	name   string
	online bool
	// addresses are where the internet reaches it: an IPv4 and an IPv6 one, as
	// far as there are any.
	addresses []netip.Addr
	// own are those that it says it has.
	own []netip.Addr
	// main says that its addresses are in the setup answers.
	main bool
}

// serverOf returns the server that goes by the name at a place in the list: the
// main server by the first, the next one by the second, and so on. If there are
// more names than servers, it goes round. A server whose address is not known
// goes by none: nobody would find it.
func (n nameServers) serverOf(i int) *dnsServer {
	reached := slices.DeleteFunc(slices.Clone(n.servers), func(s dnsServer) bool { return len(s.addresses) == 0 })
	if len(reached) == 0 {
		return nil
	}
	return &reached[i%len(reached)]
}

// forBrand returns the name servers as the customers of a brand know them.
func (n nameServers) forBrand(brand uuid.UUID) nameServers {
	if names := n.of[brand]; len(n.names) > 0 && len(names) > 0 {
		n.names, n.theirs = names, true
	}
	return n
}

// at are the addresses to which the name at a place in the list has to lead, and the server here that
// has them, if it is one here.
func (n nameServers) at(i int) ([]netip.Addr, *dnsServer) {
	if !n.theirs {
		if s := n.serverOf(i); s != nil {
			return s.addresses, s
		}
		return nil, nil
	}
	var all []dnsServer
	for _, s := range n.servers {
		if len(s.addresses) > 0 {
			all = append(all, s)
		}
	}
	here := len(all)
	for _, c := range n.copies {
		s := dnsServer{name: c.Name}
		for _, a := range c.Addresses {
			if ip, err := netip.ParseAddr(a); err == nil {
				s.addresses = append(s.addresses, ip)
			}
		}
		all = append(all, s)
	}
	if len(all) == 0 {
		return nil, nil
	}
	i %= len(all)
	if i >= here {
		return all[i].addresses, nil
	}
	return all[i].addresses, &all[i]
}

// all are the names that go to the registrar.
func (n nameServers) all() []string {
	out := slices.Clone(n.names)
	if n.theirs {
		return out
	}
	for _, c := range n.copies {
		out = append(out, c.Name)
	}
	return out
}

func aboutServers(ctx context.Context, q *db.Queries) (nameServers, error) {
	var out nameServers
	var err error
	if out.names, err = setup.NameServers(ctx, q); err != nil {
		return out, err
	}
	if out.addresses, err = publicAddresses(ctx, q); err != nil {
		return out, err
	}
	rows, err := q.DNSServers(ctx)
	if err != nil {
		return out, err
	}
	// In a network of one's own, all addresses are private.
	inside := slices.ContainsFunc(out.addresses, netip.Addr.IsPrivate)
	for _, r := range rows {
		facts := &nodev1.NodeFacts{}
		_ = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(r.Facts, facts) // as nodes does
		s := dnsServer{id: r.ID, name: r.Name, main: slices.Contains(r.Roles, "control"), online: r.LastSeenAt != nil && time.Since(*r.LastSeenAt) < nodes.OnlineWindow}
		for _, a := range facts.GetAddresses() {
			if ip, err := netip.ParseAddr(a); err == nil {
				s.own = append(s.own, ip)
			}
		}
		if s.main {
			s.addresses = out.addresses
		} else {
			s.addresses = reachedAt(r.PublicIpv4, r.PublicIpv6, s.own, inside)
		}
		out.servers = append(out.servers, s)
	}
	if out.copies, err = q.NameServerCopies(ctx); err != nil {
		return out, err
	}
	brands, err := q.BrandNameServers(ctx)
	out.of = make(map[uuid.UUID][]string, len(brands))
	for _, b := range brands {
		out.of[b.ID] = b.NameServers
	}
	return out, err
}

// reachedAt are the addresses at which the internet reaches a server: those that
// somebody entered, or else the first of each kind that it has.
func reachedAt(ipv4, ipv6 string, own []netip.Addr, inside bool) []netip.Addr {
	var out []netip.Addr
	for _, kind := range []struct {
		entered string
		fits    func(netip.Addr) bool
	}{{ipv4, netip.Addr.Is4}, {ipv6, netip.Addr.Is6}} {
		if a, err := netip.ParseAddr(kind.entered); err == nil {
			out = append(out, a.Unmap())
			continue
		}
		if i := slices.IndexFunc(own, func(a netip.Addr) bool { return kind.fits(a) && (zone.Public(a) || inside) }); i >= 0 {
			out = append(out, own[i])
		}
	}
	return out
}

// AddressesOf are the addresses at which the internet reaches a server.
func AddressesOf(ctx context.Context, q *db.Queries, node uuid.UUID) ([]netip.Addr, error) {
	main, err := publicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	n, err := q.GetNode(ctx, node)
	if err != nil || slices.Contains(n.Roles, "control") {
		return main, err
	}
	facts := &nodev1.NodeFacts{}
	_ = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(n.Facts, facts) // as nodes does
	var own []netip.Addr
	for _, a := range facts.GetAddresses() {
		if ip, err := netip.ParseAddr(a); err == nil {
			own = append(own, ip)
		}
	}
	return reachedAt(n.PublicIpv4, n.PublicIpv6, own, slices.ContainsFunc(main, netip.Addr.IsPrivate)), nil
}

// told is all that zones say of the name servers, in one line. If it is another
// one than the last time, every zone needs a new version.
func (n nameServers) told() string {
	var b strings.Builder
	for i, name := range n.names {
		fmt.Fprintf(&b, "%s", name)
		if s := n.serverOf(i); s != nil {
			fmt.Fprintf(&b, "=%v", s.addresses)
		}
		b.WriteString(" ")
	}
	for _, c := range n.copies {
		fmt.Fprintf(&b, "%s<%s%v ", c.Name, c.KeyName, c.Addresses)
	}
	for _, id := range slices.SortedFunc(maps.Keys(n.of), byText) {
		theirs := n.forBrand(id)
		for i, name := range theirs.names {
			addresses, _ := theirs.at(i)
			fmt.Fprintf(&b, "%s=%v ", name, addresses)
		}
	}
	fmt.Fprintf(&b, "sites=%v", n.addresses)
	return b.String()
}

// spec is a zone as the servers get it.
func (n nameServers) spec(domain string, records []zone.Record, serial int64) *agentv1.ZoneSpec {
	records = slices.Concat(records, n.glue(domain, records))
	m := &agentv1.ZoneSpec{Name: domain}
	for _, s := range zone.RRSets(domain, records, zone.Servers{Names: n.all()}, uint32(serial)) { //nolint:gosec // bounded by the database
		m.Records = append(m.Records, &agentv1.ZoneRecords{Name: s.Name, Type: s.Type, Ttl: s.TTL, Contents: s.Contents})
	}
	for _, c := range n.copies {
		m.Copies = append(m.Copies, &agentv1.ZoneCopy{KeyName: c.KeyName, Secret: &agentv1.SealedValue{Sealed: c.Secret, Aad: copyAAD(c.KeyName)}, Notify: c.Addresses})
	}
	return m
}

// glue are the addresses of name servers whose names are in the zone itself, such
// as ns1.example.com for example.com. Without them, nobody finds the domain.
func (n nameServers) glue(domain string, records []zone.Record) []zone.Record {
	// The domain of a brand can be a zone of the host's, who knows them by other names.
	lists := []nameServers{n}
	for _, id := range slices.SortedFunc(maps.Keys(n.of), byText) {
		lists = append(lists, n.forBrand(id))
	}
	var out []zone.Record
	for _, l := range lists {
		for i, name := range l.names {
			in, ok := zone.Relative(domain, name)
			named := func(r zone.Record) bool { return r.Name == in }
			if !ok || slices.ContainsFunc(records, named) || slices.ContainsFunc(out, named) {
				continue
			}
			addresses, _ := l.at(i)
			for _, a := range addresses {
				out = append(out, zone.Record{Name: in, Type: addressType(a), TTL: zone.DefaultTTL, Data: a.String()})
			}
		}
	}
	return out
}

func byText(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) }

// refreshNameServers gives all zones a new version if what they say of the name
// servers is not right any more: if a name, a server, an address or a copy
// elsewhere is another, or if their customer knows them by other names.
func (s *Service) refreshNameServers(ctx context.Context) error {
	q := s.store.Queries()
	about, err := aboutServers(ctx, q)
	if err != nil {
		return err
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		ids, err := q.RenameServersOfZones(ctx, db.RenameServersOfZonesParams{Serial: serialAt(now), Now: now})
		if err != nil {
			return err
		}
		return publishAll(ctx, s.events, tx, changed(EventZoneChanged, ids))
	})
	if err != nil {
		return err
	}
	if was, err := q.NameServersTold(ctx); err != nil || was == about.told() {
		return err
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if n, err := q.TellNameServers(ctx, about.told()); err != nil || n == 0 {
			return err // somebody else did it
		}
		ids, err := q.TouchZones(ctx, db.TouchZonesParams{Serial: serialAt(now), Now: now})
		if err != nil {
			return err
		}
		return publishAll(ctx, s.events, tx, changed(EventZoneChanged, ids))
	})
}

// syncNameServers is for new setup answers, and for customers and projects that are with another brand.
func (s *Service) syncNameServers(ctx context.Context, e jobs.Event) error {
	if e.Type == setup.EventChanged && !slices.Contains(strings.Split(e.Data["changed"], ","), "identity") {
		return nil
	}
	return s.refreshNameServers(ctx)
}

// nameServerHandler serves innkeeper.hosting.v1.NameServerService.
type nameServerHandler struct{ s *Service }

var _ hostingv1connect.NameServerServiceHandler = nameServerHandler{}

var (
	errNoDNSServer = connect.NewError(connect.CodeNotFound, "no server with the role of a name server has this ID")
	errNoCopy      = connect.NewError(connect.CodeNotFound, "no name server elsewhere has this ID")
)

const (
	maxNameServerCopies = 8
	maxCopyAddresses    = 8
	copyAlgorithm       = "hmac-sha256"
)

// copyAAD binds a sealed key to its name.
func copyAAD(keyName string) []byte { return []byte("name-server-copy/" + keyName) }

func addressTexts(list []netip.Addr) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out
}

func (h nameServerHandler) GetNameServers(ctx context.Context, _ *hostingv1.GetNameServersRequest) (*hostingv1.GetNameServersResponse, error) {
	q := h.s.store.Queries()
	about, err := aboutServers(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the name servers", err)
	}
	zones, err := q.CountZones(ctx)
	if err != nil {
		return nil, h.s.fail(ctx, "count the zones", err)
	}
	out := &hostingv1.GetNameServersResponse{Zones: uint32(zones), OneAddress: len(about.names) > 0 && h.s.askOneAddress(ctx, about.all())} //nolint:gosec // a count
	named := map[uuid.UUID]bool{}
	for i, name := range about.names {
		m := &hostingv1.NameServer{Name: name}
		if s := about.serverOf(i); s != nil {
			named[s.id] = true
			m.NodeId, m.NodeName, m.Addresses = s.id.String(), s.name, addressTexts(s.addresses)
		}
		h.s.lookAtName(ctx, m)
		out.Names = append(out.Names, m)
	}
	for _, s := range about.servers {
		m := &hostingv1.DnsServer{NodeId: s.id.String(), Name: s.name, Online: s.online, InSetup: s.main, OwnAddresses: addressTexts(s.own), Nameless: !named[s.id]}
		for _, a := range s.addresses {
			if a.Is4() {
				m.PublicIpv4 = a.String()
			} else {
				m.PublicIpv6 = a.String()
			}
		}
		out.Servers = append(out.Servers, m)
	}
	for _, c := range about.copies {
		out.Copies = append(out.Copies, copyMessage(c))
	}
	return out, nil
}

// lookAtName looks where the name of a name server leads.
func (s *Service) lookAtName(ctx context.Context, m *hostingv1.NameServer) {
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", m.GetName())
	if err == nil {
		for _, a := range found {
			m.Found = append(m.Found, a.Unmap().String())
		}
		slices.Sort(m.Found)
	}
	// Each address that it leads to must be the server's. It need not have all:
	// many servers have no IPv6 address in the DNS.
	m.LeadsThere = len(m.Found) > 0 && !slices.ContainsFunc(m.Found, func(a string) bool { return !slices.Contains(m.Addresses, a) })
}

func copyMessage(c db.NameServerCopy) *hostingv1.NameServerCopy {
	return &hostingv1.NameServerCopy{Id: c.ID.String(), Name: c.Name, Addresses: c.Addresses, KeyName: c.KeyName}
}

// change runs a change of the name servers in a transaction, writes it down, and
// has the zones follow.
func (h nameServerHandler) change(ctx context.Context, what string, do func(q *db.Queries, by *auth.Principal, now time.Time) (audit.Event, error)) error {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		e, err := do(q, p, now)
		if err != nil {
			return err
		}
		e.ActorUserID, e.ActorIP = &p.UserID, &ip
		_, err = audit.Append(ctx, q, now, e)
		return err
	})
	if err == nil {
		err = s.refreshNameServers(ctx)
	}
	if err != nil {
		return s.fail(ctx, what, err)
	}
	return nil
}

func (h nameServerHandler) SetServerAddresses(ctx context.Context, req *hostingv1.SetServerAddressesRequest) (*hostingv1.SetServerAddressesResponse, error) {
	id, err := uuid.Parse(req.GetNodeId())
	if err != nil {
		return nil, errNoDNSServer
	}
	check := func(text, kind string, fits func(netip.Addr) bool) (string, error) {
		if text = strings.TrimSpace(text); text == "" {
			return "", nil
		}
		a, err := netip.ParseAddr(text)
		if err != nil || !fits(a) || !a.IsGlobalUnicast() {
			return "", connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("%q is not an %s address that others can reach", text, kind))
		}
		return a.String(), nil
	}
	ipv4, err := check(req.GetPublicIpv4(), "IPv4", netip.Addr.Is4)
	if err != nil {
		return nil, err
	}
	ipv6, err := check(req.GetPublicIpv6(), "IPv6", func(a netip.Addr) bool { return a.Is6() && !a.Is4In6() })
	if err != nil {
		return nil, err
	}
	err = h.change(ctx, "change a server's addresses", func(q *db.Queries, _ *auth.Principal, _ time.Time) (audit.Event, error) {
		name, err := q.SetNodeAddresses(ctx, db.SetNodeAddressesParams{ID: id, PublicIpv4: ipv4, PublicIpv6: ipv6})
		if store.IsNotFound(err) {
			return audit.Event{}, errNoDNSServer
		}
		return audit.Event{Action: audit.ActionNameServerAddress, TargetType: "node", TargetID: id.String(), Details: map[string]string{"name": name, "ipv4": ipv4, "ipv6": ipv6}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetServerAddressesResponse{}, nil
}

func (h nameServerHandler) AddCopy(ctx context.Context, req *hostingv1.AddCopyRequest) (*hostingv1.AddCopyResponse, error) {
	name, err := zone.CheckDomain(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	var addresses []string
	for _, text := range req.GetAddresses() {
		a, err := netip.ParseAddr(strings.TrimSpace(text))
		if err != nil || !h.s.reachable(ctx, a.Unmap()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("%q is not an address of a name server elsewhere", text))
		}
		addresses = append(addresses, a.Unmap().String())
	}
	slices.Sort(addresses)
	if addresses = slices.Compact(addresses); len(addresses) == 0 || len(addresses) > maxCopyAddresses {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("enter its addresses, at most %d: Innkeeper tells them of changes", maxCopyAddresses))
	}
	var secret [32]byte
	_, _ = rand.Read(secret[:])
	key := &hostingv1.CopyKey{Name: "innkeeper-" + strings.ToLower(rand.Text()[:8]), Algorithm: copyAlgorithm, Secret: base64.StdEncoding.EncodeToString(secret[:])}
	sealed, err := containerHandler(h).seal(key.GetSecret(), copyAAD(key.GetName()))
	if err != nil {
		return nil, h.s.fail(ctx, "seal a name server's key", err)
	}
	var c db.NameServerCopy
	err = h.change(ctx, "add a name server elsewhere", func(q *db.Queries, by *auth.Principal, now time.Time) (audit.Event, error) {
		about, err := aboutServers(ctx, q)
		switch {
		case err != nil:
			return audit.Event{}, err
		case len(about.names) == 0:
			return audit.Event{}, errNoNameServers
		case len(about.copies) >= maxNameServerCopies:
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("there can be %d name servers elsewhere", maxNameServerCopies))
		case slices.Contains(about.all(), name):
			return audit.Event{}, connect.NewError(connect.CodeAlreadyExists, name+" is one of the name servers already")
		}
		for _, s := range about.servers {
			key.Addresses = append(key.Addresses, addressTexts(s.addresses)...)
			for _, a := range addresses {
				if slices.Contains(key.GetAddresses(), a) || slices.Contains(addressTexts(s.own), a) {
					return audit.Event{}, connect.NewError(connect.CodeInvalidArgument, a+" is the address of "+s.name+", a server here. It has the zones already")
				}
			}
		}
		c, err = q.InsertNameServerCopy(ctx, db.InsertNameServerCopyParams{Name: name, Addresses: addresses, KeyName: key.GetName(), Secret: sealed, CreatedBy: &by.UserID, Now: now})
		return audit.Event{Action: audit.ActionNameServerCopyAdded, TargetType: "name_server_copy", TargetID: c.ID.String(), Details: map[string]string{"name": name, "addresses": strings.Join(addresses, ",")}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddCopyResponse{Copy: copyMessage(c), Key: key}, nil
}

func (h nameServerHandler) ShowCopyKey(ctx context.Context, req *hostingv1.ShowCopyKeyRequest) (*hostingv1.ShowCopyKeyResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoCopy
	}
	var key *hostingv1.CopyKey
	err = h.change(ctx, "show a name server's key", func(q *db.Queries, _ *auth.Principal, _ time.Time) (audit.Event, error) {
		c, err := q.GetNameServerCopy(ctx, id)
		if store.IsNotFound(err) {
			return audit.Event{}, errNoCopy
		}
		if err != nil {
			return audit.Event{}, err
		}
		secret, err := h.s.cfg.Keyring.Open(c.Secret, copyAAD(c.KeyName))
		if err != nil {
			return audit.Event{}, err
		}
		about, err := aboutServers(ctx, q)
		key = &hostingv1.CopyKey{Name: c.KeyName, Algorithm: copyAlgorithm, Secret: string(secret)}
		for _, s := range about.servers {
			key.Addresses = append(key.Addresses, addressTexts(s.addresses)...)
		}
		return audit.Event{Action: audit.ActionNameServerCopyKey, TargetType: "name_server_copy", TargetID: id.String(), Details: map[string]string{"name": c.Name}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.ShowCopyKeyResponse{Key: key}, nil
}

func (h nameServerHandler) RemoveCopy(ctx context.Context, req *hostingv1.RemoveCopyRequest) (*hostingv1.RemoveCopyResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoCopy
	}
	err = h.change(ctx, "remove a name server elsewhere", func(q *db.Queries, _ *auth.Principal, _ time.Time) (audit.Event, error) {
		c, err := q.DeleteNameServerCopy(ctx, id)
		if store.IsNotFound(err) {
			return audit.Event{}, errNoCopy
		}
		return audit.Event{Action: audit.ActionNameServerCopyRemoved, TargetType: "name_server_copy", TargetID: id.String(), Details: map[string]string{"name": c.Name}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveCopyResponse{}, nil
}

// ownServers is what tells the installation's name servers from others.
type ownServers struct {
	names     []string
	addresses []netip.Addr
}

func readOwnServers(ctx context.Context, q *db.Queries) (ownServers, error) {
	about, err := aboutServers(ctx, q)
	if err != nil {
		return ownServers{}, err
	}
	if len(about.names) == 0 {
		return ownServers{}, errNoNameServers
	}
	out := ownServers{names: about.all()}
	for _, names := range about.of {
		out.names = append(out.names, names...)
	}
	for _, s := range about.servers {
		out.addresses = append(out.addresses, s.addresses...)
	}
	slices.Sort(out.names[len(about.all()):])
	slices.SortFunc(out.addresses, func(a, b netip.Addr) int { return cmp.Compare(a.String(), b.String()) })
	return out, nil
}
