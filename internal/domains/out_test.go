// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// after lets time go by until so long after the end that the domain had, and tends to it.
func (h *having) after(d time.Duration) {
	h.t.Helper()
	at := h.domain(h.id).EndsAt.Add(d)
	for h.now.Before(at) {
		h.pass(min(at.Sub(h.now), 5*aDay))
		h.tend()
	}
}

// ends has the contract of a domain end with its year.
func (h *having) contractEnds() {
	h.t.Helper()
	h.exec(`UPDATE subscriptions SET ends_on = billed_to, ending_at = now(), ending_how = 'customer' WHERE id = $1`, h.domain(h.id).SubscriptionID)
}

// strict has the host renew nothing that is not paid.
func (h *harness) strict() {
	h.t.Helper()
	_, err := h.s.SaveDomainRenewal(h.ctx, &domainv1.SaveDomainRenewalRequest{RenewUnpaid: false})
	h.ok(err)
}

// TestRunsOut: the owners of a domain whose contract ends hear of it a month and a week before, and
// once it ran out. They can have it back for a while, and then it is gone.
func TestRunsOut(t *testing.T) {
	for name, want := range map[string]struct {
		ends       string
		early      bool
		earlyUntil string
		until      string
		// late is when it costs more, and gone when nobody can have it back.
		late, gone time.Duration
	}{
		// OpenSRS does not say for how long. It shows a .com for 40 days.
		"tulips.com": {ends: "4 January 2028", early: true, late: 41 * aDay, gone: 91 * aDay},
		"tulips.de":  {ends: "2 January 2028", until: "1 February 2028", late: 0, gone: 30*aDay + 7*time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			a := h.year(b, name)
			a.contractEnds()
			a.until(31*aDay + time.Hour)
			if len(h.letters) != 0 {
				t.Errorf("too early, they read %q", h.letters)
			}
			a.until(30 * aDay)
			a.says(name+" runs out on "+want.ends, "Its contract with us ends", "/panel/products", "/panel/domains/"+b.customer.String()+"/"+a.id.String())
			a.until(7*aDay + time.Hour)
			if len(h.letters) != 0 {
				t.Errorf("before the last week, they read %q", h.letters)
			}
			a.until(6 * aDay)
			a.says(name + " runs out on " + want.ends)
			h.staff = nil
			a.after(0)
			if d := a.domain(a.id); name == "tulips.com" && d.State != stateActive {
				t.Error("nobody waits for the registrar to see to it")
			}
			a.after(25 * time.Hour)
			words := []string{name + " has run out", "was registered until " + want.ends, "/panel/domains/" + b.customer.String() + "/" + a.id.String()}
			if want.early {
				words = append(words, "For now, that costs what a year costs. Later, the registry wants more for that.")
			}
			if want.until != "" {
				words = append(words, "It is possible until "+want.until)
			}
			a.says(words...)
			d := a.read().GetDomain()
			if d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_OUT || d.GetBackEarly() != want.early || d.GetComesBack() || (d.GetBackUntil() != nil) != (want.until != "") || d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS {
				t.Errorf("its owners see %v", d)
			}
			if s := a.listed(); s.GetState() != domainv1.SoldDomainState_SOLD_DOMAIN_STATE_OUT || s.GetBackEarly() != want.early || s.GetProblem() != "" {
				t.Errorf("the staff see %v", s)
			}
			_, err := a.leads("", elsewhereServers...)
			a.refused("lead it elsewhere", err, connect.CodeFailedPrecondition, "has run out")
			if want.early {
				a.after(want.late - 2*aDay)
				if !a.domain(a.id).BackEarly {
					t.Error("it costs more too early")
				}
				a.after(want.late)
				if a.domain(a.id).BackEarly {
					t.Error("it never costs more")
				}
			}
			a.after(want.gone - 2*aDay)
			if len(h.letters) != 0 || a.domain(a.id).State != stateOut {
				t.Errorf("too early, it is %s, and they read %q", a.domain(a.id).State, h.letters)
			}
			a.after(want.gone + 6*time.Hour)
			a.says(name+" is gone", want.ends)
			if a.domain(a.id).State != stateEnded || a.read().GetDomain().GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_GONE || len(h.staff) != 0 {
				t.Errorf("it is %+v, and the staff read %q", a.domain(a.id), h.staff)
			}
			for _, action := range []string{"domain.ran_out", "domain.gone"} {
				if n := a.inLog(action); n != 1 {
					t.Errorf("%s is %d times in the log", action, n)
				}
			}
			if h.at(name).Asked("restore") != 0 {
				t.Error("somebody wanted it back")
			}
			storetest.Happened(t, h.st, "customer.created project.created site.created subscription.started domain.registered subscription.ending domain.ran_out domain.ended subscription.ended")
		})
	}
}

// TestComesBack: if a domain runs out although it is paid, as its registrar did not answer, it is had
// back by itself, and leads where it led.
func TestComesBack(t *testing.T) {
	for name, server := range map[string]string{"tulips.com": "", "tulips.eu": "openprovider"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			if server != "" {
				h.openprovider.World.Set(func(w *registrartest.World) {
					w.SetPrices("eu", registrartest.Prices{Register: 5_00, Renew: 5_00, Restore: 30_00, RestoreEarly: 5_00, EarlyDays: 40, RestoreDays: 30})
				})
				h.exec(`UPDATE domain_endings SET registrar_id = (SELECT id FROM registrars WHERE kind = 'openprovider'), early_days = 40, restore_days = 30 WHERE name = 'eu'`)
			}
			world := h.at(name)
			if server != "" {
				world = h.openprovider.World
			}
			a := h.year2(b, name, world)
			a.until(3 * aDay)
			h.pays(a.customer, a.bill("INV-7"))
			world.Set(func(w *registrartest.World) { w.Down(true) })
			a.after(26 * time.Hour)
			world.Set(func(w *registrartest.World) { w.Down(false) })
			before := world.Balance()
			h.letters, h.staff = nil, nil
			h.pass(time.Hour)
			h.tend()
			if len(h.letters) != 2 || !strings.Contains(h.letters[0], name+" has run out") || !strings.Contains(h.letters[0], "We are getting it back now.") || !strings.Contains(h.letters[1], name+" is yours again") {
				t.Errorf("they read %q", h.letters)
			}
			got, _ := world.Copy(name)
			if !slices.Equal(got.NameServers, []string{"ns1.ada.example", "ns2.ada.example"}) || len(got.Keys) != 1 || !got.Locked || got.Ends.Year() != 2029 {
				t.Errorf("the registry has %+v", got)
			}
			if cost := before - world.Balance(); cost != map[string]int64{"tulips.com": 10_52, "tulips.eu": 5_00}[name] {
				t.Errorf("it cost %d", cost)
			}
			if d := a.domain(a.id); d.State != stateActive || d.RanOutAt != nil || d.LeadSince != nil || d.Problem != "" || a.inLog("domain.had_back") != 1 || a.inLog("domain.renewed") != 0 {
				t.Errorf("it is %+v", d)
			}
			h.pass(3 * aDay)
			h.tend()
			if now := before - world.Balance(); now > 11_00 || a.listed().GetNotice() != 0 || len(h.staff) != 0 {
				t.Errorf("later, it cost %d, and the staff read %q", now, h.staff)
			}
		})
	}
}

// year2 is year for a domain that is not where its ending usually is.
func (h *harness) year2(b buyer, name string, world *registrartest.World) *having {
	h.t.Helper()
	a := h.has(b, b.wish(name))
	h.exec(`UPDATE subscriptions SET billed_to = (started_at + interval '1 year')::date - 1, anchor = 4 WHERE id = $1`, h.domain(a.id).SubscriptionID)
	world.Set(func(w *registrartest.World) { w.Have(name).Proven = h.now })
	h.pass(330 * aDay)
	h.tend()
	h.staff, h.letters = nil, nil
	return a
}

// TestPaysAfterwards: whoever pays the bill in the first days has their domain back within the hour.
// If they do not, its contract ends, and they owe nothing for the year that was not to be had.
func TestPaysAfterwards(t *testing.T) {
	for _, pays := range []bool{true, false} {
		h, b := begin(t)
		h.strict()
		a := h.year(b, "tulips.com")
		a.until(30 * aDay)
		invoice := a.bill("INV-7")
		a.until(8 * aDay)
		if len(h.letters) != 0 {
			t.Errorf("a month before, they got the bill, and read %q", h.letters)
		}
		a.until(6 * aDay)
		a.says("tulips.com runs out on 4 January 2028", "please pay INV-7 in time", "/panel/bills/"+b.customer.String()+"/"+invoice.String())
		a.after(30 * time.Hour)
		a.says("tulips.com has run out", "pay INV-7. Then it comes back by itself")
		if d := a.read().GetDomain(); d.GetBillId() != invoice.String() || d.GetComesBack() || !d.GetBackEarly() {
			t.Errorf("they see %v", d)
		}
		if !pays {
			a.after(39 * aDay)
			if len(h.undone) != 0 {
				t.Error("the contract ends although they can still pay")
			}
			a.after(41 * aDay)
			sub := a.domain(a.id).SubscriptionID
			if h.undone[sub] != "The domain tulips.com was not renewed." || h.paidIn.Year() != 2027 || h.opensrs.World.Asked("renew") != 0 {
				t.Errorf("the contract ends as %q, and they pay for %v", h.undone[sub], h.paidIn)
			}
			a.says("The contract for tulips.com has ended", "you owe nothing for the time since", "The registry wants more for that than for a year.", "/panel/domains/"+b.customer.String()+"/"+a.id.String())
			continue
		}
		a.after(5 * aDay)
		h.pays(a.customer, invoice)
		h.pass(time.Hour)
		h.tend()
		a.says("tulips.com is yours again", "until 4 January 2029")
		if d := a.read().GetDomain(); d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE || d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS || len(h.undone) != 0 {
			t.Errorf("they see %v", d)
		}
	}
}

// TestLateAtOnce: some registries want more from the first day on. Then the contract of a domain that
// nobody paid ends at once, and one email says all of that.
func TestLateAtOnce(t *testing.T) {
	h, b := begin(t)
	h.strict()
	a := h.year(b, "tulips.de")
	a.until(20 * aDay)
	a.bill("INV-7")
	a.until(aDay)
	h.letters = nil
	a.after(30 * time.Hour)
	a.says("tulips.de has run out", "Its contract with us has ended, and you owe nothing for the time since.", "The registry wants more for that than for a year. It is possible until 1 February 2028.", "/panel/domains/")
	if h.undone[a.domain(a.id).SubscriptionID] == "" {
		t.Error("its contract goes on")
	}
}

// TestPaidTooLate: once getting a domain back costs more than a year, the staff decide whether the host
// pays that.
func TestPaidTooLate(t *testing.T) {
	for _, back := range []bool{true, false} {
		h, b := begin(t)
		a := h.year(b, "tulips.de")
		a.until(3 * aDay)
		h.pays(a.customer, a.bill("INV-7"))
		h.openprovider.World.Set(func(w *registrartest.World) { w.Down(true) })
		a.after(26 * time.Hour)
		h.openprovider.World.Set(func(w *registrartest.World) { w.Down(false) })
		h.letters, h.staff = nil, nil
		h.pass(time.Hour)
		h.tend()
		if strings.Contains(strings.Join(h.letters, "\n"), "You can still have it back") {
			t.Errorf("whoever paid reads %q", h.letters)
		}
		a.says("tulips.de has run out", "Its next year is paid, so that should not have happened.")
		h.hears("tulips.de ran out", "on 2 January 2028 although it is paid, and getting it back costs you more than a year by now")
		if d := a.listed(); !d.GetStuck() || d.GetState() != domainv1.SoldDomainState_SOLD_DOMAIN_STATE_OUT || h.openprovider.World.Asked("restore") != 0 {
			t.Errorf("it is %v", d)
		}
		if d := a.read().GetDomain(); !d.GetComesBack() || !d.GetLate() || d.GetBackEarly() {
			t.Errorf("they see %v", d)
		}
		h.letters = nil
		before := h.openprovider.World.Balance()
		if back {
			_, err := h.s.RenewSoldDomain(h.ctx, &domainv1.RenewSoldDomainRequest{Id: a.id.String()})
			h.ok(err)
			h.openprovider.World.Set(func(w *registrartest.World) { w.Lose(1) })
			h.tend()
			h.pass(askLater)
			h.tend()
			a.says("tulips.de is yours again")
			if cost := before - h.openprovider.World.Balance(); cost != 25_00 || a.domain(a.id).State != stateActive || h.openprovider.World.Asked("restore") != 1 {
				t.Errorf("it cost %d, and is %+v", cost, a.domain(a.id))
			}
			continue
		}
		give := func() error {
			_, err := h.s.GiveUpSoldDomain(h.ctx, &domainv1.GiveUpSoldDomainRequest{Id: a.id.String()})
			return err
		}
		h.ok(give())
		a.says("The contract for tulips.de has ended", "you owe nothing for the time since", "What you paid for that time is yours again", "The registry wants more for that than for a year. It is possible until 1 February 2028.")
		h.tend()
		if d := a.domain(a.id); h.undone[d.SubscriptionID] == "" || d.State != stateOut || d.Stuck || a.inLog("domain.given_up") != 1 {
			t.Errorf("it is %+v", d)
		}
		a.refused("give it up twice", give(), connect.CodeFailedPrecondition, "nothing to do")
		_, err := h.s.RenewSoldDomain(h.ctx, &domainv1.RenewSoldDomainRequest{Id: a.id.String()})
		a.refused("have it back without a contract", err, connect.CodeFailedPrecondition, "contract")
		if back {
			storetest.Happened(t, h.st, "customer.created project.created site.created subscription.started domain.registered bill.issued payment.received bill.settled domain.ran_out domain.recovered")
		}
	}
}

// TestHadBackThere: somebody of the staff gets a domain back at the registrar. Innkeeper notices.
func TestHadBackThere(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.contractEnds()
	a.after(26 * time.Hour)
	h.letters = nil
	h.opensrs.World.Set(func(w *registrartest.World) {
		d := w.Have("tulips.com")
		d.State, d.Ends = "active", d.Ends.AddDate(1, 0, 0)
	})
	h.pass(outEvery)
	h.tend()
	a.says("tulips.com is yours again", "4 January 2029")
	if got, _ := h.opensrs.World.Copy("tulips.com"); a.domain(a.id).State != stateActive || !slices.Equal(got.NameServers, []string{"ns1.ada.example", "ns2.ada.example"}) {
		t.Errorf("it is %+v, and the registry has %+v", a.domain(a.id), got)
	}
}

// TestBackToNothing: a domain whose project was removed comes back all the same, and leads nowhere until
// its owners say where to.
func TestBackToNothing(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.contractEnds()
	a.after(26 * time.Hour)
	h.letters = nil
	h.exec(`UPDATE hosting_accounts SET removed_at = $2 WHERE id = $1`, a.domain(a.id).ProjectID, h.now)
	h.opensrs.World.Set(func(w *registrartest.World) {
		d := w.Have("tulips.com")
		d.State, d.Ends = "active", d.Ends.AddDate(1, 0, 0)
	})
	h.pass(outEvery)
	h.tend()
	a.says("tulips.com is yours again", "The project to which it led is not there any more", "choose on its page")
	if d := a.domain(a.id); d.State != stateActive || d.LeadSince != nil || d.Stuck || d.Problem != "" {
		t.Errorf("it is %+v", d)
	}
	if d := a.read().GetDomain(); !d.GetNowhere() {
		t.Errorf("they see %v", d)
	}
	if d, _ := h.opensrs.World.Copy("tulips.com"); slices.Contains(d.NameServers, "ns1.ada.example") {
		t.Errorf("the registry has %+v", d)
	}
}

// TestWindow: what a registrar says about a domain comes before what it says about its ending, and one
// that it still shows is not given up.
func TestWindow(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.de")
	a.contractEnds()
	h.exec(`UPDATE domain_endings SET restore_days = 99 WHERE name = 'de'`)
	a.after(30 * time.Hour)
	if d := a.read().GetDomain(); d.GetBackUntil().AsTime().Format(time.DateOnly) != "2028-02-01" {
		t.Errorf("for 30 days, and they see %v", d)
	}

	h, b = begin(t)
	a = h.year(b, "tulips.com")
	a.contractEnds()
	a.after(30 * time.Hour)
	h.exec(`UPDATE domains SET ran_out_at = ran_out_at - interval '100 days'`)
	h.pass(outEvery)
	h.tend()
	if d := a.domain(a.id); d.State != stateOut || !d.BackEarly {
		t.Errorf("the registrar shows it, and it is %+v", d)
	}
}

// TestTrustedComesBack: a domain that the host would have renewed although nobody paid comes back like
// one that is paid, if its registrar did not answer in time.
func TestTrustedComesBack(t *testing.T) {
	h, b := begin(t)
	a := h.year(b, "tulips.com")
	a.until(20 * aDay)
	a.bill("INV-7")
	a.until(3 * aDay)
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	a.after(26 * time.Hour)
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(false) })
	h.letters = nil
	h.pass(time.Hour)
	h.tend()
	if d := a.domain(a.id); d.State != stateActive || len(h.letters) != 2 || !strings.Contains(h.letters[0], "We are getting it back now.") || strings.Contains(h.letters[0], "INV-7") {
		t.Errorf("it is %+v, and they read %q", d, h.letters)
	}
}

// TestGetsItOnce: a registrar that still shows the old end is not asked again, as that could cost twice.
// After a day, the staff hear of it.
func TestGetsItOnce(t *testing.T) {
	h, b := begin(t)
	h.strict()
	a := h.year(b, "tulips.com")
	a.until(20 * aDay)
	invoice := a.bill("INV-7")
	a.after(30 * time.Hour)
	ran := *a.domain(a.id).RanOutAt
	h.pays(a.customer, invoice)
	h.exec(`UPDATE domains SET renewed_from = $1, renew_asked_at = $2, next_at = $2`, ran, h.now)
	h.staff = nil
	h.pass(time.Hour)
	h.tend()
	if d := a.domain(a.id); d.Stuck || d.Problem != "" || len(h.staff) != 0 {
		t.Errorf("for an hour: %+v, %q", d, h.staff)
	}
	h.pass(25 * time.Hour)
	h.tend()
	h.hears("tulips.com ran out", "said that it got it back, and still shows the old end")
	if n := h.opensrs.World.Asked("renew") + h.opensrs.World.Asked("restore"); n != 0 {
		t.Errorf("it is asked %d times more", n)
	}
}
