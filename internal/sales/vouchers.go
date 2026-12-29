// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Vouchers, with which somebody pays less (ADR-0051, decisions 24 to 27).

const (
	maxVoucherPeriods = 120
	maxVoucherUses    = 1_000_000
	maxVoucherNote    = 300
	maxVoucherFor     = 100
)

var (
	voucherKinds = map[salesv1.VoucherKind]string{
		salesv1.VoucherKind_VOUCHER_KIND_PERCENT: string(voucher.Percent), salesv1.VoucherKind_VOUCHER_KIND_AMOUNT: string(voucher.Amount), salesv1.VoucherKind_VOUCHER_KIND_NO_FEE: string(voucher.NoFee),
	}

	errNoVoucher = connect.NewError(connect.CodeNotFound, "there is no such voucher")

	// voucherWhys are why a voucher cannot be used, for whoever wants to.
	voucherWhys = map[voucher.Why]string{
		voucher.Over: "this voucher does not hold any more", voucher.NotYet: "this voucher does not hold yet", voucher.UsedUp: "this voucher was used as often as it can be",
		voucher.OtherProduct: "this voucher is for another product", voucher.OtherPeriod: "this voucher is for another period", voucher.OtherCurrency: "this voucher is for prices in another currency",
		voucher.ForNew: "this voucher is for new customers", voucher.NoFeeThere: "this voucher takes the fee at the beginning off, and there is none",
	}
)

// TermsOf are what a voucher can be used for.
func TermsOf(v db.Voucher) voucher.Terms {
	t := voucher.Terms{
		Periods: v.OnlyPeriods, Uses: int(v.Uses), Most: int(v.MostUses.Int32), From: v.HoldsFrom, To: v.HoldsTo, NewOnly: v.NewOnly, Stopped: v.StoppedAt != nil, Kind: voucher.Kind(v.Kind),
	}
	for _, p := range v.OnlyProducts {
		t.Products = append(t.Products, p.String())
	}
	if v.Currency != nil {
		t.Currency = *v.Currency
	}
	return t
}

// LessOf is what somebody pays less with a voucher. left is for how many periods; not valid for
// as long as they have it.
func LessOf(kind string, percent int32, amount int64, currency string, left pgtype.Int4) (voucher.Less, error) {
	l := voucher.Less{Kind: voucher.Kind(kind), Percent: int(percent), Periods: -1}
	if kind == "" {
		l.Periods = 0
		return l, nil
	}
	if left.Valid {
		l.Periods = int(left.Int32)
	}
	if l.Kind != voucher.Amount {
		return l, nil
	}
	var err error
	l.Amount, err = money.New(amount, currency)
	return l, err
}

// heldFor is how long a voucher is kept for an order that nobody has paid yet.
const heldFor = time.Hour

// CheckVoucher returns the voucher with a code, if it can be used for a price now. The error
// says in words for people why it cannot.
func CheckVoucher(ctx context.Context, q *db.Queries, code string, price db.ProductPrice, known bool, now time.Time) (db.Voucher, error) {
	v, why, err := FindVoucher(ctx, q, code, price, known, now, true)
	switch {
	case err != nil:
		return v, err
	case why == voucher.Unknown:
		return v, errNoVoucher
	case why != voucher.Fine:
		return v, connect.NewError(connect.CodeFailedPrecondition, voucherWhys[why])
	}
	return v, nil
}

// FindVoucher returns the voucher with a code, and why it cannot be used for a price now. lock
// keeps others from using it until the transaction is over.
func FindVoucher(ctx context.Context, q *db.Queries, code string, price db.ProductPrice, known bool, now time.Time, lock bool) (db.Voucher, voucher.Why, error) {
	c := voucher.Code(code)
	if c == "" {
		return db.Voucher{}, voucher.Unknown, nil
	}
	v, err := db.Voucher{}, error(nil)
	if lock {
		v, err = q.LockVoucherOfCode(ctx, db.LockVoucherOfCodeParams{ProductID: price.ProductID, Code: c})
	} else {
		v, err = q.VoucherOfCode(ctx, db.VoucherOfCodeParams{ProductID: price.ProductID, Code: c})
	}
	if store.IsNotFound(err) {
		return v, voucher.Unknown, nil
	}
	if err != nil {
		return v, voucher.Fine, err
	}
	day, err := Today(ctx, q, v.SellerID, now)
	if err != nil {
		return v, voucher.Fine, err
	}
	held, err := q.CountHeldVouchers(ctx, db.CountHeldVouchersParams{VoucherID: v.ID, Since: now.Add(-heldFor)})
	if err != nil {
		return v, voucher.Fine, err
	}
	terms := TermsOf(v)
	terms.Uses += int(held) // somebody is about to pay an order with it
	use := voucher.Use{Product: price.ProductID.String(), Period: price.Period, Currency: price.Currency, Fee: price.Setup > 0, Today: day, Known: known}
	return v, terms.Holds(use), nil
}

// useVoucher gives what a customer has just got a voucher.
func useVoucher(ctx context.Context, q *db.Queries, v db.Voucher, subscription uuid.UUID) error {
	if err := q.UseVoucher(ctx, v.ID); err != nil {
		return err
	}
	return q.GiveVoucher(ctx, db.GiveVoucherParams{ID: subscription, VoucherID: v.ID, Periods: v.Periods})
}

// Zone is a seller's time zone, or UTC as long as nobody has said who that is.
func Zone(ctx context.Context, q *db.Queries, id uuid.UUID) (*time.Location, error) {
	seller, err := sellers.ByID(ctx, q, id)
	if store.IsNotFound(err) {
		return time.UTC, nil
	}
	if err != nil {
		return nil, err
	}
	set, err := q.GetBillingSettings(ctx, id)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	return period.Zone(set.TimeZone, seller.Country), nil
}

// Today is the day at a seller's.
func Today(ctx context.Context, q *db.Queries, seller uuid.UUID, now time.Time) (time.Time, error) {
	zone, err := Zone(ctx, q, seller)
	if err != nil {
		return now, err
	}
	return period.DayIn(zone, now), nil
}

func voucherMessage(v db.Voucher) *salesv1.Voucher {
	m := &salesv1.Voucher{
		Id: v.ID.String(), Code: v.Code, Kind: valueOf(voucherKinds, v.Kind), Percent: uint32(v.Percent.Int32), Periods: uint32(v.Periods.Int32), NewOnly: v.NewOnly, //nolint:gosec // the database has no others
		MostUses: uint32(v.MostUses.Int32), Uses: uint32(v.Uses), Note: v.Note, CreatedAt: timestamppb.New(v.CreatedAt), //nolint:gosec // nor here
	}
	if v.Amount.Valid && v.Currency != nil {
		m.Amount = message(v.Amount.Int64, *v.Currency)
	}
	for _, p := range v.OnlyProducts {
		m.ProductIds = append(m.ProductIds, p.String())
	}
	for _, p := range v.OnlyPeriods {
		m.OnlyPeriods = append(m.OnlyPeriods, valueOf(periods, p))
	}
	for to, day := range map[**timestamppb.Timestamp]*time.Time{&m.HoldsFrom: v.HoldsFrom, &m.HoldsTo: v.HoldsTo, &m.StoppedAt: v.StoppedAt} {
		if day != nil {
			*to = timestamppb.New(*day)
		}
	}
	return m
}

// ListVouchers implements the VoucherService.
func (s *Service) ListVouchers(ctx context.Context, _ *salesv1.ListVouchersRequest) (*salesv1.ListVouchersResponse, error) {
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list vouchers", err)
	}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list vouchers", err)
	}
	all, err := q.ListVouchers(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list vouchers", err)
	}
	out := &salesv1.ListVouchersResponse{}
	for _, v := range all {
		out.Vouchers = append(out.Vouchers, voucherMessage(v))
	}
	return out, nil
}

// parseVoucher reads what a new voucher is to promise.
func parseVoucher(in *salesv1.Voucher) (db.InsertVoucherParams, error) {
	out := db.InsertVoucherParams{SellerID: uuid.Nil, Code: voucher.Code(in.GetCode()), Kind: voucherKinds[in.GetKind()], NewOnly: in.GetNewOnly(), OnlyProducts: []uuid.UUID{}, OnlyPeriods: []string{}}
	if out.Code == "" {
		return out, invalid("a code has 3 to 32 letters from A to Z, digits and hyphens, with a letter or digit at both ends")
	}
	var err error
	if out.Note, err = line("the note", in.GetNote(), 0, maxVoucherNote); err != nil {
		return out, err
	}
	switch voucher.Kind(out.Kind) {
	case voucher.Percent:
		if in.GetPercent() < 1 || in.GetPercent() > voucher.Whole {
			return out, invalid("say how many percent it takes off, up to 100")
		}
		out.Percent = pgtype.Int4{Int32: int32(in.GetPercent()), Valid: true} //nolint:gosec // looked at above
	case voucher.Amount:
		a, err := amountOf(in.GetAmount())
		if err != nil {
			return out, err
		}
		if a.Units() < 1 || a.Units() > maxUnits {
			return out, invalid("say how much it takes off")
		}
		currency := a.Currency()
		out.Amount, out.Currency = pgtype.Int8{Int64: a.Units(), Valid: true}, &currency
	case voucher.NoFee:
		if in.GetPeriods() > 1 {
			return out, invalid("the fee at the beginning is paid once")
		}
	default:
		return out, invalid("say what the voucher takes off")
	}
	n := in.GetPeriods()
	if voucher.Kind(out.Kind) == voucher.NoFee {
		n = 1
	}
	if n > maxVoucherPeriods {
		return out, invalid("a voucher holds for up to %d periods, or for as long as they have it", maxVoucherPeriods)
	}
	if n > 0 {
		out.Periods = pgtype.Int4{Int32: int32(n), Valid: true} //nolint:gosec // looked at above
	}
	if in.GetMostUses() > maxVoucherUses {
		return out, invalid("a voucher can be used up to %d times, or without a limit", maxVoucherUses)
	}
	if in.GetMostUses() > 0 {
		out.MostUses = pgtype.Int4{Int32: int32(in.GetMostUses()), Valid: true} //nolint:gosec // looked at above
	}
	for _, id := range in.GetProductIds() {
		p, err := uuid.Parse(id)
		if err != nil {
			return out, errNoProduct
		}
		if !slices.Contains(out.OnlyProducts, p) {
			out.OnlyProducts = append(out.OnlyProducts, p)
		}
	}
	for _, p := range in.GetOnlyPeriods() {
		name := periods[p]
		if name == "" {
			return out, invalid("say for which periods it is")
		}
		if !slices.Contains(out.OnlyPeriods, name) {
			out.OnlyPeriods = append(out.OnlyPeriods, name)
		}
	}
	if len(out.OnlyProducts) > maxVoucherFor {
		return out, invalid("a voucher can name up to %d products", maxVoucherFor)
	}
	day := func(t *timestamppb.Timestamp) *time.Time {
		if t == nil {
			return nil
		}
		d := period.DayIn(time.UTC, t.AsTime())
		return &d
	}
	out.HoldsFrom, out.HoldsTo = day(in.GetHoldsFrom()), day(in.GetHoldsTo())
	if out.HoldsFrom != nil && out.HoldsTo != nil && out.HoldsTo.Before(*out.HoldsFrom) {
		return out, invalid("the last day is before the first one")
	}
	return out, nil
}

// voucherText is what a voucher takes off, for the audit log.
func voucherText(v db.Voucher) string {
	var out string
	switch voucher.Kind(v.Kind) {
	case voucher.Percent:
		out = voucher.PercentText(int(v.Percent.Int32), ".") + "%"
	case voucher.Amount:
		a, _ := money.New(v.Amount.Int64, *v.Currency)
		out = a.String()
	case voucher.NoFee:
		return "the fee at the beginning"
	}
	if v.Periods.Valid {
		return out + ", periods: " + strconv.Itoa(int(v.Periods.Int32))
	}
	return out + ", for as long as they have it"
}

// CreateVoucher implements the VoucherService.
func (s *Service) CreateVoucher(ctx context.Context, req *salesv1.CreateVoucherRequest) (*salesv1.CreateVoucherResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	in, err := parseVoucher(req.GetVoucher())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	in.Now, in.By = now, by.User
	var made db.Voucher
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		if in.SellerID, err = sellers.AskedID(ctx, q); err != nil {
			return err
		}
		names := make([]string, len(in.OnlyProducts))
		for i, id := range in.OnlyProducts {
			p, err := lockSold(ctx, q, id)
			if err != nil {
				return err
			}
			names[i] = p.Name
		}
		made, err = q.InsertVoucher(ctx, in)
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "there is or was a voucher with this code: choose another one, so that nobody mixes them up")
		}
		if err != nil {
			return err
		}
		details := map[string]string{"code": made.Code, "off": voucherText(made)}
		if len(names) > 0 {
			details["products"] = strings.Join(names, ", ")
		}
		return s.record(ctx, q, by, audit.ActionVoucherCreated, "voucher", made.ID, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "make a voucher", err)
	}
	return &salesv1.CreateVoucherResponse{Voucher: voucherMessage(made)}, nil
}

// StopVoucher implements the VoucherService.
func (s *Service) StopVoucher(ctx context.Context, req *salesv1.StopVoucherRequest) (*salesv1.StopVoucherResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoVoucher
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		v, err := q.LockVoucher(ctx, id)
		if store.IsNotFound(err) {
			return errNoVoucher
		}
		if err != nil || v.StoppedAt != nil {
			return err
		}
		stop := func() error { return q.StopVoucher(ctx, db.StopVoucherParams{ID: id, Now: now}) }
		ordered, err := q.OrderedWith(ctx, db.OrderedWithParams{VoucherID: &id})
		if err != nil {
			return err
		}
		if v.Uses == 0 && !ordered {
			stop = func() error { return q.DeleteVoucher(ctx, id) }
		}
		if err := stop(); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionVoucherStopped, "voucher", id, now, map[string]string{"code": v.Code, "uses": strconv.Itoa(int(v.Uses))})
	})
	if err != nil {
		return nil, s.fail(ctx, "stop a voucher", err)
	}
	return &salesv1.StopVoucherResponse{}, nil
}
