// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/imitated"
	"github.com/yacineoualid/innkeeper/internal/oneday"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What is strange about an order (ADR-0052, decision 2). These are plain signs, each of which
// somebody can check, and no number that nobody can explain. They are for the staff alone.

const (
	// lately is how far back others who are alike count, and othersAlike how many of them there
	// are when a third one comes.
	lately      = 24 * time.Hour
	othersAlike = 2
	// fewRefusals is after how many refused tries a payment is a little strange, and
	// mostRefusals after how many somebody is trying out cards.
	fewRefusals, mostRefusals = 3, 10
)

// known is what there is to know of an order that somebody paid.
type known struct {
	// country is that of the address, and domain the one that they want their site at.
	country, email, domain string
	seen                   pay.Seen
	// refusals is how many tries to pay it were refused.
	refusals int
	// fromThere and withCard are how many others ordered lately from the same network, and with
	// the same card.
	fromThere, withCard int
	// tookBack says that somebody with this card took a payment back through their bank, and
	// unwelcome that the host takes nothing from this card.
	tookBack, unwelcome bool
}

// signs are what is strange, in words for the staff, or nothing. One of the first kind is
// enough, or two of the second.
func (k known) signs() []string {
	var strong, weak []string
	if k.unwelcome {
		strong = append(strong, "The card is on your list of those from whom you take nothing.")
	}
	if k.seen.Risky {
		strong = append(strong, "Stripe takes this payment for more dangerous than usual.")
	}
	if k.seen.WrongCode {
		strong = append(strong, "The bank says that the number on the back of the card is wrong.")
	}
	if k.tookBack {
		strong = append(strong, "Somebody with this card took a payment back through their bank before, or a bank warned of it.")
	}
	if oneday.Is(k.email) {
		strong = append(strong, "The email address is one that people use for a day.")
	}
	if k.fromThere >= othersAlike {
		strong = append(strong, fmt.Sprintf("%d others ordered from the same internet connection within a day.", k.fromThere))
	}
	if k.withCard >= othersAlike {
		strong = append(strong, fmt.Sprintf("%d others ordered with the same card within a day.", k.withCard))
	}
	if name := imitated.InDomain(k.domain); name != "" {
		strong = append(strong, fmt.Sprintf("The domain %s has the name of %s in it, which false pages like to use.", k.domain, name))
	}
	if c := k.seen.Country; c != "" && k.country != "" && c != k.country {
		weak = append(weak, fmt.Sprintf("The card is from another country (%s) than the address (%s).", paper.Country("en", c), paper.Country("en", k.country)))
	}
	if k.seen.Prepaid {
		weak = append(weak, "It is a prepaid card.")
	}
	if k.seen.WrongPostcode {
		weak = append(weak, "The bank has another postcode for the card.")
	}
	if k.refusals >= fewRefusals {
		weak = append(weak, fmt.Sprintf("%d tries to pay were refused before.", k.refusals))
	}
	if len(strong) == 0 && len(weak) < 2 {
		return nil
	}
	return append(strong, weak...)
}

// The host chooses which first orders wait.
const (
	looksAtSigns = "signs"
	looksAtAll   = "all"
	looksAtNone  = "none"
)

// strange returns why somebody of the staff should look at an order before it is accepted. Empty
// if nobody has to.
func (s *Service) strange(ctx context.Context, q *db.Queries, o db.Order, payment pay.Payment) ([]string, error) {
	set, err := q.GetShopSettings(ctx, o.SellerID)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	buyer, err := buyerOf(o)
	if err != nil {
		return nil, err
	}
	name, err := nameOf(ctx, q, o.ID)
	if err != nil {
		return nil, err
	}
	k := known{country: buyer.GetAddress().GetCountry(), email: buyer.GetEmail(), domain: cmp.Or(name, o.Domain), seen: payment.Seen, refusals: int(o.Refusals)}
	if card := payment.Seen.Card; card != "" {
		listed, err := s.unwelcome(ctx, q, o.SellerID, "", nil, card)
		if err != nil {
			return nil, err
		}
		k.unwelcome = listed
		if k.tookBack, err = q.CardTookBack(ctx, db.CardTookBackParams{SellerID: o.SellerID, CardID: card}); err != nil {
			return nil, err
		}
	}
	if set.Looks == looksAtNone {
		// Those on the list are another matter.
		return known{unwelcome: k.unwelcome}.signs(), nil
	}
	others, err := q.OthersLikeOrder(ctx, db.OthersLikeOrderParams{ID: o.ID, Ip: o.Ip, CardID: payment.Seen.Card, Email: k.email, Since: s.now().Add(-lately)})
	if err != nil {
		return nil, err
	}
	k.fromThere, k.withCard = int(others.FromThere), int(others.WithCard)
	signs := k.signs()
	if len(signs) == 0 && set.Looks == looksAtAll {
		signs = []string{"Nothing is strange. You look at every first order."}
	}
	return signs, nil
}

// unwelcome reports whether a seller takes nothing from somebody, by any of what is known of
// them.
func (s *Service) unwelcome(ctx context.Context, q *db.Queries, seller uuid.UUID, email string, ip *netip.Addr, card string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	p := db.FindUnwelcomeParams{SellerID: seller, Now: s.now(), Email: email, Domains: domainsOf(email), Ip: ip, CardID: card}
	all, err := q.FindUnwelcome(ctx, p)
	return len(all) > 0, err
}

// domainsOf are the domain of an email address and those above it.
func domainsOf(email string) []string {
	out := []string{}
	_, domain, ok := strings.Cut(email, "@")
	for ; ok && domain != ""; _, domain, ok = strings.Cut(domain, ".") {
		out = append(out, domain)
	}
	return out
}

// mayOrder refuses those from whom the host takes nothing, and those who tried out cards. They
// hear to whom they can write, and not why.
func (s *Service) mayOrder(ctx context.Context, q *db.Queries, seller db.Seller, language, email string, ip netip.Addr) error {
	var from *netip.Addr
	if ip.IsValid() {
		from = &ip
	}
	no, err := s.unwelcome(ctx, q, seller.ID, email, from, "")
	if err != nil {
		return err
	}
	if from != nil && !no {
		if no, err = q.TriedCardsFrom(ctx, db.TriedCardsFromParams{Ip: ip, Since: s.now().Add(-lately), Most: mostRefusals}); err != nil {
			return err
		}
	}
	if no {
		return problem{notTaken.code, fmt.Sprintf(notTaken.en, seller.Email), fmt.Sprintf(notTaken.de, seller.Email)}.in(language)
	}
	return nil
}

// addressLine is where somebody lives, on one line.
func addressLine(a *salesv1.PostalAddress) string {
	parts := slices.Clone(a.GetLines())
	parts = append(parts, strings.TrimSpace(a.GetPostcode()+" "+a.GetCity()), a.GetRegion(), paper.Country("en", a.GetCountry()))
	return oneLine(strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.TrimSpace(p) == "" }), ", "), 300)
}

var errNoOrder = form.Invalid("there is no such order")
