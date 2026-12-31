// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	needv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	*testing.T
	st   *store.Store
	svc  *Service
	now  time.Time
	node uuid.UUID
	// jonas owns the host.
	jonas  uuid.UUID
	advice []*advicev1.Advice
	unsafe []*backupv1.BackupProblem
	fills  []monitor.Filling
	low    []domains.Low
	// inside is the advice of projects, other what leads elsewhere, own a customer's domains, and terms what
	// customers are asked to agree to.
	inside []*advicev1.Advice
	other  []hosting.Elsewhere
	own    []*domainv1.OwnDomain
	terms  []string
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 30, 9, 11, 0, 0, time.UTC), node: uuid.New()}
	h.svc = New(h.st, Config{
		Now:       func() time.Time { return h.now },
		Advice:    func(context.Context) ([]*advicev1.Advice, error) { return h.advice, nil },
		Backups:   func(context.Context) ([]*backupv1.BackupProblem, error) { return h.unsafe, nil },
		FillingUp: func(context.Context) ([]monitor.Filling, error) { return h.fills, nil },
		LowMoney:  func(context.Context) ([]domains.Low, error) { return h.low, nil },
		AdviceIn: func(_ context.Context, of []uuid.UUID) ([]*advicev1.Advice, error) {
			return slices.DeleteFunc(slices.Clone(h.inside), func(a *advicev1.Advice) bool { return !slices.Contains(of, uuid.MustParse(a.GetProjectId())) }), nil
		},
		Elsewhere: func(_ context.Context, of []uuid.UUID) ([]hosting.Elsewhere, error) {
			return slices.DeleteFunc(slices.Clone(h.other), func(e hosting.Elsewhere) bool { return !slices.Contains(of, e.Project) }), nil
		},
		Terms: func(context.Context, uuid.UUID) ([]string, error) { return h.terms, nil },
		OwnDomains: func(context.Context, *domainv1.ListOwnDomainsRequest) (*domainv1.ListOwnDomainsResponse, error) {
			return &domainv1.ListOwnDomainsResponse{Domains: h.own}, nil
		},
	}, slog.New(slog.DiscardHandler))
	if _, err := h.st.Queries().InsertNode(t.Context(), db.InsertNodeParams{ID: h.node, Name: "fra-1", Roles: []string{"web"}, Now: h.now, CertSerial: "1", CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	h.jonas = h.person("jonas")
	return h
}

func (h *harness) id(sql string, args ...any) (id uuid.UUID) {
	h.Helper()
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(&id); err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(h.Context(), sql, args...); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) person(name string) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ($1 || '@example.com', $1, convert_to($1, 'UTF8'), now()) RETURNING id", name)
}

func (h *harness) customer(name string, reseller any) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO organizations (kind, name, reseller_id) VALUES ('customer', $1, $2) RETURNING id", name, reseller)
}

func (h *harness) project(name string, customer any) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO hosting_accounts (node_id, name, customer_id, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ($1, $2, $3, 1, 1, 1, now(), now()) RETURNING id", h.node, name, customer)
}

func (h *harness) site(project uuid.UUID, name string) uuid.UUID {
	h.Helper()
	return h.id("INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, $2, 'static', now(), now()) RETURNING id", project, name)
}

// alert is something that is wrong since some minutes.
func (h *harness) alert(kind, subject, summary string, grave bool, minutes int, site, account any, staff string) {
	h.Helper()
	h.exec("INSERT INTO alerts (kind, subject, node_id, site_id, account_id, grave, summary, began_at, staff) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)",
		kind, subject, h.node, site, account, grave, summary, h.now.Add(-time.Duration(minutes)*time.Minute), staff)
}

func (h *harness) down(project uuid.UUID, domain string, minutes int) {
	h.Helper()
	h.alert("site", domain, "the site "+domain+" does not work: it answered 500 (Internal Server Error)", true, minutes, h.site(project, strings.Split(domain, ".")[0]), nil, "")
}

func (h *harness) ticket(subject, state string, minutes int, customer, asker, reseller any) {
	h.Helper()
	h.exec(`INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, state, since, language, created_at, changed_at, reseller_id)
		VALUES (left(gen_random_uuid()::text, 8), gen_random_uuid()::text, $1, $2, 'trouble', $3, $4, $5, 'en', $5, $5, $6)`, customer, asker, subject, state, h.now.Add(-time.Duration(minutes)*time.Minute), reseller)
}

// as is somebody of the staff.
func (h *harness) as(user uuid.UUID, role string) context.Context {
	return auth.WithPrincipal(h.Context(), &auth.Principal{UserID: user, Role: role})
}

func (h *harness) list(ctx context.Context, reseller string) []*needv1.OpenNeed {
	h.Helper()
	r, err := h.svc.ListNeeds(ctx, &needv1.ListNeedsRequest{ResellerId: reseller})
	if err != nil {
		h.Fatal(err)
	}
	return r.GetNeeds()
}

// titles are those on somebody's list, with how pressing they are; what is put away is in brackets.
func (h *harness) titles(ctx context.Context, reseller string) []string {
	h.Helper()
	var out []string
	for _, n := range h.list(ctx, reseller) {
		t := strings.ToLower(strings.TrimPrefix(n.GetUrgency().String(), "NEED_URGENCY_")) + ": " + n.GetTitle()
		if n.GetAwayUntil() != nil {
			t = "(" + t + ")"
		}
		out = append(out, t)
	}
	return out
}

func (h *harness) want(ctx context.Context, reseller string, want ...string) {
	h.Helper()
	if got := h.titles(ctx, reseller); !slices.Equal(got, want) {
		h.Errorf("the list is\n  %s\nand should be\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func (h *harness) find(ctx context.Context, title string) *needv1.OpenNeed {
	h.Helper()
	list := h.list(ctx, "")
	i := slices.IndexFunc(list, func(n *needv1.OpenNeed) bool { return n.GetTitle() == title })
	if i < 0 {
		h.Fatalf("there is no %q in %v", title, h.titles(ctx, ""))
	}
	return list[i]
}

func TestNothing(t *testing.T) {
	h := newHarness(t)
	h.want(h.as(h.jonas, auth.RoleOwner), "")
	if _, err := h.svc.ListNeeds(t.Context(), &needv1.ListNeedsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without somebody: %v", err)
	}
}

func TestAlerts(t *testing.T) {
	h := newHarness(t)
	owner := h.as(h.jonas, auth.RoleOwner)
	lumen := h.customer("Café Lumen", nil)
	shop, own := h.project("lumen", lumen), h.project("website", nil)
	h.down(shop, "cafe-lumen.example", 40)
	h.alert("server", "fra-1", "the server fra-1 has not been heard from since 08:31", true, 5, nil, nil, "")
	h.alert("disk", "/", "the disk / of fra-1 is full to 92%", false, 600, nil, nil, "")
	h.alert("mail_list", "192.0.2.1", "the address 192.0.2.1 is on a list of senders of spam: X", false, 90, nil, nil, "")
	// What is only a customer's own is not the host's to settle. What can harm others is.
	h.alert("project", "lumen", "the project lumen is full: it has used all of 20 GiB, and cannot write any more", true, 10, nil, shop, "")
	h.alert("project", "website", "the project website is full: it has used all of 20 GiB, and cannot write any more", true, 10, nil, own, "")
	h.alert("mail", "news@cafe-lumen.example", "news@cafe-lumen.example cannot send mail for now: it sent to 400 addresses in an hour", true, 10, nil, shop, "too")
	h.alert("busy", "lumen", "the project lumen, whose customer is new, has used 98% of its share of the processor for 6 hours", false, 5, nil, shop, "only")
	h.want(owner, "",
		"now: The server fra-1 does not answer",
		"now: cafe-lumen.example does not work",
		"now: The project website is full: it has used all of 20 GiB, and cannot write any more",
		"today: The disk / of fra-1 is full to 92%",
		"today: The new project lumen keeps the server busy",
		"today: Many providers refuse the mail of fra-1",
		"today: news@cafe-lumen.example cannot send mail for now",
	)
	n := h.find(owner, "cafe-lumen.example does not work")
	if n.GetWhy() != "It answered 500 (Internal Server Error)." || n.GetLink() != "/panel/projects/"+shop.String()+"/sites/cafe-lumen" || n.GetAction() != "Look at it" ||
		!n.GetSince().AsTime().Equal(h.now.Add(-40*time.Minute)) || n.GetCount() != 1 {
		t.Errorf("the site: %v", n)
	}
	// Over is over.
	h.exec("UPDATE alerts SET ended_at = now()")
	h.want(owner, "")
}

func TestManySites(t *testing.T) {
	h := newHarness(t)
	p := h.project("lumen", h.customer("Café Lumen", nil))
	for i := range 12 {
		h.down(p, "site"+strconv.Itoa(i)+".example", 30-i)
	}
	owner := h.as(h.jonas, auth.RoleOwner)
	h.want(owner, "", "now: 12 websites on fra-1 do not work")
	n := h.list(owner, "")[0]
	if n.GetCount() != 12 || n.GetWhy() != "The first one was site0.example." || n.GetLink() != "/console/servers/"+h.node.String() {
		t.Errorf("many sites: %v", n)
	}
}

func TestWhoSettlesWhat(t *testing.T) {
	h := newHarness(t)
	luca := h.person("Luca")
	lumen := h.customer("Café Lumen", nil)
	h.down(h.project("lumen", lumen), "cafe-lumen.example", 40)
	h.ticket("My shop shows an error", "open", 24, lumen, luca, nil)
	h.ticket("Mail does not arrive", "open", 11, h.customer("Bikes", nil), nil, nil)
	h.ticket("Done", "answered", 90, lumen, luca, nil)
	h.advice = []*advicev1.Advice{{Id: "restart:1", Title: "The server waits for a restart", ServerName: "fra-1", Link: "/console/servers/1"}}
	h.unsafe = []*backupv1.BackupProblem{{AccountId: "a", Project: "lumen", Kind: backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_MISSING}}
	h.exec("INSERT INTO reports (number, received_at, kind, addresses, not_here, why, name, email, language) VALUES ('R-1', $1, 'false_page', '{https://x.example/bank}', '{}', '', '', '', 'en')", h.now.Add(-time.Hour))

	all := []string{
		"now: Somebody has reported a false page",
		"now: cafe-lumen.example does not work",
		"now: 2 customers wait for an answer",
		"today: fra-1 waits for a restart",
		"today: The project lumen has no good backup of the last day",
	}
	h.want(h.as(h.jonas, auth.RoleOwner), "", all...)
	h.want(h.as(h.jonas, auth.RoleSysadmin), "", all...)
	h.want(h.as(h.jonas, auth.RoleSupport), "", all[2])
	h.want(h.as(h.jonas, auth.RoleBilling), "", all[2])
	// Whoever only reads is needed nowhere.
	h.want(h.as(h.jonas, auth.RoleAuditor), "")
	// The site that is down brings its ticket to the top of the desk, and here.
	if n := h.find(h.as(h.jonas, auth.RoleOwner), "2 customers wait for an answer"); n.GetWhy() != "The first one is Luca of Café Lumen: “My shop shows an error”" || n.GetCount() != 2 || n.GetLink() != "/console/support" {
		t.Errorf("the tickets: %v", n)
	}
}

func TestResellers(t *testing.T) {
	h := newHarness(t)
	rosa, tom := h.person("rosa"), h.person("tom")
	agency := h.customer("Rosas Agency", nil)
	h.exec("INSERT INTO resellers (organization_id, since) VALUES ($1, now())", agency)
	h.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $3, 'owner'), ($2, $3, 'read_only')", rosa, tom, agency)
	carl := h.customer("Carl", agency)
	h.down(h.project("carl", carl), "carl.example", 7)
	h.down(h.project("lumen", h.customer("Café Lumen", nil)), "cafe-lumen.example", 40)
	h.ticket("Help", "open", 3, carl, nil, agency)
	h.alert("server", "fra-1", "the server fra-1 has not been heard from since 08:31", true, 5, nil, nil, "")

	h.want(h.as(rosa, ""), agency.String(), "now: carl.example does not work", "now: A customer waits for an answer")
	for _, n := range h.list(h.as(rosa, ""), agency.String()) {
		if strings.Contains(n.GetTitle()+n.GetWhy(), "fra-1") {
			t.Errorf("a reseller reads of the host's server: %v", n)
		}
	}
	// Whoever may only look has nothing to settle, and all others are refused.
	h.want(h.as(tom, ""), agency.String())
	for name, ctx := range map[string]context.Context{"the staff": h.as(h.jonas, auth.RoleOwner), "somebody else": h.as(h.person("eve"), "")} {
		if _, err := h.svc.ListNeeds(ctx, &needv1.ListNeedsRequest{ResellerId: agency.String()}); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := h.svc.ListNeeds(h.as(rosa, ""), &needv1.ListNeedsRequest{ResellerId: carl.String()}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("about somebody who is no reseller: %v", err)
	}
	h.want(h.as(h.jonas, auth.RoleOwner), "", "now: The server fra-1 does not answer", "now: cafe-lumen.example does not work", "now: carl.example does not work")
}

func TestPutAway(t *testing.T) {
	h := newHarness(t)
	jonas, mira := h.as(h.jonas, auth.RoleOwner), h.as(h.person("mira"), auth.RoleOwner)
	h.ticket("Help", "open", 24, nil, nil, nil)
	h.advice = []*advicev1.Advice{{Id: "restart:1", ServerName: "fra-1", Link: "/console/servers/1"}}
	const restart, one, two = "today: fra-1 waits for a restart", "now: A customer waits for an answer", "now: 2 customers wait for an answer"
	h.want(jonas, "", one, restart)

	put := func(ctx context.Context, id string, after time.Duration) error {
		_, err := h.svc.PutNeedAway(ctx, &needv1.PutNeedAwayRequest{Id: id, Until: timestamppb.New(h.now.Add(after))})
		return err
	}
	for _, c := range []struct {
		id    string
		after time.Duration
		want  connect.Code
	}{
		{"advice:restart:1", -time.Minute, connect.CodeInvalidArgument},
		{"advice:restart:1", 9 * 24 * time.Hour, connect.CodeInvalidArgument},
		{"tickets", 2 * time.Hour, connect.CodeInvalidArgument},
		{"tickets:1", time.Hour, connect.CodeNotFound},
	} {
		if err := put(jonas, c.id, c.after); connect.CodeOf(err) != c.want {
			t.Errorf("%s for %s: %v", c.id, c.after, err)
		}
	}
	if _, err := h.svc.PutNeedAway(jonas, &needv1.PutNeedAwayRequest{Id: "tickets"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("without a time: %v", err)
	}
	h.want(jonas, "", one, restart)

	if err := put(jonas, "advice:restart:1", 23*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := put(jonas, "tickets", time.Hour); err != nil {
		t.Fatal(err)
	}
	h.want(jonas, "", "("+one+")", "("+restart+")")
	h.want(mira, "", one, restart) // it is hers as before

	// Another one waits: it is worse than what was put away.
	h.ticket("And me", "open", 1, nil, nil, nil)
	h.want(jonas, "", two, "("+restart+")")
	h.exec("UPDATE tickets SET state = 'closed' WHERE subject = 'And me'")
	h.want(jonas, "", "("+one+")", "("+restart+")")
	h.now = h.now.Add(61 * time.Minute)
	h.want(jonas, "", one, "("+restart+")")

	if _, err := h.svc.BringNeedBack(jonas, &needv1.BringNeedBackRequest{Id: "advice:restart:1"}); err != nil {
		t.Fatal(err)
	}
	h.want(jonas, "", one, restart)
	// Putting something away forgets what is back anyway.
	if err := put(jonas, "advice:restart:1", time.Hour); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT count(*) FROM needs_put_away").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d are kept, %v", n, err)
	}
}

func TestTogether(t *testing.T) {
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	list := []need{{id: "a", title: "A", urgency: today, since: at}, {id: "b", title: "B", urgency: today}, {id: "c", title: "C", urgency: today, since: at.Add(-time.Hour)}}
	as := func(all []need) need { return need{id: "all", title: number(len(all)) + " of them"} }
	if got := together(list, as); len(got) != 3 {
		t.Errorf("three are named one by one: %v", got)
	}
	got := together(append(list, need{id: "d", title: "D", urgency: now}), as)
	if len(got) != 1 || got[0].title != "4 of them" || got[0].count != 4 || got[0].size != 4 || got[0].why != "One of them: A." || !got[0].since.Equal(at.Add(-time.Hour)) || got[0].urgency != now {
		t.Errorf("four are one: %+v", got)
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string]string{"": "", "it is so": "It is so.", "It is so.": "It is so.", "really?": "Really?", "über uns": "Über uns."} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) is %q", in, got)
		}
	}
	if got := title("the disk / of fra-1 is full."); got != "The disk / of fra-1 is full" {
		t.Errorf("title: %q", got)
	}
}
