// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"fmt"
	"strings"
	"testing"
	"time"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
)

func inShort(m *supportv1.SupportMonth) string {
	within := func(s uint32) time.Duration { return time.Duration(s) * time.Second }
	return fmt.Sprintf("%s: %d asked, %d by email, about %d %d %d, %d written, %d answered in %v and %v, %d wait, done in %v, helped %d of %d, drafts %d %d %d %d",
		m.GetMonth().AsTime().Format("2006-01"), m.GetAsked(), m.GetByEmail(), m.GetTrouble(), m.GetBilling(), m.GetOther(), m.GetWritten(), m.GetAnswered(), within(m.GetHalfAnswered()), within(m.GetMostAnswered()),
		m.GetWaiting(), within(m.GetHalfDone()), m.GetHelped(), m.GetHelped()+m.GetNotHelped(), m.GetDraftsAsTheyWere(), m.GetDraftsChangedALittle(), m.GetDraftsChangedALot(), m.GetDraftsNotUsed())
}

func (h *harness) numbers(w who) (months []*supportv1.SupportMonth, year string) {
	h.t.Helper()
	res, err := h.s.ReadSupportNumbers(w.ctx, &supportv1.ReadSupportNumbersRequest{})
	h.ok(err)
	return res.GetMonths(), inShort(res.GetYear())
}

func TestSupportNumbers(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027, 10:00
	ada, anna := h.person("Ada", "owner"), h.person("Anna", "")
	bakery := h.customer("Bakery")
	h.joins(anna, bakery, "owner")
	months, year := h.numbers(ada)
	const nothing = "0 asked, 0 by email, about 0 0 0, 0 written, 0 answered in 0s and 0s, 0 wait, done in 0s, helped 0 of 0, drafts 0 0 0 0"
	if len(months) != 12 || inShort(months[11]) != "2027-01: "+nothing || inShort(months[0]) != "2026-02: "+nothing || year != "2026-02: "+nothing {
		t.Errorf("without tickets: %v, and %s", months, year)
	}
	after := func(d time.Duration) { h.now = h.now.Add(d) }
	ask := func(topic supportv1.TicketTopic, subject string) string {
		return h.asks(anna, &supportv1.AskForHelpRequest{CustomerId: bakery.String(), Topic: topic, Subject: subject, Text: "Help!"})
	}

	// Ten are answered, after 1 to 10 hours. The first is answered once more, and is closed.
	first := ask(trouble, "First")
	var others []string
	for range 9 {
		others = append(others, ask(billing, "Another"))
	}
	after(time.Hour)
	h.answers(ada, first, "We look.", false)
	for _, id := range others {
		after(time.Hour)
		h.answers(ada, id, "Done.", false)
	}
	after(20 * time.Hour) // 30 hours after all began
	h.answers(ada, first, "It works.", true)
	_, err := h.s.RateMyTicket(anna.ctx, &supportv1.RateMyTicketRequest{Id: first, Helped: true})
	h.ok(err)
	// One waits, one was closed without a word, and one was not asked but written.
	ask(trouble, "Waits")
	_, err = h.s.CloseTicket(ada.ctx, &supportv1.CloseTicketRequest{Id: ask(supportv1.TicketTopic_TICKET_TOPIC_OTHER, "Nothing"), Closed: true})
	h.ok(err)
	_, err = h.s.WriteTicket(ada.ctx, &supportv1.WriteTicketRequest{CustomerId: bakery.String(), Topic: billing, Subject: "Your bill", Text: "Please look at it."})
	h.ok(err)
	// Two are one: the one that was joined is part of the other.
	from, into := ask(trouble, "Twice"), ask(trouble, "Once")
	after(time.Hour)
	_, err = h.s.JoinTickets(ada.ctx, &supportv1.JoinTicketsRequest{FromId: from, IntoId: into})
	h.ok(err)
	h.exec(`INSERT INTO ai_draft_outcomes (month, outcome, drafts) VALUES ('2027-01-01', 'as_it_was', 3), ('2027-01-01', 'little', 4), ('2027-01-01', 'lot', 5), ('2027-01-01', 'not_used', 6), ('2026-12-01', 'lot', 7), ('2026-01-01', 'lot', 100)`)
	// In December, two. One came by email. And one is from a time that does not count any more.
	h.exec(`UPDATE tickets SET created_at = '2026-12-31 23:59:59Z', first_answer_at = '2027-01-01 00:00:59Z', helped = false, state = 'answered' WHERE id = $1`, others[0])
	h.exec(`UPDATE ticket_messages SET sender = 'anna@example.org' WHERE ticket_id = $1 AND kind = 'customer'`, others[1])
	h.exec(`UPDATE tickets SET created_at = '2026-12-01 00:00:00Z', first_answer_at = '2026-12-02 00:00:00Z' WHERE id = $1`, others[1])
	h.exec(`UPDATE tickets SET created_at = '2026-01-31 23:59:59Z' WHERE id = $1`, others[2])

	months, year = h.numbers(ada)
	// Left in January: First after 1 hour, others after 5 to 10, "Waits", "Nothing" and "Once".
	for i, want := range map[int]string{
		11: "2027-01: 10 asked, 0 by email, about 3 6 1, 1 written, 7 answered in 7h0m0s and 10h0m0s, 2 wait, done in 30h0m0s, helped 1 of 1, drafts 3 4 5 6",
		10: "2026-12: 2 asked, 1 by email, about 0 2 0, 0 written, 2 answered in 1m0s and 24h0m0s, 0 wait, done in 0s, helped 0 of 1, drafts 0 0 7 0",
		9:  "2026-11: " + nothing,
	} {
		if got := inShort(months[i]); got != want {
			t.Errorf("it is\n%s\nwant\n%s", got, want)
		}
	}
	if want := "2026-02: 12 asked, 1 by email, about 3 8 1, 1 written, 9 answered in 7h0m0s and 24h0m0s, 2 wait, done in 30h0m0s, helped 1 of 2, drafts 3 4 12 6"; year != want {
		t.Errorf("the year is\n%s\nwant\n%s", year, want)
	}
	if h.now.Month() != time.January || strings.Contains(year, "2027") {
		t.Errorf("it is %v", h.now)
	}
}
