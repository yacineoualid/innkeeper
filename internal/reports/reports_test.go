// SPDX-License-Identifier: AGPL-3.0-only

package reports

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	reportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/report/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t   *testing.T
	st  *store.Store
	s   *Service
	now time.Time
	ctx context.Context // of somebody on the staff

	relay     bool
	events    []jobs.Event
	staff     []string
	sent      []mailer.Email
	suspended []string
	node      uuid.UUID
	projects  map[string]uuid.UUID
}

func (h *harness) SuspendFor(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, why suspend.Why, by uuid.UUID, ip netip.Addr, silent bool, now time.Time) (bool, error) {
	a, err := suspend.SetFor(ctx, q, id, suspend.Staff, why, &by, &ip, now)
	h.suspended = append(h.suspended, a.Name+": "+string(why.Ground)+": "+why.Text)
	if silent {
		h.t.Error("the owners do not hear of it")
	}
	return a.CustomerID != nil, err
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC), relay: true, projects: map[string]uuid.UUID{}}
	h.s = New(h.st, Config{
		Hosting: h, PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now },
		Emails: func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		Send:   func(_ context.Context, _ uuid.UUID, m mailer.Email) error { h.sent = append(h.sent, m); return nil },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) (bool, error) {
			h.staff = append(h.staff, subject+"\n"+text)
			return true, nil
		},
		Publish: func(_ context.Context, _ pgx.Tx, e jobs.Event) error { h.events = append(h.events, e); return nil },
	}, slog.New(slog.DiscardHandler))
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now()`)
	h.exec(`UPDATE sellers SET (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) = ROW('Ada Hosting GmbH', 'Ada Hosting', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now())`)
	user := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: user, Name: "Ada", Role: auth.RoleOwner})
	h.node = uuid.New()
	h.exec(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES ($1, 'main', '{web}', now(), 's', now(), '{}')`, h.node)
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) one(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// project makes one of a customer's, with a site at some domains.
func (h *harness) project(name, preview string, domains ...string) uuid.UUID {
	h.t.Helper()
	customer := h.one(`INSERT INTO organizations (name, kind, created_at) VALUES ($1, 'customer', now()) RETURNING id`, name+"'s shop")
	id := h.one(`INSERT INTO hosting_accounts (id, customer_id, node_id, name, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, $3, 100, 1073741824, 100, 0, now(), now()) RETURNING id`, customer, h.node, name)
	site := h.one(`INSERT INTO sites (account_id, name, kind, preview, created_at, updated_at) VALUES ($1, 'main', 'static', $2, now(), now()) RETURNING id`, id, preview)
	for i, d := range domains {
		h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ($1, $2, $3, now())`, d, site, i == 0)
	}
	h.projects[name] = id
	return id
}

const falsePage = reportv1.ReportKind_REPORT_KIND_FALSE_PAGE

func about(change func(*reportv1.SendReportRequest), addresses ...string) *reportv1.SendReportRequest {
	r := &reportv1.SendReportRequest{Kind: falsePage, Addresses: addresses, Why: "It looks like my bank, and asks for my password.", Name: "Rita", Email: "rita@example.org", Believes: true, Language: "en"}
	if change != nil {
		change(r)
	}
	return r
}

func (h *harness) sends(change func(*reportv1.SendReportRequest), addresses ...string) *reportv1.SendReportResponse {
	h.t.Helper()
	res, err := h.s.SendReport(h.t.Context(), about(change, addresses...))
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) list(decided bool) []*reportv1.Report {
	h.t.Helper()
	res, err := h.s.ListReports(h.ctx, &reportv1.ListReportsRequest{Decided: decided})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetReports()
}

// answers does the jobs that wait.
func (h *harness) answers() []mailer.Email {
	h.t.Helper()
	events := h.events
	h.events, h.sent = nil, nil
	for _, e := range events {
		if err := h.s.answer(h.t.Context(), e); err != nil {
			h.t.Fatal(err)
		}
	}
	return h.sent
}

// TestReport: somebody reports a page, the staff see whose it is and suspend it, and whoever sent it
// hears what came of it.
func TestReport(t *testing.T) {
	h := newHarness(t)
	anna := h.project("anna", "", "tulips.example", "www.tulips.example")
	h.project("bert", "", "bikes.example")
	h.exec(`UPDATE organizations SET new_until = $1 WHERE name LIKE 'anna%'`, h.now.Add(24*time.Hour))
	page, err := h.s.ReadReportPage(t.Context(), nil)
	if c := page.GetContacts(); err != nil || !page.GetOffered() || page.GetHost() != "Ada Hosting" || page.GetLanguage() != "de" || page.GetUsa() ||
		c.GetCustomersEmail() != "hello@ada.example" || c.GetAuthoritiesEmail() != "hello@ada.example" || !slices.Equal(c.GetAuthoritiesLanguages(), []string{"de", "en"}) {
		t.Errorf("the page has %v, %v", page, err)
	}

	res := h.sends(nil, "hxxps://tulips[.]example/bank/login.php?x=1", " https://elsewhere.example/ ", "")
	if !strings.HasPrefix(res.GetNumber(), "R-") || len(res.GetNumber()) != 11 || !res.GetEmailed() || !strings.Contains(res.GetText(), "Report to Ada Hosting") || !strings.Contains(res.GetText(), "It looks like my bank") || !strings.Contains(res.GetText(), "From: Rita rita@example.org") {
		t.Errorf("sent %v", res)
	}
	sent := h.answers()
	if len(sent) != 1 || sent[0].To != "rita@example.org" || sent[0].From != "Ada Hosting" || sent[0].ReplyTo != "hello@ada.example" || sent[0].Subject != "Your report "+res.GetNumber() || !strings.Contains(sent[0].Text, "came in on 4 January 2027") || !strings.Contains(sent[0].Text, "at https://panel.example.com/report.") {
		t.Fatalf("they are written %+v", sent)
	}
	// Anybody can enter anybody's address: nothing that they wrote is in that email.
	for _, theirs := range []string{"bank", "Rita", "tulips"} {
		if strings.Contains(sent[0].Text, theirs) {
			t.Errorf("%q is in the email to whoever sent it", theirs)
		}
	}
	if err := h.s.tellStaff(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(h.staff) != 1 || !strings.HasPrefix(h.staff[0], "Innkeeper: a report came in: a false page\n") || !strings.Contains(h.staff[0], "The project anna of anna's shop.") || !strings.Contains(h.staff[0], "https://panel.example.com/console/reports") || strings.Contains(h.staff[0], "tulips") {
		t.Errorf("the staff are written %q", h.staff)
	}
	if err := h.s.tellStaff(t.Context()); err != nil || len(h.staff) != 1 {
		t.Errorf("told %d times, %v", len(h.staff), err)
	}

	second := h.sends(func(r *reportv1.SendReportRequest) { r.Email, r.Name, r.Language = "", "", "de" }, "tulips.example")
	if second.GetEmailed() || len(h.events) != 0 || !strings.Contains(second.GetText(), "Meldung an Ada Hosting") {
		t.Errorf("without a name: %v, %v", second, h.events)
	}
	all := h.list(false)
	if len(all) != 2 || all[0].GetNumber() != res.GetNumber() {
		t.Fatalf("the list has %v", all)
	}
	r := all[0]
	if p := r.GetProjects(); len(p) != 1 || p[0].GetId() != anna.String() || p[0].GetCustomerName() != "anna's shop" || p[0].GetCustomerNewUntil() == nil || p[0].GetSuspended() || p[0].GetOtherReports() != 1 || p[0].GetWaiting() != 1 || p[0].GetLedToSuspension() != 0 {
		t.Errorf("it is about %v", p)
	}
	if !slices.Equal(r.GetAddresses(), []string{"https://tulips.example/bank/login.php?x=1", "https://elsewhere.example/"}) || !slices.Equal(r.GetNotHere(), []string{"https://elsewhere.example/"}) {
		t.Errorf("addresses %v, of which not here %v", r.GetAddresses(), r.GetNotHere())
	}

	decide := func(change func(*reportv1.DecideReportRequest)) (*reportv1.DecideReportResponse, error) {
		req := &reportv1.DecideReportRequest{
			Id: r.GetId(), Outcome: reportv1.ReportOutcome_REPORT_OUTCOME_SUSPENDED, SuspendProjectIds: []string{anna.String()}, Reason: "A page asks for passwords.", OthersToo: true, Note: "Thank you.",
			Grounds: &hostingv1.SuspensionGrounds{Ground: hostingv1.SuspensionGround_SUSPENSION_GROUND_LAW, Basis: "§ 202c StGB", Because: "It is one.", Found: hostingv1.SuspensionFound_SUSPENSION_FOUND_REPORTED},
		}
		if change != nil {
			change(req)
		}
		return h.s.DecideReport(h.ctx, req)
	}
	for name, c := range map[string]struct {
		code   connect.Code
		change func(*reportv1.DecideReportRequest)
	}{
		"another's project":   {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.SuspendProjectIds = []string{h.projects["bert"].String()} }},
		"none suspended":      {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.SuspendProjectIds = nil }},
		"without the law":     {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.Grounds.Basis = "" }},
		"nothing, for all":    {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.Outcome = reportv1.ReportOutcome_REPORT_OUTCOME_NOTHING }},
		"no outcome":          {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.Outcome = 0 }},
		"no such report":      {connect.CodeNotFound, func(r *reportv1.DecideReportRequest) { r.Id = uuid.NewString() }},
		"much to say":         {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.Note = strings.Repeat("x", 2001) }},
		"a project of none's": {connect.CodeInvalidArgument, func(r *reportv1.DecideReportRequest) { r.SuspendProjectIds = []string{"x"} }},
	} {
		if _, err := decide(c.change); connect.CodeOf(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(h.list(false)) != 2 || len(h.events) != 0 {
		t.Fatal("something was decided")
	}
	out, err := decide(nil)
	if err != nil || out.GetDecided() != 2 || !out.GetTold() || !out.GetOwnersTold() || !slices.Equal(h.suspended[len(h.suspended)-1:], []string{"anna: law: A page asks for passwords."}) {
		t.Fatalf("decided %v, %v, suspended %v", out, err, h.suspended)
	}
	if _, err := decide(nil); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("twice: %v", err)
	}
	sent = h.answers()
	if len(sent) != 1 || !strings.Contains(sent[0].Subject, "our decision") {
		t.Fatalf("they are written %+v", sent)
	}
	for _, want := range []string{"We have suspended what you reported", "A person decided about it, and not a program.", "\n  Thank you.\n", "write to us at hello@ada.example and say why", "a court"} {
		if !strings.Contains(sent[0].Text, want) {
			t.Errorf("%q is not in\n%s", want, sent[0].Text)
		}
	}
	if strings.Contains(sent[0].Text, "anna") || strings.Contains(sent[0].Text, "202c") {
		t.Error("whoever reported reads about the customer")
	}
	done := h.list(true)
	if len(h.list(false)) != 0 || len(done) != 2 || done[0].GetDecidedBy() != "Ada" || done[0].GetOutcome() != reportv1.ReportOutcome_REPORT_OUTCOME_SUSPENDED || !done[0].GetProjects()[0].GetSuspended() || done[0].GetProjects()[0].GetLedToSuspension() != 1 {
		t.Errorf("with a decision: %v", done)
	}

	// Whoever reported something else, too, does not read that it is suspended.
	h.sends(nil, "tulips.example")
	h.sends(nil, "tulips.example", "bikes.example")
	r = h.list(false)[0]
	if out, err := decide(func(r *reportv1.DecideReportRequest) { r.SuspendProjectIds, r.Reason, r.Grounds = nil, "", nil }); err != nil || out.GetDecided() != 1 {
		t.Errorf("of two, one is about another project, too: %v, %v", out, err)
	}
	r = h.list(false)[0]
	if _, err := decide(func(r *reportv1.DecideReportRequest) {
		r.Outcome, r.OthersToo = reportv1.ReportOutcome_REPORT_OUTCOME_DEALT_WITH, false
	}); err != nil {
		t.Error(err)
	}
	h.events = nil

	// The next one is about something that stands still already.
	h.sends(nil, "https://www.tulips.example/other")
	r = h.list(false)[0]
	if _, err := decide(func(r *reportv1.DecideReportRequest) {
		r.SuspendProjectIds, r.Reason, r.Grounds, r.OthersToo = nil, "", nil, false
	}); err != nil {
		t.Errorf("it is suspended already: %v", err)
	}
}

// TestOthers: of a report about two projects, one is suspended. Whoever reported only the other
// does not hear that it is.
func TestOthers(t *testing.T) {
	h := newHarness(t)
	anna := h.project("anna", "", "tulips.example")
	h.project("bert", "", "bikes.example")
	h.sends(nil, "tulips.example", "bikes.example")
	h.sends(nil, "bikes.example")
	h.sends(nil, "tulips.example")
	all := h.list(false)
	out, err := h.s.DecideReport(h.ctx, &reportv1.DecideReportRequest{
		Id: all[0].GetId(), Outcome: reportv1.ReportOutcome_REPORT_OUTCOME_SUSPENDED, SuspendProjectIds: []string{anna.String()}, Reason: "A page asks for passwords.", OthersToo: true,
	})
	if err != nil || out.GetDecided() != 2 {
		t.Fatalf("%v, %v", out, err)
	}
	if left := h.list(false); len(left) != 1 || left[0].GetNumber() != all[1].GetNumber() {
		t.Errorf("still waiting: %v", left)
	}
}

func TestWhose(t *testing.T) {
	h := newHarness(t)
	h.project("anna", "calm-otter.sites.example.com", "tulips.example", "*.shop.example")
	h.project("bert", "", "bikes.example")
	own := h.project("own", "")
	h.exec(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, 'sites.example.com', 1, now(), now())`, own)
	h.exec(`UPDATE installation SET answers = '{"identity":{"public_ipv4":"192.0.2.10"}}'`)
	h.exec(`INSERT INTO mail_domains (id, account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES (gen_random_uuid(), $1, 'tulips.example', 'ik1', '', '', now(), now())`, own)
	h.exec(`INSERT INTO mail_domains (id, account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES (gen_random_uuid(), $1, 'letters.example', 'ik1', '', '', now(), now())`, h.projects["bert"])
	names := map[uuid.UUID]string{own: "own", h.projects["anna"]: "anna", h.projects["bert"]: "bert"}
	for address, want := range map[string]string{
		"https://tulips.example/x": "anna", "http://WWW.Tulips.example": "anna", "tulips.example:8443/x": "anna", "https://user:pw@tulips.example/": "anna", "https://a.shop.example/": "anna",
		"https://calm-otter.sites.example.com/": "anna", "https://main-bert.192-0-2-10.sslip.io/x": "bert", "main-anna.192-0-2-10.sslip.io": "anna", "spam@letters.example": "bert",
		// The site is Anna's, and the domain above it the host's own.
		"https://calm-otter.sites.example.com/x": "anna", "https://other.sites.example.com/": "own", "spam@tulips.example": "own", "https://tulips.example/@x": "anna",
		"https://main-anna.203-0-113-5.sslip.io/": "", `https://evil.example\@tulips.example/`: "",
		"https://nottulips.example/": "", "https://tulips.example.evil.example/": "", "https://evil.example/tulips.example": "", "https://evil.example/?u=@tulips.example": "", "shop.example": "",
	} {
		projects, notHere, err := find(t.Context(), h.st.Queries(), []string{address})
		got := ""
		for _, p := range projects {
			got += names[p]
		}
		if err != nil || got != want || (len(notHere) == 0) != (want != "") {
			t.Errorf("%s is %q's, want %q; not here: %v, %v", address, got, want, notHere, err)
		}
	}
	// An IP address is the server's own.
	if projects, notHere, err := find(t.Context(), h.st.Queries(), []string{"192.0.2.10"}); err != nil || len(projects)+len(notHere) != 0 {
		t.Errorf("an IP address: %v, %v, %v", projects, notHere, err)
	}
	for in, want := range map[string]string{"https://münchen.example/": "xn--mnchen-3ya.example", "[2001:db8::1]": "2001:db8::1", "localhost": "", "just words": "", "https://": "", "a b.example": "", "javascript:alert(1)": ""} {
		if got := hostIn(in); got != want {
			t.Errorf("in %q: %q, want %q", in, got, want)
		}
	}
}

func TestWrongReports(t *testing.T) {
	h := newHarness(t)
	for name, c := range map[string]struct {
		says   string
		change func(*reportv1.SendReportRequest)
	}{
		"no kind":    {"choose what it is about", func(r *reportv1.SendReportRequest) { r.Kind = 0 }},
		"no address": {"enter the address of what", func(r *reportv1.SendReportRequest) { r.Addresses = []string{" "} }},
		"words":      {"is no address", func(r *reportv1.SendReportRequest) { r.Addresses = []string{"your server"} }},
		"many":       {"at most 20", func(r *reportv1.SendReportRequest) { r.Addresses = strings.Fields(manyAddresses(21)) }},
		"a long address": {"more than 2000", func(r *reportv1.SendReportRequest) {
			r.Addresses = []string{"https://a.example/" + strings.Repeat("x", 2000)}
		}},
		"hardly a reason": {"say what is wrong", func(r *reportv1.SendReportRequest) { r.Why = "bad" }},
		"a long reason":   {"more than 5000", func(r *reportv1.SendReportRequest) { r.Why = strings.Repeat("x", 5001) }},
		"no email":        {"enter an email address", func(r *reportv1.SendReportRequest) { r.Email = "rita" }},
		"not sure":        {"confirm that you believe", func(r *reportv1.SendReportRequest) { r.Believes = false }},
	} {
		if _, err := h.s.SendReport(t.Context(), about(c.change, "https://tulips.example/")); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", name, err, c.says)
		}
	}
	if len(h.list(false)) != 0 {
		t.Error("one came in")
	}
	// Where nobody else has anything, nobody reports.
	h.exec(`UPDATE installation SET profile = 'personal_server'`)
	if page, err := h.s.ReadReportPage(t.Context(), nil); err != nil || page.GetOffered() || page.GetHost() != "" {
		t.Errorf("the page of a personal server: %v, %v", page, err)
	}
	if _, err := h.s.SendReport(t.Context(), about(nil, "https://tulips.example/")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("at a personal server: %v", err)
	}
}

func manyAddresses(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("https://a" + strings.Repeat("x", i) + ".example/ ")
	}
	return b.String()
}

// TestCopyrightInTheUSA: a report has what title 17, section 512 (c)(3) wants, and the page whom one
// writes to.
func TestCopyrightInTheUSA(t *testing.T) {
	h := newHarness(t)
	agent := &reportv1.CopyrightAgent{Name: "Grace Agent", Address: []string{"1 Main St", "Springfield, IL 62701"}, Phone: "+1 217 555 0100", Email: "dmca@ada.example"}
	save := func(c *reportv1.ReportContacts) error {
		_, err := h.s.SaveReportContacts(h.ctx, &reportv1.SaveReportContactsRequest{Contacts: c})
		return err
	}
	copyright := func(change func(*reportv1.CopyrightClaim)) func(*reportv1.SendReportRequest) {
		return func(r *reportv1.SendReportRequest) {
			r.Kind = reportv1.ReportKind_REPORT_KIND_COPYRIGHT
			if change != nil {
				r.Copyright = &reportv1.CopyrightClaim{Work: "My photograph", Address: "2 Main St\nSpringfield", Phone: "+1 217 555 0101", NotAllowed: true, MayAct: true, Signature: "Rita Example"}
				change(r.Copyright)
			}
		}
	}
	h.sends(copyright(nil), "https://a.example/") // in the EU, it is like any other
	for name, c := range map[string]*reportv1.ReportContacts{
		"no telephone":  {CopyrightAgent: &reportv1.CopyrightAgent{Name: "x", Address: []string{"x"}, Email: "x@example.com"}},
		"no address":    {CopyrightAgent: &reportv1.CopyrightAgent{Name: "x", Phone: "1", Email: "x@example.com"}},
		"no email":      {CopyrightAgent: &reportv1.CopyrightAgent{Name: "x", Address: []string{"x"}, Phone: "1"}},
		"a wrong email": {AuthoritiesEmail: "x"},
		"a language":    {AuthoritiesLanguages: []string{"German"}},
	} {
		if err := save(c); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := save(&reportv1.ReportContacts{CustomersEmail: "help@ada.example", AuthoritiesEmail: "law@ada.example", AuthoritiesLanguages: []string{" EN", "fr", "en"}, CopyrightAgent: agent}); err != nil {
		t.Fatal(err)
	}
	page, err := h.s.ReadReportPage(t.Context(), nil)
	if c := page.GetContacts(); err != nil || !page.GetUsa() || c.GetCopyrightAgent().GetPhone() != agent.GetPhone() || c.GetAuthoritiesEmail() != "law@ada.example" || !slices.Equal(c.GetAuthoritiesLanguages(), []string{"en", "fr"}) {
		t.Errorf("the page has %v, %v", page, err)
	}
	res := h.sends(copyright(func(*reportv1.CopyrightClaim) {}), "https://a.example/")
	for _, want := range []string{"The work: My photograph", "Reached at: 2 Main St, Springfield, +1 217 555 0101", "under penalty of perjury, I am authorized to act", "Signed: Rita Example"} {
		if !strings.Contains(res.GetText(), want) {
			t.Errorf("%q is not in\n%s", want, res.GetText())
		}
	}
	for name, change := range map[string]func(*reportv1.CopyrightClaim){
		"work": func(c *reportv1.CopyrightClaim) { c.Work = "" }, "address": func(c *reportv1.CopyrightClaim) { c.Address = "" }, "phone": func(c *reportv1.CopyrightClaim) { c.Phone = "" },
		"not allowed": func(c *reportv1.CopyrightClaim) { c.NotAllowed = false }, "may act": func(c *reportv1.CopyrightClaim) { c.MayAct = false }, "signature": func(c *reportv1.CopyrightClaim) { c.Signature = " " },
	} {
		if _, err := h.s.SendReport(t.Context(), about(copyright(change), "https://a.example/")); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("without %s: %v", name, err)
		}
	}
	if r := h.list(false); len(r) != 2 || r[1].GetCopyright().GetSignature() != "Rita Example" {
		t.Errorf("the staff see %v", r)
	}
	customer := h.one(`INSERT INTO organizations (name, kind, created_at) VALUES ('x', 'customer', now()) RETURNING id`)
	if got, err := HostFor(t.Context(), h.st.Queries(), customer); err != nil || got != (suspend.Host{Name: "Ada Hosting", Email: "help@ada.example", Language: "en", USA: true}) {
		t.Errorf("letters are from %+v, %v", got, err)
	}
	// A host in Germany who sells nothing writes German.
	h.exec(`UPDATE sellers SET legal_name = ''`) // nobody has said who sells
	h.exec(`UPDATE installation SET answers = '{"business":{"legal_name":"Verein zur Tulpe","country":"DE"}}'`)
	if got, err := HostFor(t.Context(), h.st.Queries(), customer); err != nil || got.Language != "de" || got.Name != "Verein zur Tulpe" {
		t.Errorf("without somebody who sells: %+v, %v", got, err)
	}
}

// TestFloods: nobody fills the staff's mailbox, or that of somebody who never was here.
func TestFloods(t *testing.T) {
	h := newHarness(t)
	h.project("anna", "", "tulips.example")
	// In tests, all calls come from nowhere, which counts as one place.
	elsewhere := func() { h.s.senders = auth.NewLimiter(1000, time.Hour, nil) }
	for i := range sendBurst + 1 {
		_, err := h.s.SendReport(t.Context(), about(nil, "https://tulips.example/"))
		if want := i < sendBurst; (err == nil) != want {
			t.Fatalf("report %d from one place: %v", i+1, err)
		}
		if err != nil && (connect.CodeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "hello@ada.example")) {
			t.Errorf("too many: %v", err)
		}
	}
	elsewhere()
	res, err := h.s.SendReport(t.Context(), about(nil, "https://tulips.example/"))
	if err != nil || res.GetEmailed() || len(h.events) != answersADay {
		t.Errorf("to one address go %d emails: %v, %v", len(h.events), res, err)
	}
	for range 3 {
		if err := h.s.tellStaff(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.staff) != 1 || !strings.Contains(h.staff[0], "Innkeeper: 21 reports came in") {
		t.Errorf("the staff are written %d times: %.60q", len(h.staff), h.staff)
	}
	for range 30 {
		if _, err := h.s.SendReport(t.Context(), about(func(r *reportv1.SendReportRequest) { r.Email = "" }, "https://tulips.example/")); err != nil {
			t.Fatal(err)
		}
		if err := h.s.tellStaff(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.staff) != staffBurst {
		t.Errorf("in a flood, the staff get %d emails", len(h.staff))
	}
	h.now = h.now.Add(staffRefill)
	if err := h.s.tellStaff(t.Context()); err != nil || len(h.staff) != staffBurst+1 || !strings.Contains(h.staff[staffBurst], fmt.Sprintf("Innkeeper: %d reports", 30-(staffBurst-1))) {
		t.Errorf("then one about the others: %d, %v", len(h.staff), err)
	}
	// All emails to addresses that somebody entered.
	e := h.events[0]
	n := 0
	for range strangersBurst + 5 {
		if err := h.s.answer(t.Context(), e); err == nil {
			n++
		} else if !errors.Is(err, errMany) {
			t.Fatal(err)
		}
	}
	if n != strangersBurst {
		t.Errorf("%d went out at once", n)
	}
}

func TestOrderAndForgetting(t *testing.T) {
	h := newHarness(t)
	kind := func(k reportv1.ReportKind) string {
		h.now = h.now.Add(time.Minute)
		return h.sends(func(r *reportv1.SendReportRequest) { r.Kind = k }, "https://a.example/").GetNumber()
	}
	other, files, page, abuse := kind(reportv1.ReportKind_REPORT_KIND_OTHER), kind(reportv1.ReportKind_REPORT_KIND_HARMFUL_FILES), kind(falsePage), kind(reportv1.ReportKind_REPORT_KIND_CHILD_ABUSE)
	var got []string
	for _, r := range h.list(false) {
		got = append(got, r.GetNumber())
	}
	if !slices.Equal(got, []string{abuse, page, files, other}) {
		t.Errorf("in the order %v", got)
	}
	if err := h.s.tellStaff(t.Context()); err != nil || !strings.Contains(h.staff[0], "do not copy or send around") {
		t.Errorf("the staff are written %q, %v", h.staff, err)
	}
	if sent := h.answers(); !strings.Contains(sent[3].Text, "tell the police at once") || strings.Contains(sent[0].Text, "police") {
		t.Errorf("they are written %+v", sent)
	}
	for _, r := range h.list(false)[:3] {
		if _, err := h.s.DecideReport(h.ctx, &reportv1.DecideReportRequest{Id: r.GetId(), Outcome: reportv1.ReportOutcome_REPORT_OUTCOME_NOTHING}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string) (n int) {
		if err := h.st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM reports WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, step := range []struct {
		after       time.Duration
		named, left int
	}{{364 * 24 * time.Hour, 4, 4}, {2 * 24 * time.Hour, 1, 4}, {kept, 1, 1}} {
		h.now = h.now.Add(step.after)
		if err := h.s.forget(t.Context()); err != nil {
			t.Fatal(err)
		}
		if named, left := count(`email <> ''`), count(`true`); named != step.named || left != step.left {
			t.Errorf("at %s, %d are left, %d with a name", h.now, left, named)
		}
	}
	if len(h.answers()) != 0 {
		t.Error("somebody is written whom nobody knows any more")
	}
}
