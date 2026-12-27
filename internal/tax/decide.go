// SPDX-License-Identifier: AGPL-3.0-only

package tax

import (
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
)

// Status is how the seller stands with the tax office at home.
type Status string

const (
	// Registered sellers charge tax.
	Registered Status = "registered"
	// Small sellers are let off, as small enterprises are in most countries.
	Small Status = "small"
	// Untaxed is for sellers where there is no such tax.
	Untaxed Status = "untaxed"
)

// Seller is what the tax office knows of who sells.
type Seller struct {
	At     Place
	Status Status
	// OneStop says that the seller charges consumers in the EU the tax of their country, and
	// pays all of it through the One-Stop-Shop. Without it, a seller in the EU charges the
	// tax of home, which is right up to a limit of sales in a year.
	OneStop bool
	// Elsewhere are other countries where the seller is registered, so that consumers there
	// pay that country's tax.
	Elsewhere []string
	// Own are rates that the seller entered, which go before all others.
	Own []OwnRate
	// USA says that somebody else knows the taxes of buyers in the USA, and has to be asked: each
	// state, county and city has its own.
	USA bool
}

// OwnRate is a rate that a seller entered: for countries that this package does not know,
// and for what changed since the release.
type OwnRate struct {
	Country string
	// Region is a state or province; empty for the whole country.
	Region string
	// Name is what the tax is called there, such as "GST".
	Name string
	Rate Rate
	// Firms says that firms pay it, too.
	Firms bool
}

// Buyer is what the tax office asks of who buys.
type Buyer struct {
	At Place
	// Firm is a business that buys for itself.
	Firm bool
	// Proven says that its tax number was found good. Only then does a firm in another
	// country of the EU pay the tax itself.
	Proven bool
}

// Kind is what a sale is for the tax office.
type Kind string

const (
	// Home is taxed where the seller is.
	Home Kind = "home"
	// Abroad is taxed where the buyer is, and the seller collects it.
	Abroad Kind = "abroad"
	// Reverse is taxed where the buyer is, who pays it to the tax office themselves.
	Reverse Kind = "reverse"
	// Outside is not taxed by the seller's country, as the buyer is elsewhere.
	Outside Kind = "outside"
	// Exempt is not taxed, as the seller is a small enterprise.
	Exempt Kind = "exempt"
	// None is where there is no such tax.
	None Kind = "none"
	// Own is a rate that the seller entered.
	Own Kind = "own"
	// Asked is what somebody else has to say. The tax comes on top of the price.
	Asked Kind = "asked"
)

// Caution is something that the seller should know about a sale.
type Caution string

const (
	// NeedsOneStop: consumers there pay their country's tax from the first sale on, and the
	// seller has not said that they are registered to collect it.
	NeedsOneStop Caution = "needs_one_stop"
	// NeedsRegistration: the buyer's country may want the seller to register there.
	NeedsRegistration Caution = "needs_registration"
	// NotProven: the firm would pay the tax itself if its number were found good.
	NotProven Caution = "not_proven"
	// OwnRules: the buyer is in a region with rules of its own, such as the Canary Islands or
	// Réunion. Whether the seller owes something there is a question for an adviser.
	OwnRules Caution = "own_rules"
	// Unknown: nobody said where the buyer is, or what rate holds there.
	Unknown Caution = "unknown"
)

// Decision is how a sale is taxed.
type Decision struct {
	Kind Kind
	// Country whose tax it is; empty for none.
	Country string
	// Name of the tax, such as "VAT".
	Name string
	Rate Rate
	// Caution is empty if there is nothing to say.
	Caution Caution
	// home is the rate that a price with tax in it was made with.
	home Rate
}

// Decide says how a sale on a day is taxed. By hand says that people do the work, such as
// moving a site, and not a program: the tax office tells the two apart.
func Decide(s Seller, b Buyer, byHand bool, on time.Time) Decision {
	from := areaOf(s.At)
	usual, listed := rateOf(from.rate, on)
	home := OwnRate{Country: from.country, Name: "VAT", Rate: usual}
	own, entered := s.own(s.At, false)
	if entered {
		home = own
	}
	if s.Status != Registered {
		home.Rate = 0
	}
	d := s.decide(b, byHand, on, from, home, listed, entered)
	d.home = home.Rate
	return d
}

// decide is Decide without the rate of home, which is listed in this package, or entered by
// the seller, or neither.
func (s Seller) decide(b Buyer, byHand bool, on time.Time, from area, home OwnRate, listed, entered bool) Decision {
	atHome := func(c Caution) Decision {
		switch {
		case s.Status == Small:
			return Decision{Kind: Exempt, Caution: c}
		case s.Status != Registered || from.free:
			return Decision{Kind: None, Caution: c}
		case !listed && !entered:
			return Decision{Kind: None, Caution: Unknown}
		}
		return Decision{Kind: Home, Country: home.Country, Name: home.Name, Rate: home.Rate, Caution: c}
	}
	if b.At.Country == "" {
		return atHome(Unknown)
	}
	// Work that people in Europe do for a consumer is taxed where they are, wherever that one is.
	if atHands := byHand && !b.Firm && (from.eu || from.country == "GB"); s.USA && b.At.Country == "US" && !atHands {
		return Decision{Kind: Asked, Country: "US", Name: "Sales tax"}
	}
	to := areaOf(b.At)
	if to.country == from.country && to.eu == from.eu && to.free == from.free {
		if o, ok := s.own(b.At, b.Firm); ok && s.Status == Registered {
			return Decision{Kind: Home, Country: o.Country, Name: o.Name, Rate: o.Rate}
		}
		if s.Status == Registered && !listed && entered {
			return Decision{Kind: None} // such as a state where the seller need not collect
		}
		d := atHome("")
		// A region of the same country with a rate of its own, such as Madeira.
		if r, ok := rateOf(to.rate, on); ok && d.Kind == Home && to.rate != from.rate {
			d.Rate = r
		}
		return d
	}
	if o, ok := s.own(b.At, b.Firm); ok {
		return Decision{Kind: Own, Country: o.Country, Name: o.Name, Rate: o.Rate}
	}

	registered := slices.ContainsFunc(s.Elsewhere, func(c string) bool { return areaOf(Place{Country: c}).country == to.country })
	there, taxed := rateOf(to.rate, on)
	taxed = taxed && !to.free
	theirs := Decision{Kind: Abroad, Country: to.country, Name: "VAT", Rate: there}
	// A part of an EU country where the EU's rules on VAT do not hold.
	apart := !to.eu && InEU(to.country)
	switch {
	case apart && taxed && to.country == from.country && s.Status == Registered:
		return Decision{Kind: Home, Country: to.country, Name: "VAT", Rate: there, Caution: OwnRules}
	case from.eu && to.eu:
		switch {
		case b.Firm && b.Proven:
			return Decision{Kind: Reverse, Country: to.country, Name: "VAT"}
		case !byHand && (s.OneStop || registered):
			if b.Firm {
				theirs.Caution = NotProven
			}
			return theirs
		case b.Firm:
			return atHome(NotProven)
		}
		return atHome("")
	case b.Firm:
		return Decision{Kind: Outside}
	case apart:
		return Decision{Kind: Outside, Caution: OwnRules}
	case byHand && (from.eu || from.country == "GB"):
		return atHome("")
	case byHand:
		return Decision{Kind: Outside}
	case taxed && registered, to.eu && s.OneStop:
		return theirs
	case to.eu:
		return Decision{Kind: Outside, Caution: NeedsOneStop}
	case taxed:
		return Decision{Kind: Outside, Caution: NeedsRegistration}
	}
	return Decision{Kind: Outside}
}

// own finds the rate that the seller entered for a place: that of the region first.
func (s Seller) own(p Place, firm bool) (OwnRate, bool) {
	var whole *OwnRate
	for i, o := range s.Own {
		if o.Country != p.Country || firm && !o.Firms {
			continue
		}
		if o.Region == "" {
			whole = &s.Own[i]
		} else if strings.EqualFold(o.Region, strings.TrimSpace(p.Region)) {
			return o, true
		}
	}
	if whole == nil {
		return OwnRate{}, false
	}
	return *whole, true
}

// Taxed is an amount with its tax.
type Taxed struct {
	Net, Tax, Gross money.Amount
}

// Price returns what a buyer pays for a price, which has the tax in it or not.
//
// A price with tax in it is what a consumer pays, wherever they live: the tax of their
// country is inside. Who pays no tax to the seller pays the price less the tax of the
// seller's own country, which is what the price was made with. A price without tax is the
// same for all, and the tax comes on top. Of a tax that somebody else has to say, Price
// knows nothing: it is the price before that.
func (d Decision) Price(price money.Amount, taxIn bool) (Taxed, error) {
	if !taxIn {
		tax, err := d.Rate.On(price)
		if err != nil {
			return Taxed{}, err
		}
		gross, err := price.Add(tax)
		return Taxed{price, tax, gross}, err
	}
	in := d.Rate
	if d.lessTax() {
		in = d.home
	}
	tax, err := in.In(price)
	if err != nil {
		return Taxed{}, err
	}
	less, err := tax.Neg()
	if err != nil {
		return Taxed{}, err
	}
	net, err := price.Add(less)
	if err != nil {
		return Taxed{}, err
	}
	if d.lessTax() {
		nothing, err := money.New(0, price.Currency())
		return Taxed{net, nothing, net}, err
	}
	return Taxed{net, tax, price}, nil
}

// lessTax is a sale without tax at a price that was made with it.
func (d Decision) lessTax() bool {
	return d.Kind == Reverse || d.Kind == Outside || d.Kind == Asked
}

// Inside reports whether a price that has tax in it keeps it for this sale. Otherwise the
// buyer pays the price without the tax, as Price has it.
func (d Decision) Inside(taxIn bool) bool { return taxIn && !d.lessTax() }
