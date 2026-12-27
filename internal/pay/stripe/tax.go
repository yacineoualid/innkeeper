// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

// What Stripe Tax calls what is sold (its product tax codes).
const (
	codeHosting = "txcd_10701100" // website hosting
	codeWork    = "txcd_20030000" // services in general
)

var _ pay.Taxes = (*Client)(nil)

// usStates are those of the USA by their names, as people enter them.
var usStates = map[string]string{
	"alabama": "AL", "alaska": "AK", "arizona": "AZ", "arkansas": "AR", "california": "CA", "colorado": "CO", "connecticut": "CT", "delaware": "DE", "district of columbia": "DC",
	"florida": "FL", "georgia": "GA", "hawaii": "HI", "idaho": "ID", "illinois": "IL", "indiana": "IN", "iowa": "IA", "kansas": "KS", "kentucky": "KY", "louisiana": "LA", "maine": "ME",
	"maryland": "MD", "massachusetts": "MA", "michigan": "MI", "minnesota": "MN", "mississippi": "MS", "missouri": "MO", "montana": "MT", "nebraska": "NE", "nevada": "NV",
	"new hampshire": "NH", "new jersey": "NJ", "new mexico": "NM", "new york": "NY", "north carolina": "NC", "north dakota": "ND", "ohio": "OH", "oklahoma": "OK", "oregon": "OR",
	"pennsylvania": "PA", "rhode island": "RI", "south carolina": "SC", "south dakota": "SD", "tennessee": "TN", "texas": "TX", "utah": "UT", "vermont": "VT", "virginia": "VA",
	"washington": "WA", "west virginia": "WV", "wisconsin": "WI", "wyoming": "WY",
}

// stateOf is the code of a state that somebody entered, or nothing if it is none.
func stateOf(text string) string {
	text = strings.TrimSpace(text)
	if code := usStates[strings.ToLower(text)]; code != "" {
		return code
	}
	for _, code := range usStates {
		if strings.EqualFold(code, text) {
			return code
		}
	}
	return ""
}

// TaxStates implements pay.Taxes.
func (c *Client) TaxStates(ctx context.Context) ([]string, error) {
	var set struct {
		Status  string `json:"status"`
		Details struct {
			Pending struct {
				Missing []string `json:"missing_fields"`
			} `json:"pending"`
		} `json:"status_details"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/tax/settings", nil, "", &set); err != nil {
		return nil, err
	}
	if set.Status != "active" {
		return nil, fmt.Errorf("%w: %s", pay.ErrNotReady, strings.ReplaceAll(strings.Join(set.Details.Pending.Missing, ", "), "_", " "))
	}
	all, err := list[registration](ctx, c, "/v1/tax/registrations", url.Values{"status": {"active"}})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range all {
		if s := r.Options.USA.State; r.Country == "US" && s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out, nil
}

type registration struct {
	ID      string `json:"id"`
	Country string `json:"country"`
	Options struct {
		USA struct {
			State string `json:"state"`
		} `json:"us"`
	} `json:"country_options"`
}

func (r registration) name() string { return r.ID }

type taxLine struct {
	ID        string `json:"id"`
	Reference string `json:"reference"`
	Tax       int64  `json:"amount_tax"`
	Breakdown []struct {
		Amount int64 `json:"amount"`
		On     int64 `json:"taxable_amount"`
		Where  struct {
			Name string `json:"display_name"`
		} `json:"jurisdiction"`
		// Rate is nil where nothing is taxed.
		Rate *struct {
			Percent string `json:"percentage_decimal"`
		} `json:"tax_rate_details"`
	} `json:"tax_breakdown"`
}

// taxed is a calculation, or what became of it.
type taxed struct {
	ID       string `json:"id"`
	Currency string `json:"currency"`
	Lines    struct {
		Data []taxLine `json:"data"`
		More bool      `json:"has_more"`
	} `json:"line_items"`
}

// Tax implements pay.Taxes.
func (c *Client) Tax(ctx context.Context, s pay.Sale) (pay.TaxAnswer, error) {
	params := url.Values{
		"currency": {strings.ToLower(s.Currency)}, "customer_details[address_source]": {"billing"}, "customer_details[address][country]": {"US"},
		"expand[]": {"line_items.data.tax_breakdown"},
	}
	// Stripe wants the state by its code, and finds it by the ZIP code without it.
	for name, v := range map[string]string{"city": s.City, "state": stateOf(s.Region), "postal_code": s.Postcode} {
		if v != "" {
			params.Set("customer_details[address]["+name+"]", v)
		}
	}
	for i, l := range s.Lines[:min(len(s.Lines), 2)] {
		params.Set("customer_details[address][line"+strconv.Itoa(i+1)+"]", l)
	}
	if s.Exempt {
		params.Set("customer_details[taxability_override]", "customer_exempt")
	}
	for i, p := range s.Parts {
		n, _, err := exact(p.Net)
		if err != nil {
			return pay.TaxAnswer{}, err
		}
		code := codeHosting
		if p.ByHand {
			code = codeWork
		}
		for name, v := range map[string]string{"amount": strconv.FormatInt(n, 10), "reference": p.Name, "tax_code": code, "tax_behavior": "exclusive"} {
			params.Set("line_items["+strconv.Itoa(i)+"]["+name+"]", v)
		}
	}
	var got taxed
	if err := c.call(ctx, http.MethodPost, "/v1/tax/calculations", params, "", &got); err != nil {
		return pay.TaxAnswer{}, taxProblem(err)
	}
	out := pay.TaxAnswer{Calculation: got.ID, Parts: map[string]pay.PartTax{}}
	for _, l := range got.Lines.Data {
		part := pay.PartTax{Tax: amountOf(l.Tax, got.Currency)}
		for _, b := range l.Breakdown {
			if b.Amount != 0 && b.Rate != nil {
				part.Places = append(part.Places, pay.PlaceTax{Place: b.Where.Name, Rate: b.Rate.Percent, On: amountOf(b.On, got.Currency), Tax: amountOf(b.Amount, got.Currency)})
			}
		}
		out.Parts[l.Reference] = part
	}
	for _, p := range s.Parts {
		if t, ok := out.Parts[p.Name]; !ok || t.Tax.Currency() != p.Net.Currency() || t.Tax.Units() < 0 {
			return pay.TaxAnswer{}, fmt.Errorf("Stripe did not say the tax on %s in %s", p.Name, s.Currency) //nolint:staticcheck // Stripe is a name
		}
	}
	return out, nil
}

// taxProblem tells apart what is wrong with a question about taxes.
func taxProblem(err error) error {
	var said *Error
	if !errors.As(err, &said) {
		return err
	}
	switch {
	case said.Code == "customer_tax_location_invalid" || said.Code == "invalid_tax_location":
		return errors.Join(pay.ErrAddress, err)
	case said.Code == "stripe_tax_inactive":
		return errors.Join(pay.ErrNotReady, err)
	case said.Param == "reference":
		return errors.Join(pay.ErrTold, err)
	}
	return err
}

// TellSale implements pay.Taxes.
func (c *Client) TellSale(ctx context.Context, calculation, reference string, at time.Time) (sale string, parts map[string]string, err error) {
	var got taxed
	if err := c.call(ctx, http.MethodPost, "/v1/tax/transactions/create_from_calculation", url.Values{
		"calculation": {calculation}, "reference": {reference}, "posted_at": {strconv.FormatInt(at.Unix(), 10)}, "expand[]": {"line_items"},
	}, "tax:"+reference, &got); err != nil {
		return "", nil, taxProblem(err)
	}
	parts = map[string]string{}
	for _, l := range got.Lines.Data {
		parts[l.Reference] = l.ID
	}
	return got.ID, parts, nil
}

// TellCredit implements pay.Taxes.
func (c *Client) TellCredit(ctx context.Context, sale, reference string, back []pay.TaxBack) (string, error) {
	params := url.Values{"mode": {"partial"}, "original_transaction": {sale}, "reference": {reference}}
	for i, b := range back {
		net, _, err := exact(b.Net)
		if err != nil {
			return "", err
		}
		tax, _, err := exact(b.Tax)
		if err != nil {
			return "", err
		}
		for name, v := range map[string]string{"amount": strconv.FormatInt(-net, 10), "amount_tax": strconv.FormatInt(-tax, 10), "original_line_item": b.Part, "reference": reference + " " + b.Name} {
			params.Set("line_items["+strconv.Itoa(i)+"]["+name+"]", v)
		}
	}
	var got taxed
	if err := c.call(ctx, http.MethodPost, "/v1/tax/transactions/create_reversal", params, "taxback:"+reference, &got); err != nil {
		return "", taxProblem(err)
	}
	return got.ID, nil
}

// exact is count for sums that are no payments: Stripe takes any of them, also nothing.
func exact(a money.Amount) (int64, string, error) {
	c, ok := money.CurrencyOf(a.Currency())
	if ok && a.Units() == 0 {
		return 0, strings.ToLower(c.Code), nil
	}
	return scaled(a)
}
