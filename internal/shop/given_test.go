// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// TestGivenDomainRenews: a domain that the host had before Innkeeper is given to a customer. Its next year
// is billed for the days after its end, at the price that was agreed, and is renewed once it is paid.
func TestGivenDomainRenews(t *testing.T) {
	h := &both{lost: &lost{openShop: newShop(t)}}
	withHost(h.openShop)
	h.token = h.bought(h.small, "de", goodCard, anna(), 20)
	h.world, _ = withDomains(h.openShop)
	h.ctx, h.customer = h.owner(h.token, "anna@example.com")
	staff := h.openShop.ctx
	ends := time.Date(h.now.Year(), h.now.Month()+2, 20, 9, 0, 0, 0, time.UTC)
	h.world.Set(func(w *registrartest.World) {
		w.Show(registrartest.Domain{ID: 77, Name: "ada.de", State: registrar.StateActive, Since: h.now.AddDate(-3, 0, 0), Ends: ends, NameServers: []string{"ns1.x.example", "ns2.x.example"}, Proven: h.now, Holder: registrar.Holder{FirstName: "Anna", LastName: "Alt", Phone: "+49 30 1234567"}})
	})
	service := h.s.cfg.Domains
	_, err := service.LookForUnsoldDomains(staff, &domainv1.LookForUnsoldDomainsRequest{})
	h.ok("look for it", err)
	l, err := service.ListUnsoldDomains(staff, &domainv1.ListUnsoldDomainsRequest{})
	h.ok("list it", err)
	if len(l.GetDomains()) != 1 || l.GetDomains()[0].GetName() != "ada.de" {
		t.Fatalf("the list has %v", l)
	}
	u := l.GetDomains()[0]
	h.letters()
	given, err := service.GiveUnsoldDomain(staff, &domainv1.GiveUnsoldDomainRequest{
		RegistrarId: u.GetRegistrarId(), Name: "ada.de", CustomerId: h.customer, PriceId: u.GetPrices()[0].GetId(), Agreed: &salesv1.Money{Units: 7_00, Currency: "EUR"}, Tell: true,
	})
	h.ok("give it", err)
	h.id = h.one(`SELECT id FROM domains`)
	if h.id.String() != given.GetId() {
		t.Errorf("it is %s, and not %s", h.id, given.GetId())
	}
	h.goes()
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "ada.de ist jetzt in Ihrem Kundenbereich" && strings.Contains(m.Text, "/panel/domains/"+h.customer+"/"+h.id.String())
	}) {
		t.Errorf("nobody tells them: %v", mails)
	}
	// The registrar's day, which can be before the registry's.
	until := h.page().GetEndsAt().AsTime()
	billed := func() int64 {
		return h.count(`SELECT count(*) FROM invoice_lines WHERE description = 'Domain ada.de' AND price = 700 AND period_from = $1::date AND period_to = $1::date + interval '1 year' - interval '1 day'`, until)
	}
	h.run(func() bool { return true })
	if n := h.count(`SELECT count(*) FROM invoice_lines WHERE description LIKE '%ada.de%'`); n != 0 {
		t.Errorf("%d lines are billed at once", n)
	}
	h.days(int(until.Sub(h.now)/(24*time.Hour)) - 29)
	h.run(func() bool { return billed() == 1 })
	if billed() != 1 {
		t.Fatal("its next year is not billed for the days after its end")
	}
	// The card is charged on the day on which the bill has to be paid: ten days before the end.
	h.days(20)
	h.run(func() bool {
		return h.count(`SELECT count(*) FROM payment_attempts a JOIN invoice_lines l ON l.invoice_id = a.invoice_id WHERE l.description = 'Domain ada.de' AND a.state = 'paid'`) == 1
	})
	h.days(1)
	if d, _ := h.world.Copy("ada.de"); !d.Ends.Equal(ends.AddDate(1, 0, 0)) {
		t.Errorf("it is registered until %v, and not a year longer than %v", d.Ends, ends)
	}
	h.state("active")
}

// run has billing do what is due, until something is so.
func (h *lost) run(done func() bool) {
	h.t.Helper()
	ctx, stop := context.WithCancel(h.t.Context())
	over := make(chan struct{})
	go func() { defer close(over); h.billing.Run(ctx) }()
	defer func() { stop(); <-over }()
	for i := range 100 {
		h.billing.Wake()
		time.Sleep(50 * time.Millisecond)
		if i > 3 && done() {
			return
		}
	}
	h.t.Error("billing does not get to it")
}
