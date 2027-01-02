// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// eventEmail has a paper sent to one address. Its subject is the row of invoice_emails.
const eventEmail = "billing.email_asked"

// sendAgainAfter is the least time between two emails with a paper to the same address.
const sendAgainAfter = time.Minute

var (
	errNoPaper  = connect.NewError(connect.CodeFailedPrecondition, "this is a draft: its paper is made when it is issued")
	errNoData   = connect.NewError(connect.CodeFailedPrecondition, "this bill has no data in the European format: the country of the seller, the currency or the tax has no use for it")
	errNoRelay  = connect.NewError(connect.CodeFailedPrecondition, "there is no email relay in the settings yet: add one, or send the paper yourself")
	errNobody   = connect.NewError(connect.CodeFailedPrecondition, "nobody can be written to: the billing details have no email address, and the customer has no owner")
	errJustSent = connect.NewError(connect.CodeFailedPrecondition, "it was sent a moment ago: try again in a minute")
)

// makePaper makes the file of what was just issued, and has it sent. It returns the file's
// hash, which goes to the audit log: so one can show that it is the same years later.
func (s *Service) makePaper(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) (string, error) {
	d, err := s.readDetails(ctx, q, nil, id, true, now)
	if err != nil {
		return "", err
	}
	i, err := q.GetInvoice(ctx, id)
	if err != nil {
		return "", err
	}
	set, err := q.GetBillingSettings(ctx, i.SellerID)
	if err != nil && !store.IsNotFound(err) {
		return "", err
	}
	file, data := paper.Paper{Details: d, Footer: set.Footer, Made: now}.Make()
	if data == nil {
		data = []byte{}
	}
	if err := q.InsertPaper(ctx, db.InsertPaperParams{InvoiceID: id, Pdf: file, Data: data, Now: now}); err != nil {
		return "", err
	}
	if i.Kind == kindInvoice {
		if err := q.InsertPayLink(ctx, id); err != nil {
			return "", err
		}
	}
	hash := sha256.Sum256(file)
	// Nothing is wrong if nobody can be written to: the staff see it on the bill's page.
	if err := s.send(ctx, tx, q, i, "", now); err != nil && !errors.Is(err, errNoRelay) && !errors.Is(err, errNobody) {
		return "", err
	}
	return hex.EncodeToString(hash[:]), nil
}

// send has a paper sent to the customer once tx commits: to the address in their billing
// details, or to their owners. letter says which one about a bill that is late it goes with;
// empty for the one that brings the paper.
func (s *Service) send(ctx context.Context, tx pgx.Tx, q *db.Queries, i db.Invoice, letter string, now time.Time) error {
	if ok, err := s.cfg.Emails(ctx, q); err != nil {
		return err
	} else if !ok {
		return errNoRelay
	}
	if i.CustomerID == nil {
		return errNobody
	}
	var to []string
	var copies []string
	if b, err := q.GetBuyer(ctx, *i.CustomerID); err == nil {
		if copies = b.Buyer.Copies; b.Buyer.Email != "" {
			to = []string{b.Buyer.Email}
		}
	} else if !store.IsNotFound(err) {
		return err
	}
	if len(to) == 0 {
		people, err := q.ListMembers(ctx, *i.CustomerID)
		if err != nil {
			return err
		}
		for _, p := range people {
			if p.Role == auth.CustomerOwner {
				to = append(to, p.Email)
			}
		}
	}
	if letter == "" { // letters about what is late are for the customer alone
		to = append(to, copies...)
	}
	if len(to) == 0 {
		return errNobody
	}
	for _, address := range to {
		id, err := q.InsertInvoiceEmail(ctx, db.InsertInvoiceEmailParams{InvoiceID: i.ID, Address: address, Letter: letter, Now: now})
		if err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventEmail, Subject: id.String()}); err != nil {
			return err
		}
	}
	return nil
}

// SendOrderBill has the bill of an order sent to the customer once more. Without a relay, or if
// it is not issued, nothing is.
func (s *Service) SendOrderBill(ctx context.Context, tx pgx.Tx, q *db.Queries, invoice uuid.UUID) error {
	i, err := q.GetInvoice(ctx, invoice)
	if store.IsNotFound(err) || err == nil && i.Number == nil {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.send(ctx, tx, q, i, "", s.now()); err != nil && !errors.Is(err, errNobody) && !errors.Is(err, errNoRelay) {
		return err
	}
	return nil
}

// SendInvoice implements the InvoiceService.
func (s *Service) SendInvoice(ctx context.Context, req *billingv1.SendInvoiceRequest) (*billingv1.SendInvoiceResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := lock(ctx, q, customer); err != nil {
			return err
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
		if store.IsNotFound(err) {
			return errNoInvoice
		}
		if err != nil {
			return err
		}
		if i.Number == nil {
			return errNoPaper
		}
		was, err := q.ListInvoiceEmails(ctx, id)
		if err != nil {
			return err
		}
		if len(was) > 0 && now.Sub(was[0].AskedAt) < sendAgainAfter {
			return errJustSent
		}
		return s.send(ctx, tx, q, i, "", now)
	})
	if err != nil {
		return nil, s.fail(ctx, "send a bill", err)
	}
	return &billingv1.SendInvoiceResponse{}, nil
}

// Subscribers returns the job that sends papers, and confirmations of cancellations.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "bills", Types: []string{eventEmail, eventReceipt, eventWithdrawal, eventLetter}, Handle: s.deliver}}
}

// deliver sends a paper to one address, and writes down what came of it.
func (s *Service) deliver(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	switch e.Type {
	case eventReceipt:
		return s.confirm(ctx, id)
	case eventWithdrawal:
		return s.receiptOf(ctx, id)
	case eventLetter:
		return s.toBuyer(ctx, id, e.Data["to"], e.Data["subject"], e.Data["text"])
	}
	q := s.store.Queries()
	row, err := q.GetInvoiceEmail(ctx, id)
	if store.IsNotFound(err) || err == nil && row.SentAt != nil {
		return nil
	}
	if err != nil {
		return err
	}
	var late paper.Late
	if row.Letter != "" {
		var ok bool
		if late, ok, err = s.letterFor(ctx, q, row); err != nil || !ok {
			return err
		}
	}
	d, err := s.readDetails(ctx, q, nil, row.InvoiceID, true, s.now())
	if err != nil {
		return err
	}
	p, err := q.GetPaper(ctx, db.GetPaperParams{InvoiceID: row.InvoiceID})
	if err != nil {
		return err
	}
	bill, err := q.GetInvoice(ctx, row.InvoiceID)
	if err != nil {
		return err
	}
	brand := brands.First // of somebody who is gone
	if bill.CustomerID != nil {
		// Of the firm that wrote it, also if they buy from another one by now.
		if brand, err = q.BrandForBill(ctx, db.BrandForBillParams{CustomerID: *bill.CustomerID, SellerID: bill.SellerID}); err != nil {
			return err
		}
	}
	seller := d.GetParties().GetSeller()
	m := mailer.Email{
		To: row.Address, From: cmp.Or(seller.GetTradeName(), seller.GetName()), ReplyTo: seller.GetEmail(),
		Files: []mailer.File{{Name: paper.FileName(p.Number) + ".pdf", Type: "application/pdf", Data: p.InvoicePaper.Pdf}},
	}
	all := ""
	if s.cfg.PublicURL != "" {
		all = s.cfg.PublicURL + "/panel/bills"
	}
	m.Subject, m.Text = paper.Paper{Details: d}.Email(all)
	if row.Letter != "" {
		m.Subject, m.Text = paper.Paper{Details: d}.Late(late)
	}
	m.Language = d.GetInvoice().GetLanguage()
	if url := d.GetPayUrl(); url != "" && strings.Contains(m.Text, url) {
		m.Button = mailer.Button{Label: paper.Paper{Details: d}.PayIt(), URL: url}
	}
	err = s.cfg.Send(ctx, brand, m)
	set := db.SetInvoiceEmailParams{ID: id}
	var why *mailer.Error
	switch {
	case err == nil:
		at := s.now()
		set.SentAt = &at
	case errors.As(err, &why):
		set.Problem = why.Reason
	default:
		return err
	}
	// The email is on its way, or not, whatever happens here.
	if saved := q.SetInvoiceEmail(context.WithoutCancel(ctx), set); saved != nil {
		s.log.ErrorContext(ctx, "write down what became of a bill's email", "error", saved)
	}
	if err == nil && row.Letter != "" {
		if saved := s.letterSent(context.WithoutCancel(ctx), row, late); saved != nil {
			s.log.ErrorContext(ctx, "write down that a letter about a late bill went out", "error", saved)
		}
	}
	return err
}

// readPaper returns the file of a paper, of one customer or of any.
func (s *Service) readPaper(ctx context.Context, customer *uuid.UUID, id uuid.UUID, format billingv1.PaperFormat) (*billingv1.Paper, error) {
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a paper", err)
	}
	if i, err := q.GetInvoice(ctx, id); err == nil && !auth.FirmsFrom(ctx).Shows(i.SellerID) {
		return nil, errNoInvoice
	}
	p, err := q.GetPaper(ctx, db.GetPaperParams{InvoiceID: id, CustomerID: customer})
	if store.IsNotFound(err) {
		// Customers do not hear of drafts.
		if i, err := q.GetInvoice(ctx, id); err == nil && i.Number == nil && staff(ctx) && (customer == nil || i.CustomerID != nil && *i.CustomerID == *customer) {
			return nil, errNoPaper
		}
		return nil, errNoInvoice
	}
	if err != nil {
		return nil, s.fail(ctx, "read a paper", err)
	}
	name := paper.FileName(p.Number)
	switch format {
	case billingv1.PaperFormat_PAPER_FORMAT_XML:
		if len(p.InvoicePaper.Data) == 0 {
			return nil, errNoData
		}
		return &billingv1.Paper{Name: name + ".xml", Type: "application/xml", Content: p.InvoicePaper.Data}, nil
	case billingv1.PaperFormat_PAPER_FORMAT_PDF, billingv1.PaperFormat_PAPER_FORMAT_UNSPECIFIED:
		return &billingv1.Paper{Name: name + ".pdf", Type: "application/pdf", Content: p.InvoicePaper.Pdf}, nil
	}
	return nil, form.Invalid("choose PDF or XML")
}

// ReadPaper implements the InvoiceService.
func (s *Service) ReadPaper(ctx context.Context, req *billingv1.ReadPaperRequest) (*billingv1.ReadPaperResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	p, err := s.readPaper(ctx, &customer, id, req.GetFormat())
	if err != nil {
		return nil, err
	}
	return &billingv1.ReadPaperResponse{Paper: p}, nil
}

// ReadAnyPaper implements the InvoiceService.
func (s *Service) ReadAnyPaper(ctx context.Context, req *billingv1.ReadAnyPaperRequest) (*billingv1.ReadAnyPaperResponse, error) {
	id, err := uuid.Parse(req.GetInvoiceId())
	if err != nil {
		return nil, errNoInvoice
	}
	p, err := s.readPaper(ctx, nil, id, req.GetFormat())
	if err != nil {
		return nil, err
	}
	return &billingv1.ReadAnyPaperResponse{Paper: p}, nil
}

// emailMessages are the emails with a paper, for the staff.
func emailMessages(rows []db.InvoiceEmail) []*billingv1.InvoiceEmail {
	out := make([]*billingv1.InvoiceEmail, len(rows))
	for i, r := range rows {
		out[i] = &billingv1.InvoiceEmail{Address: r.Address, AskedAt: timestamppb.New(r.AskedAt), Problem: r.Problem, Letter: letterSteps[r.Letter]}
		if r.SentAt != nil {
			out[i].SentAt = timestamppb.New(*r.SentAt)
		}
	}
	return slices.Clip(out)
}
