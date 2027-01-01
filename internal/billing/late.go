// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	"github.com/yacineoualid/innkeeper/internal/billing/unpaid"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// When somebody does not pay (ADR-0050): which bills are late, and the letters about them.

const (
	// lettersFrom is the hour from which letters go out, where the seller is. Money is taken
	// before that, so that they know what came of it.
	lettersFrom = 9
	// lettersCount is how many days letters count, if the bill was paid meanwhile and the
	// bank took the money back.
	lettersCount = 60
	mostFirst    = 60
	mostSuspend  = 90
	// stopsUntil is the hour until which projects are suspended, where the seller is, so that
	// nobody finds their site closed in the evening.
	stopsUntil = 16
	// oldBooks is how many days the books may be behind the bank: over a weekend, nothing
	// comes. noAnswer is how long a payment service may be silent.
	oldBooks = 3
	noAnswer = 24 * time.Hour
	// usualLeast is from which sum on projects are suspended, in the smallest unit.
	usualLeast = 500
	// tellAgain is how many days are between two emails to the staff about old books.
	tellAgain = 7

	letterSuspended = "suspended"
	letterGoesOn    = "goes_on"
	letterEnds      = "ends"
	mostMoreTime    = 366
	mostLate        = 500
	maxLateNote     = 300
	// mostBounced is after how many debits that the bank did not pay a bill waits for the money:
	// what is on its way then lets nothing go on any more.
	mostBounced = 2
)

var (
	errNotLate   = connect.NewError(connect.CodeFailedPrecondition, "this bill is not late: it is paid, or there is still time")
	errNoLetters = connect.NewError(connect.CodeFailedPrecondition, "letters need an email relay: add one in the settings first")
	errToldToday = connect.NewError(connect.CodeFailedPrecondition, "they were written to about this bill today: try again tomorrow")

	// letterSteps are the letters, by their names in the database.
	letterSteps = map[string]billingv1.LateStep{
		"first": billingv1.LateStep_LATE_STEP_FIRST_LETTER, "second": billingv1.LateStep_LATE_STEP_SECOND_LETTER, "last": billingv1.LateStep_LATE_STEP_LAST_LETTER,
		letterSuspended: billingv1.LateStep_LATE_STEP_SUSPENDED, letterGoesOn: billingv1.LateStep_LATE_STEP_GOES_ON, letterEnds: billingv1.LateStep_LATE_STEP_ENDS_LETTER,
	}
	letterNames = map[unpaid.Step]string{unpaid.First: "first", unpaid.Second: "second", unpaid.Last: "last"}
	// waits are why nothing at all happens. The other ones only keep projects from being
	// suspended.
	waits = map[billingv1.LateWait]*connect.Error{
		billingv1.LateWait_LATE_WAIT_MOVING:     connect.NewError(connect.CodeFailedPrecondition, "the money for this bill is on its way"),
		billingv1.LateWait_LATE_WAIT_DISPUTED:   connect.NewError(connect.CodeFailedPrecondition, "the customer has their bank look at a payment for this bill: answer the bank first"),
		billingv1.LateWait_LATE_WAIT_MORE_TIME:  connect.NewError(connect.CodeFailedPrecondition, "you gave them more time for this bill: take that back first"),
		billingv1.LateWait_LATE_WAIT_OTHER_BILL: connect.NewError(connect.CodeFailedPrecondition, "what this bill is for is suspended for another bill already. Once that is paid, they are written to about this one"),
		billingv1.LateWait_LATE_WAIT_GONE:       connect.NewError(connect.CodeFailedPrecondition, "somebody else looks after them by now: write to them yourself about it"),
		billingv1.LateWait_LATE_WAIT_LEFT_OUT:   connect.NewError(connect.CodeFailedPrecondition, "you leave this customer out: take that back first"),
	}
)

// late is a bill that is not paid in time, and what comes next.
type late struct {
	db.LateBillsRow
	bill  unpaid.Bill
	rules unpaid.Rules
	step  unpaid.Step
	on    time.Time
	wait  billingv1.LateWait
	// small says that it is about so small a sum that nothing is suspended for it, and then whether it is so
	// once the time is over that the staff gave.
	small, then bool
	bought
}

// bought is what a bill is for: projects, and that somebody is a reseller (ADR-0068, decision 14). Nil for
// nobody.
type bought struct {
	projects []db.ProjectsOfBillsRow
	reseller *db.ResellersOfBillsRow
}

// any reports whether there is something that can be suspended.
func (b bought) any() bool { return len(b.projects) > 0 || b.reseller != nil }

// stands reports whether all of it is suspended for a bill already.
func (b bought) stands() bool {
	runs := func(p db.ProjectsOfBillsRow) bool { return !p.Stands }
	return b.any() && (b.reseller == nil || b.reseller.Stands) && !slices.ContainsFunc(b.projects, runs)
}

// text names it, for the staff.
func (b bought) text() string {
	names := make([]string, len(b.projects))
	for i, p := range b.projects {
		names[i] = p.Name
	}
	if b.reseller != nil {
		names = append(names, "what they change as a reseller")
	}
	return strings.Join(names, ", ")
}

// boughtWith reads what bills are for.
func boughtWith(ctx context.Context, q *db.Queries, bills []uuid.UUID) (map[uuid.UUID]bought, error) {
	projects, err := q.ProjectsOfBills(ctx, bills)
	if err != nil {
		return nil, err
	}
	resellers, err := q.ResellersOfBills(ctx, bills)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bought{}
	for _, p := range projects {
		b := out[p.InvoiceID]
		b.projects = append(b.projects, p)
		out[p.InvoiceID] = b
	}
	for _, r := range resellers {
		b := out[r.InvoiceID]
		b.reseller = &r
		out[r.InvoiceID] = b
	}
	return out, nil
}

// quiet reports whether nothing at all happens about it now, not even a letter.
func (l late) quiet() bool { return waits[l.wait] != nil }

// lateBills returns the bills that are late today, of all customers or of one. If letters are
// off, it is as if they were turned on today.
func (s *Service) lateBills(ctx context.Context, q *db.Queries, seller db.Seller, set settings, customer *uuid.UUID, now time.Time) ([]late, error) {
	today := dayOf(set, seller, now)
	rows, err := q.LateBills(ctx, db.LateBillsParams{SellerID: seller.ID, Today: today, CustomerID: customer})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	sums, err := q.LateSums(ctx, seller.ID)
	if err != nil {
		return nil, err
	}
	least := map[string]int64{}
	for _, l := range sums {
		least[l.Currency] = l.Least
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	what, err := boughtWith(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rules := unpaid.Rules{From: today, First: set.firstLetter, Suspend: set.suspendAfter, End: set.endAfter}
	if set.lateFrom != nil {
		rules.From = *set.lateFrom
	}

	type account struct {
		customer uuid.UUID
		currency string
	}
	owed := map[account]int64{}
	out := make([]late, len(rows))
	for i, r := range rows {
		l := late{LateBillsRow: r, rules: rules, bought: what[r.ID]}
		switch {
		case r.Gone:
			l.wait = billingv1.LateWait_LATE_WAIT_GONE
		case r.LeftOut:
			l.wait = billingv1.LateWait_LATE_WAIT_LEFT_OUT
		// Whoever is suspended is not written to meanwhile, whichever debit it is.
		case r.Moving && (r.Bounced < mostBounced || r.SuspendedOn != nil):
			l.wait = billingv1.LateWait_LATE_WAIT_MOVING
		case r.Disputed:
			l.wait = billingv1.LateWait_LATE_WAIT_DISPUTED
		case r.MoreUntil != nil && !r.MoreUntil.Before(today):
			l.wait = billingv1.LateWait_LATE_WAIT_MORE_TIME
		default:
			owed[account{r.CustomerID, r.Currency}] += r.Owed
		}
		out[i] = l
	}
	var blocked billingv1.LateWait
	looked := false
	for i := range out {
		l := &out[i]
		most, ok := least[l.Currency]
		if !ok {
			most = usualLeast
		}
		// All that is late counts together. A small part that is missing of a bill does not.
		late := owed[account{l.CustomerID, l.Currency}]
		l.small, l.then = late < most || l.Owed < l.Gross/10, late+l.Owed < most || l.Owed < l.Gross/10
		l.bill = unpaid.Bill{
			Due: l.DueOn, More: l.MoreUntil, First: l.FirstOn, Second: l.SecondOn, Last: l.LastOn, Told: l.ToldOn,
			Suspends: l.any() && !l.small, On: l.SuspendOn, Said: l.SaidOn,
		}
		if l.LostAt.Unix() > 0 {
			lost := period.DayIn(set.place, l.LostAt)
			l.bill.Lost = &lost
		}
		l.step, l.on = rules.Next(l.bill)
		if l.wait == billingv1.LateWait_LATE_WAIT_UNSPECIFIED && l.SuspendedOn == nil && l.stands() {
			l.wait = billingv1.LateWait_LATE_WAIT_OTHER_BILL
		}
		switch {
		case l.EndedOn != nil:
			l.step = unpaid.None
		case l.SuspendedOn != nil:
			if step, on, ok := rules.Ending(*l.SuspendedOn, l.EndSaidOn, l.ToldOn); ok {
				l.step, l.on = step, on
			} else {
				l.step = unpaid.None
			}
		}
		if l.step != unpaid.Suspend && l.step != unpaid.End || l.on.After(today) || l.wait != billingv1.LateWait_LATE_WAIT_UNSPECIFIED {
			continue
		}
		l.on = unpaid.Open(today)
		if !looked {
			if blocked, err = s.blocked(ctx, q, seller, set, now); err != nil {
				return nil, err
			}
			looked = true
		}
		if l.wait = blocked; l.wait == billingv1.LateWait_LATE_WAIT_UNSPECIFIED && l.Transfer {
			l.wait = billingv1.LateWait_LATE_WAIT_TRANSFER
		}
	}
	return out, nil
}

// blocked says why nobody is suspended now, whatever the bill: somebody may have paid, and the
// books do not know it.
func (s *Service) blocked(ctx context.Context, q *db.Queries, seller db.Seller, set settings, now time.Time) (billingv1.LateWait, error) {
	r, err := gateway(ctx, q, seller.ID)
	if err != nil && !errors.Is(err, errNoGateway) {
		return 0, err
	}
	if p := r.PaymentService; err == nil && p.Real && (p.MissedSince != nil || p.NewsAt == nil || now.Sub(*p.NewsAt) > noAnswer) {
		return billingv1.LateWait_LATE_WAIT_NO_ANSWER, nil
	}
	if seller.BankNumber != "" && (set.transfersTo == nil || set.transfersTo.Before(dayOf(set, seller, now).AddDate(0, 0, -oldBooks))) {
		return billingv1.LateWait_LATE_WAIT_OLD_BOOKS, nil
	}
	return billingv1.LateWait_LATE_WAIT_UNSPECIFIED, nil
}

// remindLate writes to customers of a seller whose bills are late, suspends the projects for which nobody
// pays, and writes to the staff about what is theirs to do. One with whom it fails does not
// keep the others from it.
func (s *Service) remindLate(ctx context.Context, seller db.Seller, set settings) error {
	q, now := s.store.Queries(), s.now()
	// Time that was given is over, or a project has another customer: that is no payment, and
	// nobody else looks at it.
	if err := s.tx(ctx, func(pgx.Tx, *db.Queries) error { return nil }); err != nil {
		return err
	}
	hour := now.In(set.place).Hour()
	if set.lateFrom == nil || hour < lettersFrom {
		return nil
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err // the days begin once somebody can be written to
	}
	today := dayOf(set, seller, now)
	all, err := s.lateBills(ctx, q, seller, set, nil, now)
	if err != nil {
		return err
	}
	var failed []error
	var over, nobody []late
	blocked := map[billingv1.LateWait]int{}
	for _, l := range all {
		if l.quiet() || l.EndedOn != nil || l.step != unpaid.None && l.on.After(today) {
			continue
		}
		var err error
		switch {
		case l.step == unpaid.None:
			if l.GaveUpAt == nil && l.SuspendedOn == nil && !l.on.After(today) {
				over = append(over, l)
			}
			continue
		case l.wait != billingv1.LateWait_LATE_WAIT_UNSPECIFIED: // only for what somebody would notice
			blocked[l.wait]++
			continue
		case (l.step == unpaid.Suspend || l.step == unpaid.End) && hour >= stopsUntil:
			continue
		case l.step == unpaid.EndsLetter:
			err = s.sayEnd(ctx, l.CustomerID, l.ID)
		case l.step == unpaid.End:
			err = s.endLate(ctx, l.CustomerID, l.ID)
		case l.step == unpaid.Suspend:
			err = s.stopLate(ctx, l.CustomerID, l.ID)
		default:
			err = s.writeLate(ctx, l.CustomerID, l.ID, nil)
		}
		switch {
		case errors.Is(err, errNobody):
			if l.Problem != errNobody.Message() {
				nobody = append(nobody, l)
			}
		case errors.Is(err, errNotLate), errors.Is(err, errToldToday):
			// somebody was faster
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			failed = append(failed, fmt.Errorf("the bill %s: %w", l.Number, err))
		}
	}
	failed = append(failed, s.tellLate(ctx, seller.ID, over, nobody), s.tellBlocked(ctx, seller, set, blocked, today), s.tellWeek(ctx, seller, set, all, today))
	return errors.Join(failed...)
}

// oneLate returns a bill if it is late. ok is false if not.
func (s *Service) oneLate(ctx context.Context, q *db.Queries, customer, invoice uuid.UUID, now time.Time) (l late, seller db.Seller, set settings, ok bool, err error) {
	if seller, set, err = sellerOf(ctx, q, customer, now); err != nil {
		return l, seller, set, false, err
	}
	all, err := s.lateBills(ctx, q, seller, set, &customer, now)
	i := slices.IndexFunc(all, func(l late) bool { return l.ID == invoice })
	if err != nil || i < 0 {
		return l, seller, set, false, err
	}
	return all[i], seller, set, true, nil
}

// writeLate has the next letter about a bill sent. by is nil for Innkeeper itself, which only
// sends what is due.
func (s *Service) writeLate(ctx context.Context, customer, invoice uuid.UUID, by *form.Caller) error {
	nobody := false
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		now := s.now()
		l, seller, set, ok, err := s.oneLate(ctx, q, customer, invoice, now)
		if err != nil {
			return err
		}
		if !ok {
			return errNotLate
		}
		today := dayOf(set, seller, now)
		if why := waits[l.wait]; why != nil {
			if by == nil {
				return errNotLate // since the list was read, such as by the bill before it
			}
			return why
		}
		if l.ToldOn != nil && !l.ToldOn.Before(today) && l.Problem == "" {
			return errToldToday
		}
		letter := letterNames[l.step]
		if by == nil && (set.lateFrom == nil || letter == "" || l.on.After(today)) {
			return errNotLate
		}
		switch {
		case letter != "":
		case l.SuspendedOn != nil:
			letter = letterSuspended
		default:
			letter = letterNames[unpaid.Last] // the staff want it said once more
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: invoice, CustomerID: customer})
		if err != nil {
			return err
		}
		if err := s.send(ctx, tx, q, i, letter, now); errors.Is(err, errNobody) {
			nobody = true
			return q.CouldNotTell(ctx, db.CouldNotTellParams{InvoiceID: invoice, Today: today, Problem: errNobody.Message()})
		} else if err != nil {
			return err
		}
		if err := q.ToldAbout(ctx, db.ToldAboutParams{InvoiceID: invoice, Today: today}); err != nil {
			return err
		}
		details := map[string]string{"customer": org.Name, "number": l.Number, "letter": letter, "amount": amount(l.Owed, l.Currency).String()}
		if by != nil {
			return by.Record(ctx, q, audit.ActionLateLetter, "invoice", invoice, now, details)
		}
		_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionLateLetter, TargetType: "invoice", TargetID: invoice.String(), Details: details})
		return err
	})
	if err == nil && nobody {
		return errNobody
	}
	return err
}

// letterFor returns what a letter that was asked for is about. If it is not to go out any more,
// it writes down why, and ok is false.
func (s *Service) letterFor(ctx context.Context, q *db.Queries, row db.InvoiceEmail) (about paper.Late, ok bool, err error) {
	about.Letter = letterSteps[row.Letter]
	newer, err := q.NewerLetter(ctx, row.ID)
	if err != nil {
		return about, false, err
	}
	drop := func(why string) (paper.Late, bool, error) {
		return about, false, q.SetInvoiceEmail(ctx, db.SetInvoiceEmailParams{ID: row.ID, Problem: why})
	}
	if newer {
		return drop("It was asked for again since.")
	}
	i, err := q.GetInvoice(ctx, row.InvoiceID)
	if err != nil {
		return about, false, err
	}
	const over = "It was not needed any more when it was to go out."
	if i.CustomerID == nil {
		return drop(over)
	}
	now := s.now()
	l, seller, set, late, err := s.oneLate(ctx, q, *i.CustomerID, row.InvoiceID, now)
	if err != nil {
		return about, false, err
	}
	switch row.Letter {
	case letterSuspended, letterGoesOn, letterEnds:
		stands := late && l.SuspendedOn != nil
		if stands != (row.Letter != letterGoesOn) || late && l.quiet() && row.Letter == letterEnds {
			return drop(over)
		}
		names, err := q.ProjectsSuspendedFor(ctx, row.InvoiceID)
		if err != nil {
			return about, false, err
		}
		for _, p := range names {
			// One that is suspended for something else, too, does not go on.
			if p.Suspended == stands {
				about.Projects = append(about.Projects, p.Name)
			}
		}
		if r, err := q.ResellerStoppedFor(ctx, row.InvoiceID); err != nil {
			return about, false, err
		} else if r.Was && r.Stopped == stands {
			about.Reseller = true
		}
		if len(about.Projects) == 0 && !about.Reseller {
			return drop(over)
		}
		if row.Letter != letterGoesOn && len(about.Projects) > 0 {
			if about.Take, err = s.takeAlong(ctx, q, names[0].ID); err != nil {
				return about, false, err
			}
			if about.Take != "" && len(about.Projects) > 1 {
				about.Take = s.cfg.PublicURL + "/panel"
			}
		}
		if row.Letter == letterEnds {
			day := l.rules.EndsOn(*l.SuspendedOn, dayOf(set, seller, now))
			about.On = &day
			if set.removeFrom != nil && len(about.Projects) > 0 {
				about.RemoveDays = set.removeAfter
			}
		}
		return about, true, nil
	}
	if !late || l.quiet() || l.SuspendedOn != nil || l.EndedOn != nil {
		return drop(over)
	}
	if day, says := l.rules.Says(l.bill, dayOf(set, seller, now)); says {
		about.On = &day
		for _, p := range l.projects {
			about.Projects = append(about.Projects, p.Name)
		}
		about.Reseller = l.reseller != nil
	}
	return about, true, nil
}

// letterSent writes down that a letter went out, and which day it said. The next step counts
// from this day.
func (s *Service) letterSent(ctx context.Context, row db.InvoiceEmail, about paper.Late) error {
	q, now := s.store.Queries(), s.now()
	i, err := q.GetInvoice(ctx, row.InvoiceID)
	if err != nil {
		return err
	}
	seller, set, err := sellerWith(ctx, q, i.SellerID, now)
	if err != nil {
		return err
	}
	sent := db.LetterSentParams{InvoiceID: row.InvoiceID, Letter: row.Letter, Today: dayOf(set, seller, now)}
	if row.Letter != letterEnds {
		sent.Says = about.On
	}
	return q.LetterSent(ctx, sent)
}

// tellLate writes to the staff about bills for which all letters went out, and about customers
// to whom nobody can write.
func (s *Service) tellLate(ctx context.Context, seller uuid.UUID, over, nobody []late) error {
	if len(over)+len(nobody) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var b strings.Builder
		list := func(before string, all []late) {
			if len(all) == 0 {
				return
			}
			b.WriteString(before + "\n\n")
			for i, l := range all {
				if i == 20 {
					b.WriteString("- and " + strconv.Itoa(len(all)-i) + " more\n")
					break
				}
				b.WriteString("- " + l.CustomerName + ": " + amount(l.Owed, l.Currency).String() + " for " + l.Number + "\n")
			}
			b.WriteString("\n")
		}
		list("Three letters went out about these bills, and they are still not paid. Nothing more happens by itself:", over)
		list("These bills are late, and nobody can be written to. Enter an email address in the customer's billing details, or call them:", nobody)
		b.WriteString(s.cfg.PublicURL + "/console/sales/not-paid\n")
		if err := s.tell(ctx, tx, q, seller, "Innkeeper: bills that are not paid", b.String()); err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(over))
		for i, l := range over {
			ids[i] = l.ID
		}
		now := s.now()
		return q.GaveUpOn(ctx, db.GaveUpOnParams{InvoiceIds: ids, Now: &now})
	})
}

// takeable are the bills of a customer that are late, and would be taken with a new way to
// pay: not those for which money is on its way or a bank is asked.
func (s *Service) takeable(ctx context.Context, q *db.Queries, customer uuid.UUID) ([]db.LateBillsRow, error) {
	now := s.now()
	seller, set, err := sellerOf(ctx, q, customer, now)
	if err != nil || !set.automatic {
		return nil, err
	}
	all, err := s.lateBills(ctx, q, seller, set, &customer, now)
	if err != nil {
		return nil, err
	}
	var out []db.LateBillsRow
	for _, l := range all {
		if !l.Moving && !l.Disputed && l.LostAt.Unix() <= 0 {
			out = append(out, l.LateBillsRow)
		}
	}
	return out, nil
}

// takeLate has bills that are late paid with a way that a customer has just had kept. named are
// those that they agreed to.
func (s *Service) takeLate(ctx context.Context, customer uuid.UUID, named []uuid.UUID) error {
	bills, err := s.takeable(ctx, s.store.Queries(), customer)
	if err != nil {
		return err
	}
	var failed []error
	for _, b := range bills {
		if !slices.Contains(named, b.ID) {
			continue
		}
		a, err := s.take(ctx, customer, b.ID, true)
		if err == nil {
			err = s.carryOut(ctx, a)
		}
		var known *connect.Error
		if err != nil && !errors.Is(err, pay.ErrLater) && !errors.As(err, &known) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func dayMessage(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// ahead is all that comes of it from today on if nobody pays.
func (l late) ahead(today time.Time) []unpaid.Day {
	bill, suspended := l.bill, l.SuspendedOn
	switch {
	case l.EndedOn != nil:
		return nil
	case l.wait == billingv1.LateWait_LATE_WAIT_MORE_TIME:
		// Nothing of it counts any more, and it begins anew after that day.
		bill.Suspends, suspended = l.any() && !l.then, nil
	case l.quiet():
		return nil
	}
	return l.rules.Ahead(bill, suspended, l.EndSaidOn, today)
}

// lateSteps are the steps for those who read of them.
var lateSteps = map[unpaid.Step]billingv1.LateStep{
	unpaid.First: billingv1.LateStep_LATE_STEP_FIRST_LETTER, unpaid.Second: billingv1.LateStep_LATE_STEP_SECOND_LETTER, unpaid.Last: billingv1.LateStep_LATE_STEP_LAST_LETTER,
	unpaid.Suspend: billingv1.LateStep_LATE_STEP_SUSPENDED, unpaid.EndsLetter: billingv1.LateStep_LATE_STEP_ENDS_LETTER, unpaid.End: billingv1.LateStep_LATE_STEP_ENDED,
}

// message is a late bill for the staff.
func (l late) message(set settings, tried map[uuid.UUID]db.TriesOfRow, today time.Time) *billingv1.LateBill {
	out := &billingv1.LateBill{
		CustomerId: l.CustomerID.String(), CustomerName: l.CustomerName, InvoiceId: l.ID.String(), Number: l.Number, Owed: units(l.Owed, l.Currency),
		DueOn: timestamppb.New(l.DueOn), Wait: l.wait, MoreUntil: dayMessage(l.MoreUntil), MoreWhy: l.MoreWhy, Problem: l.Problem,
	}
	for _, sent := range []struct {
		name string
		on   *time.Time
	}{{"first", l.FirstOn}, {"second", l.SecondOn}, {"last", l.LastOn}} {
		if sent.on != nil {
			out.Letters = append(out.Letters, &billingv1.LateLetter{Letter: letterSteps[sent.name], SentOn: timestamppb.New(*sent.on)})
		}
	}
	for _, p := range l.projects {
		out.Projects = append(out.Projects, p.Name)
	}
	out.Reseller = l.reseller != nil
	out.Small, out.SuspendedOn, out.EndedOn = l.small, dayMessage(l.SuspendedOn), dayMessage(l.EndedOn)
	for _, a := range l.ahead(today) {
		out.Ahead = append(out.Ahead, &billingv1.LateAhead{Step: lateSteps[a.Step], On: timestamppb.New(a.On)})
	}
	next := lateSteps[l.step]
	if day, ok := l.stops(today); ok {
		out.SuspendOn = timestamppb.New(day)
	}
	if next != billingv1.LateStep_LATE_STEP_UNSPECIFIED && !l.quiet() {
		on := l.on
		if on.Before(today) {
			on = today
		}
		out.Next, out.NextOn = next, timestamppb.New(on)
	}
	if t, ok := tried[l.ID]; ok {
		out.Tries, out.Refusal = uint32(t.Tries), t.Refusal //nolint:gosec // a count
		if on, more := set.tryAgain(t); more && set.automatic && !l.Moving && !l.Disputed {
			if on.Before(today) {
				on = today
			}
			out.TryOn = timestamppb.New(on)
		}
	}
	return out
}

// ListLate implements the LateService.
func (s *Service) ListLate(ctx context.Context, req *billingv1.ListLateRequest) (*billingv1.ListLateResponse, error) {
	var customer *uuid.UUID
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, errNoCustomer
		}
		customer = &id
	}
	q, now := s.store.Queries(), s.now()
	out := &billingv1.ListLateResponse{}
	err := func() error {
		if err := form.Open(ctx, q); err != nil {
			return err
		}
		var seller db.Seller
		var set settings
		var err error
		if customer != nil {
			seller, set, err = sellerOf(ctx, q, *customer, now)
		} else {
			seller, set, err = asked(ctx, q, now)
		}
		if err != nil {
			return err
		}
		if out.Rules, err = lateRules(ctx, q, seller, set); err != nil {
			return err
		}
		out.Transfers, out.TransfersTo = seller.BankNumber != "", dayMessage(set.transfersTo)
		if set.suspendAfter > 0 {
			if out.Blocked, err = s.blocked(ctx, q, seller, set, now); err != nil {
				return err
			}
		}
		if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
			return err
		}
		today := dayOf(set, seller, now)
		all, err := s.lateBills(ctx, q, seller, set, customer, now)
		if err != nil {
			return err
		}
		if out.More = len(all) > mostLate; out.More {
			all = all[:mostLate]
		}
		ids := make([]uuid.UUID, len(all))
		for i, l := range all {
			ids[i] = l.ID
		}
		rows, err := q.TriesOf(ctx, ids)
		if err != nil {
			return err
		}
		tried := map[uuid.UUID]db.TriesOfRow{}
		for _, t := range rows {
			tried[t.InvoiceID] = t
		}
		for _, l := range all {
			out.Bills = append(out.Bills, l.message(set, tried, today))
		}
		without, err := q.ListLeftOut(ctx, db.ListLeftOutParams{SellerID: seller.ID, CustomerID: customer})
		if err != nil {
			return err
		}
		for _, l := range without {
			out.LeftOut = append(out.LeftOut, &billingv1.LeftOut{CustomerId: l.CustomerID.String(), CustomerName: l.CustomerName, Why: l.Why, At: timestamppb.New(l.At)})
		}
		return nil
	}()
	if err != nil {
		return nil, s.fail(ctx, "list what is late", err)
	}
	return out, nil
}

// lateRules are the days, and from which sum on projects are suspended in each currency.
func lateRules(ctx context.Context, q *db.Queries, seller db.Seller, set settings) (*billingv1.LateRules, error) {
	out := &billingv1.LateRules{On: set.lateFrom != nil, FirstLetterDays: uint32(set.firstLetter), Since: dayMessage(set.lateFrom), SuspendDays: uint32(set.suspendAfter), EndDays: uint32(set.endAfter)} //nolint:gosec // up to 365
	sums, err := q.LateSums(ctx, seller.ID)
	if err != nil {
		return nil, err
	}
	least := map[string]int64{}
	for _, l := range sums {
		least[l.Currency] = l.Least
	}
	used, err := q.CurrenciesInUse(ctx, seller.ID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(used, seller.Currency) {
		used = append([]string{seller.Currency}, used...)
	}
	for _, c := range used {
		n, ok := least[c]
		if !ok {
			n = usualLeast
		}
		out.Least = append(out.Least, units(n, c))
	}
	return out, nil
}

// SaveLateRules implements the LateService.
func (s *Service) SaveLateRules(ctx context.Context, req *billingv1.SaveLateRulesRequest) (*billingv1.SaveLateRulesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	rules := req.GetRules()
	if n := rules.GetFirstLetterDays(); n < 1 || n > mostFirst {
		return nil, form.Invalid("the first letter goes out 1 to %d days after a bill was due", mostFirst)
	}
	if n := rules.GetSuspendDays(); n != 0 && n < unpaid.Warning || n > mostSuspend {
		return nil, form.Invalid("projects are suspended %d to %d days after the first letter, or never", unpaid.Warning, mostSuspend)
	}
	if n := rules.GetEndDays(); n != 0 && n < leastEnd || n > mostEnd {
		return nil, form.Invalid("products end %d to %d days after their projects were suspended, or never", leastEnd, mostEnd)
	}
	details := map[string]string{"end_days": strconv.Itoa(int(rules.GetEndDays())), "on": strconv.FormatBool(rules.GetOn()), "first_letter_days": strconv.Itoa(int(rules.GetFirstLetterDays())), "suspend_days": strconv.Itoa(int(rules.GetSuspendDays()))}
	var least []money.Amount
	for _, m := range rules.GetLeast() {
		a, err := form.Amount(m)
		if err != nil {
			return nil, err
		}
		if a.Units() < 0 {
			return nil, form.Invalid("the least sum cannot be below zero")
		}
		least = append(least, a)
		details["least_"+a.Currency()] = a.String()
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, set, err := asked(ctx, q, now)
		if err != nil {
			return err
		}
		save := db.SaveLateRulesParams{SellerID: seller.ID, DueDays: usualDueDays, FirstLetter: int32(rules.GetFirstLetterDays()), SuspendAfter: int32(rules.GetSuspendDays()), EndAfter: int32(rules.GetEndDays()), Now: now} //nolint:gosec // looked at above
		if rules.GetOn() {
			if ok, err := s.cfg.Emails(ctx, q); err != nil {
				return err
			} else if !ok {
				return errNoLetters
			}
			// After a backup, some of what looks late was paid already.
			if r, err := gateway(ctx, q, seller.ID); err == nil && r.PaymentService.MissedSince != nil {
				return errMissed
			} else if err != nil && !errors.Is(err, errNoGateway) {
				return err
			}
			today := dayOf(set, seller, now)
			save.LateFrom = &today
		}
		if err := q.SaveLateRules(ctx, save); err != nil {
			return err
		}
		for _, a := range least {
			if err := q.SaveLateSum(ctx, db.SaveLateSumParams{SellerID: seller.ID, Currency: a.Currency(), Least: a.Units()}); err != nil {
				return err
			}
		}
		if !rules.GetOn() || rules.GetSuspendDays() == 0 {
			if err := q.ForgetDays(ctx, seller.ID); err != nil {
				return err
			}
		}
		return by.Record(ctx, q, audit.ActionLateRules, "seller", seller.ID, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "save what happens to late bills", err)
	}
	s.Wake()
	return &billingv1.SaveLateRulesResponse{}, nil
}

// GiveMoreTime implements the LateService.
func (s *Service) GiveMoreTime(ctx context.Context, req *billingv1.GiveMoreTimeRequest) (*billingv1.GiveMoreTimeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	why, err := form.Line("why they get more time", req.GetWhy(), 0, maxLateNote)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
		if store.IsNotFound(err) || err == nil && (i.Number == nil || i.Kind == kindCreditNote) {
			return errNoInvoice
		}
		if err != nil {
			return err
		}
		seller, set, err := sellerWith(ctx, q, i.SellerID, now)
		if err != nil {
			return err
		}
		if owed, err := owedFor(ctx, q, id); err != nil {
			return err
		} else if owed <= 0 {
			return errNothingOwed
		}
		today, give := dayOf(set, seller, now), db.GiveMoreTimeParams{InvoiceID: id, By: by.User}
		details := map[string]string{"customer": org.Name, "number": *i.Number, "until": "", "why": why}
		if req.GetUntil() != nil {
			until := period.DayIn(time.UTC, req.GetUntil().AsTime())
			if until.Before(today) || until.After(today.AddDate(0, 0, mostMoreTime)) {
				return form.Invalid("choose a day from today on, within a year")
			}
			give.Until, give.Why = &until, why
			details["until"] = until.Format(time.DateOnly)
		}
		if err := q.GiveMoreTime(ctx, give); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionMoreTime, "invoice", id, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "give more time for a bill", err)
	}
	return &billingv1.GiveMoreTimeResponse{}, nil
}

// RemindNow implements the LateService.
func (s *Service) RemindNow(ctx context.Context, req *billingv1.RemindNowRequest) (*billingv1.RemindNowResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	if err := s.writeLate(ctx, customer, id, &by); err != nil {
		return nil, s.fail(ctx, "write about a late bill", err)
	}
	return &billingv1.RemindNowResponse{}, nil
}

// LeaveOut implements the LateService.
func (s *Service) LeaveOut(ctx context.Context, req *billingv1.LeaveOutRequest) (*billingv1.LeaveOutResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	why, err := form.Line("why they are left out", req.GetWhy(), 0, maxLateNote)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if why == "" {
			if n, err := q.TakeIn(ctx, customer); err != nil || n == 0 {
				return err
			}
		} else if err := q.LeaveOut(ctx, db.LeaveOutParams{CustomerID: customer, Why: why, Now: now, By: by.User}); err != nil {
			return err
		}
		// Whichever it is, what was written until now does not count any more.
		if err := q.BeginAnew(ctx, customer); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionLeftOut, "customer", customer, now, map[string]string{"customer": org.Name, "left_out": strconv.FormatBool(why != ""), "why": why})
	})
	if err != nil {
		return nil, s.fail(ctx, "leave a customer out", err)
	}
	return &billingv1.LeaveOutResponse{}, nil
}
