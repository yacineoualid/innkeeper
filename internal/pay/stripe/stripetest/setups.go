// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"net/http"
)

// state is what the account has.
type state struct {
	setups    map[string]*setup
	customers map[string]*customer
	intents   map[string]*intent
	methods   map[string]*method
	events    []event
	entries   []*entry
	hosts     map[string]*host
	// apple is why Apple Pay is not shown.
	apple    string
	refunds  map[string]*refund
	disputes map[string]*dispute
	payouts  map[string]*payout
}

type setup struct {
	ID     string            `json:"id"`
	Object string            `json:"object"`
	Secret string            `json:"client_secret"`
	Real   bool              `json:"livemode"`
	Status string            `json:"status"`
	Usage  string            `json:"usage"`
	Meta   map[string]string `json:"metadata"`
	// Customer is for whom the way is to be kept.
	Customer   string         `json:"customer,omitempty"`
	Error      map[string]any `json:"last_setup_error"`
	NextAction map[string]any `json:"next_action"`
	Method     *method        `json:"-"`
	Details    any            `json:"-"`
}

type customer struct {
	ID     string            `json:"id"`
	Object string            `json:"object"`
	Email  string            `json:"email"`
	Meta   map[string]string `json:"metadata"`
	Real   bool              `json:"livemode"`
}

func (s *Server) routes() {
	s.setups = map[string]*setup{}
	s.payments()
	s.ways()
	s.moneys()
	s.hostCalls()
	s.pages()
	s.handle("GET /v1/account", "connected_account_read", false, func(*request) (any, error) {
		return map[string]any{
			"id": Account, "object": "account", "country": "DE", "default_currency": "eur", "business_profile": map[string]any{"name": nil},
			"settings": map[string]any{"dashboard": map[string]any{"display_name": "Ada Hosting"}},
		}, nil
	})
	s.handle("POST /v1/setup_intents", "setup_intent_write", false, s.makeSetup)
	s.handle("GET /v1/setup_intents/{id}", "setup_intent_read", true, s.readSetup)
	s.handle("POST /v1/setup_intents/{id}/cancel", "setup_intent_write", false, s.cancelSetup)

	// What there is none of yet.
	s.handle("POST /v1/tax/transactions/create_from_calculation", "tax_calculations_and_transactions_write", false, func(r *request) (any, error) {
		return nil, missing("tax", r.str("calculation"))
	})
	for call, right := range map[string]string{
		"GET /v1/disputes": "dispute_read", "GET /v1/payouts": "payout_read",
	} {
		s.handle(call, right, false, func(r *request) (any, error) {
			r.str("limit")
			return map[string]any{"object": "list", "data": []any{}, "has_more": false}, nil
		})
	}
	s.handle("GET /v1/tax/settings", "tax_settings_read", false, func(*request) (any, error) {
		return map[string]any{"object": "tax.settings", "status": "pending"}, nil
	})
}

func (s *Server) makeSetup(r *request) (any, error) {
	if !r.flag("automatic_payment_methods[enabled]") {
		return nil, invalid("parameter_missing", "automatic_payment_methods", "This made-up Stripe wants automatic payment methods.")
	}
	r.str("description")
	i := &setup{ID: s.id("seti"), Object: "setup_intent", Real: r.real, Status: "requires_payment_method", Usage: r.str("usage"), Meta: r.metadata()}
	i.Secret = i.ID + "_secret_madeup"
	if i.Customer = r.str("customer"); i.Customer != "" && s.customers[i.Customer] == nil {
		return nil, refuse(http.StatusBadRequest, "invalid_request_error", "resource_missing", "No such customer: '"+i.Customer+"'", "param", "customer")
	}
	if err := r.unknown(); err != nil {
		return nil, err
	}
	s.setups[i.ID] = i
	return s.showSetup(i, r), nil
}

// setupOf finds one. A browser has to know its secret, and a key for trying out does not see
// what is real.
func (s *Server) setupOf(r *request) (*setup, error) {
	i := s.setups[r.PathValue("id")]
	secret := r.str("client_secret")
	if i == nil || i.Real != r.real || r.public && (secret != i.Secret || r.Header.Get("Authorization") == "Bearer "+OtherPublic) {
		return nil, missing("setupintent", r.PathValue("id"))
	}
	return i, nil
}

func (s *Server) readSetup(r *request) (any, error) {
	r.list("expand[]")
	i, err := s.setupOf(r)
	if err != nil {
		return nil, err
	}
	return s.showSetup(i, r), nil
}

func (s *Server) cancelSetup(r *request) (any, error) {
	i, err := s.setupOf(r)
	if err != nil {
		return nil, err
	}
	if i.Status == "succeeded" {
		return nil, refuse(http.StatusBadRequest, "invalid_request_error", "setup_intent_unexpected_state", "You cannot cancel this SetupIntent because it has a status of succeeded.")
	}
	i.Status = "canceled"
	return s.showSetup(i, r), nil
}
