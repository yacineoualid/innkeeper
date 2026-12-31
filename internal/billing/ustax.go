// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// askings is how often one bill may need another answer: while Stripe is asked, somebody may
// change what is billed.
const askings = 4

var (
	errNoTax      = connect.NewError(connect.CodeUnavailable, "Stripe does not say now what the tax in the USA is, and a bill does not change once it is written. So there is none yet. Try again in a minute")
	errTaxKey     = connect.NewError(connect.CodeFailedPrecondition, "Stripe does not say what the tax in the USA is: the key does not work, or lacks the rights for taxes. Look at Seller and taxes → Ways to pay")
	errTaxAddress = connect.NewError(connect.CodeFailedPrecondition, "Stripe does not know this address in the USA: look at the ZIP code and the state in the billing details")
	errTaxOff     = connect.NewError(connect.CodeFailedPrecondition, "Stripe Tax is not set up at Stripe any more: finish it there, or turn it off under Seller and taxes → Taxes")
	errChanging   = connect.NewError(connect.CodeAborted, "somebody changed what is billed at the same time: try again")
	errSaysTaxes  = connect.NewError(connect.CodeFailedPrecondition, "Stripe says the taxes for buyers in the USA: turn that off first, under Seller and taxes → Taxes. Bills for them would have no tax otherwise")
)

// answers are what the payment service said of taxes while one thing is done.
type answers map[string]pay.TaxAnswer

type answersKey struct{}

// unknownTaxError is an error of whoever needs to know a tax that nobody asked for yet.
type unknownTaxError struct {
	service uuid.UUID
	sale    pay.Sale
	key     string
}

func (*unknownTaxError) Error() string { return "the tax of this sale is not known yet" }

// asking does something in a transaction that may write a bill. If it needs a tax that the
// payment service says, all of it is undone, the service is asked, and it begins anew: nobody's
// row is held while the service thinks.
func (s *Service) asking(ctx context.Context, do func(ctx context.Context, tx pgx.Tx, q *db.Queries) error) error {
	known := answers{}
	ctx = context.WithValue(ctx, answersKey{}, known)
	for range askings {
		err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error { return do(ctx, tx, q) })
		var ask *unknownTaxError
		if !errors.As(err, &ask) {
			return err
		}
		if known[ask.key], err = s.askTax(ctx, ask); err != nil {
			return err
		}
	}
	return errChanging
}

// taxesOf says how a deal is taxed, within asking.
func taxesOf(ctx context.Context, deal sales.Deal) taxes {
	out := taxes{decide: deal.Tax}
	out.ask = func(parts []pay.SalePart) (pay.TaxAnswer, error) {
		known, ok := ctx.Value(answersKey{}).(answers)
		if !ok || deal.Buyer == nil || deal.USA == nil {
			return pay.TaxAnswer{}, errors.New("a tax is needed where nobody can be asked for it")
		}
		b := deal.Buyer
		sale := pay.Sale{
			Currency: parts[0].Net.Currency(), Lines: b.AddressLines, City: b.City, Region: b.Region, Postcode: b.Postcode, Parts: parts,
			// A firm that sells it on, or is let off, has shown its papers to the staff.
			Exempt: b.Firm && sales.Proven(*b),
		}
		key := fmt.Sprintf("%+v", sale)
		if a, ok := known[key]; ok {
			return a, nil
		}
		return pay.TaxAnswer{}, &unknownTaxError{service: *deal.USA, sale: sale, key: key}
	}
	return out
}

// askTax asks the payment service, which holds nothing up but whoever waits for this bill.
func (s *Service) askTax(ctx context.Context, u *unknownTaxError) (pay.TaxAnswer, error) {
	p, err := s.store.Queries().PaymentServiceOf(ctx, u.service)
	if err != nil {
		return pay.TaxAnswer{}, err
	}
	service, err := s.taxService(p)
	if err != nil {
		return pay.TaxAnswer{}, err
	}
	a, err := service.Tax(ctx, u.sale)
	if err == nil || ctx.Err() != nil {
		return a, err
	}
	return a, errors.Join(taxProblem(err), s.asked(ctx, p, err))
}

func (s *Service) taxService(p db.PaymentService) (pay.Taxes, error) {
	service, err := s.service(p)
	if err != nil {
		return nil, err
	}
	out, ok := service.(pay.Taxes)
	if !ok {
		return nil, errTaxOff
	}
	return out, nil
}

// taxProblem says in plain words why there is no tax.
func taxProblem(err error) error {
	switch {
	case errors.Is(err, pay.ErrLater):
		return errNoTax
	case errors.Is(err, pay.ErrKey), errors.Is(err, pay.ErrRight):
		return errTaxKey
	case errors.Is(err, pay.ErrAddress):
		return errTaxAddress
	case errors.Is(err, pay.ErrNotReady):
		return errTaxOff
	}
	return err
}

// ours is the tax that is not one of the USA: only that is told to the tax office at home.
func (t Total) ours() money.Amount {
	sum := int64(0)
	for _, x := range t.Taxes {
		if x.Kind != tax.Asked {
			sum += x.Tax.Units()
		}
	}
	return amount(sum, t.Gross.Currency())
}

// placeRow is what a tax is made of, as the database has it.
type placeRow struct {
	Place string `json:"place"`
	Rate  string `json:"rate"`
	On    int64  `json:"on"`
	Tax   int64  `json:"tax"`
}

func partsOf(places []pay.PlaceTax) ([]byte, error) {
	rows := make([]placeRow, len(places))
	for i, p := range places {
		rows[i] = placeRow{Place: cut(p.Place, 100), Rate: p.Rate, On: p.On.Units(), Tax: p.Tax.Units()}
	}
	return json.Marshal(rows)
}

func placesOf(parts []byte, currency string) ([]pay.PlaceTax, error) {
	var rows []placeRow
	if err := json.Unmarshal(parts, &rows); err != nil {
		return nil, err
	}
	var out []pay.PlaceTax
	for _, r := range rows {
		out = append(out, pay.PlaceTax{Place: r.Place, Rate: r.Rate, On: amount(r.On, currency), Tax: amount(r.Tax, currency)})
	}
	return out, nil
}

// tellTaxes tells the payment service of the bills and credit notes with taxes that it said, so
// that the host's reports there are complete.
func (s *Service) tellTaxes(ctx context.Context, p db.PaymentService) error {
	q := s.store.Queries()
	open, err := q.OpenTaxReports(ctx, p.ID)
	if err != nil || len(open) == 0 {
		return err
	}
	service, err := s.taxService(p)
	if err != nil {
		return err
	}
	var refused []string
	for _, r := range open {
		// Its own for each paper, also if another installation had the same numbers.
		reference := r.Number + " " + r.UsTaxReport.InvoiceID.String()[:8]
		done := db.TaxReportedParams{InvoiceID: r.UsTaxReport.InvoiceID, Lines: []byte("{}")}
		if r.CorrectsID == nil {
			var parts map[string]string
			if done.TransactionID, parts, err = service.TellSale(ctx, *r.UsTaxReport.CalculationID, reference, r.IssuedAt); err == nil {
				done.Lines, err = json.Marshal(parts)
			}
		} else {
			done.TransactionID, err = s.tellCredit(ctx, q, service, r, reference)
		}
		switch {
		case errors.Is(err, errWaits):
			continue
		case errors.Is(err, pay.ErrLater), errors.Is(err, pay.ErrKey), errors.Is(err, pay.ErrRight), ctx.Err() != nil:
			return s.asked(ctx, p, err)
		case err != nil:
			s.log.WarnContext(ctx, "the payment service does not take a bill for its tax reports", "number", r.Number, "error", err)
			if err := q.TaxNotReported(ctx, db.TaxNotReportedParams{InvoiceID: r.UsTaxReport.InvoiceID, Problem: cut(err.Error(), 300)}); err != nil {
				return err
			}
			refused = append(refused, r.Number+": "+err.Error())
			continue
		}
		done.Now = s.now()
		if err := q.TaxReported(ctx, done); err != nil {
			return err
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		text := "Stripe does not take these bills for its reports on taxes in the USA. They are right here, and your customers are not touched by it. But the report at Stripe lacks them, so look at it before you tell a state what you owe:\n\n"
		for _, r := range refused {
			text += "- " + r + "\n"
		}
		return s.tell(ctx, tx, q, p.SellerID, "A bill is missing in the tax report at Stripe", text+"\n"+s.cfg.PublicURL+"/console/sales/taxes\n")
	})
}

// tellCredit tells of a credit note. errWaits if the service has not heard of its bill yet.
func (s *Service) tellCredit(ctx context.Context, q *db.Queries, service pay.Taxes, r db.OpenTaxReportsRow, reference string) (string, error) {
	bill, err := q.GetTaxReport(ctx, *r.CorrectsID)
	if err != nil {
		return "", err
	}
	if bill.TransactionID == nil {
		if bill.Problem != "" {
			return "", errors.New("it has not taken the bill either")
		}
		return "", errWaits
	}
	var parts map[string]string
	if err := json.Unmarshal(bill.Lines, &parts); err != nil {
		return "", err
	}
	taxes, err := q.ListInvoiceTaxes(ctx, r.UsTaxReport.InvoiceID)
	if err != nil {
		return "", err
	}
	var back []pay.TaxBack
	for _, t := range taxes {
		name := strconv.Itoa(int(t.Position))
		if part, ok := parts[name]; ok && t.Kind == string(tax.Asked) && t.Net+t.Tax > 0 {
			back = append(back, pay.TaxBack{Part: part, Name: name, Net: amount(t.Net, r.Currency), Tax: amount(t.Tax, r.Currency)})
		}
	}
	if len(back) == 0 {
		return "", nil // nothing of it was taxed there
	}
	return service.TellCredit(ctx, *bill.TransactionID, reference, back)
}

// SetUsTaxes implements the GatewayService.
func (s *Service) SetUsTaxes(ctx context.Context, req *billingv1.SetUsTaxesRequest) (*billingv1.SetUsTaxesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	r, err := askedGateway(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	p, states := r.PaymentService, []string{}
	if req.GetOn() {
		service, err := s.taxService(p)
		if err != nil {
			return nil, s.fail(ctx, "read the payment service", err)
		}
		if states, err = service.TaxStates(ctx); err != nil {
			return nil, s.fail(ctx, "ask for the taxes of the USA", turnOnProblem(err))
		}
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		again, err := askedGateway(ctx, q)
		if err != nil {
			return err
		}
		if again.PaymentService.ID != p.ID {
			return errNoGateway
		}
		if err := q.SetUsTaxes(ctx, db.SetUsTaxesParams{ID: p.ID, Says: req.GetOn(), States: states}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionUsTaxesSet, "payment_service", p.ID, now, map[string]string{"on": strconv.FormatBool(req.GetOn())})
	})
	if err != nil {
		return nil, s.fail(ctx, "set who says the taxes of the USA", err)
	}
	return &billingv1.SetUsTaxesResponse{}, nil
}

// turnOnProblem says what the host has to do at Stripe before it can say taxes.
func turnOnProblem(err error) error {
	switch {
	case errors.Is(err, pay.ErrNotReady):
		return connect.NewError(connect.CodeFailedPrecondition, "Stripe Tax is not set up yet: enter the address of your firm there first, under Tax → Settings")
	case errors.Is(err, pay.ErrRight):
		return connect.NewError(connect.CodeFailedPrecondition, "the key lacks the rights for taxes: add “Tax Calculations, Transactions” (Write) and “Tax Settings, Registrations” (Read) to it at Stripe, and try again")
	}
	return keyProblem(err)
}
