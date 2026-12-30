// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Word says what becomes of something, as in the moves of accounts (ADR-0060).
type Word string

// The words.
const (
	Comes   Word = "comes"
	Changed Word = "changed"
	Behind  Word = "behind" // it stays behind
	Decide  Word = "decide" // somebody has to decide it
	Moved   Word = "moved"  // it is here already, by a move
)

// Reason is why what comes in here is another sum than there.
type Reason string

// The reasons, in the order in which they are worked out.
const (
	// ReasonLeft is what has no counterpart here, or stays behind.
	ReasonLeft Reason = "left"
	// ReasonAgain is what WHMCS does not bill any more, and Innkeeper would.
	ReasonAgain Reason = "again"
	// ReasonYears is a domain that is billed for several years at a time there, and each year here.
	ReasonYears Reason = "years"
	// ReasonDays is a bill more or less within the year, because of the end of a month.
	ReasonDays Reason = "days"
	// ReasonTax is another tax, and ReasonAsked one in the USA, which only the payment service knows.
	ReasonTax   Reason = "tax"
	ReasonAsked Reason = "asked"
	// ReasonCents is how taxes are rounded.
	ReasonCents Reason = "cents"
)

var reasons = []Reason{ReasonLeft, ReasonAgain, ReasonYears, ReasonDays, ReasonTax, ReasonAsked, ReasonCents}

// Here is what is in Innkeeper already, as far as it matters.
type Here struct {
	Customers []Customer
	Projects  []Project
	Products  []Product
	Plans     []Plan
	// Reselling are the plans for resellers.
	Reselling []Plan
	// Packages are plans that were made of cPanel's packages, by their names in small letters.
	Packages map[string]uuid.UUID
	// Clients and Services are what the module for WHMCS made here: customers and projects, by the numbers
	// that they have there.
	Clients, Services map[string]uuid.UUID
	// Domains are those that customers have here, with whose they are. Accounts are those in an account at a
	// registrar that nobody here has, with the end of their year there.
	Domains  map[string]uuid.UUID
	Accounts map[string]time.Time
	// Endings are the endings of domains that are sold here, such as com, with their products.
	Endings map[string]uuid.UUID
	// Tax says how something would be taxed for a buyer.
	Tax func(tax.Buyer) func(byHand bool) tax.Decision
	// Lead is how many days before a period it is billed.
	Lead int
	// Moved are the clients who came already (ADR-0071), and Became the products that somebody's became, by the keys of a
	// Kind.
	Moved  map[int64]Came
	Became map[string]uuid.UUID
}

// Came is a client who is here.
type Came struct {
	// Customer is who they are; nil for one who is gone since.
	Customer *uuid.UUID
	At       time.Time
}

// Customer is somebody who is here already.
type Customer struct {
	ID   uuid.UUID
	Name string
	// Email is that of the first owner, in small letters, if they have shown that it is theirs. Said are those of all owners, which anybody
	// can write down who orders something.
	Email string
	Said  []string
	// Other says that they buy from another firm of the host.
	Other bool
	// Currency is the one in which they pay for what they have here; empty for nothing. Buyer is what their billing details
	// say; nil for none.
	Currency string
	Buyer    *tax.Buyer
	// Resells says that they are a reseller here.
	Resells bool
}

// Project is a project of a customer, or of nobody.
type Project struct {
	ID       uuid.UUID
	Name     string
	Customer *uuid.UUID
	Domains  []string
	Account  string // its name on the old server, if it came from one
	Sold     bool   // it belongs to something that its customer has here
}

// Product is something that the firm sells here.
type Product struct {
	ID   uuid.UUID
	Name string
	Kind string // hosting, extra, reselling, other or domain
	// Plan is that of hosting, or the one for resellers.
	Plan *uuid.UUID
}

// Plan is a plan for projects, or one for resellers.
type Plan struct {
	ID   uuid.UUID
	Name string
}

// Answers are what somebody has decided. They are kept from one try to the next.
type Answers struct {
	Products map[string]ProductAnswer `json:"products,omitempty"` // by the key of a Kind of thing
	Clients  map[string]ClientAnswer  `json:"clients,omitempty"`  // by the client's number
	Things   map[string]ThingAnswer   `json:"things,omitempty"`   // by what it is and its number, such as service:12
	// Everybody says that clients who have nothing come, too.
	Everybody bool `json:"everybody,omitempty"`
}

// ProductAnswer is what becomes of a product. Of the four, only one is set.
type ProductAnswer struct {
	Product  *uuid.UUID `json:"product,omitempty"`  // this one here
	Plan     *uuid.UUID `json:"plan,omitempty"`     // a new one, for hosting with this plan
	Reseller *uuid.UUID `json:"reseller,omitempty"` // a new one, for resellers with this plan
	Other    bool       `json:"other,omitempty"`    // a new one that is something else
	Behind   bool       `json:"behind,omitempty"`   // none: whoever has it does not have it here
}

// ClientAnswer is what becomes of a client: a customer who is here, a new one, or nobody.
type ClientAnswer struct {
	Customer *uuid.UUID `json:"customer,omitempty"`
	New      bool       `json:"new,omitempty"`
	Behind   bool       `json:"behind,omitempty"`
}

// ThingAnswer is what becomes of one thing that a client has. The project is for services: one that is here, or none.
type ThingAnswer struct {
	Project *uuid.UUID `json:"project,omitempty"`
	None    bool       `json:"none,omitempty"`
	Behind  bool       `json:"behind,omitempty"`
	// From is the first day that is billed, of something that WHMCS does not bill any more, as 2027-01-31. Unbilled
	// says that it costs nothing here either.
	From     string `json:"from,omitempty"`
	Unbilled bool   `json:"unbilled,omitempty"`
}

// Result is what would become of all of it.
type Result struct {
	Clients  []*Client
	Products []*Kind
	Totals   map[string]*Total // by currency
	// Open is how many things have to be decided, by what they are: product, client, service, domain, addon, item.
	Open map[string]int
	// Over is how many services, addons and domains have ended there, and come nowhere.
	Over int
}

// Total is the money of all clients with one currency.
type Total struct {
	Clients                   int // who come
	Bills                     int
	Owed, Held, Credit, There whmcs.Amount
	Here                      whmcs.Amount
	Agree                     int // of how many clients the two sums of the year are the same
	By                        map[Reason]*Difference
}

// Difference is how much one reason makes, and for how many clients.
type Difference struct {
	Amount  whmcs.Amount
	Clients int
}

// Kind is a product there, or an addon, or billable items: what is decided once for all who have it.
type Kind struct {
	Key          string
	Name         string
	What         string // product, addon or item
	Type         string // as WHMCS calls it, such as hostingaccount
	Module, Plan string
	Count        int // how many there are that go on
	Word         Word
	Text         string
	Answer       ProductAnswer
	Given        bool // somebody gave the answer
	hosting      bool
}

// Client is what becomes of a client.
type Client struct {
	Number   int64
	Name     string
	Email    string
	Status   string
	Currency string
	Word     Word
	Text     string
	Customer *uuid.UUID
	Things   []*Thing
	// Sum is what they owe, have and will be billed there. Here is what we would bill.
	Sum  whmcs.Sum
	Here whmcs.Amount
	By   map[Reason]whmcs.Amount
	// Open is how many things of theirs have to be decided, and themselves.
	Open     int
	Contacts int
	Users    int
	Tickets  int

	c       *whmcs.Client
	nothing bool // they have nothing, owe nothing, and have no credit
	// contracts are what they would pay for here, and from the things that these are for.
	contracts []billing.Contract
	from      []*Thing
}

// Thing is something that a client has.
type Thing struct {
	What    string // service, addon, domain or item
	Number  int64
	Of      int64 // the service of an addon
	Name    string
	Domain  string
	User    string
	Status  string
	Kind    string // the key of its Kind
	Word    Word
	Text    string
	Price   whmcs.Amount // what is billed, after the group's discount
	Cycle   string
	Next    time.Time // the first day that is not billed
	Since   time.Time // when they got it
	Project *uuid.UUID
	// sure says that the host has named the project, or the module for WHMCS.
	sure bool
	// Asks is which answer it needs: project or from; empty for none, or one that is about its Kind.
	Asks string

	renewal *whmcs.Renewal
	// besides says that it would make a reseller of somebody who is one by something else already. They go on paying for it.
	besides bool
	// there says that they have this domain here already.
	there bool
	// product is what a domain becomes: that of its ending.
	product uuid.UUID
	// ends is its last day, if somebody has cancelled it.
	ends  *time.Time
	again bool // WHMCS does not bill it, and Innkeeper would, from Next on
	years int  // for how many it is billed at a time there, if it is billed each year here
}

// yearly is what WHMCS would bill for a year of it.
func (t *Thing) yearly() whmcs.Renewal {
	r := *t.renewal
	if t.years > 1 {
		r.Months, r.Price, r.Discount = 12, t.Price, 0
	}
	return r
}

// periods are the periods that we have, by their months.
var periods = map[int]period.Period{1: period.Month, 3: period.Quarter, 6: period.HalfYear, 12: period.Year, 24: period.TwoYears, 36: period.ThreeYears}

// closed is the status of a client whom WHMCS bills for nothing any more.
const closed = "Closed"

// resellerAccount is the kind of a product with which somebody hosts for others.
const resellerAccount = "reselleraccount"

func number(n int64) string { return strconv.FormatInt(n, 10) }

// looker works a Result out.
type looker struct {
	b *whmcs.Book
	f *whmcs.Findings
	h Here
	a Answers

	kinds     map[string]*Kind
	customers map[uuid.UUID]*Customer
	projects  map[uuid.UUID]*Project
	products  map[uuid.UUID]*Product
	plans     map[uuid.UUID]*Plan
	byEmail   map[string][]*Customer
	byDomain  map[string][]*Project
	renewals  map[thing]*whmcs.Renewal
	taken     map[uuid.UUID]int64 // customers whom a client became
	out       *Result
}

type thing struct {
	kind string // as on a bill: Hosting, Addon, Domain or Item
	id   int64
}

// Look works out what would become of what is in the book. It reads and writes nothing.
func Look(b *whmcs.Book, f *whmcs.Findings, h Here, a Answers) (*Result, error) {
	l := &looker{
		b: b, f: f, h: h, a: a, kinds: map[string]*Kind{}, customers: map[uuid.UUID]*Customer{}, projects: map[uuid.UUID]*Project{}, products: map[uuid.UUID]*Product{}, plans: map[uuid.UUID]*Plan{},
		byEmail: map[string][]*Customer{}, byDomain: map[string][]*Project{}, renewals: map[thing]*whmcs.Renewal{}, taken: map[uuid.UUID]int64{}, out: &Result{Totals: map[string]*Total{}, Open: map[string]int{}},
	}
	for i := range h.Customers {
		c := &h.Customers[i]
		l.customers[c.ID] = c
		if c.Email != "" {
			l.byEmail[c.Email] = append(l.byEmail[c.Email], c)
		}
	}
	for i := range h.Projects {
		p := &h.Projects[i]
		l.projects[p.ID] = p
		for _, d := range p.Domains {
			l.byDomain[d] = append(l.byDomain[d], p)
		}
	}
	for i := range h.Products {
		l.products[h.Products[i].ID] = &h.Products[i]
	}
	for i := range h.Plans {
		l.plans[h.Plans[i].ID] = &h.Plans[i]
	}
	for n, x := range h.Moved {
		if x.Customer != nil {
			l.taken[*x.Customer] = n
		}
	}
	all := b.Renewals()
	for i := range all {
		l.renewals[thing{all[i].Kind, all[i].ID}] = &all[i]
	}
	l.clients()
	l.services()
	l.addons()
	l.domains()
	l.items()
	l.who()
	if err := l.money(); err != nil {
		return nil, err
	}
	for _, k := range l.kinds {
		if k.Word == Decide {
			l.out.Open["product"]++
		}
		l.out.Products = append(l.out.Products, k)
	}
	slices.SortFunc(l.out.Products, func(x, y *Kind) int {
		return cmp.Or(cmp.Compare(what(x.What), what(y.What)), cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.Key, y.Key))
	})
	return l.out, nil
}

func what(s string) int { return slices.Index([]string{"product", "addon", "item"}, s) }

func (l *looker) clients() {
	for _, c := range l.b.Clients {
		l.out.Clients = append(l.out.Clients, &Client{
			Number: c.ID, Name: c.Name(), Email: strings.ToLower(c.Email), Status: c.Status, Currency: l.b.CurrencyOf(c), By: map[Reason]whmcs.Amount{},
			Contacts: c.Contacts, Users: c.Users, Tickets: c.Tickets, Sum: whmcs.Sum{Client: c.ID, Currency: l.b.CurrencyOf(c)}, c: c,
		})
	}
	slices.SortFunc(l.out.Clients, func(x, y *Client) int { return cmp.Compare(x.Number, y.Number) })
	for _, s := range l.b.Sums(l.f) {
		if c := l.client(s.Client); c != nil {
			c.Sum = s
		}
	}
	for _, c := range l.out.Clients {
		if x, ok := l.h.Moved[c.Number]; ok {
			c.Word, c.Customer, c.Text = Moved, x.Customer, "They came on "+inWords(x.At)+"."
		}
	}
}

// comes finds a client of whom something is to be worked out; nil for one who is gone, closed, or here already. over says that what
// they have is over there.
func (l *looker) comes(id int64) (c *Client, over bool) {
	switch c = l.client(id); {
	case c == nil || c.Status == closed:
		return nil, true
	case c.Word == Moved:
		return nil, false
	}
	return c, false
}

func (l *looker) client(id int64) *Client {
	i, ok := slices.BinarySearchFunc(l.out.Clients, id, func(c *Client, id int64) int { return cmp.Compare(c.Number, id) })
	if !ok {
		return nil
	}
	return l.out.Clients[i]
}

// kind finds the Kind of something, and makes a proposal for one that is new.
func (l *looker) kind(key string, make func() *Kind) *Kind {
	k := l.kinds[key]
	if k == nil {
		k = make()
		k.Key = key
		l.kinds[key] = k
		l.propose(k)
	}
	k.Count++
	return k
}

// propose says what becomes of a product: what somebody has decided, if that is still possible, and otherwise what
// is likely.
func (l *looker) propose(k *Kind) {
	if a, ok := l.a.Products[k.Key]; ok && l.possible(k, a) {
		k.Answer, k.Given = a, true
	} else {
		k.Answer = l.likely(k)
	}
	k.Answer = l.became(k, k.Answer)
	switch a := k.Answer; {
	case a.Behind:
		k.Word, k.Text = Behind, "It stays behind, with whoever has it."
	case a.Product != nil:
		k.Word, k.Text = Comes, "It becomes "+l.products[*a.Product].Name+", which is here."
	case a.Plan != nil:
		k.Word, k.Text = Comes, "It becomes a new product with the plan "+l.plans[*a.Plan].Name+"."
	case a.Reseller != nil:
		k.Word, k.Text = Comes, "It becomes a new product with a plan for resellers."
	case a.Other:
		k.Word, k.Text = Comes, "It becomes a new product that is something else than hosting."
	default:
		k.Word, k.Text = Decide, "It is hosting. Which plan does it get here?"
		if k.Type == resellerAccount {
			k.Text = "It is for resellers. Which plan do they get here?"
		}
	}
}

// became says that what would be a new product is one that is there already: it was made for the first client who has it.
func (l *looker) became(k *Kind, a ProductAnswer) ProductAnswer {
	id, ok := l.h.Became[k.Key]
	if plan := cmp.Or(a.Plan, a.Reseller); ok && (plan != nil || a.Other) && l.possible(k, ProductAnswer{Product: &id}) {
		if has := l.products[id].Plan; plan == nil && has == nil || plan != nil && has != nil && *plan == *has {
			return ProductAnswer{Product: &id}
		}
	}
	return a
}

// fits says that a client's thing of this kind can become a product here of that one. What hosting has besides is another
// thing than an addon: nobody but a person can tell what is in it.
func (k *Kind) fits(kind string) bool {
	switch {
	case !k.hosting:
		return kind == "other"
	case k.Type == resellerAccount:
		return kind == "reselling"
	}
	return kind == "hosting"
}

func (l *looker) possible(k *Kind, a ProductAnswer) bool {
	switch {
	case a.Product != nil:
		p := l.products[*a.Product]
		return p != nil && k.fits(p.Kind)
	case a.Plan != nil:
		return k.hosting && l.plans[*a.Plan] != nil
	case a.Reseller != nil:
		return k.Type == resellerAccount && slices.ContainsFunc(l.h.Reselling, func(p Plan) bool { return p.ID == *a.Reseller })
	}
	return a.Other || a.Behind
}

// likely is a product with the same name, or a new one: with the plan that the module names, or the one that was made of
// cPanel's package.
func (l *looker) likely(k *Kind) ProductAnswer {
	if id, ok := l.h.Became[k.Key]; ok && l.possible(k, ProductAnswer{Product: &id}) {
		return ProductAnswer{Product: &id} // somebody who is here has it already
	}
	for i, p := range l.h.Products {
		if strings.EqualFold(p.Name, k.Name) && k.Name != "" && k.fits(p.Kind) {
			return ProductAnswer{Product: &l.h.Products[i].ID}
		}
	}
	if !k.hosting {
		return ProductAnswer{Other: true}
	}
	if k.Type == resellerAccount {
		return ProductAnswer{}
	}
	for i, p := range l.h.Plans {
		if k.Plan != "" && strings.EqualFold(p.Name, k.Plan) {
			return ProductAnswer{Plan: &l.h.Plans[i].ID}
		}
	}
	if id, ok := l.h.Packages[strings.ToLower(k.Plan)]; ok && k.Plan != "" && l.plans[id] != nil {
		return ProductAnswer{Plan: &id}
	}
	return ProductAnswer{}
}

// What a question is about, if the answer is for that thing alone.
const (
	asksProject = "project"
	asksFrom    = "from"
)

// answer is what somebody has decided for one thing.
func (l *looker) answer(what string, n int64) ThingAnswer { return l.a.Things[what+":"+number(n)] }

// goesOn says that something is not over there.
func goesOn(status string) bool {
	return status == "Active" || status == "Suspended" || status == "Pending"
}

func (l *looker) services() {
	for _, s := range l.b.Services {
		c, over := l.comes(s.Client)
		if !goesOn(s.Status) || over {
			l.out.Over++
			continue
		}
		if c == nil {
			continue
		}
		p := l.b.Products[s.Product]
		if p == nil {
			p = &whmcs.Product{Name: "product " + number(s.Product)}
		}
		k := l.kind(number(s.Product), func() *Kind {
			hosting := (p.Kind == "hostingaccount" || p.Kind == resellerAccount) && p.Module != ""
			return &Kind{What: "product", Name: p.Name, Type: p.Kind, Module: p.Module, Plan: p.Plan, hosting: hosting}
		})
		t := &Thing{What: "service", Number: s.ID, Name: p.Name, Domain: s.Domain, User: s.User, Status: s.Status, Kind: k.Key, Cycle: s.Cycle, Since: s.Since, renewal: l.renewals[thing{"Hosting", s.ID}]}
		c.Things = append(c.Things, t)
		l.price(t)
		a := l.answer("service", s.ID)
		gone := l.ending(t, s)
		switch {
		case a.Behind:
			t.Word, t.Text = Behind, "It stays behind."
		case s.Status == "Pending":
			t.Word, t.Text = Decide, "Nobody has accepted the order. Accept or refuse it in WHMCS."
		case k.Word == Behind:
			t.Word, t.Text = Behind, k.Name+" stays behind."
		case gone:
			t.Word, t.Text = Behind, "They have cancelled it, and it is over. End it in WHMCS."
		case l.stuck(t, a):
		case t.ends != nil:
			t.Word, t.Text = Comes, "It ends on "+inWords(*t.ends)+", as they have cancelled it."
		default:
			t.Word, t.Text = Comes, ""
			if s.Cycle == "Free Account" || s.Amount == 0 {
				t.Text = "It costs nothing, and gets no bill."
			}
		}
		if t.Word != Behind && k.hosting && s.Status != "Pending" {
			l.project(c, t, a)
		}
	}
}

// ending is about a service that somebody has cancelled: it ends before the next day for which it would be billed. It reports whether that is
// over.
func (l *looker) ending(t *Thing, s *whmcs.Service) bool {
	how := l.b.Ends[s.ID]
	if how == "" {
		return false
	}
	last := s.NextDue.AddDate(0, 0, -1)
	if strings.HasPrefix(strings.ToLower(how), "immediate") || s.NextDue.IsZero() || last.Before(l.b.Day) {
		return true
	}
	t.ends, t.Price, t.Next = &last, s.Amount, s.NextDue
	return false
}

// price is what a thing costs, and from when on.
func (l *looker) price(t *Thing) {
	if r := t.renewal; r != nil {
		t.Price, t.Next = r.Price, r.First
		if r.Discount != 0 {
			t.Price -= r.Discount
		}
	}
}

// stuck is for what WHMCS does not bill any more, although they have it.
func (l *looker) stuck(t *Thing, a ThingAnswer) bool {
	if t.renewal == nil || t.renewal.Stuck == "" {
		return false
	}
	if a.Unbilled {
		t.Word, t.Text, t.renewal = Comes, "It costs nothing here, as nobody pays for it there.", nil
		return true
	}
	if from, err := time.Parse(time.DateOnly, a.From); err == nil {
		t.again = true
		t.Word, t.Text, t.Next = Changed, "WHMCS does not bill it. Here it is billed from "+inWords(from)+" on.", from
		return true
	}
	t.Word, t.Asks, t.Text = Decide, asksFrom, "WHMCS does not bill it: "+t.renewal.Stuck+". From when on do they pay for it here?"
	return true
}

// project finds the project of a service: by the number that the module has for it, or by its name there and its domain.
func (l *looker) project(c *Client, t *Thing, a ThingAnswer) {
	var found []*Project
	switch id, made := l.h.Services[number(t.Number)]; {
	case a.None:
		t.Text = join(t.Text, "It has no project here.")
		return
	case a.Project != nil && l.projects[*a.Project] != nil:
		found, t.sure = []*Project{l.projects[*a.Project]}, true
	case made && l.projects[id] != nil:
		found, t.sure = []*Project{l.projects[id]}, true
	default:
		// Whoever orders writes any domain down. The name of the account is WHMCS's.
		for _, p := range l.byDomain[t.Domain] {
			if t.Domain != "" && t.User != "" && (p.Account == t.User || p.Name == t.User) {
				found = append(found, p)
			}
		}
	}
	switch {
	case len(found) == 1:
		t.Project = &found[0].ID
		if t.Word == Comes && t.Text == "" {
			t.Text = "It goes with the project " + found[0].Name + "."
		}
	case len(found) > 1:
		l.ask(t, "More than one project could be meant. Which one is it?")
	default:
		l.ask(t, "Its account is not here yet. Move it first, or say which project it is.")
	}
}

// ask puts the question of a project, unless another one comes first.
func (l *looker) ask(t *Thing, question string) {
	if t.Word != Decide {
		t.Word, t.Asks, t.Text = Decide, asksProject, question
	}
}

func join(a, b string) string { return strings.TrimSpace(a + " " + b) }

func (l *looker) addons() {
	services := map[int64]*Thing{}
	for _, c := range l.out.Clients {
		for _, t := range c.Things {
			services[t.Number] = t
		}
	}
	for _, x := range l.b.Addons {
		c, over := l.comes(x.Client)
		s := services[x.Service]
		if !goesOn(x.Status) || over || c != nil && s == nil { // that of a closed client is not there either
			l.out.Over++
			continue
		}
		if c == nil {
			continue
		}
		key := "addon:" + number(x.Catalogue)
		if x.Catalogue == 0 {
			key = "addon:" + x.Name
		}
		k := l.kind(key, func() *Kind { return &Kind{What: "addon", Name: x.Name} })
		t := &Thing{What: "addon", Number: x.ID, Of: x.Service, Name: x.Name, Status: x.Status, Kind: k.Key, Cycle: x.Cycle, Since: x.Since, renewal: l.renewals[thing{"Addon", x.ID}]}
		c.Things = append(c.Things, t)
		l.price(t)
		a, of := l.answer("addon", x.ID), l.answer("service", x.Service)
		if a.From == "" && !a.Unbilled {
			a.From, a.Unbilled = of.From, of.Unbilled // it goes with its service
		}
		switch {
		case a.Behind:
			t.Word, t.Text = Behind, "It stays behind."
		case k.Word == Behind:
			t.Word, t.Text = Behind, k.Name+" stays behind."
		case s.Word == Behind:
			t.Word, t.Text = Behind, "It stays behind with its service."
		case s.Status == "Pending":
			t.Word, t.Text = Decide, "Nobody has accepted the order for its service."
		case l.stuck(t, a):
		case s.ends != nil:
			t.ends, t.Price, t.Next = s.ends, x.Amount, x.NextDue
			t.Word, t.Text = Comes, "It ends with its service."
		default:
			t.Word = Comes
		}
	}
}

func (l *looker) domains() {
	for _, d := range l.b.Domains {
		c, over := l.comes(d.Client)
		if d.Status != "Active" && !strings.HasPrefix(d.Status, "Pending") && !strings.HasPrefix(d.Status, "Grace") && !strings.HasPrefix(d.Status, "Redemption") || over {
			l.out.Over++
			continue
		}
		if c == nil {
			continue
		}
		t := &Thing{What: "domain", Number: d.ID, Name: d.Name, Domain: d.Name, Status: d.Status, Cycle: cycleOfYears(d.Years), Since: d.Since, renewal: l.renewals[thing{"Domain", d.ID}]}
		c.Things = append(c.Things, t)
		l.price(t)
		l.perYear(c, t)
		_, ending, _ := strings.Cut(d.Name, ".")
		t.product = l.h.Endings[ending]
		whose, here := l.h.Domains[d.Name]
		end, known := l.h.Accounts[d.Name]
		switch {
		case l.answer("domain", d.ID).Behind:
			t.Word, t.Text = Behind, "It stays where it is, and they pay for it elsewhere."
		case here && l.is(c, whose):
			t.Word, t.Text, t.renewal, t.there = Comes, "They have it here already.", nil, true
		case here:
			t.Word, t.Text = Decide, "Another customer has it here."
		case d.Status != "Active":
			t.Word, t.Text = Decide, "It is not theirs yet, or not any more: WHMCS says "+d.Status+"."
		case !known:
			t.Word, t.Text = Decide, "It is in no account at a registrar that is connected here"+at(d.Registrar)+"."
		case l.h.Endings[ending] == uuid.Nil:
			t.Word, t.Text = Decide, "Nothing that ends with ."+ending+" is sold here. Give it a price first."
		case d.Leave:
			last := end.AddDate(0, 0, -1)
			t.ends, t.Price, t.Next = &last, d.Amount, end
			t.Word, t.Text = Changed, "It ends when its year is over, as they do not renew it."
		case t.renewal != nil && t.renewal.Stuck != "":
			t.Word, t.Text = Changed, "WHMCS does not bill it: "+t.renewal.Stuck+". Here it is billed again before its year is over."
			if t.Next, t.again = d.Expires, true; !end.IsZero() {
				t.Next = end
			}
			if t.Next.Before(l.b.Day) {
				t.again = false
				t.Word, t.Text = Decide, "WHMCS does not bill it, and its year seems to be over."
			}
		case !end.IsZero() && d.NextDue.After(end.AddDate(0, 0, near)):
			t.Word, t.Text = Decide, "They have paid until "+inWords(d.NextDue)+", and at the registrar it ends on "+inWords(end)+". Renew it there first."
		default:
			t.Word, t.Text = Comes, ""
			if t.renewal == nil {
				t.Text, t.Next = "It costs nothing, and gets no bill.", end
			} else if !end.IsZero() {
				// Its year is that of the registrar. What was billed there already is billed.
				t.Next = end.AddDate(max(0, t.renewal.First.Year()-d.NextDue.Year()), 0, 0)
			}
			if !end.IsZero() && !d.NextDue.IsZero() && d.NextDue.Before(end.AddDate(0, 0, -near)) {
				t.Word, t.Text = Changed, "They have paid until "+inWords(d.NextDue)+", and at the registrar it goes on until "+inWords(end)+". Here it is billed from then on."
			}
			if t.years > 1 {
				t.Word, t.Text = Changed, join(t.Text, "Here it is billed each year, for its part of the price.")
			}
		}
	}
}

// near is how many days the end of a domain's year at the registrar and the day to which it is paid can be apart. With more,
// it is another year.
const near = 60

func inWords(d time.Time) string { return d.Format("2 January 2006") }

// perYear has a domain billed each year that is billed for two or three of them at a time there: a registrar renews it for
// one year here.
func (l *looker) perYear(c *Client, t *Thing) {
	if t.renewal == nil || t.renewal.Months <= 12 {
		return
	}
	t.years, t.Cycle = t.renewal.Months/12, cycleOfYears(1)
	per := whmcs.Amount(1)
	if currency, ok := money.CurrencyOf(c.Currency); ok {
		for range 4 - currency.Decimals {
			per *= 10
		}
	}
	n := whmcs.Amount(t.years) * per
	t.Price = (t.Price + n/2) / n * per
}

func at(registrar string) string {
	if registrar == "" {
		return ""
	}
	return ": it is at " + registrar
}

func cycleOfYears(n int64) string {
	switch n {
	case 0, 1:
		return "Annually"
	case 2:
		return "Biennially"
	case 3:
		return "Triennially"
	}
	return "Every " + number(n) + " years"
}

func (l *looker) items() {
	for _, i := range l.b.Items {
		r := l.renewals[thing{"Item", i.ID}]
		c, _ := l.comes(i.Client)
		if r == nil || c == nil {
			continue // it was billed
		}
		k := l.kind("item", func() *Kind { return &Kind{What: "item", Name: "Billable items"} })
		t := &Thing{What: "item", Number: i.ID, Name: i.Text, Kind: k.Key, Cycle: cycleOf(*r), renewal: r}
		c.Things = append(c.Things, t)
		l.price(t)
		if k.Word == Behind || l.answer("item", i.ID).Behind {
			t.Word, t.Text = Behind, "It stays behind."
			continue
		}
		if r.Stuck != "" {
			t.Word, t.Text = Decide, "WHMCS does not bill it: "+r.Stuck+". Bill it there, or delete it."
			continue
		}
		t.Word = Comes
	}
}

func cycleOf(r whmcs.Renewal) string {
	switch {
	case r.Times == 1 || r.Months == 0 && r.Days == 0:
		return "One Time"
	case r.Days > 0:
		return fmt.Sprintf("Every %d days", r.Days)
	default:
		return fmt.Sprintf("Every %d months", r.Months)
	}
}

// is says that a customer is the one that a client becomes.
func (l *looker) is(c *Client, customer uuid.UUID) bool {
	id, _ := l.same(c)
	return id != nil && *id == customer
}

// same finds the customer that a client is already, and says how it is known.
func (l *looker) same(c *Client) (*uuid.UUID, string) {
	if a, ok := l.a.Clients[number(c.Number)]; ok {
		switch {
		case a.New || a.Behind:
			return nil, ""
		case a.Customer != nil && l.customers[*a.Customer] != nil:
			return a.Customer, "You have said so."
		}
	}
	if id, ok := l.h.Clients[number(c.Number)]; ok && l.customers[id] != nil {
		return &id, "The module for WHMCS made them."
	}
	if all := l.byEmail[c.Email]; c.Email != "" && len(all) == 1 {
		return &all[0].ID, "Their owner has the same email address."
	}
	return nil, ""
}

// who says what becomes of each client.
func (l *looker) who() {
	owners := map[uuid.UUID][]*Client{}
	for _, c := range l.out.Clients {
		if c.Word == Moved {
			continue
		}
		a := l.a.Clients[number(c.Number)]
		has := slices.ContainsFunc(c.Things, func(t *Thing) bool { return t.Word != Behind })
		id, how := l.same(c)
		c.nothing = !has && c.Sum.Owed == 0 && c.Sum.Held == 0 && c.Sum.Credit == 0
		switch {
		case a.Behind:
			c.Word, c.Text = Behind, "They stay behind."
		case c.nothing && !l.a.Everybody && !a.New && a.Customer == nil:
			c.Word, c.Text = Behind, "They have nothing, owe nothing, and have no credit."
		case id != nil && l.customers[*id].Other:
			c.Word, c.Text = Decide, l.customers[*id].Name+" buys from another firm of yours. Is this the same customer, or a new one?"
		case id != nil && l.taken[*id] != 0:
			c.Word, c.Text = Decide, fmt.Sprintf("Client %d became %s already. Say that this is a new customer, or another one.", l.taken[*id], l.customers[*id].Name)
		case id != nil && l.customers[*id].Currency != "" && l.customers[*id].Currency != c.Currency:
			c.Word, c.Text = Decide, fmt.Sprintf("%s pays in %s here, and in %s there. Say that this is a new customer, or another one.", l.customers[*id].Name, l.customers[*id].Currency, c.Currency)
		case id != nil:
			c.Word, c.Customer, c.Text = Comes, id, "They are "+l.customers[*id].Name+", who is here. "+how
			owners[*id] = append(owners[*id], c)
			if what := lacks(c.c); what != "" && l.customers[*id].Buyer == nil && l.pays(c) {
				c.Word, c.Text = Decide, l.customers[*id].Name+" has no billing details here, and none can be taken from WHMCS, as "+what+". Correct that there, or enter them here."
			}
		case !a.New && len(l.byEmail[c.Email]) > 1:
			c.Word, c.Text = Decide, "More than one customer has an owner with this email address. Which one is it?"
		default:
			c.Word, c.Text = Comes, "They become a new customer."
			if i := slices.IndexFunc(l.h.Customers, func(x Customer) bool { return c.Email != "" && slices.Contains(x.Said, c.Email) }); i >= 0 && !a.New {
				c.Text += " An owner of " + l.h.Customers[i].Name + " has given this email address, too. If they are the same, say so."
			}
			if _, err := mail.ParseAddress(c.Email); err != nil {
				c.Word, c.Text = Decide, "Their email address is none, and nobody could sign in. Correct it in WHMCS."
			} else if what := lacks(c.c); what != "" && l.pays(c) {
				c.Word, c.Text = Decide, "No bill can be written to them, as "+what+". Correct that in WHMCS."
			}
		}
		if _, ok := money.CurrencyOf(c.Currency); !ok && c.Word != Behind {
			c.Word, c.Text = Decide, "Their currency is not known here: "+c.Currency+"."
		}
		if c.Word == Behind {
			// What stays behind is no question any more.
			for _, t := range c.Things {
				t.Word, t.Asks = Behind, ""
			}
		}
	}
	for id, all := range owners {
		if len(all) < 2 {
			continue
		}
		for _, c := range all {
			c.Word, c.Text = Decide, fmt.Sprintf("%d clients would become %s. A customer has one currency and one address for bills: say who is a new one.", len(all), l.customers[id].Name)
		}
	}
	l.once()
	for _, c := range l.out.Clients {
		resells := c.Customer != nil && l.customers[*c.Customer] != nil && l.customers[*c.Customer].Resells
		for _, t := range c.Things {
			// Somebody is a reseller once here, with one plan.
			if k := l.kinds[t.Kind]; k != nil && k.hosting && k.Type == resellerAccount && t.Word != Behind {
				if t.besides = resells; resells && t.Word == Comes {
					t.Word, t.Text = Changed, "They are a reseller by something else already. They go on paying for this one, and it adds nothing to their plan."
				}
				resells = true
			}
			// A project cannot be a customer's and another one's, nor belong to two products.
			if t.Project != nil && t.Word != Decide {
				if p := l.projects[*t.Project]; p.Sold && t.Word != Behind {
					t.Word, t.Asks, t.Text = Decide, asksProject, "The project "+p.Name+" belongs to something that its customer has here already. Say which project it is, or none."
				} else if p.Customer != nil && (c.Customer == nil || *p.Customer != *c.Customer) {
					name := "somebody else"
					if x := l.customers[*p.Customer]; x != nil {
						name = x.Name
					}
					t.Word, t.Asks, t.Text = Decide, asksProject, "The project "+p.Name+" belongs to "+name+". Give it to this customer, or say that they are the same."
				}
			}
			if t.Word == Decide {
				c.Open++
				l.out.Open[t.What]++
			}
		}
		if c.Word == Decide {
			c.Open++
			l.out.Open["client"]++
		}
	}
}

// once has the host decide where two services would get the same project, or two clients the same domain. If only one of them has the project from
// the host or from the module, it is that one's.
func (l *looker) once() {
	type claim struct {
		c *Client
		t *Thing
	}
	projects, domains := map[uuid.UUID][]claim{}, map[string][]claim{}
	for _, c := range l.out.Clients {
		for _, t := range c.Things {
			switch {
			case t.Word == Behind || c.Word == Moved:
			case t.Project != nil:
				projects[*t.Project] = append(projects[*t.Project], claim{c, t})
			case t.What == "domain" && !t.there:
				domains[t.Domain] = append(domains[t.Domain], claim{c, t})
			}
		}
	}
	who := func(all []claim) string {
		var out []string
		for _, x := range all {
			if n := number(x.c.Number); !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		if len(out) == 1 {
			return "Client " + out[0] + " has it more than once"
		}
		return "Clients " + strings.Join(out[:len(out)-1], ", ") + " and " + out[len(out)-1] + " have it"
	}
	for id, all := range projects {
		sure := 0
		for _, x := range all {
			if x.t.sure {
				sure++
			}
		}
		for _, x := range all {
			if len(all) > 1 && (!x.t.sure || sure != 1) {
				x.t.Word, x.t.Asks, x.t.Text = Decide, asksProject, "The project "+l.projects[id].Name+" would go to more than one service. "+who(all)+" in WHMCS. Say whose it is, and which one the others have, or none."
			}
		}
	}
	for name, all := range domains {
		for _, x := range all {
			if len(all) > 1 {
				x.t.Word, x.t.Asks, x.t.Text = Decide, "", name+" is there more than once. "+who(all)+" in WHMCS. Say of the wrong one that it stays behind."
			}
		}
	}
}

// lacks is why no bill can be written to a client; empty if one can.
func lacks(c *whmcs.Client) string {
	switch {
	case c.Address1 == "" && c.Address2 == "":
		return "the street is missing"
	case c.City == "":
		return "the city is missing"
	case !country.MatchString(c.Country):
		return "the country is missing"
	}
	if _, err := details(c); err != nil {
		var said *connect.Error
		if errors.As(err, &said) {
			return "their details cannot be taken: " + said.Message()
		}
		return "their details cannot be taken"
	}
	return ""
}

// details are a client's billing details, as they are here.
func details(c *whmcs.Client) (db.Buyer, error) {
	b := sales.BroughtBuyer{
		Firm: c.Company != "" || c.TaxID != "", Name: c.Name(), Lines: []string{c.Address1, c.Address2}, Postcode: c.Postcode, City: c.City, Region: c.State, Country: c.Country, Email: c.Email,
		TaxNumber: c.TaxID, Exempt: c.Exempt, Copies: c.Copies,
	}
	// WHMCS calls a language by its English name. In others than these, people get the one of the firm.
	switch strings.ToLower(c.Language) {
	case "german":
		b.Language = "de"
	case "english":
		b.Language = "en"
	}
	return sales.BuyerOf(b)
}

var country = regexp.MustCompile(`^[A-Z]{2}$`)

// pays says that a client gets bills here.
func (l *looker) pays(c *Client) bool {
	return c.Sum.Owed != 0 || slices.ContainsFunc(c.Things, func(t *Thing) bool { return t.Word != Behind && t.renewal != nil && t.Price > 0 })
}

// buyer is what the tax office would know of a client. If WHMCS takes no tax from a firm with a number, we take its word for
// the number, until the tax office was asked.
func buyer(c *whmcs.Client) tax.Buyer {
	if b, err := details(c); err == nil {
		return sales.TaxBuyer(b)
	}
	return tax.Buyer{At: tax.Place{Country: c.Country, Region: c.State, Postcode: c.Postcode}, Firm: c.Company != "" || c.TaxID != "", Proven: c.Exempt && c.TaxID != ""}
}

// money works out what each client would be billed here, and why that is not what WHMCS would bill.
func (l *looker) money() error {
	of := map[thing]*Thing{} // what is billed here
	for _, c := range l.out.Clients {
		if c.Word == Behind || c.Word == Moved {
			continue
		}
		var err error
		if c.contracts, c.from, err = l.contracts(c); err != nil {
			return err
		}
		for _, t := range c.from {
			of[thing{t.renewal.Kind, t.renewal.ID}] = t
		}
		if err := l.reckon(c, c.contracts, c.from); err != nil {
			return err
		}
	}
	if l.f.Known {
		counted := l.b.YearOf(l.f.Way, func(r whmcs.Renewal) bool { return of[thing{r.Kind, r.ID}] != nil })
		yearly := l.b.YearWith(l.f.Way, func(r whmcs.Renewal) (whmcs.Renewal, bool) {
			t := of[thing{r.Kind, r.ID}]
			if t == nil {
				return r, false
			}
			return t.yearly(), true
		})
		for _, c := range l.out.Clients {
			if c.Word == Moved {
				continue
			}
			var there, parts whmcs.Amount
			for _, x := range counted[c.Number] {
				there += x.Gross
			}
			for _, x := range yearly[c.Number] {
				parts += x.Gross
			}
			// What is left out comes first, and then the days: until here, By has what our days would cost there.
			ours, had := c.By[ReasonDays]
			delete(c.By, ReasonDays)
			l.because(c, ReasonLeft, there-c.Sum.Year)
			l.because(c, ReasonYears, parts-there)
			if had {
				l.because(c, ReasonDays, ours-parts)
			}
		}
	}
	for _, c := range l.out.Clients {
		if c.Word == Moved || c.Word == Behind && c.Sum.Owed == 0 && c.Sum.Credit == 0 && c.Sum.Year == 0 && c.Sum.Held == 0 {
			continue
		}
		t := l.out.Totals[c.Currency]
		if t == nil {
			t = &Total{By: map[Reason]*Difference{}}
			l.out.Totals[c.Currency] = t
		}
		if c.Word != Behind {
			t.Clients++
		}
		t.Bills, t.Owed, t.Held, t.Credit, t.There, t.Here = t.Bills+c.Sum.Bills, t.Owed+c.Sum.Owed, t.Held+c.Sum.Held, t.Credit+c.Sum.Credit, t.There+c.Sum.Year, t.Here+c.Here
		if len(c.By) == 0 {
			t.Agree++
		}
		for why, amount := range c.By {
			if t.By[why] == nil {
				t.By[why] = &Difference{}
			}
			t.By[why].Amount += amount
			t.By[why].Clients++
		}
	}
	return nil
}

func (l *looker) because(c *Client, why Reason, amount whmcs.Amount) {
	if amount != 0 {
		c.By[why] = amount
	}
}

// contracts are what a client would have here and pays for.
func (l *looker) contracts(c *Client) ([]billing.Contract, []*Thing, error) {
	currency, ok := money.CurrencyOf(c.Currency)
	if !ok {
		return nil, nil, nil
	}
	var out []billing.Contract
	var from []*Thing
	for _, t := range c.Things {
		r := t.renewal
		if r == nil || t.Word == Behind || r.Stuck != "" && !t.again {
			continue
		}
		p, regular := periods[t.yearly().Months]
		if r.Months == 0 && r.Days == 0 || r.Times == 1 {
			p, regular = period.Once, true
		}
		units, whole := unitsOf(t.Price, currency.Decimals)
		if !regular || !whole || t.Price <= 0 || t.Next.IsZero() {
			why := "has no counterpart: Innkeeper bills by the month, the quarter, half a year, or up to three years"
			switch {
			case t.Price <= 0:
				why = "is an amount below zero"
			case regular && !whole:
				why = "is an amount that " + c.Currency + " does not have"
			}
			if t.Word != Decide {
				t.Word, t.Text = Decide, "Its price "+why+"."
				if !regular {
					t.Text = "Its cycle " + why + "."
				}
				c.Open++
				l.out.Open[t.What]++
			}
			continue
		}
		price, err := money.New(units, c.Currency)
		if err != nil {
			return nil, nil, err
		}
		x := billing.Contract{Period: p, Price: price, TaxIncluded: l.f.Way.Inclusive, From: t.Next}
		if r.Times > 1 {
			end := t.Next
			for range r.Times {
				end = p.Next(end, t.Next.Day())
			}
			end = end.AddDate(0, 0, -1)
			x.Until = &end
		}
		out, from = append(out, x), append(from, t)
	}
	return out, from, nil
}

// unitsOf turns an amount into the smallest units of a currency, if it has no smaller part.
func unitsOf(a whmcs.Amount, digits int) (int64, bool) {
	per := whmcs.Amount(1)
	for range 4 - digits {
		per *= 10
	}
	return int64(a / per), a%per == 0
}

func amountOf(m money.Amount) whmcs.Amount {
	c, _ := money.CurrencyOf(m.Currency())
	per := int64(1)
	for range 4 - c.Decimals {
		per *= 10
	}
	return whmcs.Amount(m.Units() * per)
}

// reckon has our own code write the bills of the year, and looks what WHMCS would take for the same things on the same days.
func (l *looker) reckon(c *Client, contracts []billing.Contract, from []*Thing) error {
	if len(contracts) == 0 {
		if l.f.Known {
			c.By[ReasonDays] = 0
		}
		return nil
	}
	who := buyer(c.c)
	if c.Customer != nil && l.customers[*c.Customer].Buyer != nil {
		who = *l.customers[*c.Customer].Buyer
	}
	decide := l.h.Tax(who)
	bills, err := billing.Foresee(contracts, decide, l.b.Day, l.b.Until(), l.h.Lead)
	if err != nil {
		return fmt.Errorf("the bills of client %d: %w", c.Number, err)
	}
	// What WHMCS would take: for all of it, and without what it does not bill any more.
	var theirs, still []whmcs.Due
	asked := false
	for _, b := range bills {
		c.Here += amountOf(b.Total.Gross)
		asked = asked || b.Total.PlusTax
		for i, n := range b.Of {
			x := whmcs.Due{Renewal: from[n].yearly(), On: b.Days[i]}
			if theirs = append(theirs, x); x.Stuck == "" {
				still = append(still, x)
			}
		}
	}
	if !l.f.Known {
		return nil
	}
	there, some := l.gross(theirs), l.gross(still)
	c.By[ReasonDays] = some // see money
	l.because(c, ReasonAgain, there-some)
	why := ReasonCents
	if asked {
		why = ReasonAsked
	} else if l.otherTax(c, from, decide) {
		why = ReasonTax
	}
	l.because(c, why, c.Here-there)
	return nil
}

// gross is what WHMCS would take from one client for all of that.
func (l *looker) gross(all []whmcs.Due) (out whmcs.Amount) {
	for _, bills := range l.b.Bills(l.f.Way, all) {
		for _, x := range bills {
			out += x.Gross
		}
	}
	return out
}

// otherTax says that WHMCS and Innkeeper do not take the same tax for something.
func (l *looker) otherTax(c *Client, from []*Thing, decide func(bool) tax.Decision) bool {
	one, two := l.b.TaxOf(c.c)
	d := decide(false)
	for _, t := range from {
		a, b := one, two
		if !t.renewal.Taxed {
			a, b = 0, 0
		}
		if b != 0 || a != int64(d.Rate)*10 {
			return true
		}
	}
	return false
}

// Sorted are the reasons that a map has, in their order.
func Sorted[T any](by map[Reason]T) []Reason {
	return slices.SortedFunc(maps.Keys(by), func(x, y Reason) int { return cmp.Compare(slices.Index(reasons, x), slices.Index(reasons, y)) })
}
