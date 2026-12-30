// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1/oldbillingv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The bills that the other program wrote, for the customers to read (ADR-0071, decision 17). They are text, no papers, and in none of our
// sums.

const (
	billsOnPage = 50
	// billsAtOnce is how many are written at a time.
	billsAtOnce = 5000
	mostSkipped = 1_000_000
)

var _ oldbillingv1connect.OldBillsServiceHandler = (*Service)(nil)

var billStates = map[string]oldbillingv1.OldBillState{
	"Paid": oldbillingv1.OldBillState_OLD_BILL_STATE_PAID, "Unpaid": oldbillingv1.OldBillState_OLD_BILL_STATE_OPEN, "Cancelled": oldbillingv1.OldBillState_OLD_BILL_STATE_CANCELLED,
	"Refunded": oldbillingv1.OldBillState_OLD_BILL_STATE_REFUNDED, "Collections": oldbillingv1.OldBillState_OLD_BILL_STATE_COLLECTED, "Payment Pending": oldbillingv1.OldBillState_OLD_BILL_STATE_PENDING,
}

// saveBills keeps the old bills of all clients. Whoever comes finds theirs.
func saveBills(ctx context.Context, q *db.Queries, seller uuid.UUID, packed []byte) error {
	if err := q.ForgetOldBills(ctx, seller); err != nil {
		return err
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return err
	}
	from := json.NewDecoder(io.LimitReader(z, 8<<30))
	var some []db.SaveOldBillsParams
	write := func() error {
		_, err := q.SaveOldBills(ctx, some)
		some = some[:0]
		return err
	}
	for {
		var b whmcs.OldBill
		if err := from.Decode(&b); errors.Is(err, io.EOF) {
			return write()
		} else if err != nil {
			return err
		}
		lines, err := json.Marshal(b.Lines)
		if err != nil {
			return err
		}
		some = append(some, db.SaveOldBillsParams{
			SellerID: seller, ID: b.ID, Client: b.Client, Number: b.Number, IssuedOn: b.Date, DueOn: dayOrNone(b.Due), PaidOn: dayOrNone(b.Paid), Status: b.Status, Currency: b.Currency,
			Net: int64(b.Net), Tax: int64(b.Tax), Total: int64(b.Total), Credit: int64(b.Credit), Lines: lines,
		})
		if len(some) == billsAtOnce {
			if err := write(); err != nil {
				return err
			}
		}
	}
}

func dayOrNone(d time.Time) *time.Time {
	if d.IsZero() {
		return nil
	}
	return &d
}

func dayMessage(d *time.Time) *timestamppb.Timestamp {
	if d == nil {
		return nil
	}
	return timestamppb.New(*d)
}

// ListOldBills implements the OldBillsService.
func (s *Service) ListOldBills(ctx context.Context, req *oldbillingv1.ListOldBillsRequest) (*oldbillingv1.ListOldBillsResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoOldBill
	}
	skip := min(req.GetSkip(), mostSkipped)
	rows, err := s.store.Queries().ListOldBills(ctx, db.ListOldBillsParams{CustomerID: customer, Most: billsOnPage + 1, Skip: int32(skip)}) //nolint:gosec // cut off
	if err != nil {
		return nil, s.fail(ctx, "list old bills", err)
	}
	out, from := &oldbillingv1.ListOldBillsResponse{}, auth.FirmsFrom(ctx)
	for i, r := range rows {
		if i == billsOnPage {
			out.Next = skip + billsOnPage
			break
		}
		if !from.Shows(r.SellerID) {
			continue // what the host sold is not for a reseller
		}
		out.Bills = append(out.Bills, &oldbillingv1.OldBill{
			Id: big(r.ID), Number: r.Number, IssuedOn: timestamppb.New(r.IssuedOn), DueOn: dayMessage(r.DueOn), PaidOn: dayMessage(r.PaidOn), State: billStates[r.Status], Currency: r.Currency, Total: whmcs.Amount(r.Total).String(),
		})
	}
	return out, nil
}

var errNoOldBill = connect.NewError(connect.CodeNotFound, "there is no such bill from before")

// ProductOf returns the product here that one of WHMCS became, at the address where somebody asks for it. It is empty if nobody can order it.
func (s *Service) ProductOf(ctx context.Context, there uint64) (string, error) {
	id, err := s.store.Queries().FormerProduct(ctx, db.FormerProductParams{BrandID: brands.Here(ctx).ID, Key: strconv.FormatUint(there, 10)})
	if store.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		s.log.ErrorContext(ctx, "look for a product of another billing program", "error", err)
		return "", err
	}
	return id.String(), nil
}

// ReadOldBill implements the OldBillsService.
func (s *Service) ReadOldBill(ctx context.Context, req *oldbillingv1.ReadOldBillRequest) (*oldbillingv1.ReadOldBillResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoOldBill
	}
	r, err := s.store.Queries().GetOldBill(ctx, db.GetOldBillParams{CustomerID: customer, ID: int64(min(req.GetId(), 1<<62))}) //nolint:gosec // cut off
	if store.IsNotFound(err) || err == nil && !auth.FirmsFrom(ctx).Shows(r.OldBill.SellerID) {
		return nil, errNoOldBill
	}
	if err != nil {
		return nil, s.fail(ctx, "read an old bill", err)
	}
	b := r.OldBill
	var lines []whmcs.OldLine
	if err := json.Unmarshal(b.Lines, &lines); err != nil {
		return nil, s.fail(ctx, "read an old bill", err)
	}
	out := &oldbillingv1.ReadOldBillResponse{
		Bill: &oldbillingv1.OldBill{
			Id: big(b.ID), Number: b.Number, IssuedOn: timestamppb.New(b.IssuedOn), DueOn: dayMessage(b.DueOn), PaidOn: dayMessage(b.PaidOn), State: billStates[b.Status], Currency: b.Currency, Total: whmcs.Amount(b.Total).String(),
		},
		Net: whmcs.Amount(b.Net).String(), Tax: whmcs.Amount(b.Tax).String(), Firm: r.Firm,
	}
	if r.InvoiceID != nil {
		out.InvoiceId = r.InvoiceID.String()
	}
	if b.Credit != 0 {
		out.Credit = whmcs.Amount(b.Credit).String()
	}
	for _, l := range lines {
		out.Lines = append(out.Lines, &oldbillingv1.OldBillLine{Text: l.Text, Amount: l.Amount.String()})
	}
	return out, nil
}
