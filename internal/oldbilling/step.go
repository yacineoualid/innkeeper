// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The step of one client (ADR-0071): all of them comes, or nothing. Before it ends, it works out from what is then in the database what they owe,
// have and will be billed. If that is not what the try has said, to the cent, it is undone.

// program is the name of the only one that we read, for people.
const itsName = "WHMCS"

// mover is the step of one client.
type mover struct {
	s      *Service
	tx     pgx.Tx
	q      *db.Queries
	by     form.Caller
	now    time.Time
	seller db.Seller
	row    db.OldClient
	book   *whmcs.Book // of this client alone
	c      *Client
	kinds  map[string]*Kind
	became map[string]uuid.UUID

	products  map[string]db.Product // by what a Thing becomes
	org       db.Organization
	madeOrg   bool
	madeBuyer bool
	subs      map[thing]uuid.UUID // what they have here, by what it is there
	was       map[uuid.UUID]*wasProject
	bills     map[int64]uuid.UUID // what is open, by the ID of the bill
	// registered are their domains, as their registrars have just said, and silent why one did not say it, by the number that the
	// domain has there.
	registered map[string]domains.There
	silent     map[int64]string
	// owed and credit are what was on their account before.
	owed, credit money.Amount
}

// wasProject is how it was with a project before its customer came, so that it can be so again.
type wasProject struct {
	Project  uuid.UUID  `json:"project"`
	Customer *uuid.UUID `json:"customer,omitempty"`
	Had      plans.Had  `json:"had"`
	// Program is the one that has looked after it, under Number, for Client.
	Program *uuid.UUID `json:"program,omitempty"`
	Number  *string    `json:"number,omitempty"`
	Client  string     `json:"client,omitempty"`
	Created time.Time  `json:"created,omitzero"`
	GivenAt *time.Time `json:"given_at,omitempty"`
	GivenBy *uuid.UUID `json:"given_by,omitempty"`
	// Stopped says that the program has suspended it, and Why is what it has said.
	Stopped bool   `json:"stopped,omitempty"`
	Why     string `json:"why,omitempty"`
	// Instead is the kind of reason that the step has given it for that; empty if there was one already.
	Instead suspend.Kind `json:"instead,omitempty"`
}

var (
	errNotWaiting = errors.New("the client does not wait any more")
	errAgain      = connect.NewError(connect.CodeFailedPrecondition, "read the last database once more: what it says has changed since they were asked to come")
)

// with says what an error is about, if it is one for people.
func with(what string, err error) error {
	var said *connect.Error
	if err == nil || !errors.As(err, &said) {
		return err
	}
	return connect.NewError(said.Code(), what+": "+said.Message())
}

// carry has one client come, in one transaction.
func (s *Service) carry(ctx context.Context, seller uuid.UUID, client int64) error {
	registered, silent, err := s.askRegistrars(ctx, seller, client)
	if err != nil {
		return err
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		m := s.mover(tx, q)
		m.registered, m.silent = registered, silent
		var err error
		if m.seller, err = q.GetSellerByID(ctx, seller); err != nil {
			return err
		}
		read, err := q.LockOldBilling(ctx, seller)
		if store.IsNotFound(err) {
			return errNone
		}
		if err != nil {
			return err
		}
		if m.row, err = q.LockOldClient(ctx, db.LockOldClientParams{SellerID: seller, Client: client}); store.IsNotFound(err) || err == nil && m.row.State != stateWaiting {
			return errNotWaiting
		}
		if err != nil {
			return err
		}
		if m.row.AskedBy == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "whoever asked for this is gone: ask again")
		}
		m.by.User = *m.row.AskedBy
		if err := m.look(ctx, read); err != nil {
			return err
		}
		for _, do := range []func(context.Context) error{m.goods, m.customer, m.details, m.projects, m.contracts, m.owes, m.stays, m.compare, m.remember} {
			if err := do(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) mover(tx pgx.Tx, q *db.Queries) *mover {
	return &mover{s: s, tx: tx, q: q, now: s.now(), products: map[string]db.Product{}, subs: map[thing]uuid.UUID{}, was: map[uuid.UUID]*wasProject{}, bills: map[int64]uuid.UUID{}}
}

// look works out what becomes of the client now, and sees that nothing is left to decide.
func (m *mover) look(ctx context.Context, read db.OldBilling) error {
	kept, answers, _, err := m.s.kept(ctx, m.q, m.seller.ID)
	if err != nil {
		return err
	}
	day, err := m.q.LockOldMove(ctx, m.seller.ID)
	if err != nil {
		return err
	}
	if why := notLast(day, read, kept.Book); why != "" {
		return connect.NewError(connect.CodeFailedPrecondition, why)
	}
	is, err := here(ctx, m.q, m.seller, kept.Book, m.now)
	if err != nil {
		return err
	}
	m.book = kept.Book.Of(m.row.Client)
	m.heard(&is, &answers)
	r, err := Look(m.book, kept.Findings, is, answers)
	if err != nil {
		return err
	}
	if len(r.Clients) == 0 {
		return connect.NewError(connect.CodeFailedPrecondition, "this database has no such client any more")
	}
	m.c, m.kinds, m.became = r.Clients[0], map[string]*Kind{}, is.Became
	for _, k := range r.Products {
		m.kinds[k.Key] = k
	}
	if why := m.c.unready(m.kinds); why != "" {
		return connect.NewError(connect.CodeFailedPrecondition, why)
	}
	return nil
}

// unready is why a client cannot come; empty if they can.
func (c *Client) unready(kinds map[string]*Kind) string {
	switch c.Word {
	case Behind, Decide:
		return strings.TrimSuffix(c.Text, ".")
	case Moved:
		return "they are here already"
	case Comes, Changed:
	}
	for _, t := range c.Things {
		k := kinds[t.Kind]
		switch {
		case t.Word == Behind:
		case t.Word == Decide:
			return cmp.Or(t.Domain, t.Name) + ": " + strings.TrimSuffix(t.Text, ".")
		case k != nil && k.Word == Decide:
			return k.Name + ": nobody has said yet what it becomes"
		}
	}
	return ""
}

// kindBesides is the key of what somebody pays for who is a reseller by something else.
const kindBesides = ":besides"

func (t *Thing) becomes() string {
	if t.What == "domain" {
		return "domain:" + t.product.String()
	}
	if t.besides {
		return t.Kind + kindBesides
	}
	return t.Kind
}

// goods finds what each thing of theirs becomes here, or makes it. Products are held before the customer, as elsewhere.
func (m *mover) goods(ctx context.Context) error {
	need := map[string]ProductAnswer{}
	for _, t := range m.c.Things {
		if t.Word == Behind || t.there {
			continue
		}
		if t.What == "domain" {
			need[t.becomes()] = ProductAnswer{Product: &t.product}
			continue
		}
		a := m.kinds[t.Kind].Answer
		if t.besides {
			a = ProductAnswer{Other: true}
			if id, ok := m.became[t.becomes()]; ok {
				a = ProductAnswer{Product: &id}
			}
		}
		need[t.becomes()] = a
	}
	// Everybody holds products in the same order.
	all := slices.SortedFunc(maps.Keys(need), func(x, y string) int {
		return cmp.Or(cmp.Compare(textOf(need[x].Product), textOf(need[y].Product)), cmp.Compare(x, y))
	})
	for _, key := range all {
		of, besides := strings.CutSuffix(key, kindBesides)
		k, a := m.kinds[of], need[key]
		if k == nil {
			k = &Kind{Name: "The ending of a domain"} // it has a product already
		}
		var p db.Product
		var err error
		if a.Product != nil {
			if p, err = m.q.LockProduct(ctx, *a.Product); store.IsNotFound(err) {
				return errAgain
			}
		} else {
			name := k.Name
			switch {
			case k.What == "item":
				name = "Work and other things"
			case besides:
				name += ", one more"
			}
			p, err = m.s.cfg.Sales.MakeFor(ctx, m.q, m.by, m.seller, name, a.Plan, a.Reseller, m.now)
		}
		if err != nil {
			return with(k.Name, err)
		}
		m.products[key] = p
		if m.kinds[of] == nil {
			continue
		}
		if err := m.q.SetOldProduct(ctx, db.SetOldProductParams{SellerID: m.seller.ID, Key: key, ProductID: p.ID}); err != nil {
			return err
		}
	}
	return nil
}

func textOf(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// customer finds who they are here, or makes a new customer, and holds it.
func (m *mover) customer(ctx context.Context) (err error) {
	if m.c.Customer != nil {
		if m.org, err = m.q.LockCustomer(ctx, *m.c.Customer); store.IsNotFound(err) || err == nil && m.org.ResellerID != nil {
			return errAgain
		}
		return err
	}
	name := cmp.Or(strings.Join(strings.Fields(m.c.Name), " "), "Client "+number(m.c.Number))
	for _, more := range []string{"", " (" + number(m.c.Number) + ")", " (" + itsName + " " + number(m.c.Number) + ")"} {
		full := shorter(name, mostName-len(more)) + more
		taken, err := m.q.CustomerNameTaken(ctx, db.CustomerNameTakenParams{Name: full})
		if err != nil {
			return err
		}
		if name == full || !taken {
			name = full
		}
		if !taken {
			break
		}
	}
	m.org, err = m.q.InsertOrganization(ctx, db.InsertOrganizationParams{Name: name, Kind: "customer", BrandID: m.row.BrandID, Now: m.now})
	if err != nil {
		return err
	}
	m.madeOrg = true
	return m.by.Record(ctx, m.q, audit.ActionCustomerCreated, "customer", m.org.ID, m.now, map[string]string{"name": name, "from": itsName, "number": number(m.c.Number)})
}

// mostName is how long the name of a customer can be.
const mostName = 100

func shorter(s string, most int) string {
	if letters := []rune(s); len(letters) > most {
		return strings.TrimSpace(string(letters[:most]))
	}
	return s
}

// details has a customer without billing details get those that they have there.
func (m *mover) details(ctx context.Context) error {
	_, err := m.q.LockBuyer(ctx, m.org.ID)
	if err == nil || !store.IsNotFound(err) {
		return err
	}
	b, err := details(m.c.c)
	if err != nil {
		if len(m.c.contracts) == 0 && len(m.book.Owing) == 0 {
			return nil // they get no bills
		}
		return with("Their billing details", err)
	}
	if _, err := m.q.SaveBuyer(ctx, db.SaveBuyerParams{
		CustomerID: m.org.ID, Firm: b.Firm, Name: b.Name, AddressLines: b.AddressLines, Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country, Email: b.Email, Language: b.Language,
		Copies: b.Copies, TaxNumber: b.TaxNumber, NumberState: b.NumberState, Now: m.now,
	}); err != nil {
		return err
	}
	if sales.Proven(b) {
		if err := m.q.AcceptNumber(ctx, db.AcceptNumberParams{CustomerID: m.org.ID, Now: m.now, By: &m.by.User, Why: itsName + " took no taxes for it"}); err != nil {
			return err
		}
	}
	m.madeBuyer = true
	return m.by.Record(ctx, m.q, audit.ActionBuyerSaved, "customer", m.org.ID, m.now, map[string]string{"customer": m.org.Name, "from": itsName})
}

// projects gives the customer the projects of their services. No program looks after them any more.
func (m *mover) projects(ctx context.Context) error {
	for _, t := range m.c.Things {
		if t.Project == nil || t.Word == Behind || m.was[*t.Project] != nil {
			continue
		}
		a, err := m.q.LockHostingAccount(ctx, *t.Project)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errAgain
		}
		if err != nil {
			return err
		}
		had, err := plans.HadNow(ctx, m.q, a)
		if err != nil {
			return err
		}
		was := &wasProject{Project: a.ID, Customer: a.CustomerID, Had: had}
		m.was[a.ID] = was
		e, err := m.q.ElsewhereOfProject(ctx, a.ID)
		switch {
		case err == nil:
			x := e.ElsewhereService
			was.Program, was.Number, was.Client, was.Created, was.GivenAt, was.GivenBy = &x.ProgramID, x.Number, x.ClientNumber, x.CreatedAt, x.GivenAt, x.GivenBy
			was.Stopped, was.Why = e.StoppedAt != nil, e.StoppedFor
			if _, err := m.q.TakeElsewhere(ctx, db.TakeElsewhereParams{ProjectID: a.ID, ProgramID: x.ProgramID}); err != nil {
				return err
			}
		case !store.IsNotFound(err):
			return err
		}
		switch {
		case a.CustomerID == nil:
			if err := m.s.cfg.Move(ctx, m.tx, m.q, m.principal(), a.ID, &m.org); err != nil {
				return with(a.Name, err)
			}
		case *a.CustomerID != m.org.ID:
			return errAgain // somebody else got it a moment ago
		}
	}
	return nil
}

func (m *mover) principal() *auth.Principal { return &auth.Principal{UserID: m.by.User} }

// contracts gives them what they have there: at their price, and paid up to the day to which it is paid.
func (m *mover) contracts(ctx context.Context) error {
	paid := map[*Thing]billing.Contract{}
	for i, t := range m.c.from {
		paid[t] = m.c.contracts[i]
	}
	currency, ok := money.CurrencyOf(m.c.Currency)
	if !ok {
		return errAgain
	}
	about := map[int64]string{} // which domain a service is for
	for _, t := range m.c.Things {
		if t.What == "service" {
			about[t.Number] = t.Domain
		}
	}
	for _, t := range m.c.Things {
		if t.Word == Behind || t.there {
			continue
		}
		x, bills := paid[t]
		if !bills {
			// It costs nothing, or ends before the next bill.
			units := int64(0)
			if t.ends != nil {
				units, _ = unitsOf(max(0, t.Price), currency.Decimals)
			}
			price, err := money.New(units, currency.Code)
			if err != nil {
				return err
			}
			p, regular := periods[whmcs.MonthsOf(t.Cycle)]
			if !regular {
				p = period.Month
			}
			x = billing.Contract{Period: p, Price: price, TaxIncluded: true, From: p.Next(m.book.Day, m.book.Day.Day())}
			if t.What == "domain" {
				x.From = t.Next
			}
			if t.ends != nil {
				x.From, x.Until = t.ends.AddDate(0, 0, 1), t.ends
			}
		}
		p := m.products[t.becomes()]
		b := sales.Brought{
			Customer: m.org.ID, Product: p.ID, Price: x.Price, Period: x.Period, TaxIncluded: x.TaxIncluded, Since: t.Since, Next: x.From, Until: x.Until, Left: t.ends != nil, From: itsName,
		}
		switch {
		case t.What == "domain":
		case t.What == "item":
			b.Called = t.Name
		case t.Project != nil && p.Kind == "hosting":
			b.Project = t.Project
		case t.What == "addon" && about[t.Of] != "":
			b.Called = t.Name + " (" + about[t.Of] + ")"
		case t.Domain != "":
			b.Called = t.Name + " (" + t.Domain + ")"
		}
		id, err := m.s.cfg.Sales.Bring(ctx, m.tx, m.q, m.by, b, m.now)
		if err != nil {
			return with(cmp.Or(b.Called, t.Domain, t.Name), err)
		}
		m.subs[t.key()] = id
		if t.What != "domain" {
			continue
		}
		there, ok := m.registered[t.Domain]
		if !ok {
			return errAgain
		}
		if _, err := m.s.cfg.Domains.HandOver(ctx, m.tx, m.q, m.by, m.org.ID, id, there, m.now); err != nil {
			return with(t.Domain, err)
		}
	}
	return nil
}

// kindsOnBills are what things are called on a bill.
var kindsOnBills = map[string]string{"service": "Hosting", "addon": "Addon", "domain": "Domain", "item": "Item"}

func (t *Thing) key() thing { return thing{kindsOnBills[t.What], t.Number} }

// owes books what is open of each bill, and their credit. What is used of that comes last.
func (m *mover) owes(ctx context.Context) (err error) {
	currency, ok := money.CurrencyOf(m.c.Currency)
	if !ok {
		return errAgain
	}
	if m.owed, m.credit, err = billing.AccountOf(ctx, m.q, m.seller.ID, m.org.ID, currency.Code); err != nil {
		return err
	}
	in := func(a whmcs.Amount, what string) (money.Amount, error) {
		units, whole := unitsOf(a, currency.Decimals)
		if !whole {
			return money.Amount{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("%s is %s, which is no amount in %s", what, a, currency.Code))
		}
		return money.New(units, currency.Code)
	}
	for _, o := range m.book.Owing {
		if o.Open < 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "of bill "+o.Number+", more was paid than it is for, and it is not paid: correct it in "+itsName)
		}
		open, err := in(o.Open, "what is open of bill "+o.Number)
		if err != nil {
			return err
		}
		x := billing.Opened{Number: o.Number, IssuedOn: o.Date, DueOn: o.Due, Open: open}
		for _, l := range o.Lines {
			y := billing.OpenedLine{Text: strings.Join(strings.Fields(l.Text), " "), Weight: int64(l.Amount)}
			kind, n := l.About()
			if sub, ok := m.subs[thing{kind, n}]; ok {
				y.Subscription = &sub
				if until, ok := l.Until(m.book.Renewing); ok {
					from := l.Due
					y.From, y.To = &from, &until
				}
			}
			x.Lines = append(x.Lines, y)
		}
		id, err := m.s.cfg.Billing.Open(ctx, m.q, m.org.ID, x, m.by.User, m.now)
		if err != nil {
			return with("Bill "+o.Number, err)
		}
		m.bills[o.ID] = id
	}
	if m.c.Sum.Credit <= 0 {
		return nil
	}
	credit, err := in(m.c.Sum.Credit, "their credit")
	if err != nil {
		return err
	}
	return m.s.cfg.Billing.OpenCredit(ctx, m.q, m.seller.ID, m.org.ID, credit, m.by.User, m.now)
}

// stays has a project that the program there has suspended stay so: for the bill that is not paid, or if there is none, for the staff to
// look at.
func (m *mover) stays(ctx context.Context) error {
	for _, t := range m.c.Things {
		if t.Project == nil || t.Word == Behind || !m.was[*t.Project].Stopped {
			continue
		}
		was := m.was[*t.Project]
		bill, ok := m.lateFor(t)
		if was.Instead = suspend.Staff; ok {
			was.Instead = suspend.Unpaid
		}
		there, err := m.q.ListSuspensions(ctx, []uuid.UUID{was.Project})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(there, func(r db.ListSuspensionsRow) bool { return r.Suspension.Kind == string(was.Instead) }) {
			was.Instead = ""
		}
		switch {
		case ok:
			err = m.s.cfg.Billing.StoppedFor(ctx, m.tx, m.q, bill, was.Project, m.now)
		case was.Instead != "":
			_, err = m.s.cfg.Suspend(ctx, m.tx, m.q, was.Project, suspend.Staff, cmp.Or(was.Why, "It was suspended in "+itsName+"."), &m.by.User, m.now)
		}
		if err == nil {
			_, err = m.s.cfg.Suspend(ctx, m.tx, m.q, was.Project, suspend.Elsewhere, "", &m.by.User, m.now)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// lateFor is the first bill that is late for a service or its addons, or else the first of theirs that is late.
func (m *mover) lateFor(t *Thing) (uuid.UUID, bool) {
	of := map[thing]bool{t.key(): true}
	for _, x := range m.c.Things {
		if x.What == "addon" && x.Of == t.Number {
			of[x.key()] = true
		}
	}
	today, any := m.now.Truncate(24*time.Hour), uuid.Nil
	for _, o := range m.book.Owing {
		if !o.Due.Before(today) {
			continue
		}
		if slices.ContainsFunc(o.Lines, func(l whmcs.Line) bool { kind, n := l.About(); return of[thing{kind, n}] }) {
			return m.bills[o.ID], true
		}
		if any == uuid.Nil {
			any = m.bills[o.ID]
		}
	}
	return any, any != uuid.Nil
}

// compare works out what they owe, have and will be billed, from what is in the database now. It has to be what the try has said. Then
// their credit pays what is open.
func (m *mover) compare(ctx context.Context) error {
	code := m.c.Currency
	owed, credit, err := billing.AccountOf(ctx, m.q, m.seller.ID, m.org.ID, code)
	if err != nil {
		return err
	}
	year := money.Amount{}
	if len(m.subs) > 0 && len(m.c.contracts) > 0 {
		all, err := billing.YearOf(ctx, m.q, m.org.ID, slices.Collect(maps.Values(m.subs)), m.book.Day, m.book.Until(), m.now)
		if err != nil {
			return with("Their next bills", err)
		}
		for c := range all {
			if c != code {
				return connect.NewError(connect.CodeFailedPrecondition, "they would be billed in "+c+" here, and are in "+code+" there")
			}
		}
		year = all[code]
	}
	for _, x := range []struct {
		what      string
		is, was   money.Amount
		should    whmcs.Amount
		otherwise string
	}{
		{"they would owe", owed, m.owed, m.c.Sum.Owed, itsName + " says"},
		{"they would have a credit of", credit, m.credit, m.c.Sum.Credit, itsName + " says"},
		{"they would be billed", year, money.Amount{}, m.c.Here, "for the next year, the try has said"},
	} {
		if got := amountOf(x.is) - amountOf(x.was); got != x.should {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("%s %s %s, and %s %s", x.what, got, code, x.otherwise, x.should))
		}
	}
	if m.c.Sum.Credit <= 0 {
		return nil
	}
	return m.s.cfg.Billing.UseOpenCredit(ctx, m.q, m.seller.ID, m.org.ID, code, m.by.User, m.now)
}

// remember writes down what became of all of it, by the numbers that it has there.
func (m *mover) remember(ctx context.Context) error {
	id := m.row.Client
	if err := m.q.OldClientCame(ctx, db.OldClientCameParams{SellerID: m.seller.ID, Client: id, CustomerID: m.org.ID, Now: m.now, MadeCustomer: m.madeOrg, MadeBuyer: m.madeBuyer}); err != nil {
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "another client became "+m.org.Name+" already")
		}
		return err
	}
	for _, t := range m.c.Things {
		sub, ok := m.subs[t.key()]
		if !ok {
			continue
		}
		p := db.InsertOldMovedParams{SellerID: m.seller.ID, Client: id, Kind: t.What, Number: number(t.Number), Name: t.Domain, SubscriptionID: &sub}
		if t.Project != nil && t.Word != Behind {
			var err error
			if p.Was, err = json.Marshal(m.was[*t.Project]); err != nil {
				return err
			}
		}
		if err := m.q.InsertOldMoved(ctx, p); err != nil {
			return err
		}
	}
	for n, why := range m.silent {
		name := ""
		for _, d := range m.book.Domains {
			if d.ID == n {
				name = d.Name
			}
		}
		if err := m.q.InsertOldMoved(ctx, db.InsertOldMovedParams{SellerID: m.seller.ID, Client: id, Kind: "domain", Number: number(n), Name: name, Waits: why, TriedAt: &m.now}); err != nil {
			return err
		}
	}
	for n, bill := range m.bills {
		if err := m.q.InsertOldMoved(ctx, db.InsertOldMovedParams{SellerID: m.seller.ID, Client: id, Kind: "bill", Number: number(n), InvoiceID: &bill}); err != nil {
			return err
		}
	}
	return m.by.Record(ctx, m.q, audit.ActionOldClientCame, "customer", m.org.ID, m.now, map[string]string{
		"customer": m.org.Name, "number": number(id), "from": itsName, "owes": m.c.Sum.Owed.String() + " " + m.c.Currency, "credit": m.c.Sum.Credit.String() + " " + m.c.Currency, "year": m.c.Here.String() + " " + m.c.Currency,
	})
}
