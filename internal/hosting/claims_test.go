// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// claiming is a harness with two customers who are strangers to each other, with a project and a
// site each.
type claiming struct {
	*harness
	dns           mailRecords
	texts         registry
	node          uuid.UUID
	person        context.Context
	mallory, tina string // their customers
	projects      map[string]string
	sites         map[string]string
	told          []string
	brings        []byte // records that a domain has already
}

func newClaiming(t *testing.T) *claiming {
	t.Helper()
	h := &claiming{harness: newHarness(t), texts: registry{}, projects: map[string]string{}, sites: map[string]string{}}
	h.node = h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	h.withMail()
	h.dns = h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // withMail set it
	h.svc.cfg.Domains = h.texts
	h.svc.cfg.Tell = func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
		h.told = append(h.told, customer.String()+": "+subject+"\n"+text)
		return true, nil
	}
	h.person = auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	h.mallory, h.tina = h.customer("Mallory"), h.customer("Tina")
	for name, customer := range map[string]string{"mallory": h.mallory, "tina": h.tina} {
		p := must[*hostingv1.CreateAccountResponse](h.harness)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer})).GetAccount().GetId()
		h.projects[name] = p
		h.sites[name] = must[*hostingv1.CreateSiteResponse](h.harness)(siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: p, Name: "main"})).GetSite().GetId()
	}
	h.sync()
	return h
}

func (h *claiming) adds(who, domain string) error {
	_, err := siteHandler{h.svc}.AddDomain(h.person, &hostingv1.AddDomainRequest{SiteId: h.sites[who], Domain: domain, AddWww: true})
	h.sync()
	return err
}

// removes takes a domain and its www. from a site.
func (h *claiming) removes(who, domain string) {
	h.t.Helper()
	for _, d := range []string{"www." + domain, domain} {
		if _, err := (siteHandler{h.svc}).RemoveDomain(h.person, &hostingv1.RemoveDomainRequest{SiteId: h.sites[who], Domain: d}); err != nil {
			h.t.Fatal(err)
		}
	}
}

// served are the domains under which a site is there, without the preview.
func (h *claiming) served(who string) string {
	h.t.Helper()
	var out []string
	for _, d := range h.siteSpec(h.sites[who]).GetDomains() {
		if !strings.HasSuffix(d.GetName(), ".sslip.io") {
			out = append(out, d.GetName())
		}
	}
	return strings.Join(out, " ")
}

// has are the domains of a site as the panel lists them, those that wait with a question mark.
func (h *claiming) has(who string) (string, *hostingv1.DomainProof) {
	h.t.Helper()
	res := must[*hostingv1.ListSitesResponse](h.harness)(siteHandler{h.svc}.ListSites(h.person, &hostingv1.ListSitesRequest{ProjectId: h.projects[who]}))
	var out []string
	var proof *hostingv1.DomainProof
	for _, d := range res.GetSites()[0].GetDomains() {
		n := d.GetName()
		if d.GetPrimary() {
			n += "*"
		}
		if d.GetProof() != nil {
			n, proof = n+"?", d.GetProof()
		}
		out = append(out, n)
	}
	return strings.Join(out, " "), proof
}

func (h *claiming) look(after time.Duration) {
	h.t.Helper()
	h.now = h.now.Add(after)
	if err := h.svc.lookAtClaims(bg); err != nil {
		h.t.Fatal(err)
	}
	h.sync()
}

func (h *claiming) state(customer, name string) string {
	h.t.Helper()
	c, err := h.st.Queries().GetClaim(bg, db.GetClaimParams{CustomerID: uuid.MustParse(customer), Name: name})
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(c.State + " " + c.Proof)
}

// byItself checks that the audit log has something once that nobody did who is signed in.
func (h *claiming) byItself(action, details string) {
	h.t.Helper()
	var n int
	if err := h.st.Pool().QueryRow(bg, `SELECT count(*) FROM audit_events WHERE action = $1 AND details = $2::jsonb AND actor_user_id IS NULL`, action, details).Scan(&n); err != nil || n != 1 {
		h.t.Errorf("the audit log has %s %d times: %v", action, n, err)
	}
}

func proofIn(err error) *hostingv1.DomainProof {
	var ce *connect.Error
	if errors.As(err, &ce) {
		for _, d := range ce.Details() {
			if m, derr := connectproto.UnmarshalErrorDetail(d); derr == nil {
				if p, ok := m.(*hostingv1.DomainProof); ok {
					return p
				}
			}
		}
	}
	return nil
}

// TestLeftDomain: whoever enters a domain that somebody left here gets nothing of it, until its DNS
// says that it is theirs (ADR-0052, decision 14).
func TestLeftDomain(t *testing.T) {
	h := newClaiming(t)
	// Only the name with www. still leads here, and one of two addresses.
	h.dns["www.left.example"] = "192.0.2.10"
	if err := h.adds("mallory", "left.example"); err != nil {
		t.Fatal(err)
	}
	if got := h.served("mallory"); got != "" {
		t.Errorf("Mallory's site is served at %s", got)
	}
	got, proof := h.has("mallory")
	if got != "left.example*? www.left.example?" || proof.GetDomain() != "left.example" || proof.GetRecordName() != "_innkeeper.left.example" {
		t.Errorf("the panel has %s, with %v", got, proof)
	}
	h.look(time.Minute)
	h.look(time.Hour)
	if h.served("mallory") != "" {
		t.Error("it is served after a while")
	}
	// Taking it away and entering it again changes nothing, nor does a name below it.
	if _, err := (siteHandler{h.svc}).RemoveDomain(h.person, &hostingv1.RemoveDomainRequest{SiteId: h.sites["mallory"], Domain: "left.example"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"left.example", "www.left.example"} {
		if err := h.adds("mallory", d); err != nil && connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Fatal(err)
		}
	}
	h.dns["old.left.example"] = "192.0.2.10"
	if err := h.adds("mallory", "old.left.example"); err != nil {
		t.Fatal(err)
	}
	if got := h.served("mallory"); got != "" {
		t.Errorf("Mallory's site is served at %s", got)
	}

	// With the record, it is all theirs at once, with the names below it.
	_, proof = h.has("mallory")
	h.texts["_innkeeper.left.example TXT"] = []string{"something else", proof.GetRecordValue()}
	// Asked again at once, it does not say what it found before the record was there.
	began := time.Now()
	res, err := siteHandler{h.svc}.LookAtDomain(h.person, &hostingv1.LookAtDomainRequest{ProjectId: h.projects["mallory"], Domain: "www.left.example"})
	h.sync()
	if err != nil || !res.GetProven() || h.served("mallory") != "left.example old.left.example www.left.example www.old.left.example" {
		t.Errorf("with the record: %v, %v, served at %s", res, err, h.served("mallory"))
	}
	if waited := time.Since(began); waited < lookAtDomainAfter-time.Second {
		t.Errorf("it looked again after %s", waited)
	}
	h.byItself("hosting.domain_proven", `{"by": "record", "domain": "left.example"}`)
	// The record can go, and what they add below it is theirs.
	delete(h.texts, "_innkeeper.left.example TXT")
	h.dns["new.left.example"] = "192.0.2.10"
	if err := h.adds("mallory", "new.left.example"); err != nil || !strings.Contains(h.served("mallory"), "new.left.example") {
		t.Errorf("below it: %v, served at %s", err, h.served("mallory"))
	}
}

// TestComesHere: most people enter their domain and then change its DNS. They notice nothing
// (decision 15).
func TestComesHere(t *testing.T) {
	h := newClaiming(t)
	h.dns["tulips.example"] = "198.51.100.7"
	if err := h.adds("tina", "tulips.example"); err != nil {
		t.Fatal(err)
	}
	if got, proof := h.has("tina"); got != "tulips.example* www.tulips.example" || proof != nil || h.served("tina") != "tulips.example www.tulips.example" {
		t.Errorf("the panel has %s with %v, served at %s", got, proof, h.served("tina"))
	}
	if got := h.state(h.tina, "tulips.example"); got != "open" {
		t.Errorf("it is %s", got)
	}
	h.dns["tulips.example"] = "192.0.2.10"
	h.look(time.Minute)
	if got := h.state(h.tina, "tulips.example"); got != "open" {
		t.Errorf("while www. leads nowhere, it is %s", got)
	}
	h.dns["www.tulips.example"] = "192.0.2.10"
	h.look(time.Minute)
	if got := h.state(h.tina, "tulips.example"); got != "proven led" {
		t.Errorf("once it leads here, it is %s", got)
	}

	// If the DNS does not answer, nobody can say that it did not lead here.
	h.dns["silent.example"] = "?"
	if err := h.adds("tina", "silent.example"); err != nil {
		t.Fatal(err)
	}
	if got := h.state(h.tina, "silent.example"); got != "waits" {
		t.Errorf("without an answer, it is %s", got)
	}
	h.dns["silent.example"] = "198.51.100.7"
	h.look(time.Minute)
	if got := h.state(h.tina, "silent.example"); got != "open" || !strings.Contains(h.served("tina"), "silent.example") {
		t.Errorf("with an answer, it is %s, served at %s", got, h.served("tina"))
	}
}

// TestStaffKnow: the staff look for themselves, and can say so later (decision 14).
func TestStaffKnow(t *testing.T) {
	h := newClaiming(t)
	h.dns["left.example"], h.dns["friend.example"] = "192.0.2.10", "192.0.2.10"
	if _, err := (siteHandler{h.svc}).AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: h.sites["tina"], Domain: "friend.example"}); err != nil {
		t.Fatal(err)
	}
	if err := h.adds("tina", "left.example"); err != nil {
		t.Fatal(err)
	}
	if got := h.served("tina"); got != "friend.example" || h.state(h.tina, "friend.example") != "proven staff" {
		t.Errorf("served at %s", got)
	}
	if _, err := (siteHandler{h.svc}).ConfirmDomain(h.owner, &hostingv1.ConfirmDomainRequest{ProjectId: h.projects["tina"], Domain: "left.example"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if got := h.served("tina"); got != "friend.example left.example www.left.example" {
		t.Errorf("served at %s", got)
	}
	if _, err := (siteHandler{h.svc}).ConfirmDomain(h.owner, &hostingv1.ConfirmDomainRequest{ProjectId: h.projects["tina"], Domain: "nobody.example"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("one that they do not have: %v", err)
	}
	// The host's own projects need nothing.
	own := h.mustCreate("own", "").GetId()
	made := must[*hostingv1.CreateSiteResponse](h.harness)(siteHandler{h.svc}.CreateSite(h.person, &hostingv1.CreateSiteRequest{ProjectId: own, Name: "main", Domain: "own.example"}))
	h.dns["own2.example"] = "192.0.2.10"
	if _, err := (siteHandler{h.svc}).AddDomain(h.person, &hostingv1.AddDomainRequest{SiteId: made.GetSite().GetId(), Domain: "own2.example"}); err != nil {
		t.Fatal(err)
	}
	h.sites["own"] = made.GetSite().GetId()
	h.sync()
	if got := h.served("own"); got != "own.example own2.example" {
		t.Errorf("the host's own is served at %s", got)
	}
}

// TestTakenBack: nobody keeps others from their domain by entering it first (decision 16).
func TestTakenBack(t *testing.T) {
	h := newClaiming(t)
	// Mallory enters Tina's domain before her, and waits until she comes.
	for _, d := range []string{"mine.example", "tulips.example", "loans.example"} {
		if err := h.adds("mallory", d); err != nil {
			t.Fatal(err)
		}
	}
	h.dns["tulips.example"], h.dns["www.tulips.example"] = "192.0.2.10", "192.0.2.10"
	h.look(time.Minute)
	if got := h.state(h.mallory, "tulips.example"); got != "proven led" {
		t.Errorf("Mallory's is %s", got)
	}
	if err := h.adds("mallory", "login.tulips.example"); err != nil || !strings.Contains(h.served("mallory"), "login.tulips.example") {
		t.Fatalf("below what leads here: %v, served at %s", err, h.served("mallory"))
	}
	err := h.adds("tina", "tulips.example")
	proof := proofIn(err)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || proof.GetRecordName() != "_innkeeper.tulips.example" || !strings.Contains(err.Error(), proof.GetRecordValue()) || strings.Contains(err.Error(), "allory") {
		t.Fatalf("Tina hears %v, with %v", err, proof)
	}
	// Mallory's own record does not help Mallory: it is Tina's DNS.
	h.texts["_innkeeper.tulips.example TXT"] = []string{proof.GetRecordValue()}
	if err := h.adds("tina", "tulips.example"); err != nil {
		t.Fatal(err)
	}
	if h.served("tina") != "tulips.example www.tulips.example" || h.served("mallory") != "mine.example loans.example www.loans.example www.mine.example" {
		t.Errorf("Tina's is served at %s, Mallory's at %s", h.served("tina"), h.served("mallory"))
	}
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], h.mallory+": tulips.example is not in your project mallory any more") {
		t.Errorf("told %q", h.told)
	}
	h.byItself("hosting.domain_taken", `{"site": "main", "domain": "tulips.example", "project": "mallory"}`)
	// What Mallory has below it is served no more either.
	if got := h.state(h.mallory, "tulips.example"); got != "waits" {
		t.Errorf("Mallory's claim is %s", got)
	}
	if got, _ := h.has("mallory"); !strings.Contains(got, "login.tulips.example?") {
		t.Errorf("Mallory has %s", got)
	}
	h.removes("mallory", "login.tulips.example")
	// It is hers for good now, whatever Mallory does.
	h.look(time.Minute)
	if err := h.adds("mallory", "tulips.example"); err == nil || !strings.Contains(err.Error(), "already belongs") {
		t.Errorf("Mallory comes back: %v", err)
	}
	if err := h.adds("mallory", "login.tulips.example"); connect.CodeOf(err) != connect.CodeFailedPrecondition || proofIn(err) != nil || !strings.Contains(err.Error(), "Ask your host") {
		t.Errorf("Mallory below it: %v", err)
	}

	// If she leaves, it is not Mallory's again.
	h.removes("tina", "tulips.example")
	if err := h.adds("mallory", "tulips.example"); err != nil || strings.Contains(h.served("mallory"), "tulips") {
		t.Errorf("after she left: %v, Mallory's is served at %s", err, h.served("mallory"))
	}
	h.removes("mallory", "tulips.example")

	// The primary domain goes too, and another one takes its place.
	err = h.adds("tina", "mine.example")
	h.texts["_innkeeper.mine.example TXT"] = []string{proofIn(err).GetRecordValue()}
	if err := h.adds("tina", "mine.example"); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.has("mallory"); got != "loans.example* www.loans.example" {
		t.Errorf("Mallory has %s", got)
	}

	// Whoever buys a domain has the record, and whoever sold it has it no more.
	h.texts["_innkeeper.loans.example TXT"] = nil
	err = h.adds("tina", "shop.loans.example")
	if proof = proofIn(err); proof.GetRecordName() != "_innkeeper.shop.loans.example" {
		t.Fatalf("below what somebody else entered: %v", err)
	}
	h.texts["_innkeeper.shop.loans.example TXT"] = []string{proof.GetRecordValue()}
	if err := h.adds("tina", "shop.loans.example"); err != nil {
		t.Errorf("below it, with the record: %v", err)
	}
	if got, _ := h.has("mallory"); got != "loans.example* www.loans.example" {
		t.Errorf("Mallory has %s", got)
	}
}

// TestBareName: the name alone, with nothing below it that would keep others from it as well, goes
// to nobody without a record, and to its owner with one.
func TestBareName(t *testing.T) {
	h := newClaiming(t)
	add := func(who string) error {
		_, err := siteHandler{h.svc}.AddDomain(h.person, &hostingv1.AddDomainRequest{SiteId: h.sites[who], Domain: "bare.example"})
		h.sync()
		return err
	}
	if err := add("mallory"); err != nil {
		t.Fatal(err)
	}
	err := add("tina")
	proof := proofIn(err)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || proof.GetRecordName() != "_innkeeper.bare.example" || h.served("mallory") != "bare.example" || h.served("tina") != "" || len(h.told) != 0 {
		t.Fatalf("without a record: %v, served at %q and %q, told %q", err, h.served("mallory"), h.served("tina"), h.told)
	}
	h.texts["_innkeeper.bare.example TXT"] = []string{proof.GetRecordValue()}
	if err := add("tina"); err != nil || h.served("mallory") != "" || h.served("tina") != "bare.example" {
		t.Errorf("with the record: %v, served at %q and %q", err, h.served("mallory"), h.served("tina"))
	}
}

// TestSoldDomain: a record that is gone does not hold against one that is there.
func TestSoldDomain(t *testing.T) {
	h := newClaiming(t)
	h.dns["sold.example"] = "192.0.2.10"
	if err := h.adds("mallory", "sold.example"); err != nil {
		t.Fatal(err)
	}
	_, first := h.has("mallory")
	h.texts["_innkeeper.sold.example TXT"] = []string{first.GetRecordValue()}
	h.look(time.Minute)
	if got := h.state(h.mallory, "sold.example"); got != "proven record" {
		t.Fatalf("it is %s", got)
	}
	err := h.adds("tina", "sold.example")
	if proofIn(err) != nil || connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("while it is somebody else's: %v", err)
	}
	c, err := h.st.Queries().GetClaim(bg, db.GetClaimParams{CustomerID: uuid.MustParse(h.tina), Name: "sold.example"})
	if err != nil {
		t.Fatal(err)
	}
	// Both records are there: the first one keeps it.
	h.texts["_innkeeper.sold.example TXT"] = []string{first.GetRecordValue(), c.Word}
	if err := h.adds("tina", "sold.example"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("with both records: %v", err)
	}
	h.exec(`DELETE FROM domain_claims WHERE customer_id = $1`, h.tina)
	_ = h.adds("tina", "sold.example")
	c, err = h.st.Queries().GetClaim(bg, db.GetClaimParams{CustomerID: uuid.MustParse(h.tina), Name: "sold.example"})
	if err != nil {
		t.Fatal(err)
	}
	h.texts["_innkeeper.sold.example TXT"] = []string{c.Word}
	if err := h.adds("tina", "sold.example"); err != nil || h.served("mallory") != "" {
		t.Errorf("after it was sold: %v, Mallory's is served at %s", err, h.served("mallory"))
	}
}

// TestLeftMail: nobody gets the mail of a domain that somebody left here.
func TestLeftMail(t *testing.T) {
	h := newClaiming(t)
	mail := mailHandler{h.svc}
	h.dns["left.example MX"], h.dns["host1.host.example"] = "10 host1.host.example.", "192.0.2.10"
	h.dns["left.example"] = "198.51.100.7" // its site leads elsewhere
	if err := h.adds("mallory", "left.example"); err != nil || h.state(h.mallory, "left.example") != "open" {
		t.Fatalf("its site: %v, %s", err, h.state(h.mallory, "left.example"))
	}
	d := must[*hostingv1.AddMailDomainResponse](h.harness)(mail.AddMailDomain(h.person, &hostingv1.AddMailDomainRequest{ProjectId: h.projects["mallory"], Name: "left.example"})).GetDomain()
	placed := func() bool {
		h.t.Helper()
		if err := h.svc.syncMail(bg, jobs.Event{Type: EventMailChanged, Subject: d.GetId()}); err != nil {
			t.Fatal(err)
		}
		_, obj := h.mailObject(h.node, post.DomainKind, uuid.MustParse(d.GetId()))
		return obj.GetMailDomain().GetReceives()
	}
	list := func() *hostingv1.MailDomain {
		return must[*hostingv1.ListMailResponse](h.harness)(mail.ListMail(h.person, &hostingv1.ListMailRequest{ProjectId: h.projects["mallory"]})).GetDomains()[0]
	}
	if placed() || list().GetProof().GetRecordName() != "_innkeeper.left.example" || h.state(h.mallory, "left.example") != "waits" {
		t.Errorf("Mallory gets its mail: %v, %s", list(), h.state(h.mallory, "left.example"))
	}
	h.texts["_innkeeper.left.example TXT"] = []string{list().GetProof().GetRecordValue()}
	h.look(time.Minute)
	if !placed() || list().GetProof() != nil {
		t.Errorf("with the record: %v", list())
	}
}

// TestForgottenClaims: a domain that was removed has to be shown again after a while, as it may
// have another owner by then. One that somebody removed by mistake need not.
func TestForgottenClaims(t *testing.T) {
	h := newClaiming(t)
	if err := h.adds("tina", "tulips.example"); err != nil {
		t.Fatal(err)
	}
	h.dns["tulips.example"], h.dns["www.tulips.example"] = "192.0.2.10", "192.0.2.10"
	h.look(time.Minute)
	remove := func() {
		t.Helper()
		if _, err := (siteHandler{h.svc}).RemoveDomain(h.person, &hostingv1.RemoveDomainRequest{SiteId: h.sites["tina"], Domain: "tulips.example"}); err != nil {
			t.Fatal(err)
		}
	}
	remove()
	h.look(2 * time.Hour)
	h.look(60 * 24 * time.Hour)
	if err := h.adds("tina", "tulips.example"); err != nil || h.served("tina") == "" {
		t.Errorf("after two months: %v, served at %q", err, h.served("tina"))
	}
	h.look(2 * time.Hour)
	remove()
	h.look(time.Minute)
	h.look(91 * 24 * time.Hour)
	if err := h.adds("tina", "tulips.example"); err != nil || h.served("tina") != "" {
		t.Errorf("after three months: %v, served at %q", err, h.served("tina"))
	}
	if got := h.state(h.tina, "tulips.example"); got != "waits" {
		t.Errorf("it is %s", got)
	}
}

func TestClaimName(t *testing.T) {
	for domain, want := range map[string]string{
		"example.com": "example.com", "www.example.com": "example.com", "*.example.com": "example.com", "shop.example.com": "shop.example.com", "www.shop.example.com": "shop.example.com",
		"www.com": "www.com", "www.co.uk": "www.co.uk", "www.www.example.com": "www.example.com",
	} {
		if got := claimName(domain); got != want {
			t.Errorf("%s: %s, want %s", domain, got, want)
		}
	}
	w := waits{"example.com": {Name: "example.com"}}
	for domain, want := range map[string]bool{"example.com": true, "www.example.com": true, "a.b.example.com": true, "*.example.com": true, "myexample.com": false, "com": false} {
		if got := w.of(domain) != nil; got != want {
			t.Errorf("%s waits: %v", domain, got)
		}
	}
	if !slices.Equal(upwards("a.example.co.uk"), []string{"a.example.co.uk", "example.co.uk"}) {
		t.Error("the names above are wrong")
	}
}
