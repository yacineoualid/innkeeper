// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
)

// soaSerial is the number of a zone's version.
func soaSerial(z *agentv1.ZoneSpec) int64 {
	for _, r := range z.GetRecords() {
		if r.GetType() == "SOA" {
			n, _ := strconv.ParseInt(strings.Fields(r.GetContents()[0])[2], 10, 64)
			return n
		}
	}
	return 0
}

// TestSignedZones: a domain is signed with one click, and nothing takes that away
// while the registry says that it is (ADR-0036, decisions 22 and 23).
func TestSignedZones(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	leads := h.withNameServers("ns1.host.example", "ns2.host.example")
	zones := zoneHandler{h.svc}
	id := must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: h.mustCreate("shop", node.String()).GetId(), Name: "example.com"})).GetZone().GetId()
	leads["example.com"] = []string{"ns1.host.example", "ns2.host.example"}
	look := func(after time.Duration) *hostingv1.Zone {
		t.Helper()
		h.now = h.now.Add(after)
		if err := h.svc.lookAtZones(bg); err != nil {
			t.Fatal(err)
		}
		h.sync()
		return must[*hostingv1.GetZoneResponse](h)(zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: id})).GetZone()
	}
	want := func(what string, z *hostingv1.Zone, state hostingv1.DnssecState) {
		t.Helper()
		if got := z.GetDnssec().GetState(); got != state {
			t.Errorf("%s: %v, want %v", what, got, state)
		}
	}
	const (
		off, waiting, protected = hostingv1.DnssecState_DNSSEC_STATE_OFF, hostingv1.DnssecState_DNSSEC_STATE_WAITING, hostingv1.DnssecState_DNSSEC_STATE_PROTECTED
		wrong, leaving          = hostingv1.DnssecState_DNSSEC_STATE_WRONG, hostingv1.DnssecState_DNSSEC_STATE_LEAVING
		hour                    = 61 * time.Minute
	)
	want("at first", look(hour), off)
	sign := func() *hostingv1.Zone {
		t.Helper()
		h.now = h.now.Add(time.Minute)
		return must[*hostingv1.SignZoneResponse](h)(zones.SignZone(h.owner, &hostingv1.SignZoneRequest{ZoneId: id})).GetZone()
	}
	unsign := func() *hostingv1.Zone {
		t.Helper()
		h.now = h.now.Add(time.Minute)
		return must[*hostingv1.UnsignZoneResponse](h)(zones.UnsignZone(h.owner, &hostingv1.UnsignZoneRequest{ZoneId: id})).GetZone()
	}
	z := sign()
	want("signed", z, waiting)
	d := z.GetDnssec()
	if d.GetAlgorithm() != 13 || d.GetDigestType() != 2 || len(d.GetDigest()) != 64 || !zone.Known("example.com", d.GetDnskey(), []string{d.GetDs()}) {
		t.Errorf("for the registrar: %v", d)
	}
	h.sync()
	k := h.zoneSpec(node, id).GetKey()
	if k.GetDnskey() != d.GetDnskey() || k.GetLeaving() || k.GetPrivate().GetValue() != "" {
		t.Fatalf("the server got %v", k)
	}
	if private, err := h.svc.cfg.Keyring.Open(k.GetPrivate().GetSealed(), k.GetPrivate().GetAad()); err != nil || !strings.HasPrefix(string(private), "Private-key-format:") {
		t.Errorf("the private key: %v", err)
	}
	if sign().GetDnssec().GetDs() != d.GetDs() {
		t.Error("signed twice, it has another key")
	}
	// Taken away before the registry heard of it, it is gone at once. The version's
	// number is more than the name servers made of the signed one.
	signed, _ := h.zoneOn(node, id)
	serial := soaSerial(h.zoneSpec(node, id))
	want("not signed any more", unsign(), off)
	h.sync()
	if s := h.zoneSpec(node, id); s.GetKey() != nil || soaSerial(s) < serial+4096 {
		t.Errorf("the server has the key %v and version %d after %d (generation %d)", s.GetKey(), soaSerial(s), serial, signed.Generation)
	}

	d = sign().GetDnssec()
	if d.GetDs() == z.GetDnssec().GetDs() {
		t.Error("a new key is the old one")
	}
	leads["example.com DS"] = []string{z.GetDnssec().GetDs()}
	want("with the old key at the registry", look(hour), wrong)
	leads["example.com DS"] = []string{z.GetDnssec().GetDs(), d.GetDs()}
	want("with both", look(hour), protected)
	leads["example.com DS"] = []string{d.GetDs()}
	want("protected", look(hour), protected)
	if _, err := zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Turn DNSSEC off first") {
		t.Errorf("removed while it is protected: %v", err)
	}

	// It waits for the registry, and then until everybody has forgotten.
	want("to be taken away", unsign(), leaving)
	h.sync()
	if k := h.zoneSpec(node, id).GetKey(); k.GetDnskey() != d.GetDnskey() || !k.GetLeaving() {
		t.Errorf("the server got %v", k)
	}
	want("taken back", sign(), protected)
	want("to be taken away again", unsign(), leaving)
	want("a week later, still at the registry", look(7*24*time.Hour), leaving)
	leads["example.com DS"] = nil
	z = look(hour)
	want("gone at the registry", z, leaving)
	if in := z.GetDnssec().GetSafeAt().AsTime().Sub(h.now); in < 46*time.Hour || in > 48*time.Hour {
		t.Errorf("safe in %v", in)
	}
	want("two days later, asked once more", func() *hostingv1.Zone { look(46 * time.Hour); return unsign() }(), leaving)
	z = look(2 * time.Hour)
	want("forgotten", z, off)
	h.sync()
	if k := h.zoneSpec(node, id).GetKey(); k != nil {
		t.Errorf("the server still has %v", k)
	}
	if _, err := h.st.Queries().GetZoneKey(bg, uuid.MustParse(id)); err == nil {
		t.Error("the key is still there")
	}

	// It is not signed, and the registry says it is.
	leads["example.com DS"] = []string{d.GetDs()}
	want("the old key at the registry again", look(hour), wrong)
	if _, err := zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: id}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("removed while the registry says that it is signed: %v", err)
	}
	leads["example.com"] = []string{"ns.elsewhere.example"}
	look(hour)
	if _, err := zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: id}); err != nil {
		t.Errorf("once it leads elsewhere: %v", err)
	}
	if _, err := zones.SignZone(h.owner, &hostingv1.SignZoneRequest{ZoneId: id}); code(err) != connect.CodeNotFound {
		t.Errorf("signed after it was removed: %v", err)
	}
}
