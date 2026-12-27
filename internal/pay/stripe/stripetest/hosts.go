// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"maps"
	"slices"
)

type shown struct {
	Status  string            `json:"status"`
	Details map[string]string `json:"status_details,omitempty"`
}

// host is one on which the page for paying is.
type host struct {
	ID     string `json:"id"`
	Object string `json:"object"`
	Name   string `json:"domain_name"`
	On     bool   `json:"enabled"`
	Apple  shown  `json:"apple_pay"`
	Google shown  `json:"google_pay"`
	Real   bool   `json:"livemode"`
}

func (s *Server) hostCalls() {
	s.hosts = map[string]*host{}
	look := func(h *host) {
		h.Google, h.Apple = shown{Status: "active"}, shown{Status: "active"}
		if s.apple != "" {
			h.Apple = shown{Status: "inactive", Details: map[string]string{"error_message": s.apple}}
		}
	}
	s.handle("GET /v1/payment_method_domains", "payment_method_domain_read", false, func(r *request) (any, error) {
		name, data := r.str("domain_name"), []any{}
		r.str("limit")
		for _, h := range s.hosts {
			if h.Name == name && h.Real == r.real {
				data = append(data, h)
			}
		}
		return map[string]any{"object": "list", "data": data, "has_more": false}, nil
	})
	s.handle("POST /v1/payment_method_domains", "payment_method_domain_write", false, func(r *request) (any, error) {
		h := &host{ID: s.id("pmd"), Object: "payment_method_domain", Name: r.str("domain_name"), On: true, Real: r.real}
		if err := r.unknown(); err != nil {
			return nil, err
		}
		look(h)
		s.hosts[h.ID] = h
		return h, nil
	})
	s.handle("POST /v1/payment_method_domains/{id}/validate", "payment_method_domain_write", false, func(r *request) (any, error) {
		h := s.hosts[r.PathValue("id")]
		if h == nil {
			return nil, missing("payment_method_domain", r.PathValue("id"))
		}
		look(h)
		return h, nil
	})
}

// Hosts returns those on which the page for paying is.
func (s *Server) Hosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for h := range maps.Values(s.hosts) {
		out = append(out, h.Name)
	}
	slices.Sort(out)
	return out
}

// AppleRefuses has Apple Pay not shown on any host, or shown again for an empty reason.
func (s *Server) AppleRefuses(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apple = why
}

// TurnOff is what a host does at Stripe with all of them.
func (s *Server) TurnOff() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hosts {
		h.On = false
	}
}
