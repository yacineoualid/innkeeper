// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

func TestLookAtName(t *testing.T) {
	h := newClaiming(t)
	h.exec(`UPDATE installation SET answers = jsonb_build_object('identity', jsonb_build_object('public_ipv4', '192.0.2.10'))`)
	h.dns["tulips.example"], h.dns["here.example"], h.dns["www.here.example"] = "198.51.100.7", "192.0.2.10", "192.0.2.10"
	h.dns["silent.example"] = "?"
	if err := h.adds("mallory", "roses.example"); err != nil {
		t.Fatal(err)
	}
	rows := func() (n int) {
		if err := h.st.Pool().QueryRow(bg, `SELECT (SELECT count(*) FROM site_domains) + (SELECT count(*) FROM domain_claims) + (SELECT count(*) FROM audit_events)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := rows()
	look := func(ctx context.Context, project, domain string) *hostingv1.LookAtNameResponse {
		t.Helper()
		res, err := siteHandler{h.svc}.LookAtName(ctx, &hostingv1.LookAtNameRequest{ProjectId: project, Domain: domain})
		if err != nil {
			t.Fatalf("%s: %v", domain, err)
		}
		return res
	}
	tina := h.projects["tina"]
	for domain, want := range map[string]*hostingv1.LookAtNameResponse{
		"  Tulips.Example ": {Domain: "tulips.example", Addresses: []string{"198.51.100.7"}},
		"new.example":       {Domain: "new.example"},
		"silent.example":    {Domain: "silent.example"},
		// It leads here, and nobody has shown whose it is: somebody may have left it behind.
		"here.example": {Domain: "here.example", LeadsHere: true, Addresses: []string{"192.0.2.10"}, ToShow: true},
	} {
		if got := look(h.person, tina, domain); !proto.Equal(got, want) {
			t.Errorf("%q: %v, want %v", domain, got, want)
		}
	}
	if got := look(h.owner, tina, "here.example"); got.GetToShow() || !got.GetLeadsHere() {
		t.Errorf("the staff see for themselves: %v", got)
	}
	if n := rows(); n != before {
		t.Errorf("%d rows were there, now %d: looking left something behind", before, n)
	}
	// It led elsewhere when they entered it, so they do not have to show it once it leads here.
	h.exec(`INSERT INTO domain_claims (customer_id, name, state, proof, used_for, word, entered_at, looked_at) VALUES ($1, 'here.example', 'open', '', 'site', 'x', now(), now())`, h.tina)
	if got := look(h.person, tina, "www.here.example"); got.GetToShow() || !got.GetLeadsHere() {
		t.Errorf("one that was entered before: %v", got)
	}
	before = rows()
	// What somebody else has is no more than that. Whose it is, nobody learns.
	got := look(h.person, tina, "roses.example")
	if got.GetProblem() == "" || got.GetSite() != "" || strings.Contains(got.String(), "mallory") {
		t.Errorf("another's domain: %v", got)
	}
	if got := look(h.person, h.projects["mallory"], "roses.example"); got.GetSite() != "main" || got.GetProblem() == "" {
		t.Errorf("one's own site: %v", got)
	}
	for _, bad := range []string{"", "example", "https://example.com/x", "a b.example", "*.example.com", "x.203-0-113-10.sslip.io", strings.Repeat("a", 300) + ".example"} {
		if got := look(h.person, tina, bad); got.GetProblem() == "" || got.GetLeadsHere() {
			t.Errorf("%q: %v", bad, got)
		}
	}
	if n := rows(); n != before {
		t.Errorf("%d rows were there, now %d: looking left something behind", before, n)
	}
	if _, err := (siteHandler{h.svc}).LookAtName(h.person, &hostingv1.LookAtNameRequest{ProjectId: uuid.NewString(), Domain: "a.example"}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no such project: %v", err)
	}
	if _, err := (siteHandler{h.svc}).LookAtName(bg, &hostingv1.LookAtNameRequest{ProjectId: tina, Domain: "a.example"}); codeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without signing in: %v", err)
	}
	// Trying one name after the other comes to an end.
	tries := 0
	var err error
	for ; tries < 200 && err == nil; tries++ {
		_, err = siteHandler{h.svc}.LookAtName(h.person, &hostingv1.LookAtNameRequest{ProjectId: tina, Domain: "new.example"})
	}
	if codeOf(err) != connect.CodeResourceExhausted || tries > 61 {
		t.Errorf("after %d: %v", tries, err)
	}
}

// TestLookAtNameWithZone: with its DNS here, a domain needs no steps elsewhere, nor to be shown.
func TestLookAtNameWithZone(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	h.svc.cfg.Resolver = addressBook{"flowers.example": "192.0.2.10", "shop.flowers.example": "192.0.2.10"}
	customer := h.customer("Tina")
	project := func(name, customer string) string {
		return must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer})).GetAccount().GetId()
	}
	tina, other := project("tina", customer), project("other", h.customer("Mallory"))
	if _, err := (zoneHandler{h.svc}).CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: tina, Name: "flowers.example"}); err != nil {
		t.Fatal(err)
	}
	ctx := h.person("Somebody", customer)
	res := must[*hostingv1.LookAtNameResponse](h)(siteHandler{h.svc}.LookAtName(ctx, &hostingv1.LookAtNameRequest{ProjectId: tina, Domain: "shop.flowers.example"}))
	if res.GetZone() != "flowers.example" || !res.GetToShow() || !res.GetLeadsHere() || res.GetProblem() != "" {
		t.Errorf("with its DNS here, which nobody uses yet: %v", res)
	}
	h.exec(`UPDATE zones SET leads = 'used'`)
	res = must[*hostingv1.LookAtNameResponse](h)(siteHandler{h.svc}.LookAtName(ctx, &hostingv1.LookAtNameRequest{ProjectId: tina, Domain: "shop.flowers.example"}))
	if res.GetToShow() || !res.GetLeadsHere() || len(res.GetAddresses()) != 0 {
		t.Errorf("with its DNS here, nobody has to be asked where it leads: %v", res)
	}
	res = must[*hostingv1.LookAtNameResponse](h)(siteHandler{h.svc}.LookAtName(ctx, &hostingv1.LookAtNameRequest{ProjectId: other, Domain: "shop.flowers.example"}))
	if res.GetZone() != "" || res.GetProblem() == "" {
		t.Errorf("another customer's DNS: %v", res)
	}
}

func TestUnpackIntoSite(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	sites := siteHandler{h.svc}
	blog := must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog"})).GetSite().GetId()
	var asked []*agentv1.AgentRequest
	var answer *agentv1.AgentResponse
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		asked = append(asked, req)
		return answer, nil
	}
	files := fileHandler{h.svc}
	unpack := func(ctx context.Context, site, path string) error {
		_, err := files.UnpackIntoSite(ctx, &hostingv1.UnpackIntoSiteRequest{SiteId: site, Path: path})
		return err
	}
	for name, c := range map[string]struct {
		ctx        context.Context
		site, path string
		want       connect.Code
	}{
		"no site":            {h.owner, uuid.NewString(), "a.zip", connect.CodeNotFound},
		"no ID":              {h.owner, "x", "a.zip", connect.CodeInvalidArgument},
		"another's file":     {h.owner, blog, "../bob/a.zip", connect.CodeInvalidArgument},
		"the home itself":    {h.owner, blog, ".", connect.CodeInvalidArgument},
		"without signing in": {bg, blog, "a.zip", connect.CodeUnauthenticated},
	} {
		if err := unpack(c.ctx, c.site, c.path); codeOf(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(asked) != 0 {
		t.Errorf("the agent was asked %v", asked)
	}
	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "a file is being unpacked into this site already"}}}
	if err := unpack(h.owner, blog, "a.zip"); err == nil || h.auditCount(audit.ActionSiteFilled) != 0 {
		t.Errorf("the agent has no time: %v", err)
	}
	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartUnpack{StartUnpack: &agentv1.StartUnpackResponse{}}}
	if err := unpack(h.owner, blog, ".innkeeper-upload-1.zip"); err != nil {
		t.Fatal(err)
	}
	q := asked[len(asked)-1].GetStartUnpack()
	if q.GetAccount() != "alice" || q.GetUid() == 0 || q.GetSite() != "blog" || q.GetFile() != "/home/alice/.innkeeper-upload-1.zip" {
		t.Errorf("the agent is asked %v", q)
	}
	if d := h.auditDetails(audit.ActionSiteFilled, "site"); d["name"] != "blog" || d["project"] != "alice" {
		t.Errorf("the log has %v", d)
	}

	read := func() *hostingv1.Unpacking {
		t.Helper()
		return must[*hostingv1.ReadUnpackingResponse](h)(files.ReadUnpacking(h.owner, &hostingv1.ReadUnpackingRequest{SiteId: blog})).GetUnpacking()
	}
	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadUnpack{ReadUnpack: &agentv1.ReadUnpackResponse{}}}
	if u := read(); u != nil {
		t.Errorf("without one: %v", u)
	}
	answer.GetReadUnpack().Progress = &agentv1.UnpackProgress{
		State: agentv1.UnpackProgress_STATE_DONE, Files: 3, AllFiles: 4, Bytes: 5, AllBytes: 6, Problem: "p", FirstPage: "index.php", LeftOut: []string{"a"}, LeftOutCount: 7, Beside: []string{"b"},
	}
	if u, want := read(), (&hostingv1.Unpacking{
		State: hostingv1.UnpackingState_UNPACKING_STATE_DONE, Files: 3, AllFiles: 4, Bytes: 5, AllBytes: 6, Problem: "p", FirstPage: "index.php", LeftOut: []string{"a"}, LeftOutCount: 7, Beside: []string{"b"},
	}); !proto.Equal(u, want) {
		t.Errorf("it says %v, want %v", u, want)
	}
	if _, err := files.ReadUnpacking(auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID}), &hostingv1.ReadUnpackingRequest{SiteId: uuid.NewString()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no such site: %v", err)
	}
}

// TestAskSite: a new site gets its certificate as its own server asks it. Nobody asks for one whose domain leads
// elsewhere, and not all the time for one that cannot be had.
func TestAskSite(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	h.svc.cfg.Resolver = addressBook{"here.example": "192.0.2.10", "away.example": "198.51.100.7"}
	alice := h.mustCreate("alice", "")
	sites := siteHandler{h.svc}
	site := func(name, domain string) string {
		return must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: name, Domain: domain})).GetSite().GetId()
	}
	var asked []string
	problem := ""
	h.svc.ask = func(_ context.Context, n uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		asked = append(asked, req.GetVisitSite().GetHost())
		if n != node {
			t.Errorf("the server %s was asked", n)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_VisitSite{VisitSite: &agentv1.VisitSiteResponse{Problem: problem}}}, nil
	}
	ask := func(id string) *hostingv1.AskSiteResponse {
		t.Helper()
		return must[*hostingv1.AskSiteResponse](h)(sites.AskSite(h.owner, &hostingv1.AskSiteRequest{SiteId: id}))
	}
	if _, err := sites.AskSite(h.owner, &hostingv1.AskSiteRequest{SiteId: uuid.NewString()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no such site: %v", err)
	}

	res := ask(site("away", "away.example"))
	if want := (&hostingv1.AskSiteResponse{Host: "away.example", Addresses: []string{"198.51.100.7"}}); !proto.Equal(res, want) || len(asked) != 0 {
		t.Errorf("one that leads elsewhere: %v, asked %q", res, asked)
	}
	preview := ask(site("later", ""))
	if !preview.GetReached() || !preview.GetLeadsHere() || !strings.HasSuffix(preview.GetHost(), ".sslip.io") || len(asked) != 1 || asked[0] != preview.GetHost() {
		t.Errorf("a preview: %v, asked %q", preview, asked)
	}

	// Without a certificate, there are more and more minutes in between.
	here := site("here", "here.example")
	problem, asked = "the connection broke off", nil
	for range 60 * 60 {
		if res := ask(here); res.GetReached() || !res.GetLeadsHere() || res.GetProblem() != problem {
			t.Fatalf("while it has no certificate: %v", res)
		}
		h.now = h.now.Add(time.Second)
	}
	if n := len(asked); n < 6 || n > 12 {
		t.Errorf("in an hour, it was asked %d times", n)
	}
	h.now = h.now.Add(askMost)
	problem = "it answered 503 (Service Unavailable)"
	if res := ask(here); !res.GetReached() || res.GetProblem() != problem {
		t.Errorf("one that is closed still: %v", res)
	}
	problem, asked = "", nil
	for range 3 {
		if res := ask(here); !res.GetReached() || res.GetProblem() != "" {
			t.Errorf("one that is there: %v", res)
		}
	}
	if len(asked) != 3 {
		t.Errorf("asked %q", asked)
	}

	// With its DNS here, it is asked once our name servers have its record. Nobody looks for that before, as the DNS
	// would keep the answer that there is none.
	zone := must[*hostingv1.CreateZoneResponse](h)(zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: alice.GetId(), Name: "flowers.example"})).GetZone()
	h.exec(`UPDATE zones SET leads = 'used' WHERE id = $1`, zone.GetId())
	shop := site("shop", "shop.flowers.example")
	asked = nil
	h.svc.cfg.Resolver = addressBook{}
	for _, what := range []string{"before the zone has it", "before the name servers have it"} {
		if res := ask(shop); res.GetLeadsHere() || len(asked) != 0 {
			t.Errorf("%s: %v, asked %q", what, res, asked)
		}
		h.sync()
	}
	h.exec(`UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE kind = 'zone'`)
	if res := ask(shop); !res.GetLeadsHere() || !res.GetReached() || len(asked) != 1 {
		t.Errorf("with its record there: %v, asked %q", res, asked)
	}
}
