// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1/billingv1connect"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// partSize is how much of a file is sent at once.
const partSize = 256 << 10

// table writes a table as programs for tables read it in a country: where the comma stands
// before the cents, columns are told apart by semicolons.
type table struct {
	*csv.Writer
	comma bool
}

func newTable(w io.Writer, language string) (table, error) {
	t := table{csv.NewWriter(w), language == "de"}
	if t.comma {
		t.Comma = ';'
	}
	t.UseCRLF = true
	// So that they do not take it for the letters of Windows.
	_, err := io.WriteString(w, "\uFEFF")
	return t, err
}

func (t table) amount(n int64, currency string) string {
	text, _, _ := strings.Cut(amount(n, currency).String(), " ")
	return t.point(text)
}

func (t table) point(text string) string {
	if t.comma {
		return strings.Replace(text, ".", ",", 1)
	}
	return text
}

// words leaves no text that a program for tables takes for a formula: names and notes come
// from strangers.
func words(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func dayText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.DateOnly)
}

// ExportBooks implements the BooksService.
func (s *Service) ExportBooks(ctx context.Context, req *billingv1.ExportBooksRequest, stream billingv1connect.BooksServiceExportBooksServerStream) error {
	return s.exportBooks(ctx, req, stream.Send)
}

func (s *Service) exportBooks(ctx context.Context, req *billingv1.ExportBooksRequest, send func(*billingv1.ExportBooksResponse) error) error {
	first, last, err := parseTime(req.GetFirst(), req.GetLast())
	if err != nil {
		return err
	}
	q := s.store.Queries()
	seller, set, err := asked(ctx, q, s.now())
	if err != nil {
		return s.fail(ctx, "read who sells", err)
	}
	out := bufio.NewWriterSize(sender(send), partSize)
	z := zip.NewWriter(out)
	for _, f := range []struct {
		name  string
		write func(context.Context, *db.Queries, uuid.UUID, table, time.Time, time.Time) error
	}{{"bills.csv", writeBills}, {"ledger.csv", writeLedger}} {
		w, err := z.Create(f.name)
		if err != nil {
			return s.fail(ctx, "write the books", err)
		}
		t, err := newTable(w, set.language)
		if err == nil {
			err = f.write(ctx, q, seller.ID, t, first, last)
		}
		if err == nil {
			t.Flush()
			err = t.Error()
		}
		if err != nil {
			return s.fail(ctx, "write the books", err)
		}
	}
	if req.GetPapers() {
		if err := writePapers(ctx, q, seller.ID, z, first, last); err != nil {
			return s.fail(ctx, "write the papers", err)
		}
	}
	if err := z.Close(); err != nil {
		return s.fail(ctx, "write the books", err)
	}
	if err := out.Flush(); err != nil {
		return s.fail(ctx, "send the books", err)
	}
	return nil
}

// sender sends what is written to it.
type sender func(*billingv1.ExportBooksResponse) error

func (s sender) Write(p []byte) (int, error) {
	for part := p; len(part) > 0; {
		n := min(len(part), partSize)
		if err := s(&billingv1.ExportBooksResponse{Part: append([]byte(nil), part[:n]...)}); err != nil {
			return 0, err
		}
		part = part[n:]
	}
	return len(p), nil
}

func writePapers(ctx context.Context, q *db.Queries, seller uuid.UUID, z *zip.Writer, first, last time.Time) error {
	all, err := q.PapersOfTime(ctx, db.PapersOfTimeParams{SellerID: seller, First: first, Last: last})
	if err != nil {
		return err
	}
	for _, p := range all {
		// One after the other: they may be thousands.
		file, err := q.GetPaper(ctx, db.GetPaperParams{InvoiceID: p.ID})
		if err != nil {
			return err
		}
		// They are packed inside.
		w, err := z.CreateHeader(&zip.FileHeader{Name: "papers/" + paper.FileName(p.Number) + ".pdf", Method: zip.Store, Modified: file.InvoicePaper.MadeAt})
		if err != nil {
			return err
		}
		if _, err := w.Write(file.InvoicePaper.Pdf); err != nil {
			return err
		}
	}
	return nil
}

func writeBills(ctx context.Context, q *db.Queries, seller uuid.UUID, t table, first, last time.Time) error {
	rows, err := q.BooksOfPapers(ctx, db.BooksOfPapersParams{SellerID: seller, First: first, Last: last})
	if err != nil {
		return err
	}
	if err := t.Write([]string{
		"number", "kind", "date", "due", "corrects", "customer", "customer_country", "customer_tax_number", "from", "to",
		"sale", "tax_country", "tax_name", "tax_rate", "currency", "net", "tax", "gross", "home_currency", "home_rate",
	}); err != nil {
		return err
	}
	for _, r := range rows {
		both := &billingv1.Parties{}
		if err := protojson.Unmarshal(r.Parties, both); err != nil {
			return err
		}
		// What takes a bill back is below zero, so that a column can be added up.
		sign := int64(1)
		if r.Kind == kindCreditNote {
			sign = -1
		}
		rate := ""
		if r.HomeRate > 0 {
			rate = t.point(rateText(r.HomeRate))
		}
		if err := t.Write([]string{
			words(r.Number), r.Kind, dayText(&r.IssuedOn), dayText(r.DueOn), words(r.CorrectsNumber), words(both.GetBuyer().GetName()), r.BuyerCountry, words(both.GetBuyer().GetTaxNumber()), r.PeriodFrom, r.PeriodTo,
			r.TaxKind, r.TaxCountry, words(r.TaxName), t.point(strings.TrimSuffix(tax.Rate(r.Rate).String(), "%")), r.Currency, t.amount(sign*r.Net, r.Currency), t.amount(sign*r.Tax, r.Currency), t.amount(sign*(r.Net+r.Tax), r.Currency),
			r.HomeCurrency, rate,
		}); err != nil {
			return err
		}
	}
	return nil
}

func writeLedger(ctx context.Context, q *db.Queries, seller uuid.UUID, t table, first, last time.Time) error {
	rows, err := q.BooksOfLedger(ctx, db.BooksOfLedgerParams{SellerID: seller, First: first, Last: last})
	if err != nil {
		return err
	}
	if err := t.Write([]string{"movement", "date", "kind", "account", "customer", "bill", "currency", "debit", "credit", "note"}); err != nil {
		return err
	}
	number, movement := 0, ""
	for _, r := range rows {
		if id := r.Movement.String(); id != movement {
			movement = id
			number++
		}
		debit, credit := "", ""
		if r.Amount > 0 {
			debit = t.amount(r.Amount, r.Currency)
		} else {
			credit = t.amount(-r.Amount, r.Currency)
		}
		on := r.HappenedAt.UTC()
		if err := t.Write([]string{strconv.Itoa(number), dayText(&on), r.Kind, r.Account, words(r.Customer), words(r.Number), r.Currency, debit, credit, words(r.Note)}); err != nil {
			return err
		}
	}
	return nil
}
