// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// there is the made-up Stripe, with a client that does not wait between its tries.
func there(t *testing.T) (*stripetest.Server, *Client) { return thereAt(t, nil) }

func thereAt(t *testing.T, now func() time.Time) (*stripetest.Server, *Client) {
	t.Helper()
	s := stripetest.New(now)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, &Client{Key: stripetest.RealKey, PublicKey: stripetest.RealPublic, URL: ts.URL, Pause: func(context.Context, time.Duration) error { return nil }}
}

func TestAccount(t *testing.T) {
	s, c := there(t)
	got, err := c.Account(t.Context())
	if err != nil || got.ID != stripetest.Account || got.Name != "Ada Hosting" || got.Country != "DE" || !got.Real || len(got.Missing) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	calls := s.Calls()
	if !slices.Contains(calls, "POST /v1/setup_intents") || calls[len(calls)-1][:20] != "POST /v1/setup_inten" {
		t.Errorf("the check left something behind: %v", calls)
	}

	c.Key, c.PublicKey = stripetest.TrialKey, stripetest.TrialPublic
	if got, err := c.Account(t.Context()); err != nil || got.Real {
		t.Errorf("a key for trying out: %+v, %v", got, err)
	}
	c.PublicKey = stripetest.OtherPublic
	if _, err := c.Account(t.Context()); !errors.Is(err, ErrOther) {
		t.Errorf("keys of two accounts: %v", err)
	}
	c.PublicKey = stripetest.RealPublic // the one key is for real money, and the other one not
	if _, err := c.Account(t.Context()); !errors.Is(err, ErrOther) {
		t.Errorf("a pair that is none: %v", err)
	}
	c.Key = "rk_live_nobodyhasthis"
	if _, err := c.Account(t.Context()); !errors.Is(err, pay.ErrKey) || errors.Is(err, pay.ErrLater) {
		t.Errorf("a wrong key: %v", err)
	}
}

func TestMissingRights(t *testing.T) {
	s, c := there(t)
	for _, tt := range []struct {
		lacks []string
		want  []string
	}{
		{[]string{"payment_intent_write"}, []string{"Payment Intents"}},
		{[]string{"setup_intent_write"}, []string{"Setup Intents"}},
		{[]string{"payment_method_write", "customer_write", "charge_write"}, []string{"Payment Methods", "Customers", "Charges and Refunds"}},
		{[]string{"dispute_read", "balance_read", "payout_read", "event_read"}, []string{"Payment Disputes", "Balance", "Payouts", "Events"}},
		{[]string{"payment_method_domain_write", "tax_calculations_and_transactions_write", "tax_settings_read"}, []string{"Payment Method Domains", "Tax Calculations, Transactions", "Tax Settings, Registrations"}},
	} {
		s.Lack(tt.lacks...)
		got, err := c.Account(t.Context())
		if err != nil || !slices.Equal(got.Missing, tt.want) || !got.Real {
			t.Errorf("without %v: %+v, %v", tt.lacks, got, err)
		}
	}
	s.Lack("connected_account_read")
	if _, err := c.Account(t.Context()); !errors.Is(err, ErrAccount) {
		t.Errorf("without the account: %v", err)
	}
	for _, r := range Rights() {
		if r.Name == "" || r.Why == "" {
			t.Errorf("a right without words: %+v", r)
		}
	}
}

func TestTriesAgain(t *testing.T) {
	s, c := there(t)
	var got account
	read := func() error { return c.call(t.Context(), http.MethodGet, "/v1/account", nil, "", &got) }
	s.Fail(stripetest.Fault{Call: "GET /v1/account"}, stripetest.Fault{Call: "GET /v1/account", Status: 500})
	if err := read(); err != nil || got.ID != stripetest.Account {
		t.Errorf("after a cut line and an error of theirs: %v", err)
	}
	s.Fail(stripetest.Fault{Call: "GET /v1/account", Status: 429}, stripetest.Fault{Call: "GET /v1/account", Status: 409, Code: "lock_timeout"}, stripetest.Fault{Call: "GET /v1/account", Status: 503})
	if err := read(); !errors.Is(err, pay.ErrLater) {
		t.Errorf("after three: %v", err)
	}

	// What changes something is asked for again only under a name.
	params := url.Values{"usage": {"off_session"}, "automatic_payment_methods[enabled]": {"true"}}
	s.Calls()
	s.Fail(stripetest.Fault{Call: "POST /v1/setup_intents", After: true})
	if err := c.call(t.Context(), http.MethodPost, "/v1/setup_intents", params, "", &setup{}); !errors.Is(err, pay.ErrLater) || len(s.Calls()) != 1 {
		t.Errorf("without a name: %v", err)
	}
	var one, two setup
	s.Fail(stripetest.Fault{Call: "POST /v1/setup_intents", After: true})
	if err := c.call(t.Context(), http.MethodPost, "/v1/setup_intents", params, "a", &one); err != nil {
		t.Fatal(err)
	}
	if err := c.call(t.Context(), http.MethodPost, "/v1/setup_intents", params, "a", &two); err != nil || one.ID != two.ID {
		t.Errorf("made twice: %q and %q, %v", one.ID, two.ID, err)
	}
	params.Set("usage", "on_session")
	var said *Error
	if err := c.call(t.Context(), http.MethodPost, "/v1/setup_intents", params, "a", &two); !errors.As(err, &said) || said.Type != "idempotency_error" {
		t.Errorf("another thing under the same name: %v", err)
	}
}

func TestErrors(t *testing.T) {
	_, c := there(t)
	var said *Error
	err := c.call(t.Context(), http.MethodPost, "/v1/setup_intents", url.Values{"automatic_payment_methods[enabled]": {"true"}, "payment_method_types[]": {"card"}}, "", &setup{})
	if !errors.As(err, &said) || said.Code != "parameter_unknown" || said.Param != "payment_method_types[]" || said.Status != 400 {
		t.Errorf("a setting that is gone: %v", err)
	}
	if err := c.call(t.Context(), http.MethodGet, "/v1/setup_intents/seti_none", nil, "", &setup{}); !errors.Is(err, pay.ErrGone) {
		t.Errorf("nothing there: %v", err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }))
	defer ts.Close()
	c.URL = ts.URL
	if err := c.call(t.Context(), http.MethodGet, "/v1/account", nil, "", &account{}); !errors.Is(err, pay.ErrLater) {
		t.Errorf("a page in place of an answer: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.call(ctx, http.MethodGet, "/v1/account", nil, "", &account{}); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits any more: %v", err)
	}
}
