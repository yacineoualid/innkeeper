// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"slices"
	"strconv"
	"strings"
)

type taxLine struct {
	ID        string           `json:"id"`
	Object    string           `json:"object"`
	Amount    int64            `json:"amount"`
	Tax       int64            `json:"amount_tax"`
	Reference string           `json:"reference"`
	Behaviour string           `json:"tax_behavior"`
	Code      string           `json:"tax_code"`
	Breakdown []map[string]any `json:"tax_breakdown,omitempty"`
	// back is what was taken back, with its tax.
	back, backTax int64
}

// taxed is a calculation, a sale that Stripe was told of, or what of it was taken back.
type taxed struct {
	ID        string         `json:"id"`
	Object    string         `json:"object"`
	Currency  string         `json:"currency"`
	Reference string         `json:"reference,omitempty"`
	Type      string         `json:"type,omitempty"`
	Lines     map[string]any `json:"line_items"`
	lines     []*taxLine
}

// place is a state, a county or a city with its rate, in thousandths of a percent, on a part of
// the price in hundredths.
type place struct {
	name, level string
	rate, on    int64
}

// places are made up, near what is true. Hosting is taxed there, and work by hand is not.
var places = map[string][]place{
	"TX": {{"Texas", "state", 6250, 80}, {"Austin", "city", 1000, 80}, {"Austin MTA", "district", 1000, 80}},
	"NY": {{"New York", "state", 4000, 100}, {"New York City", "city", 4500, 100}, {"Metropolitan Commuter Transportation District", "district", 375, 100}},
	"OH": {{"Ohio", "state", 5750, 100}},
}

func percent(thousandths int64) string {
	text := strconv.FormatInt(thousandths/1000, 10)
	if rest := thousandths % 1000; rest > 0 {
		text += "." + strings.TrimRight(strconv.FormatInt(1000+rest, 10)[1:], "0")
	}
	return text
}

func (s *Server) taxes() {
	s.calculations, s.transactions, s.states = map[string]*taxed{}, map[string]*taxed{}, []string{"NY", "TX"}
	const write = "tax_calculations_and_transactions_write"
	s.handle("GET /v1/tax/settings", "tax_settings_read", false, func(*request) (any, error) {
		if s.taxOff {
			return map[string]any{"object": "tax.settings", "status": "pending", "status_details": map[string]any{"pending": map[string]any{"missing_fields": []string{"head_office"}}}}, nil
		}
		return map[string]any{"object": "tax.settings", "status": "active", "status_details": map[string]any{"active": map[string]any{}, "pending": nil}}, nil
	})
	s.handle("GET /v1/tax/registrations", "tax_settings_read", false, func(r *request) (any, error) {
		r.str("status")
		r.str("limit")
		data := []any{map[string]any{"id": "taxreg_de", "country": "DE", "country_options": map[string]any{"de": map[string]any{"type": "oss_union"}}, "status": "active"}}
		for _, state := range s.states {
			data = append(data, map[string]any{"id": "taxreg_" + state, "country": "US", "country_options": map[string]any{"us": map[string]any{"state": state, "type": "state_sales_tax"}}, "status": "active"})
		}
		return map[string]any{"object": "list", "data": data, "has_more": false}, nil
	})
	s.handle("POST /v1/tax/calculations", write, false, s.calculate)
	s.handle("POST /v1/tax/transactions/create_from_calculation", write, false, s.tellSale)
	s.handle("POST /v1/tax/transactions/create_reversal", write, false, s.tellCredit)
}

func (t *taxed) show() *taxed {
	data := make([]any, len(t.lines))
	for i, l := range t.lines {
		data[i] = l
	}
	t.Lines = map[string]any{"object": "list", "data": data, "has_more": false}
	return t
}

func (s *Server) calculate(r *request) (any, error) {
	if s.taxOff {
		return nil, invalid("stripe_tax_inactive", "", "Stripe Tax hasn't been activated on your account.")
	}
	const at = "customer_details[address]"
	c := &taxed{ID: s.id("taxcalc"), Object: "tax.calculation", Currency: r.str("currency")}
	country, state, code := r.str(at+"[country]"), r.str(at+"[state]"), r.str(at+"[postal_code]")
	exempt := r.str("customer_details[taxability_override]") == "customer_exempt"
	for _, p := range []string{at + "[city]", at + "[line1]", at + "[line2]", "customer_details[address_source]", "expand[]"} {
		r.str(p)
	}
	if country != "US" || len(code) < 5 || code == "00000" {
		return nil, invalid("customer_tax_location_invalid", "customer_details[address]", "The customer's location isn't recognized. Set a valid customer address in order to calculate tax.")
	}
	for i := 0; ; i++ {
		p := "line_items[" + strconv.Itoa(i) + "]"
		if !r.params.Has(p + "[amount]") {
			break
		}
		n, err := r.number(p + "[amount]")
		if err != nil {
			return nil, err
		}
		l := &taxLine{ID: s.id("tax_li"), Object: "tax.calculation_line_item", Amount: n, Reference: r.str(p + "[reference]"), Behaviour: r.str(p + "[tax_behavior]"), Code: r.str(p + "[tax_code]")}
		if slices.ContainsFunc(c.lines, func(o *taxLine) bool { return o.Reference == l.Reference }) || l.Behaviour != "exclusive" {
			return nil, invalid("parameter_invalid", p+"[reference]", "This made-up Stripe wants one reference for each line, and taxes on top.")
		}
		s.tax(l, state, exempt)
		c.lines = append(c.lines, l)
	}
	if err := r.unknown(); err != nil {
		return nil, err
	}
	s.calculations[c.ID] = c
	return c.show(), nil
}

// tax works out what a line costs in a state.
func (s *Server) tax(l *taxLine, state string, exempt bool) {
	one := func(p place, reason string) {
		b := map[string]any{"amount": 0, "taxable_amount": 0, "sourcing": "destination", "taxability_reason": reason, "tax_rate_details": nil, "jurisdiction": map[string]any{"country": "US", "display_name": p.name, "level": p.level, "state": state}}
		if reason == "standard_rated" {
			on := (l.Amount*p.on + 50) / 100
			n := (on*p.rate + 50_000) / 100_000
			l.Tax += n
			b["amount"], b["taxable_amount"], b["tax_rate_details"] = n, on, map[string]any{"display_name": "Sales Tax", "percentage_decimal": percent(p.rate), "tax_type": "sales_tax"}
		}
		l.Breakdown = append(l.Breakdown, b)
	}
	for _, p := range places[state] {
		switch {
		case !slices.Contains(s.states, state):
			one(p, "not_collecting")
		case exempt:
			one(p, "customer_exempt")
		case l.Code != "txcd_10701100":
			one(p, "product_exempt")
		default:
			one(p, "standard_rated")
		}
	}
	if places[state] == nil {
		one(place{name: "Somewhere", level: "state"}, "not_collecting")
	}
}

func (s *Server) unused(reference string) error {
	for _, t := range s.transactions {
		if t.Reference == reference {
			return invalid("", "reference", "A transaction with this reference already exists.")
		}
	}
	return nil
}

func (s *Server) tellSale(r *request) (any, error) {
	c := s.calculations[r.str("calculation")]
	if c == nil {
		return nil, missing("tax calculation", r.params.Get("calculation"))
	}
	t := &taxed{ID: s.id("tax"), Object: "tax.transaction", Type: "transaction", Currency: c.Currency, Reference: r.str("reference")}
	r.str("posted_at")
	r.str("expand[]")
	if err := r.unknown(); err != nil {
		return nil, err
	}
	if err := s.unused(t.Reference); err != nil {
		return nil, err
	}
	for _, l := range c.lines {
		again := *l
		again.ID, again.Object, again.Breakdown = s.id("tax_li"), "tax.transaction_line_item", nil
		t.lines = append(t.lines, &again)
	}
	s.transactions[t.ID] = t
	return t.show(), nil
}

func (s *Server) tellCredit(r *request) (any, error) {
	was := s.transactions[r.str("original_transaction")]
	if was == nil {
		return nil, missing("tax transaction", r.params.Get("original_transaction"))
	}
	t := &taxed{ID: s.id("tax"), Object: "tax.transaction", Type: "reversal", Currency: was.Currency, Reference: r.str("reference")}
	if r.str("mode") != "partial" {
		return nil, invalid("parameter_invalid", "mode", "This made-up Stripe knows partial reversals only.")
	}
	if err := s.unused(t.Reference); err != nil {
		return nil, err
	}
	for i := 0; r.params.Has("line_items[" + strconv.Itoa(i) + "][amount]"); i++ {
		p := "line_items[" + strconv.Itoa(i) + "]"
		n, err := r.number(p + "[amount]")
		if err != nil {
			return nil, err
		}
		tax, err := r.number(p + "[amount_tax]")
		if err != nil {
			return nil, err
		}
		id := r.str(p + "[original_line_item]")
		j := slices.IndexFunc(was.lines, func(l *taxLine) bool { return l.ID == id })
		if j < 0 {
			return nil, missing("line item", id)
		}
		l := was.lines[j]
		if n > 0 || tax > 0 || n == 0 && tax == 0 || l.back-n > l.Amount || l.backTax-tax > l.Tax {
			return nil, invalid("parameter_invalid", p+"[amount]", "The amounts are below zero, and not more than is left of the line.")
		}
		l.back, l.backTax = l.back-n, l.backTax-tax
		t.lines = append(t.lines, &taxLine{ID: s.id("tax_li"), Object: "tax.transaction_line_item", Amount: n, Tax: tax, Reference: r.str(p + "[reference]")})
	}
	if err := r.unknown(); err != nil {
		return nil, err
	}
	s.transactions[t.ID] = t
	return t.show(), nil
}

// TaxTold returns the sum of the sales without tax that Stripe was told of, less what was taken
// back, the tax on them, and how many there were of both.
func (s *Server) TaxTold() (net, tax int64, transactions int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.transactions {
		for _, l := range t.lines {
			net, tax = net+l.Amount, tax+l.Tax
		}
	}
	return net, tax, len(s.transactions)
}

// Calculations is how often somebody asked for a tax.
func (s *Server) Calculations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calculations)
}

// TaxOff has Stripe Tax not set up, or set up again.
func (s *Server) TaxOff(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taxOff = off
}
