// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// shop has a customer with a project, and products to give them.
type shop struct {
	*harness
	customer, project    uuid.UUID
	hosting, extra, work *salesv1.Product
}

const (
	gib  = 1 << 30
	disk = planv1.LimitKind_LIMIT_KIND_DISK_SPACE
)

// end takes something from the customer, as internal/billing does.
func (h *shop) end(id string, keepProject bool) (details map[string]string) {
	h.t.Helper()
	err := h.st.TxPgx(h.ctx, func(tx pgx.Tx, q *db.Queries) error {
		sub, err := q.LockSubscription(h.ctx, uuid.MustParse(id))
		if err != nil {
			return err
		}
		org, err := q.LockCustomer(h.ctx, sub.CustomerID)
		if err != nil {
			return err
		}
		details, err = h.s.End(h.ctx, tx, q, sub, org, End{How: EndHost, KeepProject: keepProject, Reason: "It ended.", Now: h.now})
		return err
	})
	h.ok("end something", err)
	return details
}

// TestEndedHostingStopsItsProject: the project is suspended, belongs to no product, and goes
// on with the next one.
func TestEndedHostingStopsItsProject(t *testing.T) {
	h := newShop(t)
	give := func() *salesv1.Subscription {
		t.Helper()
		res, err := h.s.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: h.customer.String(), ProductId: h.hosting.GetId(), PriceId: h.hosting.GetPrices()[0].GetId(), ProjectId: h.project.String()})
		h.ok("give hosting", err)
		return res.GetSubscription()
	}
	sub := give()
	if d := h.end(sub.GetId(), false); d["suspended_project"] != "bakery" {
		t.Errorf("the audit log is to have %v", d)
	}
	a, err := h.st.Queries().GetHostingAccount(h.ctx, h.project)
	h.ok("read the project", err)
	if a.SubscriptionID != nil || a.EndedWith == nil || a.EndedWith.String() != sub.GetId() || len(h.stopped) != 1 || h.stopped[0] != "bakery: ended: It ended." {
		t.Errorf("the project is %+v, and %q were stopped", a, h.stopped)
	}
	if have := h.list(h.ctx); have[0].GetProjectName() != "bakery" || have[0].GetEndedAt() == nil {
		t.Errorf("they had %v", have[0])
	}
	h.exec(`UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'It ended.' WHERE id = $1`, h.project)
	give()
	a, err = h.st.Queries().GetHostingAccount(h.ctx, h.project)
	h.ok("read the project", err)
	if a.EndedWith != nil || a.SubscriptionID == nil || len(h.stopped) != 2 || h.stopped[1] != "bakery: ended: " {
		t.Errorf("with a new product it is %+v, and %q", a, h.stopped)
	}
}

func newShop(t *testing.T) *shop {
	t.Helper()
	h := &shop{harness: newHarness(t)}
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'cpu', 100), ($1, 'memory', $2), ($1, 'processes', 100), ($1, 'disk_space', $3), ($1, 'sites', 1), ($1, 'ssh', 0)`, h.plan, gib, 10*gib)
	h.customer = h.one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	h.project = h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, plan_id)
		VALUES ('bakery', $1, 100, $4, 100, now(), now(), $2, $3) RETURNING id`, node, h.customer, h.plan, gib)
	make := func(r *salesv1.CreateProductRequest) *salesv1.Product {
		t.Helper()
		res, err := h.s.CreateProduct(h.ctx, r)
		h.ok("make a product", err)
		return res.GetProduct()
	}
	h.hosting = make(h.harness.hosting("Small hosting", salesv1.Shelf_SHELF_ON_SALE, price(month, 500, "EUR"), price(month, 600, "USD")))
	h.extra = make(&salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_EXTRA, Prices: []*salesv1.NewPrice{price(month, 100, "EUR")},
		Details: &salesv1.ProductDetails{Name: "More room", Shelf: salesv1.Shelf_SHELF_ON_REQUEST, Extras: []*planv1.Limit{{Kind: disk, Most: proto.Uint64(5 * gib)}}},
	})
	h.work = make(&salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Prices: []*salesv1.NewPrice{price(once, 9000, "EUR")},
		Details: &salesv1.ProductDetails{Name: "An hour of work", Shelf: salesv1.Shelf_SHELF_ON_REQUEST},
	})
	h.changed = nil
	return h
}

func (h *shop) start(p *salesv1.Product, project string) *salesv1.StartSubscriptionRequest {
	return &salesv1.StartSubscriptionRequest{CustomerId: h.customer.String(), ProductId: p.GetId(), PriceId: p.GetPrices()[0].GetId(), ProjectId: project}
}

func (h *shop) give(p *salesv1.Product, project string) *salesv1.Subscription {
	h.t.Helper()
	res, err := h.s.StartSubscription(h.ctx, h.start(p, project))
	h.ok("give them "+p.GetName(), err)
	return res.GetSubscription()
}

// room is how much disk space the project may have, and what its server is told.
func (h *shop) room() string {
	h.t.Helper()
	l, err := plans.OfProject(h.ctx, h.st.Queries(), h.project)
	h.ok("read the limits", err)
	a, err := h.st.Queries().GetHostingAccount(h.ctx, h.project)
	h.ok("read the project", err)
	most, _ := l.Most(plans.DiskSpace)
	return fmt.Sprintf("%d GiB, told %d", most/gib, a.DiskBytes/gib)
}

func (h *shop) list(ctx context.Context) []*salesv1.Subscription {
	h.t.Helper()
	res, err := h.s.ListSubscriptions(ctx, &salesv1.ListSubscriptionsRequest{CustomerId: h.customer.String()})
	h.ok("list what they have", err)
	return res.GetSubscriptions()
}

func TestWhatACustomerHas(t *testing.T) {
	h := newShop(t)
	id := h.project.String()

	// Hosting: the project that is there belongs to it, and its plan is the product's.
	sub := h.give(h.hosting, id)
	if sub.GetProductName() != "Small hosting" || sub.GetProjectName() != "bakery" || sub.GetPlanName() != "Small" || sub.GetPrice().GetAmount().GetUnits() != 500 || sub.GetAgreed() != nil {
		t.Errorf("they have %v", sub)
	}
	_, err := h.s.StartSubscription(h.ctx, h.start(h.hosting, id))
	h.code("a project in two products", err, connect.CodeFailedPrecondition, "belongs to another product")

	// Extras add up, and the project's server is told.
	if got := h.room(); got != "10 GiB, told 0" {
		t.Fatalf("before: %s", got)
	}
	first := h.give(h.extra, id)
	h.give(h.extra, id)
	if got := h.room(); got != "20 GiB, told 20" || !slices.Equal(h.changed, []uuid.UUID{h.project, h.project}) {
		t.Errorf("with two extras: %s, %v", got, h.changed)
	}
	// An exception takes the plan's place, and the extras come on top of it.
	h.exec(`INSERT INTO project_limits (account_id, kind, most) VALUES ($1, 'disk_space', $2)`, h.project, 50*gib)
	if got := h.room(); got != "60 GiB, told 20" {
		t.Errorf("with an exception: %s", got)
	}
	ps := plans.New(h.st, plans.Config{}, h.s.log)
	limits, err := ps.ReadProjectLimits(h.ctx, &planv1.ReadProjectLimitsRequest{ProjectId: id})
	h.ok("read the limits", err)
	i := slices.IndexFunc(limits.GetLimits().GetLimits(), func(l *planv1.ProjectLimit) bool { return l.GetKind() == disk })
	if l := limits.GetLimits().GetLimits()[i]; l.GetMost() != 60*gib || l.GetExtra() != 10*gib || !l.GetOwn() {
		t.Errorf("people read %v", l)
	}
	h.exec(`DELETE FROM project_limits`)

	// The extra gives more: at once, for all who have it.
	h.changed = nil
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: h.extra.GetId(), Details: &salesv1.ProductDetails{Name: "More room", Shelf: salesv1.Shelf_SHELF_ON_REQUEST, Extras: []*planv1.Limit{{Kind: disk, Most: proto.Uint64(10 * gib)}}}})
	h.ok("change the extra", err)
	if got := h.room(); got != "30 GiB, told 30" || len(h.changed) != 1 {
		t.Errorf("with larger extras: %s, %v", got, h.changed)
	}

	// Another price for this customer, and the product's again.
	agreed, err := h.s.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: sub.GetId(), Agreed: &salesv1.Money{Units: 400, Currency: "EUR"}})
	h.ok("agree on a price", err)
	if s := agreed.GetSubscription(); s.GetAgreed().GetUnits() != 400 || s.GetAgreedBy() != "Ada" || s.GetPrice().GetAmount().GetUnits() != 500 {
		t.Errorf("agreed %v", s)
	}
	if d := h.audited("sales.price_agreed"); d["agreed"] != "4.00 EUR" || d["old_agreed"] != "none" || d["product"] != "Small hosting" || d["customer"] != "Annas Bakery" {
		t.Errorf("the audit log has %v", d)
	}
	_, err = h.s.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: sub.GetId(), Agreed: &salesv1.Money{Units: 400, Currency: "USD"}})
	h.code("another currency", err, connect.CodeInvalidArgument, "the price is in EUR")
	usual, err := h.s.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: sub.GetId()})
	h.ok("the product's price again", err)
	if usual.GetSubscription().GetAgreed() != nil {
		t.Errorf("still agreed: %v", usual)
	}

	// The host raises the price: who has it keeps theirs, and the list counts them.
	_, err = h.s.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: h.hosting.GetId(), Prices: []*salesv1.NewPrice{price(month, 700, "EUR")}})
	h.ok("raise the price", err)
	for _, s := range h.list(h.ctx) {
		if s.GetProductName() == "Small hosting" && s.GetPrice().GetAmount().GetUnits() != 500 {
			t.Errorf("they pay %v", s)
		}
	}
	all, err := h.s.ListPrices(h.ctx, &salesv1.ListPricesRequest{ProductId: h.hosting.GetId()})
	h.ok("list the prices", err)
	for _, p := range all.GetPrices() {
		if want := uint32(0); p.GetAmount().GetUnits() == 500 && p.GetSubscriptions() != 1 || p.GetAmount().GetUnits() != 500 && p.GetSubscriptions() != want {
			t.Errorf("%d have %v", p.GetSubscriptions(), p)
		}
	}

	// One extra ends, and gives nothing any more.
	h.end(first.GetId(), false)
	if got := h.room(); got != "20 GiB, told 20" {
		t.Errorf("with one extra: %s", got)
	}

	// Hosting ends, and its project stays as it is.
	d := h.end(sub.GetId(), true)
	a, err := h.st.Queries().GetHostingAccount(h.ctx, h.project)
	h.ok("read the project", err)
	if a.SubscriptionID != nil || a.EndedWith != nil || a.PlanID == nil || *a.PlanID != h.plan || a.RemovedAt != nil || len(h.stopped) != 0 {
		t.Errorf("the project is %+v", a)
	}
	if d["kept_project"] != "bakery" || d["product"] != "Small hosting" {
		t.Errorf("the audit log has %v", d)
	}
	var have []string
	for _, s := range h.list(h.ctx) {
		have = append(have, fmt.Sprintf("%s %v", s.GetProductName(), s.GetEndedAt() != nil))
	}
	if len(have) != 3 || have[0] != "More room false" || !slices.Contains(have, "Small hosting true") {
		t.Errorf("they have %q", have)
	}

	// What somebody had stays known.
	_, err = h.s.RemoveProduct(h.ctx, &salesv1.RemoveProductRequest{Id: h.hosting.GetId()})
	h.code("remove what somebody had", err, connect.CodeFailedPrecondition, "or had it: retire it")
}

func TestStartSubscriptionRefused(t *testing.T) {
	h := newShop(t)
	other := h.one(`INSERT INTO organizations (name, kind) VALUES ('Somebody else', 'customer') RETURNING id`)
	theirs := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id)
		SELECT 'theirs', node_id, 1, 1, 1, now(), now(), $1 FROM hosting_accounts LIMIT 1 RETURNING id`, other)
	for words, tc := range map[string]struct {
		code   connect.Code
		p      *salesv1.Product
		change func(*salesv1.StartSubscriptionRequest)
	}{
		"no customer has":        {connect.CodeNotFound, h.work, func(r *salesv1.StartSubscriptionRequest) { r.CustomerId = uuid.NewString() }},
		"no product has":         {connect.CodeNotFound, h.work, func(r *salesv1.StartSubscriptionRequest) { r.ProductId = uuid.NewString() }},
		"this price is not":      {connect.CodeFailedPrecondition, h.work, func(r *salesv1.StartSubscriptionRequest) { r.PriceId = h.hosting.GetPrices()[0].GetId() }},
		"choose the project":     {connect.CodeInvalidArgument, h.extra, func(*salesv1.StartSubscriptionRequest) {}},
		"is not about a project": {connect.CodeInvalidArgument, h.work, func(r *salesv1.StartSubscriptionRequest) { r.ProjectId = h.project.String() }},
		"not one of the cust":    {connect.CodeFailedPrecondition, h.extra, func(r *salesv1.StartSubscriptionRequest) { r.ProjectId = theirs.String() }},
		"or it was removed":      {connect.CodeFailedPrecondition, h.hosting, func(r *salesv1.StartSubscriptionRequest) { r.ProjectId = uuid.NewString() }},
		"less than nothing":      {connect.CodeInvalidArgument, h.work, func(r *salesv1.StartSubscriptionRequest) { r.Agreed = &salesv1.Money{Units: -1, Currency: "EUR"} }},
	} {
		r := h.start(tc.p, "")
		tc.change(r)
		_, err := h.s.StartSubscription(h.ctx, r)
		h.code(words, err, tc.code, words)
	}
	// A reseller's customers buy from the reseller.
	agency := h.one(`INSERT INTO organizations (name, kind) VALUES ('Agency', 'customer') RETURNING id`)
	h.exec(`INSERT INTO resellers (organization_id, since) VALUES ($1, now())`, agency)
	h.exec(`UPDATE organizations SET reseller_id = $1 WHERE id = $2`, agency, other)
	resold := h.start(h.work, "")
	resold.CustomerId = other.String()
	_, err := h.s.StartSubscription(h.ctx, resold)
	h.code("a reseller's customer", err, connect.CodeFailedPrecondition, "a reseller looks after Somebody else")
	// Nobody owes in two currencies.
	h.give(h.work, "")
	r := h.start(h.hosting, "")
	r.PriceId = h.hosting.GetPrices()[1].GetId()
	_, err = h.s.StartSubscription(h.ctx, r)
	h.code("dollars besides euros", err, connect.CodeFailedPrecondition, "Annas Bakery pays in EUR")
	// What is retired, nobody gets.
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: h.work.GetId(), Details: &salesv1.ProductDetails{Name: "An hour of work", Shelf: salesv1.Shelf_SHELF_RETIRED}})
	h.ok("retire it", err)
	_, err = h.s.StartSubscription(h.ctx, h.start(h.work, ""))
	h.code("what is retired", err, connect.CodeFailedPrecondition, "nobody can get An hour of work")
	// Another plan is another product.
	h.give(h.hosting, "")
	large := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Large', now(), now()) RETURNING id`)
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: h.hosting.GetId(), Details: &salesv1.ProductDetails{Name: "Small hosting", Shelf: salesv1.Shelf_SHELF_ON_SALE, PlanId: large.String()}})
	h.code("another plan", err, connect.CodeFailedPrecondition, "make another product")
	// A domain has a name, and is ordered with it.
	q, year := h.st.Queries(), int64(1690)
	com, err := NewEnding(h.ctx, q, h.one("SELECT seller_id FROM brands WHERE host IS NULL"), "com", h.now)
	h.ok("make an ending", err)
	_, err = PriceEnding(h.ctx, q, com.ID, "EUR", EndingPrice{Year: &year}, h.now)
	h.ok("price it", err)
	h.ok("put it on sale", q.SetShelf(h.ctx, db.SetShelfParams{ID: com.ID, Shelf: ShelfOnSale, Now: h.now}))
	p, err := h.s.product(h.ctx, com.ID)
	h.ok("read it", err)
	_, err = h.s.StartSubscription(h.ctx, h.start(p, ""))
	h.code("a domain without a name", err, connect.CodeFailedPrecondition, "under Products and plans → Domains")
}

// Prices are for those who pay, and for whoever does the billing. All others who may see
// the customer see what there is.
func TestWhoSeesPrices(t *testing.T) {
	h := newShop(t)
	sub := h.give(h.hosting, "")
	_, err := h.s.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: sub.GetId(), Agreed: &salesv1.Money{Units: 400, Currency: "EUR"}})
	h.ok("agree on a price", err)
	as := func(role, customerRole string) context.Context {
		name := role + "-" + customerRole
		id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1, $1, $2) RETURNING id`, name+"@example.com", []byte(name))
		if customerRole != "" {
			h.exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, $3)`, h.customer, id, customerRole)
		}
		return auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Role: role})
	}
	for who, tc := range map[string]struct {
		ctx  context.Context
		sees bool
	}{
		"the host's owner": {as(auth.RoleOwner, ""), true}, "billing": {as(auth.RoleBilling, ""), true}, "an auditor": {as(auth.RoleAuditor, ""), true},
		"a system administrator": {as(auth.RoleSysadmin, ""), false}, "support": {as(auth.RoleSupport, ""), false},
		"the customer's owner": {as("", auth.CustomerOwner), true}, "a member": {as("", auth.CustomerMember), false}, "who only reads": {as("", auth.CustomerReadOnly), false},
	} {
		got := h.list(tc.ctx)
		if len(got) != 1 || got[0].GetProductName() != "Small hosting" {
			t.Errorf("%s sees %v", who, got)
		} else if s := got[0]; (s.GetPrice() != nil) != tc.sees || (s.GetAgreed() != nil) != tc.sees || strings.Contains(s.String(), "EUR") != tc.sees {
			t.Errorf("%s sees %v", who, s)
		}
	}
}
