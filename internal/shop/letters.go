// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What happens to an order, for the jobs that write about it. The subject of each is the order.
const (
	eventAccepted = "shop.accepted"
	eventPaid     = "shop.transfer_came"
	eventLapsed   = "shop.lapsed"
	eventBounced  = "shop.debit_bounced"
	eventReady    = "shop.site_ready"
	// Somebody of the staff looks at it first (ADR-0052). Then they did not accept it, or whoever
	// ordered was faster and changed their mind.
	eventReview    = "shop.looked_at"
	eventRefused   = "shop.refused"
	eventCancelled = "shop.cancelled"
)

// Subscribers returns the job that writes to those who ordered.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{
		{Name: "orders", Types: []string{eventAccepted, eventPaid, eventLapsed, eventBounced, eventReady, eventReview, eventRefused, eventCancelled}, Handle: s.letter},
		{Name: "corrected addresses", Types: []string{identity.EventAddressChanged}, Handle: s.corrected},
	}
}

// letter writes to whoever ordered about what happened.
func (s *Service) letter(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	o, err := q.GetOrder(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	to, err := q.EmailOfOrder(ctx, id)
	if err != nil {
		return err
	}
	if to == "" || e.Type == eventAccepted && o.ConfirmedAt != nil {
		return nil // somebody was here
	}
	seller, err := sellers.ByID(ctx, q, o.SellerID)
	if err != nil {
		return err
	}
	if seller, err = brands.Seller(ctx, q, seller, o.BrandID); err != nil {
		return err
	}
	host, w := cmp.Or(seller.TradeName, seller.LegalName), wordsIn(o.Language).mail
	m := mailer.Email{To: to, From: host, ReplyTo: seller.Email, Language: o.Language, Button: mailer.Button{Label: w.toOrder, URL: s.pageOf(o)}}
	switch e.Type {
	case eventAccepted:
		m.Subject = fmt.Sprintf(w.subject, o.Number, host)
		if m.Text, err = s.confirmation(ctx, q, o, w); err != nil {
			return err
		}
		if m.Files, err = s.files(ctx, q, o, host); err != nil {
			return err
		}
	case eventReview:
		if o.State != orderReview {
			return nil // it is decided by now, and they hear of that
		}
		m.Subject, m.Text = fmt.Sprintf(w.reviewSubject, o.Number, host), paragraphs(w.review, "- "+strings.Join(o.Facts, "\n- "), w.reviewThen, fmt.Sprintf(w.look, s.pageOf(o)))
	case eventRefused:
		m.Subject, m.Text = fmt.Sprintf(w.refusedSubject, o.Number), paragraphs(fmt.Sprintf(w.refused, o.Number), w.moneyBack, fmt.Sprintf(w.refusedAsk, cmp.Or(seller.Email, host)))
	case eventCancelled:
		m.Subject, m.Text = fmt.Sprintf(w.cancelledSubject, o.Number), paragraphs(fmt.Sprintf(w.cancelled, o.Number), w.moneyBack)
	case eventPaid:
		m.Subject, m.Text = fmt.Sprintf(w.paidSubject, o.Number), paragraphs(w.paid, fmt.Sprintf(w.look, s.pageOf(o)))
	case eventReady:
		m.Subject = w.readySubject
		m.Button = mailer.Button{Label: w.toSite}
		if o.Begins == beginsBrings {
			m.Subject, m.Button.Label = w.bringSubject, w.toBring
		}
		if m.Text, err = s.readyText(ctx, q, o, w); err != nil || m.Text == "" {
			return err
		}
		// Where it is, or where one brings it: that stands first.
		if found := mailer.Addresses(m.Text); len(found) > 0 {
			m.Button.URL = found[0]
		}
	case eventLapsed:
		m.Subject, m.Text = fmt.Sprintf(w.lapsedSubject, o.Number), paragraphs(fmt.Sprintf(w.lapsed, o.Number, paper.Day(o.Language, o.CreatedAt)))
	case eventBounced:
		m.Subject, m.Text = fmt.Sprintf(w.bouncedSubject, o.Number), paragraphs(fmt.Sprintf(w.bounced, o.Number))
	}
	m.Text += "\n" + host + "\n"
	if err := s.cfg.Send(ctx, o.BrandID, m); err != nil {
		return err
	}
	// It is on its way whatever happens here.
	ctx = context.WithoutCancel(ctx)
	switch e.Type {
	case eventAccepted:
		return q.ConfirmedOrder(ctx, db.ConfirmedOrderParams{ID: id, Now: s.now()})
	case eventBounced:
		return q.ForgetOrderer(ctx, id)
	}
	return nil
}

func paragraphs(all ...string) string { return strings.Join(all, "\n\n") + "\n" }

// pageOf is where whoever ordered sees how it goes on.
func (s *Service) pageOf(o db.Order) string { return s.cfg.PublicURL + "/store/done/" + o.Token }

// confirmation is the text of the email that confirms an order: all that stood above the
// button, and what they ticked.
func (s *Service) confirmation(ctx context.Context, q *db.Queries, o db.Order, w letters) (string, error) {
	var agreed []ticked
	if err := json.Unmarshal(o.Agreed, &agreed); err != nil {
		return "", jobs.GiveUp(err)
	}
	if o.AcceptedAt == nil {
		return "", jobs.GiveUp(errors.New("an order is confirmed that nobody accepted"))
	}
	list := func(lines []string) string { return "- " + strings.Join(lines, "\n- ") }
	all := []string{w.thanks, list(o.Facts)}
	var words []string
	for _, a := range agreed {
		words = append(words, a.Text)
	}
	if o.KeepText != "" {
		words = append(words, o.KeepText)
	}
	if len(words) > 0 {
		all = append(all, w.ticked, list(words))
	}
	if o.ServiceID == nil && !o.Again {
		all = append(all, fmt.Sprintf(w.transfer, paper.Day(o.Language, o.AcceptedAt.Add(transferIn))))
	} else if o.Begins != "" {
		all = append(all, w.site)
	}
	d, err := s.registers(ctx, q, o)
	if err != nil {
		return "", err
	}
	switch {
	case d == nil:
	case d.GetMoves():
		all = append(all, wordsIn(o.Language).domain.beingMoved)
	case d.GetBack():
		all = append(all, wordsIn(o.Language).domain.beingBack)
	case o.ServiceID == nil && !o.Again:
		all = append(all, wordsIn(o.Language).domain.beingPaid)
	default:
		all = append(all, wordsIn(o.Language).domain.being)
	}
	all = append(all, fmt.Sprintf(w.look, s.pageOf(o)))
	if o.Again {
		all = append(all, w.again)
	} else {
		all = append(all, w.account)
	}
	buyer, err := buyerOf(o)
	if err != nil {
		return "", jobs.GiveUp(err)
	}
	until, ok, err := s.cfg.Billing.LastToWithdraw(ctx, q, o.BrandID, buyer.GetAddress().GetCountry(), buyer.GetFirm(), *o.AcceptedAt)
	if err != nil {
		return "", err
	}
	if ok {
		all = append(all, fmt.Sprintf(w.withdraw, paper.Day(o.Language, until), s.cfg.PublicURL+"/withdraw?language="+o.Language+"&order="+o.Number))
	}
	return paragraphs(append(all, w.files)...), nil
}

// files are the texts of that day, as whoever ordered reads them.
func (s *Service) files(ctx context.Context, q *db.Queries, o db.Order, host string) ([]mailer.File, error) {
	texts, err := q.OrderTexts(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	var out []mailer.File
	names := map[string]bool{}
	for _, t := range texts {
		name, body, in, err := sales.TextIn(ctx, q, t.TermVersion.ID, o.Language)
		if err != nil {
			return nil, err
		}
		file := fileName(name)
		for n := 2; names[file]; n++ {
			file = fmt.Sprintf("%s-%d", fileName(name), n)
		}
		names[file] = true
		out = append(out, mailer.File{Name: file + ".pdf", Type: "application/pdf", Data: paper.Text{Language: in, Host: host, Name: name, Body: body, Made: o.CreatedAt.Truncate(time.Second)}.Make()})
	}
	return out, nil
}

// fileName is a name that every computer takes.
func fileName(name string) string {
	umlauts := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss")
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		}
		return '-'
	}, umlauts.Replace(name))
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	return cmp.Or(strings.Trim(out, "-"), "text")
}
