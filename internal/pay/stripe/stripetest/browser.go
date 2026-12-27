// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"embed"
	"net/http"
)

//go:embed browser
var browser embed.FS

// pages serves the program for browsers with its frames, and what a customer does in them.
func (s *Server) pages() {
	for address, file := range map[string]string{"/endive/stripe.js": "stripe.js", "/made-up/fields": "fields.html", "/made-up/bank": "bank.html"} {
		s.mux.HandleFunc("GET "+address, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, browser, "browser/"+file) })
	}
	// Browsers ask first whether a page of another site may call.
	s.mux.HandleFunc("OPTIONS /", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "authorization, stripe-version")
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("POST /made-up/methods", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		m, err := s.methodFor(r.FormValue("number"), r.FormValue("key") == RealPublic)
		s.send(w, m, err)
	})
	s.mux.HandleFunc("POST /made-up/v1/setup_intents/{id}/seen", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		i := s.setups[r.PathValue("id")]
		if i == nil || i.Status != "requires_action" || r.FormValue("client_secret") != i.Secret {
			s.send(w, nil, missing("setupintent", r.PathValue("id")))
			return
		}
		var err error
		if r.FormValue("yes") == "true" {
			err = s.setUp(i, i.Method, true)
		} else {
			i.Status, i.NextAction = "requires_payment_method", nil
			err = refuse(http.StatusPaymentRequired, "card_error", "setup_intent_authentication_failure", "We are unable to authenticate your payment method.")
		}
		s.send(w, s.showSetup(i, nil), err)
	})
	s.mux.HandleFunc("POST /made-up/v1/payment_intents/{id}/seen", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		i := s.intents[r.PathValue("id")]
		if i == nil || i.Status != "requires_action" || r.FormValue("client_secret") != i.Secret {
			s.send(w, nil, missing("payment_intent", r.PathValue("id")))
			return
		}
		var err error
		if r.FormValue("yes") == "true" {
			err = s.pay(i, i.Method, true)
		} else {
			i.Status, i.NextAction = "requires_payment_method", nil
			err = refuse(http.StatusPaymentRequired, "card_error", "payment_intent_authentication_failure", "We are unable to authenticate your payment method.")
		}
		s.send(w, s.show(i, nil), err)
	})
}

func (s *Server) send(w http.ResponseWriter, v any, err error) {
	status, body := reply(err)
	if err == nil {
		status, body = http.StatusOK, encode(v)
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body) //nolint:gosec // JSON, and for tests
}
