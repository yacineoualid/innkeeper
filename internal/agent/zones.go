// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/powerdns"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
)

// zonesCheckEvery is how often the agent looks whether the name server has all
// zones and answers at all of the node's addresses.
const zonesCheckEvery = time.Minute

// nameServer answers for zones; *powerdns.Server is one.
type nameServer interface {
	Installed() bool
	Ensure(ctx context.Context) error
	Stop(ctx context.Context) error
	ApplyZone(ctx context.Context, z powerdns.Zone) error
	DeleteZone(ctx context.Context, name string) error
	// Zones returns the names of the zones that it has.
	Zones(ctx context.Context) (map[string]bool, error)
	// Changed reports whether the node has other addresses than it answers at.
	Changed() bool
}

// zones reconciles the zones that the node answers for (ADR-0036).
type zones struct {
	server nameServer
	// limit holds back those who ask too much; nil for nobody.
	limit   *nftRules
	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)
	log     *slog.Logger
}

func newZones() *zones {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	return &zones{
		server: powerdns.New(powerdns.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename}, webstack.ExecRunner{}),
		limit: &nftRules{
			table: "innkeeper-dns", file: "/etc/innkeeper/dns.nft", unit: "innkeeper-dns.service",
			about: "how much others may ask the name server", adr: "ADR-0036", root: "/", log: slog.Default(), run: run, out: output,
		},
		log: slog.Default(),
	}
}

// dnsLimit lets each network ask 100 questions a second over UDP, where anybody
// can ask in another's name and have them flooded with the answers. Whoever has
// more asks over TCP, where that is not possible (ADR-0036, decision 16). The
// node itself is not limited.
const dnsLimit = `	set asked4 { type ipv4_addr; size 65535; flags dynamic, timeout; timeout 10s; }
	set asked6 { type ipv6_addr; size 65535; flags dynamic, timeout; timeout 10s; }
	chain in {
		type filter hook input priority filter - 5; policy accept;
		iifname "lo" accept
		meta nfproto ipv4 udp dport 53 update @asked4 { ip saddr & 255.255.255.0 limit rate over 100/second burst 500 packets } counter drop
		meta nfproto ipv6 udp dport 53 update @asked6 { ip6 saddr & ffff:ffff:ffff:ff00:: limit rate over 100/second burst 500 packets } counter drop
	}
`

func (z *zones) useDesired(objects func(kind string) []*agentv1.DesiredObject) { z.objects = objects }

func (z *zones) useRequeue(requeue func(kind, id string)) { z.requeue = requeue }

// checkZoneObject returns the zone of an object that can be applied.
func checkZoneObject(obj *agentv1.DesiredObject) (*agentv1.ZoneSpec, error) {
	spec := obj.GetZone()
	if spec == nil {
		return nil, errors.New("the object has no zone")
	}
	if name, err := zone.CheckDomain(spec.GetName()); err != nil || name != spec.GetName() {
		return nil, fmt.Errorf("%q is not a zone's name", spec.GetName())
	}
	for _, r := range spec.GetRecords() {
		if in := strings.TrimSuffix(r.GetName(), "."); in != spec.GetName() && !strings.HasSuffix(in, "."+spec.GetName()) {
			return nil, fmt.Errorf("%q is not in the zone %s", r.GetName(), spec.GetName())
		}
	}
	return spec, nil
}

func (z *zones) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, err := checkZoneObject(obj)
	if err != nil {
		return failed("InvalidSpec", err.Error())
	}
	// First the limit: a name server without one helps those who flood others.
	if z.limit != nil {
		if err := z.limit.keep(ctx, dnsLimit); err != nil {
			return failed("DNSLimit", err.Error())
		}
	}
	if err := z.server.Ensure(ctx); err != nil {
		return failed("NameServer", err.Error())
	}
	want := powerdns.Zone{Name: spec.GetName()}
	for _, r := range spec.GetRecords() {
		want.Records = append(want.Records, powerdns.RRSet{Name: r.GetName(), Type: r.GetType(), TTL: r.GetTtl(), Contents: r.GetContents()})
	}
	if k := spec.GetKey(); k != nil {
		want.Key = &powerdns.Key{DNSKEY: k.GetDnskey(), Private: k.GetPrivate().GetValue(), Leaving: k.GetLeaving()}
	}
	for _, c := range spec.GetCopies() {
		want.Copies = append(want.Copies, powerdns.Copy{KeyName: c.GetKeyName(), Secret: c.GetSecret().GetValue(), Notify: c.GetNotify()})
	}
	if err := z.server.ApplyZone(ctx, want); err != nil {
		return failed("Zone", err.Error())
	}
	return ready()
}

func (z *zones) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, err := checkZoneObject(obj)
	if err != nil {
		return deleted() // Apply made nothing of it either
	}
	if !z.server.Installed() {
		return deleted()
	}
	var live []*agentv1.DesiredObject
	for _, o := range z.desired() {
		if !o.GetDeleted() && o.GetId() != obj.GetId() {
			live = append(live, o)
		}
	}
	// Somebody may have added the domain again, which is another zone.
	again := slices.ContainsFunc(live, func(o *agentv1.DesiredObject) bool { return o.GetZone().GetName() == spec.GetName() })
	if again {
		return deleted()
	}
	if err := z.server.Ensure(ctx); err != nil {
		return failed("NameServer", err.Error())
	}
	if err := z.server.DeleteZone(ctx, spec.GetName()); err != nil {
		return failed("Zone", err.Error())
	}
	if len(live) == 0 {
		if err := z.server.Stop(ctx); err != nil {
			return failed("NameServer", err.Error())
		}
		if z.limit != nil {
			if err := z.limit.keep(ctx, ""); err != nil {
				return failed("DNSLimit", err.Error())
			}
		}
	}
	return deleted()
}

func (z *zones) desired() []*agentv1.DesiredObject {
	if z.objects == nil {
		return nil
	}
	return z.objects(zone.Kind)
}

// background mends what changes behind the worker's back.
func (z *zones) background(ctx context.Context) {
	for {
		if sleep(ctx, zonesCheckEvery); ctx.Err() != nil {
			return
		}
		if z.limit != nil {
			z.limit.check(ctx)
		}
		z.check(ctx)
	}
}

// check has zones applied again that the name server lacks, as when its files
// were lost, and takes those from it that nobody asked for. If the node has
// other addresses now, one zone is enough to have the name server's settings
// looked at.
func (z *zones) check(ctx context.Context) {
	live := func(o *agentv1.DesiredObject) bool { return !o.GetDeleted() && o.GetZone() != nil }
	if !slices.ContainsFunc(z.desired(), live) || !z.server.Installed() {
		return
	}
	// First what it has and then what it should have: a zone that comes in
	// between is no stranger.
	have, err := z.server.Zones(ctx)
	desired := z.desired()
	if z.server.Changed() || err != nil {
		if i := slices.IndexFunc(desired, live); i >= 0 {
			z.requeue(zone.Kind, desired[i].GetId())
		}
		return
	}
	for _, o := range desired {
		name := o.GetZone().GetName()
		if live(o) && !have[name] {
			z.log.Warn("the name server lost a zone; bringing it again", "zone", name)
			z.requeue(zone.Kind, o.GetId())
		}
		delete(have, name)
	}
	for name := range have {
		z.log.Warn("the name server has a zone that is not Innkeeper's; taking it away", "zone", name)
		if err := z.server.DeleteZone(ctx, name); err != nil {
			z.log.Error("cannot take a zone from the name server", "zone", name, "error", err)
		}
	}
}
