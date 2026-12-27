// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/pay"
)

// ErrOther means that the two keys are not of the same account.
var ErrOther = errors.New("the publishable key is of another account at Stripe")

// ErrAccount means that the key has no right to say whose it is.
var ErrAccount = errors.New("the key lacks the right Accounts: Read")

// right is one that a key needs, and a call that shows whether it has it.
type right struct {
	pay.Right
	method, path string
	params       url.Values
}

// none is the name of nothing. Whoever wants to change it hears that there is no such thing,
// or, without the right, that they may not.
const none = "innkeeper_looks_for_nothing"

// rights are all that a key needs, in the order of the page in the console. Stripe has no
// call that lists the rights of a key.
var rights = []right{
	{Right: pay.Right{Name: "Accounts", Why: "to see whose the key is"}, method: http.MethodGet, path: "/v1/account"},
	{Right: pay.Right{Name: "Payment Intents", Why: "to have a bill paid", Write: true}, method: http.MethodPost, path: "/v1/payment_intents/pi_" + none + "/cancel"},
	{Right: pay.Right{Name: "Setup Intents", Why: "to keep a way to pay", Write: true}, method: http.MethodPost, path: "/v1/setup_intents/seti_" + none + "/cancel"},
	{Right: pay.Right{Name: "Payment Methods", Why: "to forget one again", Write: true}, method: http.MethodPost, path: "/v1/payment_methods/pm_" + none + "/detach"},
	{Right: pay.Right{Name: "Customers", Why: "to know for whom it is kept", Write: true}, method: http.MethodPost, path: "/v1/customers/cus_" + none},
	{Right: pay.Right{Name: "Charges and Refunds", Why: "to give money back", Write: true}, method: http.MethodPost, path: "/v1/refunds", params: url.Values{"payment_intent": {"pi_" + none}}},
	{Right: pay.Right{Name: "Payment Disputes", Why: "to hear when somebody takes a payment back"}, method: http.MethodGet, path: "/v1/disputes", params: one},
	{Right: pay.Right{Name: "Balance", Why: "for fees, and what a payout is made of"}, method: http.MethodGet, path: "/v1/balance_transactions", params: one},
	{Right: pay.Right{Name: "Payouts", Why: "to compare what reaches your bank"}, method: http.MethodGet, path: "/v1/payouts", params: one},
	{Right: pay.Right{Name: "Events", Why: "to ask what is new"}, method: http.MethodGet, path: "/v1/events", params: one},
	{Right: pay.Right{Name: "Payment Method Domains", Why: "for Apple Pay and Google Pay", Write: true, Optional: true}, method: http.MethodPost, path: "/v1/payment_method_domains/pmd_" + none + "/validate"},
	{Right: pay.Right{Name: "Tax Calculations, Transactions", Why: "for taxes in the USA", Write: true, Optional: true}, method: http.MethodPost, path: "/v1/tax/transactions/create_from_calculation", params: url.Values{"calculation": {"taxcalc_" + none}, "reference": {none}}},
	{Right: pay.Right{Name: "Tax Settings, Registrations", Why: "for taxes in the USA", Optional: true}, method: http.MethodGet, path: "/v1/tax/settings"},
}

var one = url.Values{"limit": {"1"}}

// Rights returns what a key needs.
func Rights() []pay.Right {
	out := make([]pay.Right, len(rights))
	for i, r := range rights {
		out[i] = r.Right
	}
	return out
}

type account struct {
	ID       string `json:"id"`
	Country  string `json:"country"`
	Business struct {
		Name string `json:"name"`
	} `json:"business_profile"`
	Settings struct {
		Dashboard struct {
			Name string `json:"display_name"`
		} `json:"dashboard"`
	} `json:"settings"`
}

type setup struct {
	ID     string `json:"id"`
	Secret string `json:"client_secret"`
	Real   bool   `json:"livemode"`
}

// Account checks the key, and says whose it is and which rights it lacks. It also sees that
// the publishable key is of the same account: ErrOther if not.
func (c *Client) Account(ctx context.Context) (pay.Account, error) {
	var a account
	if err := c.call(ctx, http.MethodGet, "/v1/account", nil, "", &a); errors.Is(err, pay.ErrRight) {
		return pay.Account{}, ErrAccount
	} else if err != nil {
		return pay.Account{}, err
	}
	out := pay.Account{ID: a.ID, Name: a.Business.Name, Country: a.Country}
	if n := a.Settings.Dashboard.Name; n != "" {
		out.Name = n
	}
	for _, r := range rights[1:] {
		var any struct{}
		var said *Error
		switch err := c.call(ctx, r.method, r.path, r.params, "", &any); {
		case errors.Is(err, pay.ErrRight):
			out.Missing = append(out.Missing, r.Name)
		case err == nil || errors.As(err, &said) && !errors.Is(err, pay.ErrLater) && !errors.Is(err, pay.ErrKey):
			// It may do this. That there is no such thing is what it should say.
		default:
			return pay.Account{}, err
		}
	}
	if slices.Contains(out.Missing, "Setup Intents") {
		// Then only the test of the pair is missing, and it is made with the next check.
		var b struct {
			Real bool `json:"livemode"`
		}
		err := c.call(ctx, http.MethodGet, "/v1/balance", nil, "", &b)
		out.Real = b.Real
		return out, err
	}
	var err error
	out.Real, err = c.pair(ctx)
	return out, err
}

// pair sees whether both keys are of one account: what the one makes, the other can read. It
// also says whether real money moves.
func (c *Client) pair(ctx context.Context) (real bool, err error) {
	var made setup
	if err := c.call(ctx, http.MethodPost, "/v1/setup_intents", url.Values{"usage": {"off_session"}, "automatic_payment_methods[enabled]": {"true"}, "description": {"Innkeeper checks the keys"}}, "", &made); err != nil {
		return false, err
	}
	defer func() {
		// Nothing depends on it: nobody has its secret.
		_ = c.call(context.WithoutCancel(ctx), http.MethodPost, "/v1/setup_intents/"+made.ID+"/cancel", nil, "", &setup{})
	}()
	browser := *c
	browser.Key = c.PublicKey
	var seen setup
	err = browser.call(ctx, http.MethodGet, "/v1/setup_intents/"+made.ID, url.Values{"client_secret": {made.Secret}}, "", &seen)
	switch {
	case err == nil && seen.ID == made.ID:
		return made.Real, nil
	case errors.Is(err, pay.ErrLater):
		return false, err
	}
	return false, ErrOther
}

// shown is whether a way to pay is shown on a host.
type shown struct {
	Status  string `json:"status"`
	Details struct {
		Why string `json:"error_message"`
	} `json:"status_details"`
}

type host struct {
	ID     string `json:"id"`
	Name   string `json:"domain_name"`
	On     bool   `json:"enabled"`
	Apple  shown  `json:"apple_pay"`
	Google shown  `json:"google_pay"`
}

func (h host) ready() bool {
	return h.On && h.Apple.Status == "active" && h.Google.Status == "active"
}

// Announce implements pay.Service.
func (c *Client) Announce(ctx context.Context, name string) ([]string, error) {
	const hosts = "/v1/payment_method_domains"
	var known struct {
		Data []host `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, hosts, url.Values{"domain_name": {name}, "limit": {"1"}}, "", &known); err != nil {
		return nil, err
	}
	var h host
	if len(known.Data) > 0 {
		h = known.Data[0]
	} else if err := c.call(ctx, http.MethodPost, hosts, url.Values{"domain_name": {name}}, "", &h); err != nil {
		return nil, err
	}
	if h.On && !h.ready() {
		if err := c.call(ctx, http.MethodPost, path("payment_method_domains", h.ID)+"/validate", nil, "", &h); err != nil {
			return nil, err
		}
	}
	if !h.On {
		return []string{"Apple Pay and Google Pay: somebody turned " + name + " off at Stripe"}, nil
	}
	var out []string
	for _, w := range []struct {
		name string
		is   shown
	}{{"Apple Pay", h.Apple}, {"Google Pay", h.Google}} {
		if w.is.Status != "active" {
			out = append(out, strings.TrimSuffix(w.name+": "+w.is.Details.Why, ": "))
		}
	}
	return out, nil
}
