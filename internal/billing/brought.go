// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A card that a customer has saved with another billing program, at the same payment service (ADR-0071, decision 18).

// BroughtCard is a card as another program has it.
type BroughtCard struct {
	// Payer and Way are the payment service's names for the customer and for the card.
	Payer, Way string
	// Last4, Month and Year are what else it knows of the card, for one that has another name here; 0 for not known.
	Last4       string
	Month, Year int
}

// CameWay is what came of it.
type CameWay string

// The answers.
const (
	// WayKept says that the customer pays with it from now on.
	WayKept CameWay = "kept"
	// WayThere says that they keep a way to pay here already, which stays.
	WayThere CameWay = "there"
	// WayGone says that the payment service does not have it, or not any more.
	WayGone CameWay = "gone"
	// WayTaken says that another customer here is the same one for the payment service.
	WayTaken CameWay = "taken"
)

// among finds the card in what the service has of the customer: by its name, or if the service has copied it from another account, by what
// stands on it.
func (b BroughtCard) among(ways []pay.Way) (pay.Way, bool) {
	if i := slices.IndexFunc(ways, func(w pay.Way) bool { return w.ID == b.Way }); i >= 0 {
		return ways[i], true
	}
	i := slices.IndexFunc(ways, func(w pay.Way) bool {
		return b.Last4 != "" && w.Last4 == b.Last4 && w.Month == b.Month && w.Year == b.Year
	})
	if i < 0 {
		return pay.Way{}, false
	}
	return ways[i], true
}

// BringWay has a customer pay with a card that they have saved with another program, if the payment service says that it is there, and
// theirs. What was due before today is not taken from it. They do not hear of it from here.
func (s *Service) BringWay(ctx context.Context, seller, customer uuid.UUID, b BroughtCard, by form.Caller, from string) (uuid.UUID, CameWay, error) {
	r, err := gateway(ctx, s.store.Queries(), seller)
	if err != nil {
		return uuid.Nil, "", err
	}
	p := r.PaymentService
	service, err := s.service(p)
	if err != nil {
		return uuid.Nil, "", err
	}
	ways, err := service.WaysOf(ctx, b.Payer)
	switch {
	case errors.Is(err, pay.ErrGone):
		return uuid.Nil, WayGone, nil
	case errors.Is(err, pay.ErrKey):
		return uuid.Nil, "", errors.Join(connect.NewError(connect.CodeFailedPrecondition, "Stripe does not take its key any more. Connect it again, under Seller and taxes → Ways to pay"), s.asked(ctx, p, err))
	case errors.Is(err, pay.ErrRight):
		return uuid.Nil, "", errors.Join(connect.NewError(connect.CodeFailedPrecondition, "the key for Stripe may not read what customers pay with. Give it the rights that stand under Seller and taxes → Ways to pay"), s.asked(ctx, p, err))
	case err != nil:
		return uuid.Nil, "", err
	}
	way, ok := b.among(ways)
	now := s.now()
	if !ok || way.Year != 0 && (way.Year < now.Year() || way.Year == now.Year() && way.Month < int(now.Month())) {
		return uuid.Nil, WayGone, nil // it has run out, or was removed there
	}
	var id uuid.UUID
	came := WayKept
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if there, err := q.KeepsWay(ctx, customer); err != nil {
			return err
		} else if there {
			came = WayThere
			return nil
		}
		if err := q.LeavePayer(ctx, db.LeavePayerParams{ServiceID: p.ID, PayerID: b.Payer, CustomerID: customer}); err != nil {
			return err
		}
		n, err := q.TakePayer(ctx, db.TakePayerParams{ServiceID: p.ID, PayerID: b.Payer, CustomerID: customer})
		if err != nil {
			return err
		}
		if n == 0 {
			came = WayTaken
			return nil
		}
		at, set, err := sellerOf(ctx, q, org.ID, now)
		if err != nil {
			return err
		}
		if at.ID != seller {
			return errNoGateway // they buy from somebody else since
		}
		id, err = q.InsertWay(ctx, db.InsertWayParams{
			ServiceID: p.ID, CustomerID: org.ID, WayID: way.ID, Kind: cut(way.Kind, 40), Brand: cut(way.Brand, 40), Last4: cut(way.Last4, 10), EndsMonth: int32(way.Month), EndsYear: int32(way.Year), //nolint:gosec // of a date
			AgreedText: "They agreed to this with " + at.LegalName + " before they came here from " + from + ", which has the proof. The day is the one on which it came.", AgreedAt: now, AgreedOn: dayOf(set, at, now),
		})
		if err != nil {
			return err
		}
		w, err := q.WayByID(ctx, id)
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionWayKept, "customer", org.ID, now, map[string]string{"customer": org.Name, "way": wayName(w), "from": from})
	})
	if err != nil {
		return uuid.Nil, "", err
	}
	return id, came, nil
}

// LeaveWay takes a card away again that BringWay has brought, as if it had not been. The payment service keeps it: the other program goes on with
// it. The caller holds the customer.
func (s *Service) LeaveWay(ctx context.Context, q *db.Queries, customer, way uuid.UUID) error {
	return q.LeaveWay(ctx, db.LeaveWayParams{ID: way, CustomerID: customer})
}
