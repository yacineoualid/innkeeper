// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestReadable(t *testing.T) {
	for typed, want := range map[string][]string{
		"":                                 nil,
		"  tul   shop ":                    {"tul", "shop"},
		"https://www.annas.example/a?id=1": {"annas.example"},
		"http://annas.example:8080":        {"annas.example"},
		"annas.example/wp-admin/":          {"annas.example"},
		"www.annas.example.":               {"annas.example"},
		"www.example":                      {"www.example"},
		"info@www.annas.example":           {"info@annas.example"},
		"“The shop”":                       {"The", "shop"},
		"#T-12,":                           {"T-12"},
		"<anna@annas.example>":             {"anna@annas.example"},
		"café.example":                     {"xn--caf-dma.example"},
		"info@café.example":                {"info@xn--caf-dma.example"},
		"café":                             {"café"},
		"https://":                         {"https://"},
		"and/or":                           {"and/or"},
		"a b c d e f g h i j":              {"a", "b", "c", "d", "e", "f", "g", "h"},
		"tab\tand\nline\x00end":            {"tab", "and", "line", "end"},
	} {
		if got := readable(typed); !slices.Equal(got, want) {
			t.Errorf("%q is %q, want %q", typed, got, want)
		}
	}
}

// TestSigns: whoever types a sign that means something to the database means just that sign.
func TestSigns(t *testing.T) {
	h := newHarness(t)
	h.customer("100% Wool_Works", nil)
	h.customer("A (new) Shop*", nil)
	h.customer("1000 Wool Works", nil)
	owner := h.staff("Jonas", auth.RoleOwner)
	h.want(owner, "100%", "customer 100% Wool_Works")
	h.want(owner, "wool_", "customer 100% Wool_Works")
	h.want(owner, "wool", "customer 1000 Wool Works", "customer 100% Wool_Works") // whole words first
	h.want(owner, "(new)", "customer A (new) Shop*")
	h.want(owner, "shop*", "customer A (new) Shop*")
	h.want(owner, "'; DROP TABLE users; --")
	for _, words := range []string{`\`, `\\`, "%%", "__", "[a", "(", "((", "a{2", "^$", ".*", `\d`, "\u0301\u0301", strings.Repeat("(", 200)} {
		h.search(owner, &findv1.FindRequest{Words: words})
	}
	if _, err := h.svc.Find(owner, &findv1.FindRequest{Words: strings.Repeat("a", 201)}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a very long text: %v", err)
	}
}

func TestWithoutAccents(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"Café Lumen", "Müller & Söhne", "Straßenbahn", "Øystein Ås", "Łódź Print", "Ελλάδα"} {
		h.customer(name, nil)
	}
	h.site(h.project("lumen", nil), "cafe", "xn--caf-dma.example")
	owner := h.staff("Jonas", auth.RoleOwner)
	h.want(owner, "cafe lum", "customer Café Lumen", "site cafe")
	h.want(owner, "CAFÉ", "customer Café Lumen", "site cafe")
	h.want(owner, "muller", "customer Müller & Söhne")
	h.want(owner, "SOHNE", "customer Müller & Söhne")
	h.want(owner, "strasse", "customer Straßenbahn")
	h.want(owner, "oystein as", "customer Øystein Ås")
	h.want(owner, "lodz", "customer Łódź Print")
	h.want(owner, "ελλαδα", "customer Ελλάδα")
	h.want(owner, "café.example", "site cafe")
}

// TestBestFirst: whole words come before beginnings, these before what is within a word, and last what something else led to.
func TestBestFirst(t *testing.T) {
	h := newHarness(t)
	shop := h.customer("Shop", nil)
	h.customer("Bishopsgate", nil)
	h.customer("Shopping Mile", nil)
	h.site(h.project("mile", h.customer("Mile End Shop", nil)), "blog", "blog.example")
	h.site(h.project("web", shop), "shop", "web.example")
	owner := h.staff("Jonas", auth.RoleOwner)
	h.want(owner, "shop",
		"customer Mile End Shop", "customer Shop", "site shop",
		"customer Shopping Mile",
		"customer Bishopsgate",
		"site blog", "project mile", "project web",
	)
	// In any order, and each word somewhere else.
	h.want(owner, "web shop", "site shop", "project web")
	h.want(owner, "web.example shop", "site shop")
	h.want(owner, "s")
	h.want(owner, " ")
}

func TestWordsForKinds(t *testing.T) {
	n := newTown(t)
	// Somebody's own are all found by what they are.
	n.want(n.anna, "mail", "mailbox orders@tulip-tree.example", "mail address sales@tulip-tree.example")
	n.want(n.anna, "mailboxes", "mailbox orders@tulip-tree.example", "mail address sales@tulip-tree.example")
	n.want(n.anna, "bill", "bill TULIP-1")
	n.want(n.anna, "websites", "site tulip-site")
	n.want(n.anna, "dat", "database tulip_wp")
	n.want(n.anna, "mailbox orders", "mailbox orders@tulip-tree.example")
	n.want(n.anna, "mailbox lea")
	// For the host, these would be thousands: there it is a word like others.
	n.want(n.owner, "mailbox")
	n.want(n.owner, "mailbox bike", "mailbox orders@bike-tree.example", "mail address sales@bike-tree.example")
	n.want(n.owner, "bill bert", "bill BIKE-1")
	n.want(n.owner, "orders tulip", "mailbox orders@tulip-tree.example")
	n.wants(n.owner, &findv1.FindRequest{Words: "mailbox", CustomerId: n.bikes.String()}, "mailbox orders@bike-tree.example", "mail address sales@bike-tree.example")
	// Only the last word can be the beginning of one: it may not be over yet.
	n.customer("Pro Shop", nil)
	n.want(n.owner, "pro shop", "customer Pro Shop")
}

func TestHowItIs(t *testing.T) {
	n := newTown(t)
	one := func(ctx context.Context, words string, kind findv1.FoundKind) *findv1.Found {
		t.Helper()
		for _, f := range n.search(ctx, &findv1.FindRequest{Words: words}).GetFound() {
			if f.GetKind() == kind {
				return f
			}
		}
		t.Fatalf("%q finds no %v", words, kind)
		return nil
	}
	site := func() findv1.FoundState {
		return one(n.anna, "tulip-site", findv1.FoundKind_FOUND_KIND_SITE).GetState()
	}
	if s := site(); s != findv1.FoundState_FOUND_STATE_UNSPECIFIED {
		t.Errorf("a site that nobody has asked: %v", s)
	}
	id := n.id("SELECT id FROM sites WHERE name = 'tulip-site'")
	n.exec("INSERT INTO site_checks (site_id, checked_at, good, bad, problem, took_ms) VALUES ($1, now(), 1, 0, '', 9)", id)
	if s := site(); s != findv1.FoundState_FOUND_STATE_UP {
		t.Errorf("a site that answers: %v", s)
	}
	n.exec("UPDATE site_checks SET problem = 'it answered 500'")
	if s := site(); s != findv1.FoundState_FOUND_STATE_DOWN {
		t.Errorf("a site that does not work: %v", s)
	}
	n.exec("UPDATE sites SET watched = false")
	if s := site(); s != findv1.FoundState_FOUND_STATE_UNSPECIFIED {
		t.Errorf("a site that nobody watches: %v", s)
	}
	n.exec("UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'the bill' WHERE id = $1", n.tulipShop)
	if s := site(); s != findv1.FoundState_FOUND_STATE_SUSPENDED {
		t.Errorf("a site that is suspended: %v", s)
	}

	if f := one(n.anna, "tulip-tree", findv1.FoundKind_FOUND_KIND_DOMAIN); f.GetState() != findv1.FoundState_FOUND_STATE_LEADS_HERE || f.GetProjectId() != n.tulipShop.String() || f.GetDomainId() == "" || f.GetId() == "" {
		t.Errorf("the domain with its contract: %v", f)
	}
	if f := one(n.mia, "tulip-tree", findv1.FoundKind_FOUND_KIND_DOMAIN); f.GetDomainId() != "" {
		t.Errorf("a member reads of the contract: %v", f)
	}
	if f := one(n.anna, "tulip-new", findv1.FoundKind_FOUND_KIND_DOMAIN); f.GetDomainId() == "" || f.GetId() != "" || f.GetProjectId() != "" || f.GetCustomerId() != n.tulips.String() {
		t.Errorf("a domain that is only registered: %v", f)
	}
	if f := one(n.anna, "orders", findv1.FoundKind_FOUND_KIND_MAILBOX); f.GetUsedBytes() != 1400 || f.GetSizeBytes() != 5000 || f.GetProject() != "tulipshop" {
		t.Errorf("the mailbox: %v", f)
	}
	if f := one(n.anna, "tulip-1", findv1.FoundKind_FOUND_KIND_BILL); f.GetState() != findv1.FoundState_FOUND_STATE_PAID || f.GetAmount().GetUnits() != 1900 || f.GetAmount().GetCurrency() != "EUR" || f.GetAmount().GetDecimals() != 2 || f.GetCustomerId() != n.tulips.String() || f.GetAt().AsTime().Day() != 14 {
		t.Errorf("the bill that is paid: %v", f)
	}
	if f := one(n.bert, "bike-1", findv1.FoundKind_FOUND_KIND_BILL); f.GetState() != findv1.FoundState_FOUND_STATE_NOT_PAID {
		t.Errorf("the open bill: %v", f)
	}
	n.now = n.now.Add(5 * 24 * time.Hour)
	if f := one(n.bert, "bike-1", findv1.FoundKind_FOUND_KIND_BILL); f.GetState() != findv1.FoundState_FOUND_STATE_OVERDUE {
		t.Errorf("the late bill: %v", f)
	}
	n.now = n.now.Add(-5 * 24 * time.Hour)
	if f := one(n.owner, "T-TULIP1", findv1.FoundKind_FOUND_KIND_TICKET); f.GetState() != findv1.FoundState_FOUND_STATE_WAITS || !f.GetAt().AsTime().Equal(n.now.Add(-69*time.Minute)) || f.GetCustomer() != "Annas Tulips" || f.GetFit() != 0 {
		t.Errorf("the ticket that waits: %v", f)
	}
	if f := one(n.owner, "tulips", findv1.FoundKind_FOUND_KIND_CUSTOMER); f.GetCount() != 1 || f.GetPlan() != "" || f.GetCustomerId() != n.tulips.String() {
		t.Errorf("the customer: %v", f)
	}

	// Servers, with the disk that is full first.
	n.fills = []monitor.Filling{
		{NodeID: n.node, FullAt: n.now.Add(12 * 24 * time.Hour)},
		{NodeID: n.node, FullAt: n.now.Add(9 * 24 * time.Hour)},
		{NodeID: n.node, Project: n.tulipShop, FullAt: n.now.Add(time.Hour)},
		{NodeID: uuid.New(), FullAt: n.now},
	}
	if f := one(n.owner, "fra", findv1.FoundKind_FOUND_KIND_SERVER); f.GetState() != findv1.FoundState_FOUND_STATE_UP || !f.GetFullAt().AsTime().Equal(n.now.Add(9*24*time.Hour)) {
		t.Errorf("the server: %v", f)
	}
	n.now = n.now.Add(time.Hour)
	if f := one(n.owner, "192.0.2.10", findv1.FoundKind_FOUND_KIND_SERVER); f.GetState() != findv1.FoundState_FOUND_STATE_DOWN {
		t.Errorf("a server that says nothing: %v", f)
	}
}

func TestAddresses(t *testing.T) {
	h := newHarness(t)
	owner, support, billing := h.staff("Jonas", auth.RoleOwner), h.staff("Sue", auth.RoleSupport), h.staff("Bea", auth.RoleBilling)
	h.exec("INSERT INTO bans (network, service, node_id, failures, began_at, ends_at) VALUES ('203.0.113.77', 'wordpress', $1, 14, $2, $3), ('2001:db8:1:2::/64', 'ssh', $1, 5, $2, $3), ('203.0.113.78', 'ssh', $1, 5, $2, $2)", h.node, h.now.Add(-20*time.Minute), h.now.Add(time.Hour))
	for address, out := range map[string]bool{"203.0.113.77": true, " 203.0.113.77 ": true, "::ffff:203.0.113.77": true, "2001:db8:1:2:3::9": true, "2001:db8:1:3::9": false, "203.0.113.78": false, "192.0.2.1": false} {
		for _, who := range []context.Context{owner, support} {
			f := h.search(who, &findv1.FindRequest{Words: address}).GetFound()
			if len(f) != 1 || f[0].GetKind() != findv1.FoundKind_FOUND_KIND_ADDRESS || (f[0].GetState() == findv1.FoundState_FOUND_STATE_SHUT_OUT) != out || (f[0].GetId() != "") != out {
				t.Errorf("%s: %v", address, f)
			}
			if out && len(f) == 1 && (f[0].GetCount() == 0 || f[0].GetDetail() != "fra-1" || !f[0].GetAt().AsTime().Equal(h.now.Add(-20*time.Minute))) {
				t.Errorf("%s: %v", address, f[0])
			}
		}
		h.want(billing, address)
	}
	h.want(owner, "203.0.113")
	h.exec("UPDATE bans SET lifted_at = now()")
	if f := h.search(owner, &findv1.FindRequest{Words: "203.0.113.77"}).GetFound(); f[0].GetState() != findv1.FoundState_FOUND_STATE_NOT_SHUT_OUT {
		t.Errorf("after it was let in again: %v", f)
	}
}

func TestInside(t *testing.T) {
	n := newTown(t)
	n.exec("UPDATE hosting_accounts SET plan_id = (SELECT id FROM plans ORDER BY name LIMIT 1) WHERE id = $1", n.bikeShop)
	req := func(words string) *findv1.FindRequest {
		return &findv1.FindRequest{Words: words, CustomerId: n.bikes.String()}
	}
	r := n.search(n.owner, req(""))
	if got, want := names(r), []string{"site bike-blog", "site bike-site", "domain bike-new.example", "domain bike-tree.example", "ticket How do I add a bike?"}; !slices.Equal(got, want) {
		t.Errorf("within a customer, before somebody types:\n%s", strings.Join(got, "\n"))
	}
	in := r.GetInside()
	if in.GetSites() != 2 || in.GetMailboxes() != 1 || in.GetMailBytes() != 1400 || in.GetBills() != 1 || in.GetUnpaid() != 1 || in.GetWaiting() != 1 || !in.GetWaitingSince().AsTime().Equal(n.now.Add(-30*time.Minute)) ||
		len(in.GetProjects()) != 2 || in.GetProjects()[1].GetId() != n.bikeShop.String() {
		t.Errorf("what they have: %v", in)
	}
	n.wants(n.owner, req("bill"), "bill BIKE-1")
	n.wants(n.owner, req("bert"), "person Bert", "site bike-blog", "site bike-site", "project bikesecond", "project bikeshop", "domain bike-new.example", "domain bike-tree.example",
		"mailbox orders@bike-tree.example", "mail address sales@bike-tree.example", "database bike_wp", "app bike-cloud", "app bike-queue", "ticket How do I add a bike?", "ticket A bike is missing", "bill BIKE-1")
	n.wants(n.owner, req("tulip"))
	n.wants(n.owner, req("fra-1"))
	// Who does not see money, or tickets, reads nothing of them there either.
	if in := n.search(n.admin, req("")).GetInside(); in.GetBills() != 0 || in.GetUnpaid() != 0 || in.GetWaiting() != 1 {
		t.Errorf("to a sysadmin: %v", in)
	}
	if in := n.search(n.au, req("")).GetInside(); in.GetBills() != 1 || in.GetWaiting() != 0 || in.GetWaitingSince() != nil {
		t.Errorf("to an auditor: %v", in)
	}
	r = n.search(n.rita, &findv1.FindRequest{ResellerId: n.agency.String(), CustomerId: n.quinces.String()})
	if in := r.GetInside(); in.GetSites() != 1 || in.GetBills() != 1 || in.GetWaiting() != 1 {
		t.Errorf("to a reseller: %v", in)
	}
	if in := n.search(n.owner, &findv1.FindRequest{CustomerId: n.quinces.String()}).GetInside(); in.GetBills() != 0 || in.GetSites() != 1 {
		t.Errorf("the host reads of a reseller's bills: %v", in)
	}
	// Of their own, the pages say so.
	if r := n.search(n.bert, req("orders")); r.GetInside() != nil || len(r.GetFound()) != 1 {
		t.Errorf("one's own: %v", r)
	}
}

func TestMore(t *testing.T) {
	h := newHarness(t)
	of := h.customer("Rows", nil)
	for i := range 9 {
		h.site(h.project("rows"+strconv.Itoa(i), of), "tulip"+strconv.Itoa(i))
	}
	owner := h.staff("Jonas", auth.RoleOwner)
	r := h.search(owner, &findv1.FindRequest{Words: "tulip"})
	if len(r.GetFound()) != most || !r.GetMore() || r.GetFound()[0].GetName() != "tulip0" {
		t.Errorf("nine sites: %v", r)
	}
	// Of those to which only the customer's name led, there are fewer.
	if r = h.search(owner, &findv1.FindRequest{Words: "rows"}); !r.GetMore() {
		t.Errorf("by the customer's name: %v", r)
	}
	sites := 0
	for _, f := range r.GetFound() {
		if f.GetKind() == findv1.FoundKind_FOUND_KIND_SITE {
			sites++
		}
	}
	if sites != mostNear {
		t.Errorf("%d sites by the customer's name", sites)
	}
	if r = h.search(owner, &findv1.FindRequest{Words: "tulip3"}); len(r.GetFound()) != 1 || r.GetMore() {
		t.Errorf("one of them: %v", r)
	}
}

func TestTogether(t *testing.T) {
	a, b, p := uuid.New(), uuid.New(), uuid.New()
	got := together([]db.FindDomainsRow{
		{Name: "x.example", CustomerID: &a, DomainID: "contract"},
		{Name: "x.example", CustomerID: &a, ProjectID: &p, ZoneID: "zone"},
		{Name: "y.example", CustomerID: &a, ProjectID: &p},
		{Name: "y.example", CustomerID: &b, DomainID: "other"},
		{Name: "z.example", ProjectID: &p},
		{Name: "z.example", CustomerID: &b, DomainID: "z"},
	})
	if len(got) != 5 || got[0].ProjectID == nil || got[0].ZoneID != "zone" || got[0].DomainID != "contract" || got[1].DomainID != "" || got[2].DomainID != "other" {
		t.Errorf("together: %+v", got)
	}
}

// TestInNoLog: whatever goes wrong, the log says nothing of what was typed.
func TestInNoLog(t *testing.T) {
	h := newHarness(t)
	owner := h.staff("Jonas", auth.RoleOwner)
	gone, stop := context.WithCancel(owner)
	stop()
	if _, err := h.svc.Find(gone, &findv1.FindRequest{Words: "secret-word"}); connect.CodeOf(err) != connect.CodeCanceled || h.log.Len() > 0 {
		t.Errorf("who goes on typing: %v, and the log has %q", err, h.log.String())
	}
	h.exec("ALTER TABLE organizations RENAME COLUMN name TO called")
	if _, err := h.svc.Find(owner, &findv1.FindRequest{Words: "secret-word"}); connect.CodeOf(err) != connect.CodeInternal || strings.Contains(err.Error(), "secret-word") {
		t.Errorf("what cannot be read: %v", err)
	}
	if s := h.log.String(); s == "" || strings.Contains(s, "secret-word") {
		t.Errorf("the log has %q", s)
	}
}

// TestQueriesSayWhose: each query of the search is told whose things it may look at. A new one without that is caught here.
func TestQueriesSayWhose(t *testing.T) {
	b, err := os.ReadFile("../store/queries/find.sql")
	if err != nil {
		t.Fatal(err)
	}
	alone := map[string]string{
		"SearchPlain": "only words", "FindServers": "only the staff call it", "FindBan": "only the staff call it",
		"InsideCustomer": "within a customer that was checked", "InsideProjects": "within a customer that was checked", "InsideMail": "within a customer that was checked",
		"ProjectsOfPerson": "it says whose",
	}
	var says *regexp.Regexp
	more := regexp.MustCompile(`name, ''\)|\bo\.name\b`)
	seen := 0
	for _, q := range strings.Split(string(b), "-- name: ")[1:] {
		name, rest, _ := strings.Cut(q, " ")
		if alone[name] != "" {
			seen++
			continue
		}
		if name == "GlanceAtDebts" {
			if says = regexp.MustCompile(`i\.seller_id = ANY \(@sellers::uuid\[\]\)`); !says.MatchString(rest) {
				t.Errorf("%s does not say whose bills it looks at", name)
			}
			continue
		}
		if name == "FindBills" {
			says = regexp.MustCompile(`\(i\.seller_id = ANY \(@sellers::uuid\[\]\) OR i\.customer_id = ANY \(@payers::uuid\[\]\)\)`)
		} else if says = regexp.MustCompile(`@everywhere::boolean`); !strings.Contains(rest, "sqlc.narg('reseller_id')") {
			t.Errorf("%s says nothing of resellers", name)
		}
		if !says.MatchString(rest) {
			t.Errorf("%s does not say whose things it looks at", name)
		}
		// Whose it is may lead there only if who looks may know that.
		for _, line := range strings.Split(rest, "\n") {
			if strings.Contains(line, "LIKE ALL (@needed") && more.MatchString(line) && !strings.Contains(line, "@by_customer::boolean") && name != "FindCustomers" && name != "FindPeople" {
				t.Errorf("%s: whose it is leads there for everybody: %s", name, strings.TrimSpace(line))
			}
		}
	}
	if seen != len(alone) {
		t.Errorf("%d of %d exceptions are there", seen, len(alone))
	}
}
