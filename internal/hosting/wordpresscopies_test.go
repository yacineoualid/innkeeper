// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestCopyName(t *testing.T) {
	taken := []string{"shop-copy", "shop-copy-2"}
	for of, want := range map[string]string{
		"shop": "shop-copy-3", "blog": "blog-copy",
		"a-very-long-name-for-one-site-32": "a-very-long-name-for-one-si-copy",
		"twenty-seven-letters-long-x-yz":   "twenty-seven-letters-long-x-copy",
	} {
		got := copyName(of, copySuffix, func(name string) bool { return slices.Contains(taken, name) })
		if got != want || site.CheckName(got) != nil {
			t.Errorf("a copy of %s: %q, %v", of, got, site.CheckName(got))
		}
	}
}

// TestCopyWordPress makes a copy of a site, until its server says that it is
// there, and removes it with all that was made for it.
func TestCopyWordPress(t *testing.T) {
	h := newHarness(t)
	h.withCatalog()
	sites, wp := siteHandler{h.svc}, wordPressHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	made, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "shop", Domain: "shop.example", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	shop := made.GetSite()
	if _, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: shop.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP, PhpVersion: "8.3", PhpSettings: &hostingv1.PhpSettings{
		MemoryLimitMib: 512, UploadMaxMib: 200, MaxExecutionSeconds: 90,
	}}); err != nil {
		t.Fatal(err)
	}
	docs, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	copied := func(id, name string) (*hostingv1.Site, error) {
		res, err := wp.CopyWordPress(h.owner, &hostingv1.CopyWordPressRequest{SiteId: id, Name: name})
		return res.GetSite(), err
	}
	says := func(what string, err error, code connect.Code, words string) {
		t.Helper()
		if codeOf(err) != code || !strings.Contains(err.Error(), words) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = copied(shop.GetId(), "")
	says("no address", err, connect.CodeFailedPrecondition, "a copy needs an address")
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	_, err = copied(docs.GetSite().GetId(), "")
	says("no PHP", err, connect.CodeFailedPrecondition, "only PHP sites")
	_, err = copied(shop.GetId(), "My Copy")
	says("a bad name", err, connect.CodeInvalidArgument, "name:")
	_, err = copied(shop.GetId(), "docs")
	says("a taken name", err, connect.CodeAlreadyExists, "already has a site named docs")
	_, err = copied(uuid.NewString(), "")
	says("no site", err, connect.CodeNotFound, "")
	var left int
	if err := h.st.Pool().QueryRow(bg, `SELECT (SELECT count(*) FROM databases) + (SELECT count(*) FROM app_installations) + (SELECT count(*) FROM sites WHERE copy_of IS NOT NULL)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows are left, %v", left, err)
	}

	c, err := copied(shop.GetId(), "")
	if err != nil {
		t.Fatal(err)
	}
	if c.GetName() != "shop-copy" || !c.GetLocked() || c.GetPhpVersion() != "8.3" || c.GetPhpSettings().GetMemoryLimitMib() != 512 || c.GetPhpSettings().GetUploadMaxMib() != 200 ||
		c.GetPhpSettings().GetMaxExecutionSeconds() != 90 || len(c.GetDomains()) != 0 || c.GetPreviewDomain() == "" || c.GetInstallation().GetState() != hostingv1.InstallationState_INSTALLATION_STATE_WAITING {
		t.Errorf("the copy %v", c)
	}
	if o := c.GetCopy(); o.GetOfSiteId() != shop.GetId() || o.GetOfSiteName() != "shop" || o.GetMadeAt() != nil {
		t.Errorf("it is a copy of %v", o)
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["copy_of"] != "shop" || d["locked"] != "yes" || d["catalog"] != "" {
		t.Errorf("audit %v", d)
	}
	_, err = copied(c.GetId(), "")
	says("a copy of the copy", err, connect.CodeFailedPrecondition, "is a copy itself")

	// What the server gets: where from, and a database of its own.
	h.sync()
	id := h.installationIDs()[0]
	if _, spec := h.installationObject(node, id); spec.GetWordpressCopy().GetOfSite() != "shop" || spec.GetSite() != "shop-copy" || spec.GetDatabase() != "alice_shop_copy" ||
		spec.GetDatabaseUser() != "alice_shop_copy" || spec.GetDatabasePassword() == nil || spec.GetUrl() != "https://"+c.GetPreviewDomain() || spec.GetPhpVersion() != "8.3" || spec.GetWordpress() != nil {
		t.Errorf("the installation %v", spec)
	}
	if s := h.siteSpec(c.GetId()); s.GetCopy().GetOfSite() != "shop" || s.GetCopy().GetAddress() != "shop.example" || s.GetCopy().GetMadeAt() != nil || len(s.GetLockSha256()) == 0 || !s.GetUnwatched() {
		t.Errorf("the site %v", s)
	}
	if s := h.siteSpec(shop.GetId()); s.GetCopy() != nil {
		t.Errorf("the live site is a copy: %v", s)
	}

	// It is there, and stays closed.
	h.now = h.now.Add(time.Minute)
	finish := func() {
		t.Helper()
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}
	finish()
	now, err := sites.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(c.GetId()))
	if err != nil || !now.GetLocked() || now.GetInstallation() != nil || !now.GetCopy().GetMadeAt().AsTime().Equal(h.now) {
		t.Errorf("the copy once it is there: %v, %v", now, err)
	}
	if s := h.siteSpec(c.GetId()); !s.GetCopy().GetMadeAt().AsTime().Equal(h.now) {
		t.Errorf("the site %v", s)
	}
	events, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 1})
	if err != nil || len(events) != 1 || events[0].Action != audit.ActionWordPressCopied || events[0].ActorUserID != nil || !strings.Contains(string(events[0].Details), `"copy_of": "shop"`) {
		t.Errorf("audit %+v, %v", events, err)
	}
	_, err = sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: c.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP, Folder: proto.String("elsewhere")})
	says("another folder", err, connect.CodeFailedPrecondition, "stays in its own folder")

	// Its mail.
	_, err = wp.ListHeldMails(h.owner, &hostingv1.ListHeldMailsRequest{SiteId: shop.GetId()})
	says("the mail of the live site", err, connect.CodeFailedPrecondition, "is no copy")
	h.svc.ask = func(_ context.Context, n uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		r := req.GetReadHeldMail()
		if n != node || r.GetAccount() != "alice" || r.GetSite() != "shop-copy" {
			t.Errorf("asked %v", req)
		}
		m := &agentv1.HeldMail{Id: "1-a", HeldAt: timestamppb.New(h.now), From: "shop@shop.example", To: []string{"bob@example.net"}, Subject: "Your order", Attachments: []string{"bill.pdf"}}
		if r.GetId() != "" {
			m.Text = "Thank you"
		}
		out := &agentv1.ReadHeldMailResponse{Mails: []*agentv1.HeldMail{m}}
		if r.GetId() == "gone" {
			out.Mails = nil
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadHeldMail{ReadHeldMail: out}}, nil
	}
	if l, err := wp.ListHeldMails(h.owner, &hostingv1.ListHeldMailsRequest{SiteId: c.GetId()}); err != nil || len(l.GetMails()) != 1 || l.GetMails()[0].GetSubject() != "Your order" ||
		l.GetMails()[0].GetTo()[0] != "bob@example.net" || l.GetMails()[0].GetText() != "" || l.GetMails()[0].GetAttachments()[0] != "bill.pdf" {
		t.Errorf("the mails %v, %v", l, err)
	}
	if m, err := wp.ReadHeldMail(h.owner, &hostingv1.ReadHeldMailRequest{SiteId: c.GetId(), MailId: "1-a"}); err != nil || m.GetMail().GetText() != "Thank you" {
		t.Errorf("one mail %v, %v", m, err)
	}
	_, err = wp.ReadHeldMail(h.owner, &hostingv1.ReadHeldMailRequest{SiteId: c.GetId(), MailId: "gone"})
	says("a mail that is gone", err, connect.CodeNotFound, "the last 200")
	_, err = wp.ReadHeldMail(h.owner, &hostingv1.ReadHeldMailRequest{SiteId: c.GetId()})
	says("no mail", err, connect.CodeInvalidArgument, "which mail")

	// The way back.
	_, err = wp.CompareWordPressCopy(h.owner, &hostingv1.CompareWordPressCopyRequest{SiteId: shop.GetId()})
	says("comparing the live site", err, connect.CodeFailedPrecondition, "is no copy")
	answer := &agentv1.CompareWordPressCopyResponse{
		Since: &agentv1.WordPressSince{Orders: 3, Comments: 12}, More: 1, Skipped: []string{"acme"},
		Changes: []*agentv1.WordPressChange{
			{Id: "plugin:acme", Kind: "plugin", Title: "Acme", State: "changed", From: "1.0", To: "1.1", Count: 4, Active: "on", Names: []string{"a.php"}},
			{Id: "post:42", Kind: "post", Type: "page", Title: "Home", State: "changed", LiveChanged: true},
		},
	}
	h.svc.ask = func(_ context.Context, n uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if r := req.GetCompareWordpressCopy(); n != node || r.GetAccount() != "alice" || r.GetSite() != "shop-copy" {
			t.Errorf("asked %v", req)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CompareWordpressCopy{CompareWordpressCopy: answer}}, nil
	}
	cmp, err := wp.CompareWordPressCopy(h.owner, &hostingv1.CompareWordPressCopyRequest{SiteId: c.GetId()})
	if err != nil || cmp.GetSince().GetOrders() != 3 || cmp.GetSince().GetComments() != 12 || cmp.GetMore() != 1 || len(cmp.GetSkipped()) != 1 || len(cmp.GetChanges()) != 2 {
		t.Fatalf("%v, %v", cmp, err)
	}
	if p := cmp.GetChanges()[0]; p.GetKind() != hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_PLUGIN || p.GetState() != hostingv1.WordPressChangeState_WORD_PRESS_CHANGE_STATE_CHANGED ||
		p.GetFromVersion() != "1.0" || p.GetToVersion() != "1.1" || !p.GetTurnedOn() || p.GetTurnedOff() || p.GetLiveChanged() {
		t.Errorf("%v", p)
	}
	if p := cmp.GetChanges()[1]; p.GetKind() != hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_POST || p.GetType() != "page" || !p.GetLiveChanged() {
		t.Errorf("%v", p)
	}
	answer = &agentv1.CompareWordPressCopyResponse{Error: "It is broken."}
	_, err = wp.CompareWordPressCopy(h.owner, &hostingv1.CompareWordPressCopyRequest{SiteId: c.GetId()})
	says("what cannot be compared", err, connect.CodeFailedPrecondition, "It is broken.")
	_, err = wp.BringWordPressCopy(h.owner, &hostingv1.BringWordPressCopyRequest{SiteId: c.GetId()})
	says("bringing nothing", err, connect.CodeInvalidArgument, "choose what to bring")
	_, err = wp.BringWordPressCopy(h.owner, &hostingv1.BringWordPressCopyRequest{SiteId: c.GetId(), ChangeIds: []string{"look"}})
	says("without a server", err, connect.CodeFailedPrecondition, "not connected")

	// The live site goes: the copy says so, and stays a copy.
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: shop.GetId()}); err != nil {
		t.Fatal(err)
	}
	if now, err = sites.one(h.owner, uuid.MustParse(alice.GetId()), uuid.MustParse(c.GetId())); err != nil || now.GetCopy().GetOfSiteId() != "" || now.GetCopy().GetOfSiteName() != "shop" {
		t.Errorf("the copy of what is gone: %v, %v", now, err)
	}

	_, err = wp.BringWordPressCopy(h.owner, &hostingv1.BringWordPressCopyRequest{SiteId: c.GetId(), ChangeIds: []string{"look"}})
	says("bringing it to what is gone", err, connect.CodeFailedPrecondition, "is gone")

	// Removing it takes its database along, and it is not put back.
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: c.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	dbs, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
	if err != nil || len(dbs.GetDatabases()) != 0 || len(dbs.GetUsers()) != 0 {
		t.Errorf("databases %v, %v", dbs, err)
	}
	if s := h.siteSpec(c.GetId()); s.GetCopy() == nil {
		t.Error("the server does not learn that what it removes is a copy")
	}
	l, err := sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: alice.GetId()})
	if err != nil || len(l.GetRemoved()) != 1 || l.GetRemoved()[0].GetName() != "shop" {
		t.Errorf("to put back: %v, %v", l.GetRemoved(), err)
	}
}

// TestGiveUpCopy removes a copy that is not there yet.
func TestGiveUpCopy(t *testing.T) {
	h := newHarness(t)
	h.withCatalog()
	sites, wp := siteHandler{h.svc}, wordPressHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	made, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "shop", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	c, err := wp.CopyWordPress(h.owner, &hostingv1.CopyWordPressRequest{SiteId: made.GetSite().GetId(), Name: "trial"})
	if err != nil || c.GetSite().GetName() != "trial" {
		t.Fatalf("%v, %v", c, err)
	}
	h.sync()
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: c.GetSite().GetId()}); err != nil {
		t.Fatal(err)
	}
	dbs, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: alice.GetId()})
	if err != nil || len(dbs.GetDatabases()) != 0 || len(dbs.GetUsers()) != 0 || h.auditCount(audit.ActionDatabaseRemoved) != 1 {
		t.Errorf("databases %v, %v", dbs, err)
	}
	// Its folder is still on the server.
	if _, err := wp.CopyWordPress(h.owner, &hostingv1.CopyWordPressRequest{SiteId: made.GetSite().GetId(), Name: "trial"}); codeOf(err) != connect.CodeAlreadyExists || !strings.Contains(err.Error(), "still being removed") {
		t.Errorf("another one with the name: %v", err)
	}
}
