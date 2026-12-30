// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/said"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// SaveOldBillingReport implements the OldBillingService.
func (s *Service) SaveOldBillingReport(ctx context.Context, _ *oldbillingv1.SaveOldBillingReportRequest) (*oldbillingv1.SaveOldBillingReportResponse, error) {
	q, now := s.store.Queries(), s.now()
	move, err := s.readMove(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read how far a move is", err)
	}
	v, err := s.look(ctx, q)
	var gone *connect.Error
	if errors.As(err, &gone) {
		v, err = nil, nil // what was read is deleted, or nothing was read
	}
	if err != nil {
		return nil, s.fail(ctx, "work out what becomes of another program's clients", err)
	}
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read whose clients these are", err)
	}
	var o *own
	if v != nil {
		if o, err = readOwn(ctx, q, seller.ID, v.kept); err != nil {
			return nil, s.fail(ctx, "read what another program says itself", err)
		}
	}
	problems, err := q.OldClientProblems(ctx, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "read why clients did not come", err)
	}
	text, err := reportOf(v, o, move, problems, now)
	if err != nil {
		return nil, s.fail(ctx, "write a report without names", err)
	}
	return &oldbillingv1.SaveOldBillingReportResponse{FileName: "leaving-whmcs-" + now.UTC().Format(time.DateOnly) + ".md", Text: text}, nil
}

var sentences = sync.OnceValues(func() (*said.Book, error) { return said.Read(source, whmcs.Source) })

// version of the other program, as far as it is one.
var versionKnown = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}(\.[0-9]{1,3})?`)

// reportOf writes how it goes. There is no name in it and no amount: how much the sums differ, it says in parts of a
// hundred. v is nil if nothing was read, or it is gone.
func reportOf(v *view, o *own, move *oldbillingv1.ReadOldMoveResponse, problems []string, now time.Time) (string, error) {
	book, err := sentences()
	if err != nil {
		return "", err
	}
	r := said.NewReport("How the clients of a WHMCS come here", version.Version, now)
	if v == nil {
		r.Part("The database")
		r.Say("It is not here, or not any more")
	} else {
		tryPart(r, book, v)
		if o != nil {
			r.Part("What WHMCS says itself")
			m := o.message(v.kept)
			r.Count("Clients that it was asked for", int(m.GetAsked()))
			tested(r, "Clients who owe and have what it says", whmcs.Test{Good: int(m.GetSame().GetGood()), All: int(m.GetSame().GetAll())})
			if m.GetProblem() != "" {
				r.Said(book, []string{m.GetProblem()})
			}
		}
	}
	r.Part("The move")
	r.Say(map[bool]string{true: "WHMCS is stopped", false: "WHMCS is not stopped"}[move.GetStoppedAt() != nil])
	r.Counts(map[string]int{
		"Clients who are here": int(move.GetHere()), "Clients on their way": int(move.GetWaiting()), "Clients who did not come": int(move.GetFailed()), "Clients who went back": int(move.GetBack()),
		"Clients who can come": int(move.GetReady()), "Clients of whom something is to be decided": int(move.GetUndecided()), "Domains that did not come with their clients": len(move.GetLate()),
	})
	if len(problems) > 0 {
		r.Part("Why some did not come")
		r.Said(book, problems)
	}
	if c := move.GetCards(); c.GetClients() > c.GetUnasked() {
		r.Part("Their cards")
		r.Counts(map[string]int{
			"They pay with their card here": int(c.GetKept()), "They had another way to pay here": int(c.GetThere()), "They have saved none": int(c.GetNone()),
			"It is at another service than Stripe": int(c.GetElsewhere()), "Stripe does not have it any more": int(c.GetGone()), "It is that of another customer here": int(c.GetTaken()),
		})
	}
	if l := move.GetLetters(); l.GetSent()+l.GetFailed() > 0 {
		r.Part("The letters")
		r.Counts(map[string]int{"Went out": int(l.GetSent()), "Did not get through": int(l.GetFailed()), "Nobody has come in yet": int(l.GetSilent())})
	}
	return r.String(), nil
}

func tested(r *said.Report, what string, t whmcs.Test) {
	r.Say(fmt.Sprintf("%s: %d of %d", what, t.Good, t.All))
}

var reasonWords = map[Reason]string{
	ReasonLeft: "what stays behind", ReasonAgain: "what is billed again", ReasonYears: "domains for several years", ReasonDays: "the end of a month", ReasonTax: "another tax", ReasonAsked: "a tax that Stripe works out", ReasonCents: "rounding",
}

var becomesWords = map[Word]string{Comes: "come", Changed: "come, and something changes", Decide: "wait for a decision", Behind: "stay behind", Moved: "are here"}

func tryPart(r *said.Report, book *said.Book, v *view) {
	b, f := v.kept.Book, v.kept.Findings
	r.Part("The database")
	if is := versionKnown.FindString(b.Version); is != "" {
		r.Say("WHMCS " + is)
	} else {
		r.Say("A version that we do not know")
	}
	for _, m := range b.Missing {
		r.Say("It is not there: " + m.String()) // one of those that we look for
	}
	words := 0
	for _, n := range b.Unknown {
		words += n
	}
	r.Counts(map[string]int{"Clients": len(v.result.Clients), "Currencies": len(v.result.Totals), "Words that we do not know": len(b.Unknown), "How often these are there": words})

	r.Part("How far we understand it")
	r.Say(map[bool]string{true: "Innkeeper understands how it reckons", false: "Innkeeper does not understand how it reckons"}[f.Known])
	tested(r, "Bills that are the sum of their lines", f.Bills)
	tested(r, "Paid bills that were paid", f.Paid)
	tested(r, "Clients whose credit is the sum of its log", f.Credit)
	tested(r, "Bills of the last year that come out anew", f.Again)
	tested(r, "Days on which something renewed", f.Days)
	tested(r, "The last bill of each client, made of what they have", f.Last)
	for is, what := range map[*bool]string{&f.Way.Inclusive: "Prices include taxes", &f.Way.Compound: "The second tax is on the first", &f.Way.PerLine: "Taxes are rounded for each line", &f.Way.Continuous: "It goes on billing who does not pay"} {
		if *is {
			r.Say(what)
		}
	}
	r.Counts(map[string]int{"Settings that say something else than the bills": len(f.Way.Against), "Lines without a bill": f.LoneLines, "Payments without a bill": f.LonePayments})

	r.Part("The year after, here and there, for those who are still to come")
	n := 0
	for _, t := range v.result.Totals {
		n++
		of := fmt.Sprintf("Currency %d", n)
		r.Say(fmt.Sprintf("%s: the same for %d of %d clients", of, t.Agree, t.Clients))
		if !f.Known || t.There <= 0 {
			continue
		}
		r.Say(fmt.Sprintf("%s: here, it is %s of there", of, share(t.Here, t.There)))
		for _, why := range Sorted(t.By) {
			r.Say(fmt.Sprintf("%s: %s, because of %s, for %d", of, share(t.By[why].Amount, t.There), reasonWords[why], t.By[why].Clients))
		}
	}

	r.Part("What becomes of them")
	clients, things, texts := map[string]int{}, map[string]int{}, []string{}
	for _, c := range v.result.Clients {
		clients["Clients who "+becomesWords[c.Word]]++
		if c.Word == Decide || c.Word == Changed {
			texts = append(texts, c.Text)
		}
		for _, t := range c.Things {
			things[thingWords[t.What]+" that "+becomesWords[t.Word]]++
			if t.Word == Decide || t.Word == Changed || t.Word == Behind {
				texts = append(texts, t.Text)
			}
		}
	}
	r.Counts(clients)
	r.Counts(things)
	r.Part("In which words")
	r.Said(book, texts)
}

var thingWords = map[string]string{"service": "Services", "addon": "Addons", "domain": "Domains", "item": "Lines entered by hand"}

// share is how much one amount is of another one, in parts of a hundred. Nobody can work out an amount from it.
func share(of, whole whmcs.Amount) string {
	parts, sign := int64(of)*1000/int64(whole), ""
	if parts == 0 && of != 0 {
		return "less than 0.1 %"
	}
	if parts < 0 {
		parts, sign = -parts, "-"
	}
	return fmt.Sprintf("%s%d.%d %%", sign, parts/10, parts%10)
}
