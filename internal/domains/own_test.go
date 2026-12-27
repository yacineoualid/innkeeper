// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// having is somebody who has a domain, and is one of its owners.
type having struct {
	*harness
	buyer
	ctx  context.Context
	id   uuid.UUID
	name string
}

func (h *harness) has(b buyer, w Wish) *having {
	h.t.Helper()
	user := h.id(`INSERT INTO users (email, name, webauthn_handle) VALUES ('anna@tulips.example', 'Anna', 'b') RETURNING id`)
	out := &having{harness: h, buyer: b, ctx: auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: user, Name: "Anna"}), id: h.orders(b, w), name: w.Name}
	h.tend()
	if d := h.domain(out.id); d.ReadyAt == nil {
		h.t.Fatalf("%s is not there: %+v", w.Name, d)
	}
	h.letters = nil
	return out
}

func (h *having) read() *domainv1.ReadOwnDomainResponse {
	h.t.Helper()
	r, err := h.s.ReadOwnDomain(h.ctx, &domainv1.ReadOwnDomainRequest{CustomerId: h.customer.String(), Id: h.id.String()})
	h.ok(err)
	return r
}

func (h *having) leads(project string, servers ...string) (*domainv1.OwnDomain, error) {
	r, err := h.s.LeadOwnDomain(h.ctx, &domainv1.LeadOwnDomainRequest{CustomerId: h.customer.String(), Id: h.id.String(), ProjectId: project, NameServers: servers})
	return r.GetDomain(), err
}

func (h *having) refused(what string, err error, code connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, code, words)
	}
}

// says looks for one letter to the owners, and forgets it.
func (h *having) says(words ...string) {
	h.t.Helper()
	if len(h.letters) != 1 {
		h.t.Errorf("there are %d letters: %q", len(h.letters), h.letters)
		return
	}
	for _, w := range words {
		if !strings.Contains(h.letters[0], w) {
			h.t.Errorf("without %q, the owners read\n%s", w, h.letters[0])
		}
	}
	h.letters = nil
}

func (h *having) inLog(action string) int64 {
	h.t.Helper()
	return h.number(`SELECT count(*) FROM audit_events WHERE action = $1 AND target_id = $2`, action, h.id.String())
}

var elsewhereServers = []string{"ns1.other.example", "ns2.other.example"}

// TestOwnDomains: a customer sees what they have, what comes, and nothing of others.
func TestOwnDomains(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.com"))
	h.host.ready = false
	h.orders(b, b.wish("bulbs.de"))
	h.host.ready = true
	other := buyer{customer: h.id(`INSERT INTO organizations (name, kind) VALUES ('Berts Bikes', 'customer') RETURNING id`)}
	r, err := h.s.ListOwnDomains(a.ctx, &domainv1.ListOwnDomainsRequest{CustomerId: b.customer.String()})
	h.ok(err)
	all := r.GetDomains()
	if len(all) != 2 || all[0].GetName() != "bulbs.de" || all[0].GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_COMING {
		t.Fatalf("they have %v", all)
	}
	d := all[1]
	if d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE || d.GetLeads().GetProjectName() != "tulips" || !d.GetLocked() || !d.GetLockable() || d.GetProof() != domainv1.HolderProof_HOLDER_PROOF_OPEN ||
		d.GetProofBy() == nil || d.GetHolderEmail() != "anna@tulips.example" || d.GetTo() != nil || d.GetNowhere() || !d.GetStaysUntil().AsTime().Equal(h.now.Add(newFor)) {
		t.Errorf("the domain is %v", d)
	}
	one := a.read()
	if one.GetHolder().GetLastName() != "Müller" || !strings.HasPrefix(one.GetRegistrar(), "OpenSRS") || !strings.Contains(one.GetAgreement(), "tulips.com") || !one.GetLeadsHere() || len(one.GetAsks()) != 0 {
		t.Errorf("all of it is %v", one)
	}
	if r, err := h.s.ListOwnDomains(a.ctx, &domainv1.ListOwnDomainsRequest{CustomerId: other.customer.String()}); err != nil || len(r.GetDomains()) != 0 {
		t.Errorf("somebody else has %v, %v", r.GetDomains(), err)
	}
	_, err = h.s.ReadOwnDomain(a.ctx, &domainv1.ReadOwnDomainRequest{CustomerId: other.customer.String(), Id: a.id.String()})
	a.refused("read somebody else's", err, connect.CodeNotFound, "")
	// After two months, nobody refuses a move for its age. The registrar is asked how it is, once.
	calls := h.at(a.name).Asked("look")
	h.pass(61 * 24 * time.Hour)
	if d := a.read().GetDomain(); d.GetStaysUntil() != nil || d.GetProof() != domainv1.HolderProof_HOLDER_PROOF_LATE {
		t.Errorf("two months later: %v", d)
	}
	if now := h.at(a.name).Asked("look"); now == calls {
		t.Error("nobody asked the registrar")
	} else if a.read(); h.at(a.name).Asked("look") != now {
		t.Error("the registrar is asked each time")
	}
	h.at(a.name).Down(true)
	h.pass(time.Hour)
	if a.read().GetDomain().GetEndsAt() == nil {
		t.Error("without the registrar, nothing is known")
	}
}

// TestLeadElsewhere: a signed domain leads elsewhere only once everybody has forgotten its key.
func TestLeadElsewhere(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.de"))
	world := h.at(a.name)
	for what, servers := range map[string][]string{"none": nil, "one": {"ns1.other.example"}, "its own": {"ns1.tulips.de", "ns2.tulips.de"}, "no name": {"ns1.other.example", "192.0.2.1"}} {
		if _, err := a.leads("", servers...); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := a.leads(b.project.String())
	a.refused("to where it leads", err, connect.CodeFailedPrecondition, "already")
	d, err := a.leads("", elsewhereServers...)
	h.ok(err)
	if len(d.GetTo().GetNameServers()) != 2 || !d.GetToSince().AsTime().Equal(h.now) || d.GetToBy() == nil || d.GetLeads().GetProjectName() != "tulips" {
		t.Errorf("it is to lead to %v", d)
	}
	a.says("tulips.de is to lead elsewhere", "ns1.other.example, ns2.other.example", "about two days", "Anna did that in your panel, on 2027-01-04, 10:00 UTC", "https://panel.example.com/panel/domains")
	h.tend()
	got, _ := world.Copy(a.name)
	if len(got.Keys) != 0 || got.NameServers[0] != "ns1.ada.example" || !h.host.leaving {
		t.Errorf("at first, the registry has %+v", got)
	}
	h.pass(47 * time.Hour)
	h.tend()
	if got, _ := world.Copy(a.name); got.NameServers[0] != "ns1.ada.example" {
		t.Fatal("some still believe that it is signed, and it leads elsewhere")
	}
	if d := h.domain(a.id); d.Problem != "" || d.Stuck || len(h.staff) != 0 || a.read().GetDomain().GetKey() != domainv1.DomainKey_DOMAIN_KEY_LEAVING {
		t.Errorf("while it waits: %+v, and the staff heard %q", d, h.staff)
	}
	h.host.forgot = true
	h.pass(2 * time.Hour)
	h.tend()
	got, _ = world.Copy(a.name)
	if strings.Join(got.NameServers, " ") != "ns1.other.example ns2.other.example" || !got.Locked {
		t.Errorf("the registry has %+v", got)
	}
	a.says("tulips.de leads there now", "ns1.other.example")
	m := a.read().GetDomain()
	if m.GetTo() != nil || m.GetLeads().GetProjectId() != "" || len(m.GetLeads().GetNameServers()) != 2 || m.GetKey() != domainv1.DomainKey_DOMAIN_KEY_UNSPECIFIED || m.GetNowhere() {
		t.Errorf("it leads to %v", m)
	}
	if a.inLog("domain.to_lead") != 1 || a.inLog("domain.leads") != 1 {
		t.Error("it is not in the audit log")
	}

	// And back: the DNS first, then the registry, then the key.
	h.host.ready, h.host.forgot = false, false
	d, err = a.leads(b.project.String())
	h.ok(err)
	if d.GetToBy() != nil || d.GetTo().GetProjectName() != "tulips" {
		t.Errorf("it is to lead to %v", d)
	}
	a.says("tulips.de is to lead to the project tulips.", "some minutes")
	h.tend()
	if got, _ := world.Copy(a.name); got.NameServers[0] != "ns1.other.example" {
		t.Error("it leads here before its DNS is here")
	}
	h.host.ready = true
	h.pass(zoneLook)
	h.tend()
	got, _ = world.Copy(a.name)
	if got.NameServers[0] != "ns1.ada.example" || len(got.Keys) != 1 {
		t.Errorf("the registry has %+v", got)
	}
	if d := h.domain(a.id); d.KeyState != keyThere || d.NextAt != nil || d.LeadSince != nil || *d.ProjectID != b.project || len(h.letters) != 0 {
		t.Errorf("Innkeeper has %+v, and wrote %q", d, h.letters)
	}
}

// TestLeadsBack: somebody changes their mind while everybody forgets the key.
func TestLeadsBack(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.de"))
	_, err := a.leads("", elsewhereServers...)
	h.ok(err)
	h.tend()
	_, err = a.leads("", "NS2.other.example.", "ns1.other.example")
	a.refused("the same again", err, connect.CodeFailedPrecondition, "already")
	h.pass(time.Minute)
	h.letters = nil
	_, err = a.leads(b.project.String())
	h.ok(err)
	a.says("tulips.de stays where it is", "goes on leading to the project tulips.", "taken back")
	h.tend()
	got, _ := h.at(a.name).Copy(a.name)
	if len(got.Keys) != 1 || got.NameServers[0] != "ns1.ada.example" || h.host.leaving {
		t.Errorf("the registry has %+v", got)
	}
	if m := a.read().GetDomain(); m.GetTo() != nil || m.GetKey() != domainv1.DomainKey_DOMAIN_KEY_THERE {
		t.Errorf("it is %v", m)
	}
}

// TestRegistryRefusesServers: some look whether a name server answers. The domain stays where it was,
// signed again, and the owners read why.
func TestRegistryRefusesServers(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.de"))
	h.at(a.name).Set(func(w *registrartest.World) { w.Refuses("ns2.other.example") })
	_, err := a.leads("", elsewhereServers...)
	h.ok(err)
	h.letters = nil
	h.tend()
	h.host.forgot = true
	h.pass(49 * time.Hour)
	h.tend()
	a.says("tulips.de leads where it did", "could not be led elsewhere: ", "ns2.other.example")
	got, _ := h.at(a.name).Copy(a.name)
	if len(got.Keys) != 1 || got.NameServers[0] != "ns1.ada.example" || a.inLog("domain.stays") != 1 {
		t.Errorf("the registry has %+v", got)
	}
	if d := h.domain(a.id); d.LeadSince != nil || d.KeyState != keyThere || *d.ProjectID != b.project {
		t.Errorf("Innkeeper has %+v", d)
	}
}

// TestKeyFollowsZone: whoever turns off the signatures of the DNS, or removes it, need not think of
// the registry. And one that is gone can be made again.
func TestKeyFollowsZone(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.de"))
	keys := func() int { got, _ := h.at(a.name).Copy(a.name); return len(got.Keys) }
	h.exec(`UPDATE zones SET signing = 'leaving'`)
	h.host.leaving = true
	h.tend()
	if keys() != 0 || h.domain(a.id).KeyState != keyNone {
		t.Errorf("the registry has %d keys", keys())
	}
	calls := h.at(a.name).Asked("look")
	h.tend()
	if n := h.at(a.name).Asked("look"); n != calls {
		t.Error("the registrar is asked again and again")
	}
	h.exec(`UPDATE zones SET signing = 'on'`)
	h.host.leaving = false
	h.tend()
	if keys() != 1 {
		t.Error("the new key is not at the registry")
	}
	h.exec(`UPDATE zones SET removed_at = now()`)
	h.host.gone = true
	h.tend()
	if keys() != 0 {
		t.Error("the key of DNS that is gone is still at the registry")
	}
	if m := a.read().GetDomain(); !m.GetNowhere() {
		t.Errorf("without its DNS, it is %v", m)
	}
	_, err := a.leads(b.project.String())
	h.ok(err)
	h.host.gone = false
	h.tend()
	if m := a.read().GetDomain(); m.GetNowhere() || keys() != 1 || m.GetTo() != nil {
		t.Errorf("with DNS again, it is %v with %d keys", m, keys())
	}
}

// TestHolder: the holder can be changed, with all that the registry wants to know.
func TestHolder(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.com"))
	bert := anna()
	bert.FirstName, bert.LastName, bert.Email = "Bert", "Baker", "bert@tulips.example"
	change := func(agreed string, holder *domainv1.Holder) (*domainv1.OwnDomain, error) {
		r, err := h.s.ChangeOwnHolder(a.ctx, &domainv1.ChangeOwnHolderRequest{CustomerId: b.customer.String(), Id: a.id.String(), Holder: holder, Agreed: agreed})
		return r.GetDomain(), err
	}
	h.at(a.name).Set(func(w *registrartest.World) { w.Have(a.name).Proven = h.now })
	agreed := a.read().GetAgreement()
	_, err := change("yes", bert)
	a.refused("without the words", err, connect.CodeAborted, "another one")
	no := anna()
	no.Phone = "030 123"
	_, err = change(agreed, no)
	a.refused("without the country's code", err, connect.CodeInvalidArgument, "code of the country")
	if len(h.letters) != 0 {
		t.Errorf("nothing changed, and they read %q", h.letters)
	}
	d, err := change(agreed, bert)
	h.ok(err)
	if d.GetProof() != domainv1.HolderProof_HOLDER_PROOF_OPEN || d.GetHolderEmail() != "bert@tulips.example" {
		t.Errorf("a new address has to be confirmed: %v", d)
	}
	got, _ := h.at(a.name).Copy(a.name)
	if got.Holder.LastName != "Baker" || a.read().GetHolder().GetFirstName() != "Bert" || a.inLog("domain.holder_changed") != 1 {
		t.Errorf("the registry has %+v", got.Holder)
	}
	a.says("tulips.com has another holder", "It is Bert Baker now", "Anna did that")
	if n := h.number(`SELECT count(*) FROM domains WHERE agreed_text = $1 AND agreed_at IS NOT NULL`, agreed); n != 1 {
		t.Error("nobody can say to what the new holder agreed")
	}
	remind := func() error {
		_, err := h.s.RemindOwnHolder(a.ctx, &domainv1.RemindOwnHolderRequest{CustomerId: b.customer.String(), Id: a.id.String()})
		return err
	}
	h.ok(remind())
	if h.at(a.name).Asked("remind") != 1 {
		t.Error("nobody reminds them")
	}
	h.at(a.name).Set(func(w *registrartest.World) { w.Have(a.name).Proven = h.now })
	a.refused("once they did", remind(), connect.CodeFailedPrecondition, "nobody has to confirm")
	h.at(a.name).Down(true)
	_, err = change(agreed, anna())
	a.refused("without the registrar", err, connect.CodeUnavailable, "does not answer")
}

// TestHolderBefore: what keeps a domain from being registered can be the holder.
func TestHolderBefore(t *testing.T) {
	h, b := begin(t)
	a := &having{harness: h, buyer: b, ctx: h.ctx, name: "tulips.de"}
	h.openprovider.World.Set(func(w *registrartest.World) { w.Refuses("Müller") })
	a.id = h.orders(b, b.wish("tulips.de"))
	h.tend()
	if d := h.domain(a.id); d.State != stateOrdered || !d.Stuck {
		t.Fatalf("the domain is %+v", d)
	}
	bert := anna()
	bert.LastName = "Baker"
	_, err := h.s.ChangeOwnHolder(h.ctx, &domainv1.ChangeOwnHolderRequest{CustomerId: b.customer.String(), Id: a.id.String(), Holder: bert, Agreed: a.read().GetAgreement()})
	h.ok(err)
	h.tend()
	if got, there := h.at(a.name).Copy(a.name); !there || got.Holder.LastName != "Baker" {
		t.Errorf("the registry has %+v", got)
	}
}

// TestMovesAway: whoever wants to go gets the code, all owners hear of it, and once the domain has
// left, its contract is over.
func TestMovesAway(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.com"))
	lock := func(on bool) (*domainv1.OwnDomain, error) {
		r, err := h.s.LockOwnDomain(a.ctx, &domainv1.LockOwnDomainRequest{CustomerId: b.customer.String(), Id: a.id.String(), Locked: on})
		return r.GetDomain(), err
	}
	d, err := lock(false)
	h.ok(err)
	a.says("tulips.com is not locked any more", "Anna did that")
	if d.GetLocked() || d.GetCodeReadAt() != nil {
		t.Errorf("without its lock, it is %v", d)
	}
	h.exec(`UPDATE domains SET next_at = $1`, h.now)
	h.tend()
	if got, _ := h.at(a.name).Copy(a.name); got.Locked {
		t.Error("Innkeeper locks it again")
	}
	d, err = lock(true)
	h.ok(err)
	if got, _ := h.at(a.name).Copy(a.name); !got.Locked || !d.GetLocked() || len(h.letters) != 0 {
		t.Errorf("with its lock, it is %v, and they read %q", d, h.letters)
	}
	code := func() *domainv1.ReadMovingCodeResponse {
		t.Helper()
		r, err := h.s.ReadMovingCode(a.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: b.customer.String(), Id: a.id.String()})
		h.ok(err)
		return r
	}
	got := code()
	if at, _ := h.at(a.name).Copy(a.name); got.GetCode() == "" || got.GetCode() != at.Code || at.Locked || got.GetDomain().GetLocked() || !got.GetDomain().GetCodeReadAt().AsTime().Equal(h.now) {
		t.Errorf("the code is %q, of %+v", got.GetCode(), at)
	}
	a.says("The code of tulips.com", "its contract with us ends")
	h.pass(time.Minute)
	code()
	if len(h.letters) != 0 || a.inLog("domain.code_read") != 2 {
		t.Errorf("a minute later, they read %q", h.letters)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%' || $1 || '%'`, got.GetCode()); n != 0 || strings.Contains(h.logged.String(), got.GetCode()) {
		t.Error("the code is written down somewhere")
	}
	// It is still here an hour later, and then it is not.
	h.pass(time.Hour)
	h.tend()
	if d := h.domain(a.id); d.State != stateActive || d.NextAt == nil || !d.NextAt.Equal(h.now.Add(askRarely)) || d.Stuck {
		t.Errorf("before it left, it is %+v", d)
	}
	h.at(a.name).Set(func(w *registrartest.World) { w.Leave(a.name) })
	h.pass(time.Hour)
	h.tend()
	if d := h.domain(a.id); d.State != stateEnded || d.EndedWhy != "left" || d.NextAt != nil || h.undone[d.SubscriptionID] != "The domain tulips.com moved to another provider." {
		t.Errorf("after it left, it is %+v", d)
	}
	a.says("tulips.com has moved away", "no more bills", "your site and your mail go on")
	if len(h.staff) != 0 || a.inLog("domain.left") != 1 {
		t.Errorf("the staff heard %q", h.staff)
	}
	if d := a.read().GetDomain(); d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_LEFT || d.GetLeftAt() == nil {
		t.Errorf("it is %v", d)
	}
	_, err = lock(true)
	a.refused("lock it once it has left", err, connect.CodeFailedPrecondition, "not registered")
	h.pass(leftFor)
	if r, err := h.s.ListOwnDomains(a.ctx, &domainv1.ListOwnDomainsRequest{CustomerId: b.customer.String()}); err != nil || len(r.GetDomains()) != 0 {
		t.Errorf("a month later, they have %v, %v", r.GetDomains(), err)
	}
}

// TestGoneWithoutCode: a domain that is not in the account, and of which nobody had the code, did not
// just move. The staff look at it.
func TestGoneWithoutCode(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.com"))
	h.at(a.name).Set(func(w *registrartest.World) { w.Leave(a.name) })
	h.exec(`UPDATE domains SET next_at = $1`, h.now)
	h.tend()
	if d := h.domain(a.id); d.State != stateActive || !d.Stuck || len(h.staff) != 1 {
		t.Errorf("it is %+v", d)
	}
}

// TestLooksLessOften: a domain that never leaves is not asked about for ever.
func TestLooksLessOften(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.com"))
	_, err := h.s.ReadMovingCode(a.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: b.customer.String(), Id: a.id.String()})
	h.ok(err)
	next := func(after time.Duration) {
		t.Helper()
		h.tend()
		if d := h.domain(a.id); d.NextAt == nil || !d.NextAt.Equal(h.now.Add(after)) {
			t.Errorf("it looks again at %v, now is %v", d.NextAt, h.now)
		}
	}
	h.pass(time.Hour)
	next(askRarely)
	h.pass(leavesSoon)
	next(leavesLater)
	h.pass(leavesLast)
	h.tend()
	if d := h.domain(a.id); d.NextAt != nil {
		t.Error("it is looked at for ever")
	}
}

// TestNoLock: registries of countries often have none. The code is enough there.
func TestNoLock(t *testing.T) {
	h, b := begin(t)
	a := h.has(b, b.wish("tulips.de"))
	h.at(a.name).Set(func(w *registrartest.World) { w.Have(a.name).Locked, w.Have(a.name).NoLock = false, true })
	h.pass(freshFor)
	if m := a.read().GetDomain(); m.GetLockable() || m.GetStaysUntil() != nil {
		t.Errorf("it is %v", m)
	}
	_, err := h.s.LockOwnDomain(a.ctx, &domainv1.LockOwnDomainRequest{CustomerId: b.customer.String(), Id: a.id.String(), Locked: true})
	a.refused("lock it", err, connect.CodeFailedPrecondition, "has no lock")
	r, err := h.s.ReadMovingCode(a.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: b.customer.String(), Id: a.id.String()})
	if err != nil || r.GetCode() == "" {
		t.Errorf("the code is %q, %v", r.GetCode(), err)
	}
}
