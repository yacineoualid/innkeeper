// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The cards of clients (ADR-0071, decision 18). WHMCS is asked for the names that Stripe has given a client and their card, and then the
// host's account at Stripe whether it has both. That comes after the step, for all who are here: so the key for WHMCS is needed for some
// minutes only, and a card that does not come keeps nobody.

// What came of a card, besides what billing.CameWay has.
const (
	cardNone      = "none"
	cardElsewhere = "elsewhere"
)

var cardStates = map[string]oldbillingv1.OldCard{
	string(billing.WayKept): oldbillingv1.OldCard_OLD_CARD_KEPT, string(billing.WayThere): oldbillingv1.OldCard_OLD_CARD_THERE, cardNone: oldbillingv1.OldCard_OLD_CARD_NONE,
	cardElsewhere: oldbillingv1.OldCard_OLD_CARD_ELSEWHERE, string(billing.WayGone): oldbillingv1.OldCard_OLD_CARD_GONE, string(billing.WayTaken): oldbillingv1.OldCard_OLD_CARD_TAKEN,
}

// stripeThere is WHMCS's name for its module for cards at Stripe.
const stripeThere = "stripe"

func aboutCards(seller uuid.UUID) []byte { return []byte("old-cards:" + seller.String()) }

// AskOldCards implements the OldBillingService.
func (s *Service) AskOldCards(ctx context.Context, req *oldbillingv1.AskOldCardsRequest) (*oldbillingv1.AskOldCardsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	at, plain, err := door(req.GetUrl(), req.GetIdentifier(), req.GetSecret())
	if err != nil {
		return nil, s.fail(ctx, "ask another billing program for cards", err)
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
		if _, err := q.LockOldMove(ctx, seller.ID); err != nil {
			return err
		}
		here, err := q.OldClientsHere(ctx, seller.ID)
		if err != nil {
			return err
		}
		if len(here) == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "nobody is here yet whose card could come along")
		}
		if _, err := q.GetPaymentService(ctx, seller.ID); store.IsNotFound(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "connect Stripe first, under Seller and taxes → Ways to pay: with the account that "+itsName+" uses")
		} else if err != nil {
			return err
		}
		sealed, err := s.cfg.Keyring.Seal(plain, aboutCards(seller.ID))
		if err != nil {
			return err
		}
		if err := q.BeginToAskOldCards(ctx, db.BeginToAskOldCardsParams{SellerID: seller.ID, Url: at, Inside: req.GetInside(), KeySealed: sealed, AskedBy: &by.User, Now: &now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldCardsAsked, "seller", seller.ID, now, map[string]string{"url": at})
	})
	if err != nil {
		return nil, s.fail(ctx, "ask another billing program for cards", err)
	}
	s.WakeAsking()
	return &oldbillingv1.AskOldCardsResponse{}, nil
}

// StopAskingOldCards implements the OldBillingService.
func (s *Service) StopAskingOldCards(ctx context.Context, _ *oldbillingv1.StopAskingOldCardsRequest) (*oldbillingv1.StopAskingOldCardsResponse, error) {
	err := s.tx(ctx, func(q *db.Queries) error {
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		w, err := q.LockOldCards(ctx, seller.ID)
		if store.IsNotFound(err) || err == nil && w.AskingSince == nil {
			return nil
		}
		if err != nil {
			return err
		}
		now := s.now()
		return q.EndOldCards(ctx, db.EndOldCardsParams{SellerID: seller.ID, Now: &now, Problem: "Somebody stopped it."})
	})
	if err != nil {
		return nil, s.fail(ctx, "stop asking another billing program for cards", err)
	}
	return &oldbillingv1.StopAskingOldCardsResponse{}, nil
}

// CardRound asks for the cards of all for whom nobody has asked yet, one firm after the other.
func (s *Service) CardRound(ctx context.Context) error {
	waiting, err := s.store.Queries().OldCardsToAsk(ctx)
	if err != nil {
		return err
	}
	for _, id := range waiting {
		if err := s.askCards(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// card is what came of one.
type card struct {
	state string
	way   *uuid.UUID
}

func (s *Service) askCards(ctx context.Context, seller uuid.UUID) error {
	q := s.store.Queries()
	w, err := q.GetOldCards(ctx, seller)
	if store.IsNotFound(err) || err == nil && w.AskingSince == nil {
		return nil // somebody stopped it meanwhile
	}
	if err != nil {
		return err
	}
	if w.AskedBy == nil {
		return s.endCards(ctx, w, "Whoever has asked for this is gone. Ask again.")
	}
	var k key
	plain, err := s.cfg.Keyring.Open(w.KeySealed, aboutCards(seller))
	if err == nil {
		err = json.Unmarshal(plain, &k)
	}
	if err != nil {
		s.log.ErrorContext(ctx, "open the key of another billing program", "seller", seller, "error", err)
		return s.endCards(ctx, w, "Its key cannot be read any more. Enter it again.")
	}
	rows, err := q.OldClientsWithoutCard(ctx, seller)
	if err != nil {
		return err
	}
	who := map[int64]uuid.UUID{}
	rest := make([]int64, len(rows))
	for i, r := range rows {
		who[r.Client], rest[i] = r.CustomerID, r.Client
	}
	client, done := s.caller(w.Inside)
	defer done()
	at := whmcs.Door{URL: w.Url, Identifier: k.Identifier, Secret: k.Secret, HTTP: client}
	one := func(ctx context.Context, id int64) (card, error) {
		return s.cardOf(ctx, at, seller, id, who[id], form.Caller{User: *w.AskedBy})
	}
	// The first one alone, as in askAll.
	first := min(len(rest), 1)
	for _, some := range slices.Concat(slices.Collect(slices.Chunk(rest[:first], 1)), slices.Collect(slices.Chunk(rest[first:], batch))) {
		if goes, err := s.goesOn(ctx, w); err != nil || !goes {
			return err
		}
		said, why := askSome(ctx, s.cfg.Pause, some, one)
		// What came is written down, whatever else happens: they pay with it already.
		for id, c := range said {
			if err := q.SetOldCard(context.WithoutCancel(ctx), db.SetOldCardParams{SellerID: seller, Client: id, CustomerID: who[id], Card: c.state, WayID: c.way}); err != nil {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err() // it goes on when the control plane starts again
		}
		if why != nil {
			return s.endCards(ctx, w, trouble(why))
		}
	}
	return s.endCards(ctx, w, "")
}

// cardOf asks for the card of one client, and takes it along.
func (s *Service) cardOf(ctx context.Context, at whmcs.Door, seller uuid.UUID, client int64, customer uuid.UUID, by form.Caller) (card, error) {
	all, _, err := at.PayMethods(ctx, client)
	if err != nil {
		return card{}, err
	}
	out := card{state: cardNone}
	for _, m := range all {
		if !m.Card || m.Gateway != stripeThere || m.Customer == "" {
			if out.state == cardNone {
				out.state = cardElsewhere
			}
			continue
		}
		way, came, err := s.cfg.Billing.BringWay(ctx, seller, customer, billing.BroughtCard{Payer: m.Customer, Way: m.Method, Last4: m.Last4, Month: m.Month, Year: m.Year}, by, itsName)
		if err != nil {
			return card{}, err
		}
		switch out.state = string(came); came {
		case billing.WayKept:
			return card{string(came), &way}, nil
		case billing.WayThere:
			return out, nil
		case billing.WayGone, billing.WayTaken: // they can have another one
		}
	}
	return out, nil
}

// goesOn reports whether it is still this round that asks.
func (s *Service) goesOn(ctx context.Context, w db.OldCard) (bool, error) {
	now, err := s.store.Queries().GetOldCards(ctx, w.SellerID)
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil && now.AskingSince != nil && now.AskingSince.Equal(*w.AskingSince), err
}

func (s *Service) endCards(ctx context.Context, w db.OldCard, problem string) error {
	return s.tx(ctx, func(q *db.Queries) error {
		is, err := q.LockOldCards(ctx, w.SellerID)
		if store.IsNotFound(err) || err == nil && (is.AskingSince == nil || !is.AskingSince.Equal(*w.AskingSince)) {
			return nil
		}
		if err != nil {
			return err
		}
		now := s.now()
		return q.EndOldCards(ctx, db.EndOldCardsParams{SellerID: w.SellerID, Now: &now, Problem: problem})
	})
}

// cardsMessage is how far it is.
func cardsMessage(ctx context.Context, q *db.Queries, seller uuid.UUID) (*oldbillingv1.OldCards, error) {
	out := &oldbillingv1.OldCards{}
	w, err := q.GetOldCards(ctx, seller)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	out.Url, out.Inside, out.Asking, out.Problem = w.Url, w.Inside, w.AskingSince != nil, w.Problem
	if w.AskedAt != nil {
		out.AskedAt = timestamppb.New(w.AskedAt.Truncate(time.Second))
	}
	rows, err := q.CountOldCards(ctx, seller)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		n := count(int(r.Clients))
		out.Clients += n
		switch cardStates[r.Card] {
		case oldbillingv1.OldCard_OLD_CARD_UNSPECIFIED:
			out.Unasked = n
		case oldbillingv1.OldCard_OLD_CARD_KEPT:
			out.Kept = n
		case oldbillingv1.OldCard_OLD_CARD_THERE:
			out.There = n
		case oldbillingv1.OldCard_OLD_CARD_NONE:
			out.None = n
		case oldbillingv1.OldCard_OLD_CARD_ELSEWHERE:
			out.Elsewhere = n
		case oldbillingv1.OldCard_OLD_CARD_GONE:
			out.Gone = n
		case oldbillingv1.OldCard_OLD_CARD_TAKEN:
			out.Taken = n
		}
	}
	return out, nil
}
