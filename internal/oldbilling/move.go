// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

// The day on which a firm moves (ADR-0071): first the other program is stopped, then its last database is read, and then its clients come, each
// in a step of their own.

// The states of a client who was asked to come.
const (
	stateWaiting = "waiting"
	stateHere    = "here"
	stateNot     = "not"
	stateBack    = "back"
)

const (
	moversOnPage = 100
	// mostProblem is how long the text can be that says why somebody did not come.
	mostProblem = 1000
	// restAfter is how long RunMoving waits when the database does not answer.
	restAfter = time.Minute
)

var moverStates = map[string]oldbillingv1.OldMoverState{
	stateWaiting: oldbillingv1.OldMoverState_OLD_MOVER_STATE_WAITING, stateHere: oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE,
	stateNot: oldbillingv1.OldMoverState_OLD_MOVER_STATE_FAILED, stateBack: oldbillingv1.OldMoverState_OLD_MOVER_STATE_BACK,
}

// notLast is why clients cannot come from what was read; empty if they can. What the other program does after its database was sent
// would be lost.
func notLast(day db.OldMove, read db.OldBilling, b *whmcs.Book) string {
	switch {
	case day.StoppedAt == nil:
		return "say first that " + itsName + " writes no bills any more"
	case read.SentAt == nil || read.SentAt.Before(*day.StoppedAt):
		return "send the database once more: the one that was read is from before " + itsName + " was stopped"
	case b.Day.Before(day.StoppedAt.UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)): // its clock can be a day behind
		return "the database that was read is from " + inWords(b.Day) + ", and " + itsName + " was stopped later: send a new one"
	}
	return ""
}

// ReadOldMove implements the OldBillingService.
func (s *Service) ReadOldMove(ctx context.Context, _ *oldbillingv1.ReadOldMoveRequest) (*oldbillingv1.ReadOldMoveResponse, error) {
	out, err := s.readMove(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read how far a move is", err)
	}
	return out, nil
}

func (s *Service) readMove(ctx context.Context, q *db.Queries) (*oldbillingv1.ReadOldMoveResponse, error) {
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &oldbillingv1.ReadOldMoveResponse{}
	day, err := q.GetOldMove(ctx, seller.ID)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	if day.OldMove.StoppedAt != nil {
		out.StoppedAt, out.StoppedBy = timestamppb.New(*day.OldMove.StoppedAt), day.StoppedByName
	}
	brands, err := q.BrandOfSeller(ctx, seller.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range brands {
		out.Brands = append(out.Brands, &oldbillingv1.OldBrand{Id: b.ID.String(), Name: cmp.Or(b.Name, seller.TradeName, seller.LegalName), Host: b.Host})
	}
	counts, err := q.CountOldClients(ctx, seller.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range counts {
		switch n := count(int(c.Clients)); c.State {
		case stateWaiting:
			out.Waiting = n
		case stateHere:
			out.Here = n
		case stateNot:
			out.Failed = n
		case stateBack:
			out.Back = n
		}
	}
	if out.RenewalsOn, err = q.BillsAutomatically(ctx, seller.ID); err != nil {
		return nil, err
	}
	late, err := q.OldDomainsWaiting(ctx, db.OldDomainsWaitingParams{SellerID: &seller.ID, Before: s.now(), Most: moversOnPage})
	if err != nil {
		return nil, err
	}
	for _, r := range late {
		out.Late = append(out.Late, &oldbillingv1.OldLate{Number: big(r.Client), Domain: r.Name, CustomerId: r.CustomerID.String(), CustomerName: r.CustomerName, Text: r.Waits})
	}
	if out.Cards, err = cardsMessage(ctx, q, seller.ID); err != nil {
		return nil, err
	}
	if out.Letters, err = s.lettersMessage(ctx, q, seller.ID, day.OldMove.LetterNote); err != nil {
		return nil, err
	}
	need := func(kind oldbillingv1.OldNeedKind, problem string) {
		out.Needs = append(out.Needs, &oldbillingv1.OldNeed{Kind: kind, Done: problem == "", Text: problem})
	}
	need(oldbillingv1.OldNeedKind_OLD_NEED_KIND_SELLER, nameless(seller))
	v, err := s.look(ctx, q)
	var said *connect.Error
	if errors.As(err, &said) {
		need(oldbillingv1.OldNeedKind_OLD_NEED_KIND_READ, sentence(said.Message()))
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if v.row.SentAt != nil {
		out.SentAt = timestamppb.New(*v.row.SentAt)
	}
	for _, n := range v.unmet(day.OldMove) {
		need(n.kind, n.why)
	}
	ready, err := v.ready(ctx, q)
	if err != nil {
		return nil, err
	}
	kinds := v.kinds()
	out.Ready = count(len(ready))
	before := s.now().AddDate(0, 0, soonDays)
	for _, c := range v.result.Clients {
		if c.Word == Moved || c.Word == Behind {
			continue
		}
		if c.unready(kinds) != "" {
			out.Undecided++
		}
		for _, t := range c.Things {
			if end, ok := v.here.Accounts[t.Domain]; ok && t.What == "domain" && end.Before(before) {
				out.Soon = append(out.Soon, &oldbillingv1.OldSoon{Number: big(c.Number), Name: c.Name, Domain: t.Domain, EndsAt: timestamppb.New(end)})
			}
		}
	}
	slices.SortStableFunc(out.Soon, func(a, b *oldbillingv1.OldSoon) int { return a.GetEndsAt().AsTime().Compare(b.GetEndsAt().AsTime()) })
	out.AllSoon = count(len(out.Soon))
	out.Soon = out.Soon[:min(len(out.Soon), mostSoon)]
	return out, nil
}

// nameless is what a firm still needs for its bills.
func nameless(s db.Seller) string {
	if s.LegalName == "" || s.Country == "" || len(s.AddressLines) == 0 || s.City == "" {
		return "Say who sells, with an address, under Seller and taxes."
	}
	return ""
}

type unmet struct {
	kind oldbillingv1.OldNeedKind
	why  string // empty for one that is met
}

// unmet are the needs that are about the database that was read.
func (v *view) unmet(day db.OldMove) []unmet {
	read, known, products, stopped, last := "", "", "", "", ""
	if len(v.kept.Book.NoSums()) > 0 {
		read = "The database has not all that the sums need. Take all the tables that the command names."
	}
	if !v.kept.Findings.Known {
		known = "We do not understand how " + itsName + " reckons in this installation. Compare the sums yourself."
	}
	if v.result.Open["product"] > 0 {
		products = "Say what each product becomes here."
	}
	if day.StoppedAt == nil {
		stopped = "Say that " + itsName + " writes no bills any more."
	} else if why := notLast(day, v.row, v.kept.Book); why != "" {
		last = sentence(why)
	}
	if stopped != "" {
		last = "It comes after that."
	}
	return []unmet{
		{oldbillingv1.OldNeedKind_OLD_NEED_KIND_READ, read},
		{oldbillingv1.OldNeedKind_OLD_NEED_KIND_KNOWN, known},
		{oldbillingv1.OldNeedKind_OLD_NEED_KIND_PRODUCTS, products},
		{oldbillingv1.OldNeedKind_OLD_NEED_KIND_STOPPED, stopped},
		{oldbillingv1.OldNeedKind_OLD_NEED_KIND_LAST, last},
	}
}

func (v *view) kinds() map[string]*Kind {
	out := map[string]*Kind{}
	for _, k := range v.result.Products {
		out[k.Key] = k
	}
	return out
}

// sentence makes a whole one of what an error says.
func sentence(s string) string {
	if s = strings.TrimSuffix(strings.TrimSpace(s), "."); s == "" {
		return ""
	}
	first, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[n:] + "."
}

// SayOldStopped implements the OldBillingService.
func (s *Service) SayOldStopped(ctx context.Context, req *oldbillingv1.SayOldStoppedRequest) (*oldbillingv1.SayOldStoppedResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		day, err := q.LockOldMove(ctx, seller.ID)
		if err != nil {
			return err
		}
		if (day.StoppedAt != nil) == req.GetStopped() {
			return nil
		}
		p, now := db.SetOldStoppedParams{SellerID: seller.ID}, s.now()
		if req.GetStopped() {
			p.Now, p.By = &now, &by.User
		} else {
			here, err := q.OldClientsHere(ctx, seller.ID)
			if err != nil {
				return err
			}
			if len(here) > 0 {
				return connect.NewError(connect.CodeFailedPrecondition, itsName+" would bill clients who are here once more: take them back first")
			}
			if _, err := q.StopOldClients(ctx, seller.ID); err != nil {
				return err
			}
		}
		if err := q.SetOldStopped(ctx, p); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingStopped, "seller", seller.ID, now, map[string]string{"program": itsName, "stopped": map[bool]string{true: "yes", false: "no"}[req.GetStopped()]})
	})
	if err != nil {
		return nil, s.fail(ctx, "say that another program was stopped", err)
	}
	return &oldbillingv1.SayOldStoppedResponse{}, nil
}

// MoveOldClients implements the OldBillingService.
func (s *Service) MoveOldClients(ctx context.Context, req *oldbillingv1.MoveOldClientsRequest) (*oldbillingv1.MoveOldClientsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetAll() == (len(req.GetNumbers()) > 0) {
		return nil, form.Invalid("say who comes")
	}
	out := &oldbillingv1.MoveOldClientsResponse{}
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		day, err := q.LockOldMove(ctx, seller.ID)
		if err != nil {
			return err
		}
		v, err := s.look(ctx, q)
		if err != nil {
			return err
		}
		if why := nameless(seller); why != "" {
			return connect.NewError(connect.CodeFailedPrecondition, strings.ToLower(why[:1])+strings.TrimSuffix(why[1:], "."))
		}
		for _, n := range v.unmet(day) {
			// What a product becomes matters to those who have it: each of them says so.
			if n.why == "" || n.kind == oldbillingv1.OldNeedKind_OLD_NEED_KIND_PRODUCTS || n.kind == oldbillingv1.OldNeedKind_OLD_NEED_KIND_KNOWN && req.GetEvenSo() {
				continue
			}
			return connect.NewError(connect.CodeFailedPrecondition, strings.ToLower(n.why[:1])+strings.TrimSuffix(n.why[1:], "."))
		}
		brand, err := s.brand(ctx, q, seller.ID, req.GetBrandId())
		if err != nil {
			return err
		}
		kinds, now := v.kinds(), s.now()
		for _, c := range v.result.Clients {
			if !req.GetAll() && !slices.Contains(req.GetNumbers(), big(c.Number)) || req.GetAll() && (c.Word == Moved || c.Word == Behind) {
				continue
			}
			if why := c.unready(kinds); why != "" {
				if req.GetAll() {
					continue // the page says how many these are
				}
				return connect.NewError(connect.CodeFailedPrecondition, c.Name+" cannot come yet: "+why)
			}
			n, err := q.AskOldClient(ctx, db.AskOldClientParams{SellerID: seller.ID, Client: c.Number, Now: now, By: &by.User, BrandID: brand, Soon: v.firstEnd(c)})
			if err != nil {
				return err
			}
			out.Asked += count(int(n))
		}
		if out.Asked == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "nobody can come now: they are here, are on their way, or something has to be decided first")
		}
		details := map[string]string{"from": itsName, "clients": number(int64(out.GetAsked()))}
		if req.GetEvenSo() {
			details["even_so"] = "yes"
		}
		return by.Record(ctx, q, audit.ActionOldClientsAsked, "seller", seller.ID, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "have clients come", err)
	}
	s.WakeMoving()
	return out, nil
}

// firstEnd is when the first domain of a client ends; nil if they have none.
func (v *view) firstEnd(c *Client) *time.Time {
	var first *time.Time
	for _, t := range c.Things {
		if end, ok := v.here.Accounts[t.Domain]; ok && t.What == "domain" && t.Word != Behind && (first == nil || end.Before(*first)) {
			first = &end
		}
	}
	return first
}

// brand is the one that new customers get: one at which the firm sells.
func (s *Service) brand(ctx context.Context, q *db.Queries, seller uuid.UUID, asked string) (uuid.UUID, error) {
	all, err := q.BrandOfSeller(ctx, seller)
	if err != nil {
		return uuid.Nil, err
	}
	for _, b := range all {
		if asked == "" || b.ID.String() == asked {
			return b.ID, nil
		}
	}
	return uuid.Nil, connect.NewError(connect.CodeFailedPrecondition, "choose a brand at which this firm sells")
}

// StopMovingOldClients implements the OldBillingService.
func (s *Service) StopMovingOldClients(ctx context.Context, _ *oldbillingv1.StopMovingOldClientsRequest) (*oldbillingv1.StopMovingOldClientsResponse, error) {
	out := &oldbillingv1.StopMovingOldClientsResponse{}
	err := s.tx(ctx, func(q *db.Queries) error {
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		n, err := q.StopOldClients(ctx, seller.ID)
		out.Stopped = count(int(n))
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "stop a move", err)
	}
	return out, nil
}

// ListOldMovers implements the OldBillingService.
func (s *Service) ListOldMovers(ctx context.Context, req *oldbillingv1.ListOldMoversRequest) (*oldbillingv1.ListOldMoversResponse, error) {
	q := s.store.Queries()
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list who came", err)
	}
	state := ""
	for name, x := range moverStates {
		if x == req.GetState() {
			state = name
		}
	}
	rows, err := q.ListOldMovers(ctx, db.ListOldMoversParams{SellerID: seller.ID, State: state, After: int64(min(req.GetAfter(), 1<<62)), Most: moversOnPage + 1}) //nolint:gosec // cut off
	if err != nil {
		return nil, s.fail(ctx, "list who came", err)
	}
	names := map[int64]*whmcs.Client{}
	if kept, _, _, err := s.kept(ctx, q, seller.ID); err == nil {
		names = kept.Book.Clients
	} else if !errors.Is(err, errNone) {
		return nil, s.fail(ctx, "list who came", err)
	}
	out := &oldbillingv1.ListOldMoversResponse{}
	for i, r := range rows {
		if i == moversOnPage {
			out.Next = out.Movers[i-1].GetNumber()
			break
		}
		m := &oldbillingv1.OldMover{Number: big(r.OldClient.Client), State: moverStates[r.OldClient.State], Problem: r.OldClient.Problem, CustomerName: r.CustomerName, Card: cardStates[r.OldClient.Card]}
		if c := names[r.OldClient.Client]; c != nil {
			m.Name = c.Name()
		}
		if r.OldClient.CustomerID != nil {
			m.CustomerId = r.OldClient.CustomerID.String()
		}
		if r.OldClient.CameAt != nil {
			m.CameAt = timestamppb.New(*r.OldClient.CameAt)
		}
		withLetter(m, r)
		out.Movers = append(out.Movers, m)
	}
	return out, nil
}

// WakeMoving has RunMoving look at once.
func (s *Service) WakeMoving() {
	select {
	case s.wakeMoving <- struct{}{}:
	default:
	}
}

// RunMoving has those come who were asked to, one after the other, until ctx ends.
func (s *Service) RunMoving(ctx context.Context) {
	for {
		wait := lookEvery
		if err := errors.Join(s.MoveRound(ctx), s.DomainRound(ctx)); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "have clients of other billing programs come", "error", err)
			wait = restAfter
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wakeMoving:
		case <-time.After(wait):
		}
	}
}

// MoveRound has all come who wait.
func (s *Service) MoveRound(ctx context.Context) error {
	q := s.store.Queries()
	for {
		w, err := q.NextOldClient(ctx)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		err = s.carry(ctx, w.SellerID, w.Client)
		if ctx.Err() != nil {
			return ctx.Err() // nothing was changed, and they still wait
		}
		if err == nil || errors.Is(err, errNotWaiting) {
			continue
		}
		why := "Something went wrong, and nothing was changed. The control plane's log says what."
		var said *connect.Error
		if errors.As(err, &said) {
			why = sentence(said.Message())
		} else {
			s.log.ErrorContext(ctx, "have a client of another billing program come", "client", w.Client, "error", err)
		}
		if err := q.OldClientStays(ctx, db.OldClientStaysParams{SellerID: w.SellerID, Client: w.Client, Problem: shorter(why, mostProblem)}); err != nil {
			return err
		}
	}
}
