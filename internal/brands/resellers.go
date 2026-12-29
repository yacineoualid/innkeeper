// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/internal/imitated"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A reseller can have a brand (ADR-0068, decisions 17 and 18): all their customers know the panel by it.
// What could harm others is checked more strictly than for the staff, whoever enters it: an address has
// to lead here before it is taken, as the customers go there at once; the relay of the installation sends
// only from the domain of that address; and any other relay is on the internet.

// relayPorts are those of relays, so that nobody tries out what else listens somewhere.
var relayPorts = []uint32{25, 465, 587, 2465, 2525, 2587}

var (
	errNoReseller = connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	errNotInPlan  = connect.NewError(connect.CodeFailedPrecondition, "a name of your own is not in what you may have: ask your host for it")
	errHasBrand   = connect.NewError(connect.CodeAlreadyExists, "this reseller has a brand already: change that one")
	errNotFree    = connect.NewError(connect.CodeFailedPrecondition, "this name cannot be the address of a panel here: choose another one, or ask your host")
	errTooOften   = connect.NewError(connect.CodeResourceExhausted, "the address has changed often in a short time, and each time all your customers need new passkeys: try again tomorrow")
	errTheirs     = connect.NewError(connect.CodeFailedPrecondition, "this brand belongs to a reseller, and only their customers can have it")
	errNoEmail    = connect.NewError(connect.CodeInvalidArgument, "enter an email address where the customers write to")
	errRemains    = connect.NewError(connect.CodeFailedPrecondition, "some people have an account under this name and another one under yours with the same email address: they have to delete one of them first, under Your account")
)

// resellerOf is the reseller that a request is about; nil for the host.
func (s *Service) resellerOf(ctx context.Context, id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	of, err := uuid.Parse(id)
	if err == nil {
		_, err = s.store.Queries().GetReseller(ctx, of)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
	}
	if err != nil {
		return nil, errNoReseller
	}
	return &of, nil
}

// checkResellers is what a reseller's brand has to be besides what every one has. It asks the DNS, so
// it is called before a transaction.
func (s *Service) checkResellers(ctx context.Context, reseller uuid.UUID, name, host, email string, moves bool) error {
	if email == "" {
		return errNoEmail // or their customers would read the host's, and write there
	}
	if plans.Held(ctx) {
		// The first emails that somebody gets from here have the name on them.
		for _, known := range []string{imitated.InText(name), imitated.InDomain(host)} {
			if known != "" {
				return connect.NewError(connect.CodeInvalidArgument, "that looks like "+known+", whom people know: choose another name, or ask your host")
			}
		}
	}
	if !moves {
		return nil
	}
	if plans.Held(ctx) {
		if ok, _ := s.cfg.Moves.AllowPerson(reseller); !ok {
			return errTooOften
		}
	}
	want, err := s.cfg.Domains.PanelAddresses(ctx, s.store.Queries())
	if err != nil {
		return err
	}
	leads, found, _, err := s.cfg.Domains.PanelLeads(ctx, host, want)
	if err != nil || leads {
		return err
	}
	all := make([]string, len(want))
	for i, a := range want {
		all[i] = a.String()
	}
	now := "nobody has entered an address for it"
	if len(found) > 0 {
		now = "it leads to " + strings.Join(found, " and ")
	}
	return connect.NewError(connect.CodeFailedPrecondition, host+" does not lead here yet: "+now+". Enter "+strings.Join(all, " and ")+" where the DNS of its domain is, and try again once that is known")
}

// mayBePanel is Domains.MayBePanel. Whoever is not on the staff does not hear in whose way a name stands.
func (s *Service) mayBePanel(ctx context.Context, q *db.Queries, host string) error {
	err := s.cfg.Domains.MayBePanel(ctx, q, host)
	var known *connect.Error
	if errors.As(err, &known) && plans.Held(ctx) {
		return errNotFree
	}
	return err
}

// mayHaveOne says no to a brand for a reseller who has one, or whose plan has none. The reseller is held:
// nobody gets customers meanwhile who would not know of it.
func mayHaveOne(ctx context.Context, q *db.Queries, reseller uuid.UUID) (db.LockResellerToEndRow, error) {
	r, err := q.LockResellerToEnd(ctx, reseller)
	if store.IsNotFound(err) {
		return r, errNoReseller
	}
	if err != nil {
		return r, err
	}
	n, err := plans.NumbersOf(ctx, q, reseller, false)
	if err != nil {
		return r, err
	}
	if plans.Held(ctx) && (n.Plan == nil || !n.Plan.OwnBrand) {
		return r, errNotInPlan
	}
	return r, nil
}

// giveAll has all customers of a reseller belong to a brand from now on.
func (s *Service) giveAll(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller, to uuid.UUID) (*brandv1.NewPasskeys, error) {
	theirs, err := q.LockCustomersOf(ctx, reseller)
	if err != nil {
		return nil, err
	}
	out := &brandv1.NewPasskeys{}
	for _, c := range theirs {
		more, err := s.Give(ctx, tx, q, c, to)
		if err != nil {
			return nil, err
		}
		out.Emailed += more.GetEmailed()
		out.NotReached = append(out.NotReached, more.GetNotReached()...)
	}
	return out, nil
}

// leave has the customers of a reseller know the host again as the reseller does, so that their brand can
// go.
func (s *Service) leave(ctx context.Context, tx pgx.Tx, q *db.Queries, brand, reseller uuid.UUID) error {
	// The customer first, as whoever sells them something does.
	org, err := q.LockCustomer(ctx, reseller)
	if err != nil {
		return err
	}
	if _, err := q.LockResellerToEnd(ctx, reseller); err != nil {
		return err
	}
	if _, err := s.giveAll(ctx, tx, q, reseller, org.BrandID); err != nil {
		return err
	}
	return q.TakeIdlePeopleAlong(ctx, db.TakeIdlePeopleAlongParams{BrandID: brand, ToBrand: org.BrandID})
}

// checkSender is what the emails of a reseller's brand have to be from.
func checkSender(host string, row db.SetBrandSenderParams) error {
	if row.Address == "" {
		return nil
	}
	if row.Host != "" {
		if !slices.Contains(relayPorts, uint32(row.Port)) { //nolint:gosec // checked before
			return connect.NewError(connect.CodeInvalidArgument, "enter a port of a relay: 587, 465, 25, 2525, 2465 or 2587")
		}
		return nil // it says itself from whom it takes emails
	}
	domain := strings.ToLower(row.Address[strings.LastIndexByte(row.Address, '@')+1:])
	if _, err := publicsuffix.EffectiveTLDPlusOne(domain); err != nil || domain != host && !strings.HasSuffix(host, "."+domain) {
		return connect.NewError(connect.CodeInvalidArgument, "without a relay of your own, the address has to be of the domain of "+host)
	}
	return nil
}
