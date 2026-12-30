// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
)

// What an order in the shop needs of sales (ADR-0051).

// askNumberFor is how long somebody who orders waits for the tax office's answer. Without one,
// their number is asked about later, as others are.
const askNumberFor = 6 * time.Second

// OrderedBuyer checks who orders, as SaveBuyer does, and asks at once whether the VAT number of
// a firm is good: it decides about the price.
func (s *Service) OrderedBuyer(ctx context.Context, in *salesv1.Buyer) (db.Buyer, error) {
	p, err := parseBuyer(in)
	if err != nil {
		return db.Buyer{}, err
	}
	b := db.Buyer{
		Firm: p.Firm, Name: p.Name, AddressLines: p.AddressLines, Postcode: p.Postcode, City: p.City, Region: p.Region, Country: p.Country,
		Email: p.Email, Language: p.Language, TaxNumber: p.TaxNumber, NumberState: p.NumberState, Copies: p.Copies,
	}
	if b.NumberState == numberAsking {
		s.askNow(ctx, &b)
	}
	return b, nil
}

// askNow asks the tax office about the number of somebody who orders. Answers are kept for a
// while, as a page asks for a price again and again. No answer is no error.
func (s *Service) askNow(ctx context.Context, b *db.Buyer) {
	n, err := tax.ParseNumber(b.Country, b.TaxNumber)
	if err != nil || s.cfg.VIES == nil {
		return
	}
	now := s.cfg.Now()
	got, at, ok := s.numbers.get(n.String(), now)
	if !ok {
		var own *tax.Number
		if seller, err := sellers.Of(ctx, s.store.Queries(), b.CustomerID); err == nil {
			if n, err := tax.ParseNumber(seller.Country, seller.TaxNumber); err == nil {
				own = &n
			}
		}
		ctx, cancel := context.WithTimeout(ctx, askNumberFor)
		defer cancel()
		if got, err = s.cfg.VIES.Check(ctx, n, own); err != nil {
			s.log.InfoContext(ctx, "the tax office does not say now whether a VAT number is good", "error", err)
			return
		}
		at = now
		s.numbers.put(n.String(), got, now)
	}
	b.NumberState = numberBad
	if got.Valid {
		b.NumberState = numberGood
	}
	b.NumberAt, b.NumberName, b.NumberAddress, b.NumberProof = &at, got.Name, got.Address, got.Proof
}

// numbers are what the tax office said of VAT numbers a while ago.
type numbers struct {
	mu  sync.Mutex
	all map[string]toldNumber
}

type toldNumber struct {
	answer vies.Answer
	at     time.Time
}

const (
	numbersFor  = time.Hour
	mostNumbers = 1000
)

func (n *numbers) get(number string, now time.Time) (vies.Answer, time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, ok := n.all[number]
	return t.answer, t.at, ok && now.Sub(t.at) < numbersFor
}

func (n *numbers) put(number string, a vies.Answer, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.all == nil || len(n.all) >= mostNumbers {
		n.all = map[string]toldNumber{}
	}
	n.all[number] = toldNumber{a, now}
}

// BuyerMessage is who buys as the contract has it, and BuyerFrom the other way round, for what
// BuyerMessage returned.
func BuyerMessage(b db.Buyer) *salesv1.Buyer { return buyerMessage(b, nil) }

// BuyerFrom is described at BuyerMessage.
func BuyerFrom(m *salesv1.Buyer) db.Buyer {
	at := m.GetAddress()
	b := db.Buyer{
		Firm: m.GetFirm(), Name: m.GetName(), AddressLines: at.GetLines(), Postcode: at.GetPostcode(), City: at.GetCity(), Region: at.GetRegion(), Country: at.GetCountry(),
		Email: m.GetEmail(), Language: m.GetLanguage(), TaxNumber: m.GetTaxNumber(), NumberState: numberStates[m.GetNumberState()],
		NumberName: m.GetNumberName(), NumberAddress: m.GetNumberAddress(), NumberProof: m.GetNumberProof(),
	}
	if m.GetNumberAt() != nil {
		t := m.GetNumberAt().AsTime()
		b.NumberAt = &t
	}
	return b
}

// SaveOrderedBuyer keeps who ordered as the buyer of a customer who has just come. b is what
// OrderedBuyer returned.
func (s *Service) SaveOrderedBuyer(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, b db.Buyer, now time.Time) error {
	if _, err := q.SaveBuyer(ctx, db.SaveBuyerParams{
		CustomerID: customer, Firm: b.Firm, Name: b.Name, AddressLines: b.AddressLines, Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country,
		Email: b.Email, Language: b.Language, TaxNumber: b.TaxNumber, NumberState: b.NumberState, Copies: append([]string{}, b.Copies...), Now: now,
	}); err != nil {
		return err
	}
	if b.NumberState == numberAsking {
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventNumber, Subject: customer.String()})
	}
	if b.NumberAt == nil {
		return nil
	}
	_, err := q.SetNumberAnswer(ctx, db.SetNumberAnswerParams{
		CustomerID: customer, TaxNumber: b.TaxNumber, Country: b.Country, NumberState: b.NumberState, NumberName: b.NumberName, NumberAddress: b.NumberAddress, NumberProof: b.NumberProof, Now: *b.NumberAt,
	})
	return err
}

// Ordered is what somebody ordered.
type Ordered struct {
	Customer db.Organization
	Product  db.Product
	Price    db.ProductPrice
	Voucher  *db.Voucher
	// Number is that of the order, for the audit log.
	Number string
	// Until is the first day after the first period, if that is not as long as others. Its price is the
	// same: a year at a registry is one, whenever somebody pays for it.
	Until *time.Time
	// Waits says that the money for it comes later, by a transfer. What a stranger could do harm with
	// waits for that: see Came.
	Waits bool
}

// StartOrdered gives a customer what they ordered, from today on. The price and the voucher
// were promised to them with the order: it does not matter what the host changed since.
func (s *Service) StartOrdered(ctx context.Context, tx pgx.Tx, q *db.Queries, o Ordered, now time.Time) (uuid.UUID, error) {
	if err := s.MayResell(ctx, q, o.Product, o.Customer); err != nil {
		return uuid.Nil, err
	}
	made, err := q.InsertSubscription(ctx, db.InsertSubscriptionParams{CustomerID: o.Customer.ID, ProductID: o.Product.ID, PriceID: o.Price.ID, Now: now})
	if err != nil {
		return uuid.Nil, err
	}
	all := map[string]string{"customer": o.Customer.Name, "product": o.Product.Name, "price": offerOf(o.Price).text(), "period": o.Price.Period, "order": o.Number}
	if v := o.Voucher; v != nil {
		if err := useVoucher(ctx, q, *v, made.ID); err != nil {
			return made.ID, err
		}
		all["voucher"] = v.Code
	}
	day, err := Today(ctx, q, o.Product.SellerID, now)
	if err != nil {
		return made.ID, err
	}
	anchor := day.Day()
	if o.Until != nil {
		anchor = o.Until.Day()
		if err := q.SetCotermTo(ctx, db.SetCotermToParams{ID: made.ID, CotermTo: *o.Until}); err != nil {
			return made.ID, err
		}
	}
	if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: made.ID, BilledTo: day.AddDate(0, 0, -1), Anchor: int16(anchor), Fresh: true}); err != nil { //nolint:gosec // a day of the month
		return made.ID, err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionSubscriptionStarted, TargetType: "customer", TargetID: o.Customer.ID.String(), Details: all})
	if err != nil || o.Waits {
		return made.ID, err
	}
	return made.ID, s.resells(ctx, tx, q, o.Customer, o.Product, made.ID, now)
}

// Came is about something that waited for its money, which is here now.
func (s *Service) Came(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, subscription uuid.UUID, now time.Time) error {
	sub, err := q.LockSubscription(ctx, subscription)
	if err != nil || sub.EndedAt != nil {
		return err
	}
	row, err := q.GetPriceOfProduct(ctx, sub.PriceID)
	if err != nil {
		return err
	}
	return s.resells(ctx, tx, q, org, row.Product, sub.ID, now)
}

// resells makes a customer a reseller, if that is what they ordered.
func (s *Service) resells(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, p db.Product, subscription uuid.UUID, now time.Time) error {
	if p.Kind != KindReselling {
		return nil
	}
	return s.cfg.Resellers.Sell(ctx, tx, q, resellers.Sold{Customer: org, Plan: *p.ResellerPlanID, Subscription: subscription}, now)
}

// Fresh is something as if somebody had just ordered it, for working out what it costs.
func Fresh(customer uuid.UUID, p db.Product, price db.ProductPrice, v *db.Voucher, day time.Time) db.LivingSubscriptionsRow {
	before := day.AddDate(0, 0, -1)
	out := db.LivingSubscriptionsRow{ProductName: p.Name, Kind: p.Kind, ByHand: p.ByHand, ProductPrice: price}
	out.Subscription = db.Subscription{ID: uuid.New(), CustomerID: customer, ProductID: p.ID, PriceID: price.ID, StartedAt: day, BilledTo: &before, Fresh: true}
	out.Subscription.Anchor.Int16, out.Subscription.Anchor.Valid = int16(day.Day()), true //nolint:gosec // a day of the month
	if v != nil {
		out.Voucher, out.VoucherKind, out.VoucherPercent, out.VoucherAmount = v.Code, v.Kind, v.Percent.Int32, v.Amount.Int64
		out.Subscription.VoucherID, out.Subscription.VoucherLeft = &v.ID, v.Periods
	}
	return out
}

// Text is one of the host's texts that holds.
type Text struct {
	Version uuid.UUID
	// Role is what it is, as the database has it, and Name what it is called.
	Role, Name string
	Number     int32
	// Asks says that customers agree to it. All do so to the terms.
	Asks bool
}

// Texts returns the texts of a seller that hold now, in a language as far as they are there in it.
func Texts(ctx context.Context, q *db.Queries, seller uuid.UUID, language string, now time.Time) ([]Text, error) {
	all, err := readTexts(ctx, q, seller)
	if err != nil {
		return nil, err
	}
	var out []Text
	for _, t := range all.all {
		holds := standingOf(all.versions[t.ID], 0, now).holds
		if t.RetiredAt != nil || holds == nil {
			continue
		}
		one := Text{Version: holds.ID, Role: t.Role, Name: t.Name, Number: holds.Number, Asks: holds.Asks || t.Role == "terms"}
		if slices.Contains(holds.Languages, language) {
			words, err := q.ListTermWords(ctx, holds.ID)
			if err != nil {
				return nil, err
			}
			for _, w := range words {
				if w.Language == language {
					one.Name = w.Name
				}
			}
		}
		out = append(out, one)
	}
	return out, nil
}

// TextIn is a version of a text in a language, or in the one in which it was written.
func TextIn(ctx context.Context, q *db.Queries, version uuid.UUID, language string) (name, body, in string, err error) {
	row, err := q.GetTermVersion(ctx, version)
	if store.IsNotFound(err) {
		return "", "", "", errNoVersion
	}
	if err != nil {
		return "", "", "", err
	}
	name, body, in = row.Name, row.TermVersion.Body, row.TermVersion.Language
	if in == language {
		return name, body, in, nil
	}
	words, err := q.ListTermWords(ctx, version)
	for _, w := range words {
		if w.Language == language {
			name, body, in = w.Name, w.Body, w.Language
		}
	}
	return name, body, in, err
}

// PeriodOf is how often a price is paid.
func PeriodOf(name string) salesv1.Period { return valueOf(periods, name) }

// LooseBuyer is who orders as far as they have said it, for a price before the order: what is
// missing or wrong is left out. Without a country, they are where the seller is.
func (s *Service) LooseBuyer(ctx context.Context, in *salesv1.Buyer, seller db.Seller) db.Buyer {
	at := in.GetAddress()
	b := db.Buyer{Firm: in.GetFirm(), Country: strings.ToUpper(strings.TrimSpace(at.GetCountry())), NumberState: numberNone}
	if !countryCode.MatchString(b.Country) {
		b.Country, b.Region, b.Postcode = seller.Country, seller.Region, seller.Postcode
	} else {
		loose := func(text string) string { return (&checked{}).line("", text, 0, maxAddress) }
		b.Region, b.Postcode, b.City = loose(at.GetRegion()), loose(at.GetPostcode()), loose(at.GetCity())
		for _, l := range at.GetLines() {
			if l = loose(l); l != "" && len(b.AddressLines) < maxLines {
				b.AddressLines = append(b.AddressLines, l)
			}
		}
	}
	if n, err := tax.ParseNumber(b.Country, strings.ToUpper(strings.TrimSpace(in.GetTaxNumber()))); err == nil && b.Firm {
		b.TaxNumber, b.NumberState = n.String(), numberAsking
		s.askNow(ctx, &b)
	}
	return b
}
