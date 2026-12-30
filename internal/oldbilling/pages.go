// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	clientsOnPage = 50
	oddsOnPage    = 500
	longestSearch = 100
	mostMeant     = 20
)

var (
	words    = map[Word]oldbillingv1.OldWord{Comes: oldbillingv1.OldWord_OLD_WORD_COMES, Changed: oldbillingv1.OldWord_OLD_WORD_CHANGED, Behind: oldbillingv1.OldWord_OLD_WORD_BEHIND, Decide: oldbillingv1.OldWord_OLD_WORD_DECIDE, Moved: oldbillingv1.OldWord_OLD_WORD_MOVED}
	becauses = map[Reason]oldbillingv1.OldReason{
		ReasonLeft: oldbillingv1.OldReason_OLD_REASON_LEFT, ReasonAgain: oldbillingv1.OldReason_OLD_REASON_AGAIN, ReasonDays: oldbillingv1.OldReason_OLD_REASON_DAYS, ReasonTax: oldbillingv1.OldReason_OLD_REASON_TAX,
		ReasonAsked: oldbillingv1.OldReason_OLD_REASON_ASKED, ReasonCents: oldbillingv1.OldReason_OLD_REASON_CENTS, ReasonYears: oldbillingv1.OldReason_OLD_REASON_YEARS,
	}
	productKinds = map[string]oldbillingv1.OldProductKind{"product": oldbillingv1.OldProductKind_OLD_PRODUCT_KIND_PRODUCT, "addon": oldbillingv1.OldProductKind_OLD_PRODUCT_KIND_ADDON, "item": oldbillingv1.OldProductKind_OLD_PRODUCT_KIND_ITEMS}
	choiceKinds  = map[string]oldbillingv1.OldChoiceKind{
		"other": oldbillingv1.OldChoiceKind_OLD_CHOICE_KIND_PRODUCT, "hosting": oldbillingv1.OldChoiceKind_OLD_CHOICE_KIND_HOSTING, "reselling": oldbillingv1.OldChoiceKind_OLD_CHOICE_KIND_RESELLING,
	}
	thingKinds = map[string]oldbillingv1.OldThingKind{
		"service": oldbillingv1.OldThingKind_OLD_THING_KIND_SERVICE, "addon": oldbillingv1.OldThingKind_OLD_THING_KIND_ADDON, "domain": oldbillingv1.OldThingKind_OLD_THING_KIND_DOMAIN, "item": oldbillingv1.OldThingKind_OLD_THING_KIND_ITEM,
	}
	questions = map[string]oldbillingv1.OldQuestion{asksProject: oldbillingv1.OldQuestion_OLD_QUESTION_PROJECT, asksFrom: oldbillingv1.OldQuestion_OLD_QUESTION_FROM}
)

// view is all that a page needs.
type view struct {
	seller  db.Seller
	kept    *Kept
	answers Answers
	row     db.OldBilling
	here    Here
	result  *Result
}

// look reads what was kept, and works out what would become of it now.
func (s *Service) look(ctx context.Context, q *db.Queries) (*view, error) {
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, err
	}
	v := &view{seller: seller}
	if v.kept, v.answers, v.row, err = s.kept(ctx, q, seller.ID); err != nil {
		return nil, err
	}
	if v.here, err = here(ctx, q, seller, v.kept.Book, s.now()); err != nil {
		return nil, err
	}
	v.result, err = Look(v.kept.Book, v.kept.Findings, v.here, v.answers)
	return v, err
}

// ReadOldBilling implements the OldBillingService.
func (s *Service) ReadOldBilling(ctx context.Context, _ *oldbillingv1.ReadOldBillingRequest) (*oldbillingv1.ReadOldBillingResponse, error) {
	q := s.store.Queries()
	out := &oldbillingv1.ReadOldBillingResponse{MostBytes: mostBytes, Tables: whmcs.Tables()}
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read a database of another program", err)
	}
	if out.From, err = from(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a database of another program", err)
	}
	row, err := q.GetOldBilling(ctx, seller.ID)
	if store.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "read a database of another program", err)
	}
	out.Problem, out.Reading = row.Problem, row.ReadingSince != nil
	if row.FileName != "" && !out.Reading {
		have, err := s.have(seller.ID)
		if err != nil {
			return nil, s.fail(ctx, "read a database of another program", err)
		}
		out.Upload = &oldbillingv1.OldUpload{Name: row.FileName, Size: uint64(row.FileSize), Have: have} //nolint:gosec // never negative
	}
	if row.Book == nil {
		return out, nil
	}
	v, err := s.look(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "work out what becomes of another program's clients", err)
	}
	if out.Book, err = v.book(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a database of another program", err)
	}
	return out, nil
}

func count(n int) uint32 { return uint32(max(n, 0)) } //nolint:gosec // never so many

func big(n int64) uint64 { return uint64(max(n, 0)) } //nolint:gosec // never negative

func test(t whmcs.Test) *oldbillingv1.OldTest {
	return &oldbillingv1.OldTest{Good: count(t.Good), All: count(t.All)}
}

// trust says how far the sums can be believed.
func (v *view) trust() *oldbillingv1.OldTrust {
	b, f := v.kept.Book, v.kept.Findings
	out := &oldbillingv1.OldTrust{
		SumsNeedThem: len(b.NoSums()) > 0, Bills: test(f.Bills), Paid: test(f.Paid), Credit: test(f.Credit), Again: test(f.Again), Days: test(f.Days), Last: test(f.Last), Known: f.Known,
		TaxesIncluded: f.Way.Inclusive, TaxOnTax: f.Way.Compound, RoundedPerLine: f.Way.PerLine, GoesOnUnpaid: f.Way.Continuous, Against: f.Way.Against, LoneLines: count(f.LoneLines), LonePayments: count(f.LonePayments),
	}
	for _, m := range b.Missing {
		out.Missing = append(out.Missing, m.String())
	}
	for _, w := range slices.Sorted(maps.Keys(b.Unknown)) {
		out.Unknown = append(out.Unknown, &oldbillingv1.OldUnknown{Word: w, Times: count(b.Unknown[w])})
	}
	return out
}

func (v *view) book(ctx context.Context, q *db.Queries) (*oldbillingv1.OldBook, error) {
	b, r := v.kept.Book, v.result
	out := &oldbillingv1.OldBook{
		ReadAt: timestamppb.New(*v.row.ReadAt), KeptUntil: timestamppb.New(v.row.UsedAt.Add(keptFor)), Version: b.Version, Day: timestamppb.New(b.Day), Guessed: b.Guessed, Trust: v.trust(),
		Clients: count(len(r.Clients)), Everybody: v.answers.Everybody, Over: count(r.Over), Others: map[string]uint32{},
		Open: &oldbillingv1.OldOpen{Products: count(r.Open["product"]), Clients: count(r.Open["client"]), Services: count(r.Open["service"]), Addons: count(r.Open["addon"]), Domains: count(r.Open["domain"]), Items: count(r.Open["item"])},
	}
	if v.row.ReadBy != nil {
		u, err := q.GetUser(ctx, *v.row.ReadBy)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
		out.ReadBy = u.Name
	}
	o, err := readOwn(ctx, q, v.seller.ID, v.kept)
	if err != nil {
		return nil, err
	}
	out.Words = o.message(v.kept)
	for name, n := range b.Rows {
		out.Others[name] = count(n)
	}
	for _, x := range b.Renewing {
		if x.Stuck != "" {
			out.Unbilled++
		}
	}
	for _, c := range r.Clients {
		if c.Word != Behind && c.Word != Moved {
			out.Coming++
		}
		if c.nothing {
			out.WithNothing++
		}
	}
	for _, currency := range slices.Sorted(maps.Keys(r.Totals)) {
		out.Totals = append(out.Totals, v.total(currency, r.Totals[currency]))
	}
	for _, k := range r.Products {
		out.Products = append(out.Products, &oldbillingv1.OldProduct{
			Key: k.Key, Name: k.Name, Kind: productKinds[k.What], Module: k.Module, Package: k.Plan, Count: count(k.Count), Word: words[k.Word], Text: k.Text, Answer: productAnswer(k.Answer), Decided: k.Given,
			Hosting: k.hosting, ForResellers: k.Type == "reselleraccount",
		})
	}
	for _, p := range v.here.Products {
		if kind, ok := choiceKinds[p.Kind]; ok {
			out.Here = append(out.Here, &oldbillingv1.OldChoice{Id: p.ID.String(), Name: p.Name, Kind: kind})
		}
	}
	for _, p := range v.here.Plans {
		out.Here = append(out.Here, &oldbillingv1.OldChoice{Id: p.ID.String(), Name: p.Name, Kind: oldbillingv1.OldChoiceKind_OLD_CHOICE_KIND_PLAN})
	}
	for _, p := range v.here.Reselling {
		out.Here = append(out.Here, &oldbillingv1.OldChoice{Id: p.ID.String(), Name: p.Name, Kind: oldbillingv1.OldChoiceKind_OLD_CHOICE_KIND_RESELLER_PLAN})
	}
	return out, nil
}

func (v *view) total(currency string, t *Total) *oldbillingv1.OldTotal {
	out := &oldbillingv1.OldTotal{Currency: currency, Clients: count(t.Clients), Bills: count(t.Bills), Owed: t.Owed.String(), Held: t.Held.String(), Credit: t.Credit.String()}
	if v.kept.Findings.Known {
		out.YearThere, out.YearHere, out.Agree = t.There.String(), t.Here.String(), count(t.Agree)
		for _, why := range Sorted(t.By) {
			out.Differences = append(out.Differences, &oldbillingv1.OldDifference{Reason: becauses[why], Amount: t.By[why].Amount.String(), Clients: count(t.By[why].Clients)})
		}
	}
	return out
}

func productAnswer(a ProductAnswer) *oldbillingv1.OldProductAnswer {
	switch {
	case a.Product != nil:
		return &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ProductId{ProductId: a.Product.String()}}
	case a.Plan != nil:
		return &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_PlanId{PlanId: a.Plan.String()}}
	case a.Reseller != nil:
		return &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ResellerPlanId{ResellerPlanId: a.Reseller.String()}}
	case a.Other:
		return &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_Other{Other: true}}
	case a.Behind:
		return &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_Behind{Behind: true}}
	}
	return nil
}

func (v *view) client(c *Client) *oldbillingv1.OldClient {
	out := &oldbillingv1.OldClient{
		Number: big(c.Number), Name: c.Name, Email: c.Email, Status: c.Status, Currency: c.Currency, Word: words[c.Word], Text: c.Text, Owed: c.Sum.Owed.String(), Credit: c.Sum.Credit.String(), Open: count(c.Open),
	}
	if c.Customer != nil {
		out.CustomerId = c.Customer.String()
		for _, x := range v.here.Customers {
			if x.ID == *c.Customer {
				out.CustomerName = x.Name
			}
		}
	}
	if v.kept.Findings.Known {
		out.YearThere, out.YearHere = c.Sum.Year.String(), c.Here.String()
		for _, why := range Sorted(c.By) {
			out.Differences = append(out.Differences, &oldbillingv1.OldDifference{Reason: becauses[why], Amount: c.By[why].String(), Clients: 1})
		}
	}
	return out
}

// fits says that a client is what somebody searches.
func (c *Client) fits(search string) bool {
	if search == "" {
		return true
	}
	if number(c.Number) == search || strings.Contains(strings.ToLower(c.Name), search) || strings.Contains(c.Email, search) {
		return true
	}
	return slices.ContainsFunc(c.Things, func(t *Thing) bool { return strings.Contains(t.Domain, search) || t.User != "" && t.User == search })
}

// ListOldClients implements the OldBillingService.
func (s *Service) ListOldClients(ctx context.Context, req *oldbillingv1.ListOldClientsRequest) (*oldbillingv1.ListOldClientsResponse, error) {
	search := strings.ToLower(strings.TrimSpace(req.GetSearch()))
	if len(search) > longestSearch {
		return nil, form.Invalid("search for something shorter")
	}
	q := s.store.Queries()
	v, err := s.look(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list another program's clients", err)
	}
	var ready map[int64]bool
	if req.GetShown() == oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_READY {
		if ready, err = v.ready(ctx, q); err != nil {
			return nil, s.fail(ctx, "list another program's clients", err)
		}
	}
	out := &oldbillingv1.ListOldClientsResponse{}
	for _, c := range v.result.Clients {
		switch req.GetShown() {
		case oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_TO_DECIDE:
			if c.Open == 0 {
				continue
			}
		case oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_DIFFERENT:
			if len(c.By) == 0 || !v.kept.Findings.Known {
				continue
			}
		case oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_BEHIND:
			if c.Word != Behind {
				continue
			}
		case oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_READY:
			if !ready[c.Number] {
				continue
			}
		case oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_UNSPECIFIED:
		}
		if req.GetReason() != oldbillingv1.OldReason_OLD_REASON_UNSPECIFIED && !slices.ContainsFunc(Sorted(c.By), func(r Reason) bool { return becauses[r] == req.GetReason() }) || !c.fits(search) {
			continue
		}
		out.All++
		if big(c.Number) <= req.GetAfter() {
			continue
		}
		if len(out.Clients) == clientsOnPage {
			out.Next = out.Clients[clientsOnPage-1].GetNumber()
			continue
		}
		out.Clients = append(out.Clients, v.client(c))
	}
	return out, nil
}

// ready are the numbers of those who can come now, and have not been asked to yet.
func (v *view) ready(ctx context.Context, q *db.Queries) (map[int64]bool, error) {
	coming, err := q.OldClientsOnTheWay(ctx, v.row.SellerID)
	if err != nil {
		return nil, err
	}
	out, kinds := map[int64]bool{}, v.kinds()
	for _, c := range v.result.Clients {
		if c.unready(kinds) == "" && !slices.Contains(coming, c.Number) {
			out[c.Number] = true
		}
	}
	return out, nil
}

var errNoClient = connect.NewError(connect.CodeNotFound, "this database has no such client")

func (v *view) find(n uint64) (*Client, error) {
	for _, c := range v.result.Clients {
		if big(c.Number) == n && n != 0 {
			return c, nil
		}
	}
	return nil, errNoClient
}

// ReadOldClient implements the OldBillingService.
func (s *Service) ReadOldClient(ctx context.Context, req *oldbillingv1.ReadOldClientRequest) (*oldbillingv1.ReadOldClientResponse, error) {
	v, err := s.look(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read a client of another program", err)
	}
	c, err := v.find(req.GetNumber())
	if err != nil {
		return nil, err
	}
	out := &oldbillingv1.ReadOldClientResponse{Client: v.client(c), Users: count(c.Users), Contacts: count(c.Contacts), Tickets: count(c.Tickets)}
	names := map[uuid.UUID]string{}
	for _, p := range v.here.Projects {
		names[p.ID] = p.Name
	}
	for _, t := range c.Things {
		m := &oldbillingv1.OldThing{
			Kind: thingKinds[t.What], Number: big(t.Number), Of: big(t.Of), Name: t.Name, Domain: t.Domain, UserName: t.User, Status: t.Status, Word: words[t.Word], Text: t.Text, Cycle: t.Cycle, Question: questions[t.Asks],
			Answer: thingAnswer(v.answers.Things[t.What+":"+number(t.Number)]),
		}
		if t.renewal != nil {
			m.Price = t.Price.String()
			if !t.Next.IsZero() {
				m.Next = timestamppb.New(t.Next)
			}
		}
		if t.Project != nil {
			m.ProjectId, m.ProjectName = t.Project.String(), names[*t.Project]
		}
		if t.Asks == asksProject {
			m.Projects = v.meant(c, t)
		}
		out.Things = append(out.Things, m)
	}
	out.Customers = v.like(c)
	return out, nil
}

// meant are projects that could belong to a service of a client: those with its domain or its name first, then those of the customer who they
// are here, and then those of nobody. What was sold here already is not among them.
func (v *view) meant(c *Client, t *Thing) []*oldbillingv1.OldMeant {
	type found struct {
		p    Project
		rank int
	}
	var all []found
	for _, p := range v.here.Projects {
		switch {
		case p.Sold:
		case t.Domain != "" && slices.Contains(p.Domains, t.Domain):
			all = append(all, found{p, 0})
		case t.User != "" && (p.Name == t.User || p.Account == t.User):
			all = append(all, found{p, 1})
		case p.Customer != nil && c.Customer != nil && *p.Customer == *c.Customer:
			all = append(all, found{p, 2})
		case p.Customer == nil:
			all = append(all, found{p, 3})
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]*oldbillingv1.OldMeant, 0, min(len(all), mostMeant))
	for _, f := range all[:min(len(all), mostMeant)] {
		out = append(out, &oldbillingv1.OldMeant{Id: f.p.ID.String(), Name: f.p.Name})
	}
	return out
}

// like are customers whom a client could be.
func (v *view) like(c *Client) []*oldbillingv1.OldMeant {
	name := strings.ToLower(c.Name)
	var out []*oldbillingv1.OldMeant
	for _, x := range v.here.Customers {
		if len(out) == mostMeant {
			break
		}
		there := strings.ToLower(x.Name)
		if c.Email != "" && slices.Contains(x.Emails, c.Email) || name != "" && (strings.Contains(there, name) || strings.Contains(name, there)) || c.Customer != nil && *c.Customer == x.ID {
			out = append(out, &oldbillingv1.OldMeant{Id: x.ID.String(), Name: x.Name})
		}
	}
	return out
}

func thingAnswer(a ThingAnswer) *oldbillingv1.OldThingAnswer {
	if a == (ThingAnswer{}) {
		return nil
	}
	out := &oldbillingv1.OldThingAnswer{NoProject: a.None, Behind: a.Behind, Unbilled: a.Unbilled}
	if a.Project != nil {
		out.ProjectId = a.Project.String()
	}
	if from, err := time.Parse(time.DateOnly, a.From); err == nil {
		out.From = timestamppb.New(from)
	}
	return out
}

// ListOldOdds implements the OldBillingService.
func (s *Service) ListOldOdds(ctx context.Context, req *oldbillingv1.ListOldOddsRequest) (*oldbillingv1.ListOldOddsResponse, error) {
	q := s.store.Queries()
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list what does not add up", err)
	}
	k, _, _, err := s.kept(ctx, q, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "list what does not add up", err)
	}
	f := k.Findings
	out := &oldbillingv1.ListOldOddsResponse{}
	add := func(o whmcs.Odd) {
		if out.All++; len(out.Odds) == oddsOnPage {
			return
		}
		m := &oldbillingv1.OldOdd{Client: big(o.Client), Invoice: big(o.Invoice), Service: big(o.Service), Addon: big(o.Addon), Domain: big(o.Domain), Item: big(o.Item), Text: o.What}
		if c := k.Book.Clients[o.Client]; c != nil {
			m.ClientName = c.Name()
		}
		if o.Is != 0 || o.Should != 0 {
			m.Is, m.Should = o.Is.String(), o.Should.String()
		}
		out.Odds = append(out.Odds, m)
	}
	if req.GetKind() == oldbillingv1.OldOddKind_OLD_ODD_KIND_UNBILLED {
		for _, r := range k.Book.Renewing {
			if r.Stuck == "" {
				continue
			}
			o := whmcs.Odd{Client: r.Client, What: r.Name + ": " + r.Stuck}
			switch r.Kind {
			case "Hosting":
				o.Service = r.ID
			case "Addon":
				o.Addon = r.ID
			case "Domain":
				o.Domain = r.ID
			case "Item":
				o.Item = r.ID
			}
			add(o)
		}
		return out, nil
	}
	if req.GetKind() == oldbillingv1.OldOddKind_OLD_ODD_KIND_SAID {
		o, err := readOwn(ctx, q, seller.ID, k)
		if err != nil {
			return nil, s.fail(ctx, "list what another program says itself", err)
		}
		if o != nil {
			for _, x := range o.odd {
				add(x)
			}
		}
		return out, nil
	}
	t, ok := map[oldbillingv1.OldOddKind]whmcs.Test{
		oldbillingv1.OldOddKind_OLD_ODD_KIND_BILLS: f.Bills, oldbillingv1.OldOddKind_OLD_ODD_KIND_PAID: f.Paid, oldbillingv1.OldOddKind_OLD_ODD_KIND_CREDIT: f.Credit,
		oldbillingv1.OldOddKind_OLD_ODD_KIND_AGAIN: f.Again, oldbillingv1.OldOddKind_OLD_ODD_KIND_DAYS: f.Days, oldbillingv1.OldOddKind_OLD_ODD_KIND_LAST: f.Last,
	}[req.GetKind()]
	if !ok {
		return nil, form.Invalid("say what you want to see")
	}
	for _, o := range t.Odd {
		add(o)
	}
	out.All = count(t.All - t.Good) // it does not keep all of them
	return out, nil
}

// decide changes the answers of a firm.
func (s *Service) decide(ctx context.Context, doing string, change func(v *view, a *Answers) (map[string]string, error)) error {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		if _, err := q.LockOldBilling(ctx, seller.ID); err != nil && !store.IsNotFound(err) {
			return err
		}
		v, err := s.look(ctx, q)
		if err != nil {
			return err
		}
		if v.answers.Products == nil {
			v.answers.Products = map[string]ProductAnswer{}
		}
		if v.answers.Clients == nil {
			v.answers.Clients = map[string]ClientAnswer{}
		}
		if v.answers.Things == nil {
			v.answers.Things = map[string]ThingAnswer{}
		}
		details, err := change(v, &v.answers)
		if err != nil {
			return err
		}
		if len(v.answers.Products)+len(v.answers.Clients)+len(v.answers.Things) > mostAnswers {
			return form.Invalid("that is more than can be decided")
		}
		b, err := json.Marshal(v.answers)
		if err != nil {
			return err
		}
		if err := q.SaveOldAnswers(ctx, db.SaveOldAnswersParams{SellerID: seller.ID, Answers: b, Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingDecided, "seller", seller.ID, now, details)
	})
	if err != nil {
		return s.fail(ctx, doing, err)
	}
	return nil
}

// DecideOldProduct implements the OldBillingService.
func (s *Service) DecideOldProduct(ctx context.Context, req *oldbillingv1.DecideOldProductRequest) (*oldbillingv1.DecideOldProductResponse, error) {
	return &oldbillingv1.DecideOldProductResponse{}, s.decide(ctx, "decide what a product becomes", func(v *view, a *Answers) (map[string]string, error) {
		i := slices.IndexFunc(v.result.Products, func(k *Kind) bool { return k.Key == req.GetKey() })
		if i < 0 {
			return nil, connect.NewError(connect.CodeNotFound, "this database has no such product")
		}
		k := v.result.Products[i]
		var x ProductAnswer
		var pick string
		switch y := req.GetAnswer().GetAnswer().(type) {
		case nil:
			delete(a.Products, k.Key)
			return map[string]string{"product": k.Name, "becomes": "as proposed"}, nil
		case *oldbillingv1.OldProductAnswer_ProductId:
			pick = y.ProductId
			for _, p := range v.here.Products {
				if p.ID.String() == pick && k.fits(p.Kind) {
					x.Product = &p.ID
				}
			}
		case *oldbillingv1.OldProductAnswer_PlanId:
			pick = y.PlanId
			for _, p := range v.here.Plans {
				if p.ID.String() == pick && k.hosting {
					x.Plan = &p.ID
				}
			}
		case *oldbillingv1.OldProductAnswer_ResellerPlanId:
			pick = y.ResellerPlanId
			for _, p := range v.here.Reselling {
				if p.ID.String() == pick && k.Type == "reselleraccount" {
					x.Reseller = &p.ID
				}
			}
		case *oldbillingv1.OldProductAnswer_Other:
			x.Other = y.Other
		case *oldbillingv1.OldProductAnswer_Behind:
			x.Behind = y.Behind
		}
		if x == (ProductAnswer{}) {
			return nil, form.Invalid("%s cannot become that: choose something else", k.Name)
		}
		a.Products[k.Key] = x
		b, err := json.Marshal(x)
		return map[string]string{"product": k.Name, "becomes": string(b)}, err
	})
}

// DecideOldClient implements the OldBillingService.
func (s *Service) DecideOldClient(ctx context.Context, req *oldbillingv1.DecideOldClientRequest) (*oldbillingv1.DecideOldClientResponse, error) {
	return &oldbillingv1.DecideOldClientResponse{}, s.decide(ctx, "decide who a client becomes", func(v *view, a *Answers) (map[string]string, error) {
		c, err := v.find(req.GetNumber())
		if err != nil {
			return nil, err
		}
		key, details := number(c.Number), map[string]string{"client": number(c.Number)}
		var x ClientAnswer
		switch y := req.GetAnswer().(type) {
		case nil:
			delete(a.Clients, key)
			details["becomes"] = "as proposed"
			return details, nil
		case *oldbillingv1.DecideOldClientRequest_CustomerId:
			for _, p := range v.here.Customers {
				if p.ID.String() == y.CustomerId && !p.Other {
					x.Customer = &p.ID
					details["becomes"] = p.Name
				}
			}
			if x.Customer == nil {
				return nil, connect.NewError(connect.CodeNotFound, "this firm has no such customer")
			}
		case *oldbillingv1.DecideOldClientRequest_New:
			x.New = y.New
			details["becomes"] = "a new customer"
		case *oldbillingv1.DecideOldClientRequest_Behind:
			x.Behind = y.Behind
			details["becomes"] = "nobody"
		}
		if x == (ClientAnswer{}) {
			return nil, form.Invalid("say who this client becomes")
		}
		a.Clients[key] = x
		return details, nil
	})
}

// DecideOldThing implements the OldBillingService.
func (s *Service) DecideOldThing(ctx context.Context, req *oldbillingv1.DecideOldThingRequest) (*oldbillingv1.DecideOldThingResponse, error) {
	return &oldbillingv1.DecideOldThingResponse{}, s.decide(ctx, "decide what becomes of something", func(v *view, a *Answers) (map[string]string, error) {
		var t *Thing
		for _, c := range v.result.Clients {
			for _, y := range c.Things {
				if thingKinds[y.What] == req.GetKind() && big(y.Number) == req.GetNumber() {
					t = y
				}
			}
		}
		if t == nil {
			return nil, connect.NewError(connect.CodeNotFound, "this database has nothing like that")
		}
		key, y := t.What+":"+number(t.Number), req.GetAnswer()
		details := map[string]string{"what": key}
		x := ThingAnswer{Behind: y.GetBehind()}
		if t.What == "service" {
			x.None = y.GetNoProject()
			if y.GetProjectId() != "" {
				i := slices.IndexFunc(v.here.Projects, func(p Project) bool { return p.ID.String() == y.GetProjectId() })
				if i < 0 {
					return nil, connect.NewError(connect.CodeNotFound, "there is no such project")
				}
				x.Project = &v.here.Projects[i].ID
				details["project"] = v.here.Projects[i].Name
			}
		}
		if t.What == "service" || t.What == "addon" {
			x.Unbilled = y.GetUnbilled()
			if y.GetFrom() != nil {
				from, day := y.GetFrom().AsTime(), v.kept.Book.Day
				if from.Before(day) || from.After(day.AddDate(3, 0, 0)) {
					return nil, form.Invalid("choose a day after that of the dump, and within three years")
				}
				x.From = from.Format(time.DateOnly)
			}
		}
		if x.None && x.Project != nil || x.Unbilled && x.From != "" {
			return nil, form.Invalid("only one of these can be")
		}
		if x == (ThingAnswer{}) {
			if y != nil && (y.GetProjectId() != "" || y.GetNoProject() || y.GetFrom() != nil || y.GetUnbilled()) {
				return nil, form.Invalid("that cannot be said of it")
			}
			delete(a.Things, key)
			details["decided"] = "nothing"
			return details, nil
		}
		a.Things[key] = x
		b, err := json.Marshal(x)
		details["decided"] = string(b)
		return details, err
	})
}

// SetOldClientsWanted implements the OldBillingService.
func (s *Service) SetOldClientsWanted(ctx context.Context, req *oldbillingv1.SetOldClientsWantedRequest) (*oldbillingv1.SetOldClientsWantedResponse, error) {
	return &oldbillingv1.SetOldClientsWantedResponse{}, s.decide(ctx, "decide which clients come", func(_ *view, a *Answers) (map[string]string, error) {
		a.Everybody = req.GetEverybody()
		return map[string]string{"everybody": strconv.FormatBool(a.Everybody)}, nil
	})
}

// SaveOldClients implements the OldBillingService.
func (s *Service) SaveOldClients(ctx context.Context, _ *oldbillingv1.SaveOldClientsRequest) (*oldbillingv1.SaveOldClientsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	now := s.now()
	err = s.tx(ctx, func(q *db.Queries) error {
		out.Reset()
		v, err := s.look(ctx, q)
		if err != nil {
			return err
		}
		if err := v.csv(&out); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingSaved, "seller", v.seller.ID, now, map[string]string{"clients": strconv.Itoa(len(v.result.Clients))})
	})
	if err != nil {
		return nil, s.fail(ctx, "save another program's clients", err)
	}
	return &oldbillingv1.SaveOldClientsResponse{FileName: "clients-" + now.Format(time.DateOnly) + ".csv", Csv: out.Bytes()}, nil
}

// cell is a text that no spreadsheet takes for a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (v *view) csv(out *bytes.Buffer) error {
	w := csv.NewWriter(out)
	rows := [][]string{{"client", "name", "email", "becomes", "why", "to decide", "currency", "owed", "credit", "12 months there", "12 months here", "difference", "because of"}}
	for _, c := range v.result.Clients {
		there, here, differ, because := "", "", "", ""
		if v.kept.Findings.Known {
			there, here, differ = c.Sum.Year.String(), c.Here.String(), (c.Here - c.Sum.Year).String()
			for _, why := range Sorted(c.By) {
				because += " " + string(why)
			}
		}
		rows = append(rows, []string{number(c.Number), cell(c.Name), cell(c.Email), string(c.Word), cell(c.Text), strconv.Itoa(c.Open), c.Currency, c.Sum.Owed.String(), c.Sum.Credit.String(), there, here, differ, strings.TrimSpace(because)})
	}
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	return w.Error()
}
