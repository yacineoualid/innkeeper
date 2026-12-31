// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	kindInvoice    = "invoice"
	kindCreditNote = "credit_note"

	maxFooter     = 1000
	maxDueDays    = 180
	usualDueDays  = 14
	usualLead     = 14
	usualRemind   = 45
	usualFirst    = 3
	usualSuspend  = 14
	usualEnd      = 45
	usualRemove   = 30
	usualDigits   = 4
	usualInvoices = "INV-{year}-"
	usualCredits  = "CN-{year}-" //nolint:gosec // credit notes, and no credentials
	yearWord      = "{year}"
)

// Words before a number have what is safe in a file's name and in a transfer's text.
var prefixLike = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,20}$`)

var errNoSeller = connect.NewError(connect.CodeFailedPrecondition, "say who sells first, under Seller and taxes")

// settings is what holds for all bills of a seller.
type settings struct {
	dueDays int32
	footer  string
	// language is that of papers, and zone where a day begins; empty for that of the country.
	language string
	zone     string
	// automatic says that what customers have is billed by itself, so many days before a
	// period begins.
	automatic bool
	lead      int
	// restored is the time of the backup from which Innkeeper was put back since.
	restored *time.Time
	// leaveEarly lets consumers leave after their first period with a month's notice.
	leaveEarly bool
	// allBack gives whoever withdraws all back, also for the days on which they had it.
	allBack bool
	// remindDays is how many days before a long period begins its customer is reminded, 0 for
	// never, and remindShort whether consumers hear twice a year of the rest.
	remindDays  int
	remindShort bool
	// lateFrom is the day from which on customers are written to about bills that are late, nil
	// for not at all, and firstLetter how many days after a bill was due that begins.
	lateFrom    *time.Time
	firstLetter int
	// suspendAfter is how many days after that letter projects are suspended, 0 for never.
	suspendAfter int
	// transfersTo is the day until which the books know what came to the bank. toldOldBooks and
	// toldWeek are the days on which the staff heard last that they do not, and of what comes.
	transfersTo, toldOldBooks, toldWeek *time.Time
	// endAfter is how many days after that the products on a late bill end, 0 for never.
	endAfter int
	// removeFrom is the day from which on projects whose product has ended are removed, nil for
	// not at all, and removeAfter how many days after the end.
	removeFrom  *time.Time
	removeAfter int
	updated     *time.Time
	series      map[string]db.InvoiceSeries
	// place is the time zone in which a day begins.
	place *time.Location
}

// readSettings returns what somebody saved, or what is usual. The prefix and the next number
// that the setup asked for are the beginning.
func readSettings(ctx context.Context, q *db.Queries, seller db.Seller, now time.Time) (settings, error) {
	out := settings{dueDays: usualDueDays, language: paper.Usual, lead: usualLead, leaveEarly: true, remindDays: usualRemind, remindShort: true, firstLetter: usualFirst, suspendAfter: usualSuspend, endAfter: usualEnd, removeAfter: usualRemove, series: map[string]db.InvoiceSeries{}}
	row, err := q.GetBillingSettings(ctx, seller.ID)
	if err == nil {
		out.dueDays, out.footer, out.language, out.zone, out.updated = row.DueDays, row.Footer, row.Language, row.TimeZone, &row.UpdatedAt
		out.automatic, out.lead, out.restored = row.Automatic, int(row.LeadDays), row.RestoredFrom
		out.allBack = row.AllBack
		out.leaveEarly, out.remindDays, out.remindShort = row.LeaveEarly, int(row.RemindDays), row.RemindShort
		out.lateFrom, out.firstLetter, out.suspendAfter = row.LateFrom, int(row.FirstLetter), int(row.SuspendAfter)
		out.endAfter, out.removeFrom, out.removeAfter = int(row.EndAfter), row.RemoveFrom, int(row.RemoveAfter)
		out.transfersTo, out.toldOldBooks, out.toldWeek = row.TransfersTo, row.OldBooksToldOn, row.WeekToldOn
	} else if !store.IsNotFound(err) {
		return out, err
	}
	out.place = period.Zone(out.zone, seller.Country)
	saved, err := q.ListInvoiceSeries(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, s := range saved {
		out.series[s.Kind] = s
	}
	for kind, prefix := range map[string]string{kindInvoice: usualInvoices, kindCreditNote: usualCredits} {
		if _, ok := out.series[kind]; ok {
			continue
		}
		s := db.InvoiceSeries{SellerID: seller.ID, Kind: kind, Prefix: prefix, Digits: usualDigits, Next: 1}
		if kind == kindInvoice {
			b, err := setup.Business(ctx, q)
			if err != nil {
				return out, err
			}
			if p := b.GetInvoicePrefix(); p != "" && prefixLike.MatchString(strings.ReplaceAll(p, yearWord, "")) {
				s.Prefix = p
			}
			if next := b.GetInvoiceNextNumber(); next > 1 && next < 1_000_000_000 {
				s.Next = int64(next)
			}
		}
		if strings.Contains(s.Prefix, yearWord) {
			s.Year = int32(dayOf(out, seller, now).Year()) //nolint:gosec // a year
		}
		out.series[kind] = s
	}
	return out, nil
}

// numberOf writes a number as papers have it.
func numberOf(prefix string, digits int32, n int64, year int) string {
	return strings.ReplaceAll(prefix, yearWord, strconv.Itoa(year)) + fmt.Sprintf("%0*d", digits, n)
}

func seriesMessage(s db.InvoiceSeries, today time.Time) *billingv1.NumberSeries {
	next := s.Next
	if s.Year != 0 && int(s.Year) != today.Year() {
		next = 1 // another year has begun
	}
	return &billingv1.NumberSeries{Prefix: s.Prefix, Digits: uint32(s.Digits), Next: uint64(next), Example: numberOf(s.Prefix, s.Digits, next, today.Year())} //nolint:gosec // above zero, says the database
}

func (s settings) message(today time.Time) *billingv1.BillingSettings {
	out := &billingv1.BillingSettings{
		Invoices: seriesMessage(s.series[kindInvoice], today), CreditNotes: seriesMessage(s.series[kindCreditNote], today),
		DueDays: uint32(s.dueDays), Footer: s.footer, Language: s.language, TimeZone: s.zone, //nolint:gosec // 0 to 180, says the database
	}
	if s.updated != nil {
		out.UpdatedAt = timestamppb.New(*s.updated)
	}
	return out
}

// ReadBillingSettings implements the BillingSettingsService.
func (s *Service) ReadBillingSettings(ctx context.Context, _ *billingv1.ReadBillingSettingsRequest) (*billingv1.ReadBillingSettingsResponse, error) {
	q, now := s.store.Queries(), s.now()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read how bills are numbered", err)
	}
	seller, err := sellers.Asked(ctx, q)
	if store.IsNotFound(err) {
		return nil, errNoSeller
	}
	var got settings
	if err == nil {
		got, err = readSettings(ctx, q, seller, now)
	}
	if err != nil {
		return nil, s.fail(ctx, "read how bills are numbered", err)
	}
	today := dayOf(got, seller, now)
	return &billingv1.ReadBillingSettingsResponse{Settings: got.message(today), Rule: ruleOf(seller.Country), Today: timestamppb.New(today)}, nil
}

// parseSeries reads how papers are numbered. Whoever saves it says of which seller.
func parseSeries(what string, in *billingv1.NumberSeries, now time.Time) (db.SaveInvoiceSeriesParams, error) {
	out := db.SaveInvoiceSeriesParams{SellerID: uuid.Nil, Prefix: strings.TrimSpace(in.GetPrefix()), Now: now}
	if !prefixLike.MatchString(strings.ReplaceAll(out.Prefix, yearWord, "")) || strings.Count(out.Prefix, yearWord) > 1 {
		return out, form.Invalid("%s: enter up to 20 letters, digits, dots, hyphens and slashes before the number, and {year} once at most", what)
	}
	if in.GetDigits() < 1 || in.GetDigits() > 10 {
		return out, form.Invalid("%s: a number has 1 to 10 digits", what)
	}
	if in.GetNext() < 1 || in.GetNext() > 999_999_999 {
		return out, form.Invalid("%s: the next number is between 1 and 999,999,999", what)
	}
	out.Digits, out.Next = int32(in.GetDigits()), int64(in.GetNext()) //nolint:gosec // looked at above
	return out, nil
}

// SaveBillingSettings implements the BillingSettingsService.
func (s *Service) SaveBillingSettings(ctx context.Context, req *billingv1.SaveBillingSettingsRequest) (*billingv1.SaveBillingSettingsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now, in := s.now(), req.GetSettings()
	invoices, err := parseSeries("Bills", in.GetInvoices(), now)
	if err != nil {
		return nil, err
	}
	credits, err := parseSeries("Credit notes", in.GetCreditNotes(), now)
	if err != nil {
		return nil, err
	}
	invoices.Kind, credits.Kind = kindInvoice, kindCreditNote
	if in.GetDueDays() > maxDueDays {
		return nil, form.Invalid("customers can have %d days to pay at most", maxDueDays)
	}
	footer, err := form.Paragraphs("what stands at the end", in.GetFooter(), maxFooter)
	if err != nil {
		return nil, err
	}
	language, zone := in.GetLanguage(), strings.TrimSpace(in.GetTimeZone())
	if language == "" {
		language = paper.Usual
	}
	if !paper.Known(language) {
		return nil, form.Invalid("bills come in these languages: %s", strings.Join(paper.Languages(), ", "))
	}
	if _, err := time.LoadLocation(zone); err != nil || strings.EqualFold(zone, "local") {
		return nil, form.Invalid("enter a time zone such as Europe/Berlin, or leave it empty for that of your country")
	}
	var out settings
	var today time.Time
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		// It also keeps two from saving at once.
		i, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if err := form.Opened(i.Profile); err != nil {
			return err
		}
		seller, err := sellers.Asked(ctx, q)
		if store.IsNotFound(err) {
			return errNoSeller
		}
		if err != nil {
			return err
		}
		today = period.DayIn(period.Zone(zone, seller.Country), now)
		for _, series := range []db.SaveInvoiceSeriesParams{invoices, credits} {
			series.SellerID = seller.ID
			if strings.Contains(series.Prefix, yearWord) {
				series.Year = int32(today.Year()) //nolint:gosec // a year
			}
			if err := q.SaveInvoiceSeries(ctx, series); err != nil { // it holds the row, so no number is given meanwhile
				return err
			}
			words := strings.ReplaceAll(series.Prefix, yearWord, strconv.Itoa(today.Year()))
			highest, err := q.HighestInvoiceNumber(ctx, db.HighestInvoiceNumberParams{SellerID: seller.ID, Prefix: words, Pattern: strings.ReplaceAll(words, "_", `\_`) + "%"})
			if err != nil {
				return err
			}
			if highest >= series.Next {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("%s was given already: the next number is %d or above", numberOf(series.Prefix, series.Digits, highest, today.Year()), highest+1))
			}
		}
		if err := q.SaveBillingSettings(ctx, db.SaveBillingSettingsParams{SellerID: seller.ID, DueDays: int32(in.GetDueDays()), Footer: footer, Language: language, TimeZone: zone, Now: now}); err != nil { //nolint:gosec // looked at above
			return err
		}
		if out, err = readSettings(ctx, q, seller, now); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionBillingSettingsSaved, "seller", seller.ID, now, map[string]string{
			"invoices": seriesMessage(out.series[kindInvoice], today).GetExample(), "credit_notes": seriesMessage(out.series[kindCreditNote], today).GetExample(),
			"due_days": strconv.Itoa(int(out.dueDays)), "language": language, "time_zone": zone,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "save how bills are numbered", err)
	}
	return &billingv1.SaveBillingSettingsResponse{Settings: out.message(today)}, nil
}

// takeNumber gives a paper the number that comes next. Nobody else gets it, and if the
// transaction fails, it is still free: there is never a gap. Today is the day on it.
func takeNumber(ctx context.Context, q *db.Queries, seller db.Seller, kind string, today, now time.Time) (string, error) {
	if _, err := q.LockSeller(ctx, seller.ID); err != nil {
		return "", err
	}
	year := int32(today.Year()) //nolint:gosec // a year
	row, err := q.TakeInvoiceNumber(ctx, db.TakeInvoiceNumberParams{SellerID: seller.ID, Kind: kind, Year: year, Now: now})
	if store.IsNotFound(err) {
		// Nobody saved how they are numbered.
		all, err := readSettings(ctx, q, seller, now)
		if err != nil {
			return "", err
		}
		first := all.series[kind]
		if err := q.SaveInvoiceSeries(ctx, db.SaveInvoiceSeriesParams{SellerID: seller.ID, Kind: kind, Prefix: first.Prefix, Digits: first.Digits, Next: first.Next, Year: first.Year, Now: now}); err != nil {
			return "", err
		}
		row, err = q.TakeInvoiceNumber(ctx, db.TakeInvoiceNumberParams{SellerID: seller.ID, Kind: kind, Year: year, Now: now})
		if err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	return numberOf(row.Prefix, row.Digits, row.Number, today.Year()), nil
}

// dayOf is the day of a seller's papers now.
func dayOf(s settings, seller db.Seller, now time.Time) time.Time {
	return period.DayIn(period.Zone(s.zone, seller.Country), now)
}
