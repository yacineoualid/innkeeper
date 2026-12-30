// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
)

func (s *Server) ways() {
	s.customers = map[string]*customer{}
	s.handle("POST /v1/customers", "customer_write", false, func(r *request) (any, error) {
		c := &customer{ID: s.id("cus"), Object: "customer", Email: r.str("email"), Meta: r.metadata(), Real: r.real}
		if err := r.unknown(); err != nil {
			return nil, err
		}
		s.customers[c.ID] = c
		return c, nil
	})
	s.handle("POST /v1/customers/{id}", "customer_write", false, func(r *request) (any, error) {
		return nil, missing("customer", r.PathValue("id")) // nobody changes one here
	})
	s.handle("DELETE /v1/customers/{id}", "customer_write", false, func(r *request) (any, error) {
		id := r.PathValue("id")
		if s.customers[id] == nil {
			return nil, missing("customer", id)
		}
		delete(s.customers, id)
		for _, m := range s.methods {
			if m.Customer == id {
				m.Customer = ""
			}
		}
		return map[string]any{"id": id, "object": "customer", "deleted": true}, nil
	})
	s.handle("GET /v1/customers/{id}/payment_methods", "payment_method_read", false, func(r *request) (any, error) {
		c := s.customers[r.PathValue("id")]
		if c == nil || c.Real != r.real {
			return nil, missing("customer", r.PathValue("id"))
		}
		kind := r.str("type")
		var all []*method
		for _, m := range s.methods {
			if m.Customer == c.ID && (kind == "" || m.Type == kind) {
				all = append(all, m)
			}
		}
		slices.SortFunc(all, func(a, b *method) int { return cmp.Compare(b.ID, a.ID) })
		limit, _ := strconv.Atoi(r.str("limit"))
		if after := r.str("starting_after"); after != "" {
			all = slices.DeleteFunc(all, func(m *method) bool { return m.ID >= after })
		}
		more := limit > 0 && len(all) > limit
		if more {
			all = all[:limit]
		}
		return map[string]any{"object": "list", "data": all, "has_more": more}, nil
	})
	s.handle("GET /v1/payment_methods/{id}", "payment_method_read", false, func(r *request) (any, error) {
		m := s.methods[r.PathValue("id")]
		if m == nil || m.Real != r.real {
			return nil, missing("PaymentMethod", r.PathValue("id"))
		}
		return m, nil
	})
	s.handle("POST /v1/payment_methods/{id}/detach", "payment_method_write", false, func(r *request) (any, error) {
		m := s.methods[r.PathValue("id")]
		if m == nil || m.Real != r.real {
			return nil, missing("PaymentMethod", r.PathValue("id"))
		}
		if m.Customer == "" {
			return nil, invalid("payment_method_unexpected_state", "", "The payment method you provided is not attached to a customer so detachment is impossible.")
		}
		m.Customer = ""
		s.tell("payment_method.detached", m.ID)
		return m, nil
	})
	s.handle("POST /v1/setup_intents/{id}/confirm", "setup_intent_write", true, func(r *request) (any, error) {
		i, err := s.setupOf(r)
		if err != nil {
			return nil, err
		}
		r.str("return_url")
		m := s.methods[r.str("payment_method")]
		if m == nil || m.Real != i.Real {
			return nil, missing("PaymentMethod", r.params.Get("payment_method"))
		}
		if err := r.unknown(); err != nil {
			return nil, err
		}
		if err := s.setUp(i, m, false); err != nil {
			return nil, err
		}
		return s.showSetup(i, r), nil
	})
}

// setUp keeps a way for a customer without a payment.
func (s *Server) setUp(i *setup, m *method, seen bool) error {
	i.Error, i.NextAction, i.Method = nil, nil, m
	d := m.does
	switch {
	case d.decline != "":
		p := refuse(http.StatusPaymentRequired, "card_error", "card_declined", "Your card was declined.", "decline_code", d.decline)
		i.Status, i.Method, i.Error = "requires_payment_method", nil, p.fields
		return p
	case d.asks && !seen:
		i.Status, i.NextAction = "requires_action", map[string]any{"type": "use_stripe_sdk"}
		return nil
	}
	m.seen = true
	i.Status = "succeeded"
	if m.Type == "ideal" {
		i.Details = map[string]any{"type": "ideal", "ideal": map[string]any{"iban_last4": "5264", "generated_sepa_debit": s.debitFor(i.Customer, m.Real)}}
	} else {
		m.Customer = i.Customer
	}
	s.tell("setup_intent.succeeded", i.ID)
	return nil
}

func (s *Server) showSetup(i *setup, r *request) any {
	out := struct {
		*setup
		Method  any `json:"payment_method"`
		Attempt any `json:"latest_attempt"`
	}{setup: i}
	if i.Method != nil {
		out.Method, out.Attempt = i.Method.ID, "setatt_1"
		if r != nil && slices.Contains(r.params["expand[]"], "payment_method") {
			out.Method = i.Method
		}
		if r != nil && slices.Contains(r.params["expand[]"], "latest_attempt") {
			out.Attempt = map[string]any{"id": "setatt_1", "payment_method_details": i.Details}
		}
	}
	return out
}

// SetUp does what a customer does in the browser: it has a number kept.
func (s *Server) SetUp(id, number string, seen bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.setups[id]
	m, err := s.methodFor(number, i.Real)
	if err != nil {
		return err
	}
	if err := s.setUp(i, m, false); err != nil || i.Status != "requires_action" || !seen {
		return err
	}
	return s.setUp(i, m, true)
}

// Existing is a customer whom another program has made in this account, with a card for each number, in this order. It returns Stripe's
// names for them.
func (s *Server) Existing(real bool, numbers ...string) (customerID string, cards []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &customer{ID: s.id("cus"), Object: "customer", Real: real}
	s.customers[c.ID] = c
	for _, n := range numbers {
		m, err := s.methodFor(n, real)
		if err != nil {
			panic(err)
		}
		m.Customer, m.seen = c.ID, true
		cards = append(cards, m.ID)
	}
	return c.ID, cards
}

// Setups returns the names of those that somebody can still finish, or finished, the oldest
// first.
func (s *Server) Setups() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, i := range s.setups {
		if i.Status != "canceled" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Customers says how many customers the account has.
func (s *Server) Customers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.customers)
}

// Ways returns the names of all ways that are kept for somebody.
func (s *Server) Ways() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, m := range s.methods {
		if m.Customer != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// NewCard is what a bank does that sends a customer a new card, and tells Stripe.
func (s *Server) NewCard(way, last4 string, year int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.methods[way].Card["last4"], s.methods[way].Card["exp_year"] = last4, year
	s.tell("payment_method.automatically_updated", way)
}

// Drop is what a host does who removes a way at Stripe.
func (s *Server) Drop(way string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.methods[way].Customer = ""
	s.tell("payment_method.detached", way)
}
