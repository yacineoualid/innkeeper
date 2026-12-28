// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) removal(on bool, days uint32) {
	h.t.Helper()
	_, err := h.s.SaveRemoval(h.ctx, &billingv1.SaveRemovalRequest{Remove: on, RemoveDays: days})
	h.ok("say when projects are removed", err)
}

func (h *harness) ended() []*billingv1.EndedProject {
	h.t.Helper()
	r, err := h.s.ListEnded(h.ctx, &billingv1.ListEndedRequest{})
	h.ok("list what has ended", err)
	return r.GetProjects()
}

// hears counts what the staff heard with some words in the subject.
func (h *harness) hears(words string) (n int) {
	for _, s := range h.told {
		if strings.Contains(s, words) {
			n++
		}
	}
	return n
}

// TestTwoMonthsWithoutPaying goes from the first letter to the day on which the project is
// removed.
func TestTwoMonthsWithoutPaying(t *testing.T) {
	h, project, bill := shop(t)
	h.place = true
	h.ownedBy(h.anna, "anna@bakery.example")
	h.removal(true, 30)
	h.until("2027-02-04")
	h.mailed("bills@bakery.example", "Suspended, as invoice", "You can take your data along, also without paying: https://panel.example.com/panel/projects/"+project.String()+"/backups")
	if got := h.late(h.anna)[0]; got.GetNext() != billingv1.LateStep_LATE_STEP_ENDS_LETTER || dayAt(got.GetNextOn()) != "2027-03-14" {
		t.Errorf("after it is suspended: %v", got)
	}
	n := len(h.sent)
	h.until("2027-03-13")
	if len(h.sent) != n {
		t.Errorf("before the letter: %s", h.subjects(n))
	}
	h.until("2027-03-14")
	h.mailed("bills@bakery.example", "Your contract ends, as invoice "+bill.GetNumber()+" is not paid", "If it is still not paid on 22 March 2027, the contract for your project shop ends on that day. 30 days later, all that is in there is removed.",
		"You can take your data along")
	if got := h.late(h.anna)[0]; got.GetNext() != billingv1.LateStep_LATE_STEP_ENDED || dayAt(got.GetNextOn()) != "2027-03-22" {
		t.Errorf("after the letter: %v", got)
	}
	h.until("2027-03-21")
	if h.why(project) != "unpaid" || len(h.ended()) != 0 {
		t.Fatalf("too early: %q", h.why(project))
	}
	h.until("2027-03-22") // Monday
	if h.why(project) != "ended" {
		t.Fatalf("it is suspended for %q", h.why(project))
	}
	h.lastLetter("Your contract has ended: Small (shop)", "ended on 22 March 2027, as invoice "+bill.GetNumber()+" was not paid", "still owed", "you can take it along: https://panel.example.com/panel/projects/", "removed around 21 April 2027")
	if h.hears("a contract of Annas Bakery has ended, as nobody paid") != 1 {
		t.Errorf("the staff heard %q", h.told)
	}
	if got := h.subjects(n); strings.Contains(got, "goes on") {
		t.Errorf("they read that it goes on: %s", got)
	}
	for _, l := range h.late(h.anna) {
		if l.GetInvoiceId() == bill.GetId() && (dayAt(l.GetEndedOn()) != "2027-03-22" || l.GetNext() != 0 || l.GetOwed().GetUnits() != 1190) {
			t.Errorf("the bill: %v", l)
		}
	}
	// Paying the old bill does not bring the contract back, and they cannot order more before.
	owes, err := h.st.Queries().CustomerOwes(t.Context(), h.anna)
	if h.ok("ask whether they owe", err); !owes {
		t.Error("they can order more")
	}
	h.pay(h.anna, 1190, bill.GetId())
	if h.why(project) != "ended" {
		t.Errorf("after they paid it is suspended for %q", h.why(project))
	}

	if e := h.ended(); len(e) != 1 || e[0].GetName() != "shop" || dayAt(e[0].GetEndedOn()) != "2027-03-22" || dayAt(e[0].GetRemoveOn()) != "2027-04-21" || e[0].GetSaidOn() != nil {
		t.Errorf("what has ended: %v", e)
	}
	wrote := len(h.wrote)
	h.until("2027-04-13")
	if len(h.wrote) != wrote {
		t.Errorf("too early: %s", h.wrote[wrote:])
	}
	h.until("2027-04-14")
	h.lastLetter("Your project shop will be removed on 21 April 2027", "The contract for your project shop ended on 22 March 2027. On 21 April 2027, we will remove it", "mailboxes with their messages", "also without paying: https://", "a last backup for 30 days")
	h.until("2027-04-20")
	if len(h.leave) != 0 {
		t.Fatal("it is removed too early")
	}
	h.until("2027-04-21")
	if !slices.Equal(h.leave, []uuid.UUID{project}) || len(h.wrote) != wrote+1 {
		t.Errorf("to be removed: %v", h.leave)
	}
	h.whole(3)
	if len(h.leave) != 1 {
		t.Errorf("it is removed %d times", len(h.leave))
	}
	if h.hears("what will be suspended, ended or removed this week") < 3 {
		t.Errorf("the staff heard %q", h.told)
	}
	h.endedBy("unpaid")
}

func TestPaidBeforeTheEnd(t *testing.T) {
	h, project, bill := shop(t)
	h.until("2027-03-15")
	h.pay(h.anna, 1190, bill.GetId())
	if h.why(project) != "" {
		t.Fatal("it does not go on")
	}
	h.whole(20)
	if len(h.ended()) != 0 || h.subscription(h.anna).GetEndedAt() != nil {
		t.Error("it has ended, though it was paid")
	}
	// Never is never.
	h, project, _ = shop(t)
	for days, words := range map[uint32]string{13: "14 to 365", 366: "14 to 365"} {
		_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, EndDays: days}})
		h.code("other days", err, connect.CodeInvalidArgument, words)
	}
	_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14}})
	h.ok("never end anything", err)
	h.until("2027-06-01")
	if h.why(project) != "unpaid" || strings.Contains(h.subjects(0), "ends") {
		t.Errorf("it is suspended for %q: %s", h.why(project), h.subjects(0))
	}
}

// TestOldBooksKeepItFromEnding has the books fall behind the bank before the end.
func TestOldBooksKeepItFromEnding(t *testing.T) {
	h, project, _ := shop(t)
	h.until("2027-03-15")
	h.days(10)
	if h.why(project) != "unpaid" {
		t.Fatalf("it is suspended for %q", h.why(project))
	}
	if got := h.late(h.anna)[0]; got.GetWait() != billingv1.LateWait_LATE_WAIT_OLD_BOOKS || got.GetNext() != billingv1.LateStep_LATE_STEP_ENDED {
		t.Errorf("with old books: %v", got)
	}
	h.whole(1) // Friday
	h.whole(3)
	if h.why(project) != "ended" {
		t.Errorf("with new books, it is suspended for %q", h.why(project))
	}
}

// TestOnlyAnExtraIsNotPaid ends the extra, and lets the project go on.
func TestOnlyAnExtraIsNotPaid(t *testing.T) {
	h, project, _ := shop(t)
	extra, more := h.product("extra", "Backup", "month", 1000, 0)
	h.give(h.anna, extra, more, project.String())
	h.run()
	pays := func() {
		for _, b := range h.bills(h.anna) {
			hosting := slices.ContainsFunc(b.GetLines(), func(l *billingv1.InvoiceLine) bool { return strings.HasPrefix(l.GetDescription(), "Small") })
			if o := b.GetInvoice().GetOwed().GetUnits(); hosting && o > 0 {
				h.pay(h.anna, o, b.GetInvoice().GetId())
			}
		}
	}
	for h.now.Format(time.DateOnly) < "2027-03-20" {
		pays()
		h.whole(1)
	}
	if h.why(project) != "unpaid" {
		t.Fatalf("it is suspended for %q", h.why(project))
	}
	h.whole(5)
	if h.why(project) != "" {
		t.Errorf("the extra has ended, and the project is suspended for %q", h.why(project))
	}
	if living, _ := h.living(h.anna); len(living) != 1 || !strings.HasPrefix(living[0], "Small") {
		t.Errorf("they have %v", living)
	}
}

// TestNothingIsRemovedAfterARestore has Innkeeper put back from a copy, which does not know
// what somebody has bought since.
func TestNothingIsRemovedAfterARestore(t *testing.T) {
	h, project, _ := shop(t)
	h.place = true
	h.ownedBy(h.anna, "anna@bakery.example")
	h.removal(true, 30)
	h.until("2027-04-15")
	if e := h.ended()[0]; e.GetSaidOn() == nil {
		t.Fatalf("they did not hear of it: %v", e)
	}
	h.ok("put it back from a copy", h.st.Tx(t.Context(), func(q *db.Queries) error { return Missed(t.Context(), q, h.now) }))
	wrote := len(h.wrote)
	h.until("2027-05-10") // Monday
	if len(h.leave) != 0 || len(h.wrote) != wrote || h.ended()[0].GetRemoveOn() != nil {
		t.Fatalf("after a restore: %v, %v, %q", h.leave, h.ended(), h.wrote[wrote:])
	}
	// The days begin again, and so does the letter.
	h.removal(true, 14)
	if e := h.ended()[0]; e.GetSaidOn() != nil || dayAt(e.GetRemoveOn()) != "2027-05-24" {
		t.Errorf("turned on again: %v", e)
	}
	h.until("2027-05-18")
	h.lastLetter("will be removed on 24 May 2027")
	h.until("2027-05-24")
	if !slices.Equal(h.leave, []uuid.UUID{project}) {
		t.Errorf("to be removed: %v", h.leave)
	}
}

func TestRemovalWaits(t *testing.T) {
	h, project, _ := shop(t)
	for _, n := range []uint32{6, 366} {
		_, err := h.s.SaveRemoval(h.ctx, &billingv1.SaveRemovalRequest{Remove: true, RemoveDays: n})
		h.code("too few or too many days", err, connect.CodeInvalidArgument, "7 to 365 days")
	}
	h.until("2027-03-22")
	if e := h.ended(); len(e) != 1 || e[0].GetRemoveOn() != nil || e[0].GetWait() != 0 {
		t.Fatalf("while nothing is removed: %v", e)
	}
	// What had ended before counts from the day on which it was turned on.
	h.until("2027-05-03") // Monday
	h.removal(true, 14)
	wait := func(what string, want billingv1.EndedWait) {
		t.Helper()
		h.whole(1)
		if e := h.ended()[0]; e.GetWait() != want || (e.GetRemoveOn() != nil) != (want == 0) {
			t.Errorf("%s: %v", what, e)
		}
	}
	wait("without a place for backups", billingv1.EndedWait_ENDED_WAIT_NO_BACKUPS)
	h.place = true
	wait("without an owner", billingv1.EndedWait_ENDED_WAIT_NOBODY)
	h.ownedBy(h.anna, "anna@bakery.example")
	set := func(reason string) {
		h.ok("suspend it by hand", h.st.TxPgx(t.Context(), func(_ pgx.Tx, q *db.Queries) error {
			_, err := suspend.Set(t.Context(), q, project, suspend.Staff, reason, nil, nil, h.now)
			return err
		}))
	}
	set("The police asked for it")
	wait("while the staff keep it", billingv1.EndedWait_ENDED_WAIT_STAFF)
	set("")
	wait("nothing in the way", billingv1.EndedWait_ENDED_WAIT_UNSPECIFIED)
	if e := h.ended()[0]; dayAt(e.GetRemoveOn()) != "2027-05-17" {
		t.Errorf("it is removed on %s", dayAt(e.GetRemoveOn()))
	}
	h.until("2027-05-11")
	if e := h.ended()[0]; dayAt(e.GetSaidOn()) != "2027-05-10" {
		t.Errorf("they heard on %s", dayAt(e.GetSaidOn()))
	}
	// They ask for more time. They hear of the new day a week before it.
	keep := func(day string) error {
		r := &billingv1.KeepEndedRequest{ProjectId: project.String()}
		if day != "" {
			d, _ := time.Parse(time.DateOnly, day)
			r.Until = timestamppb.New(d)
		}
		_, err := h.s.KeepEnded(h.ctx, r)
		return err
	}
	h.code("a day that is over", keep("2027-05-01"), connect.CodeInvalidArgument, "from today on")
	h.ok("keep it", keep("2027-06-30"))
	_, err := h.s.KeepEnded(h.ctx, &billingv1.KeepEndedRequest{ProjectId: uuid.NewString()})
	h.code("another one", err, connect.CodeNotFound, "no such project")
	wrote := len(h.wrote)
	h.until("2027-06-23")
	if len(h.leave) != 0 || len(h.wrote) != wrote {
		t.Errorf("kept, and yet: %v, %q", h.leave, h.wrote[wrote:])
	}
	h.until("2027-06-24")
	h.lastLetter("will be removed on 1 July 2027")
	h.until("2027-07-01")
	if len(h.leave) != 1 {
		t.Fatal("it is not to be removed")
	}
	// Its last backup does not work: it stays, and the staff hear of it once.
	h.exec(`UPDATE hosting_accounts SET leaving_since = NULL, removal_problem = 'The disk is full.' WHERE id = $1`, project)
	h.whole(5)
	if e := h.ended()[0]; e.GetWait() != billingv1.EndedWait_ENDED_WAIT_BACKUP_FAILED || e.GetProblem() != "The disk is full." || len(h.leave) != 1 || h.hears("the project shop was not removed") != 1 {
		t.Errorf("the last backup failed: %v, %q", e, h.told)
	}
}
