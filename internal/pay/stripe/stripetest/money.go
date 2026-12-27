// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"slices"
	"strconv"
)

// entry is something that moved on the account (a balance transaction), which is in euros.
type entry struct {
	ID       string `json:"id"`
	Object   string `json:"object"`
	Amount   int64  `json:"amount"`
	Fee      int64  `json:"fee"`
	Net      int64  `json:"net"`
	Currency string `json:"currency"`
	Category string `json:"reporting_category"`
	Source   string `json:"source"`
	Created  int64  `json:"created"`
	Real     bool   `json:"-"`
	payout   string
}

type refund struct {
	ID       string            `json:"id"`
	Object   string            `json:"object"`
	Amount   int64             `json:"amount"`
	Currency string            `json:"currency"`
	Payment  string            `json:"payment_intent"`
	Status   string            `json:"status"`
	Why      string            `json:"failure_reason,omitempty"`
	Created  int64             `json:"created"`
	Meta     map[string]string `json:"metadata"`
}

type dispute struct {
	ID       string         `json:"id"`
	Object   string         `json:"object"`
	Amount   int64          `json:"amount"`
	Currency string         `json:"currency"`
	Payment  string         `json:"payment_intent"`
	Status   string         `json:"status"`
	Reason   string         `json:"reason"`
	Created  int64          `json:"created"`
	Moved    []*entry       `json:"balance_transactions"`
	Evidence map[string]any `json:"evidence_details"`
}

type payout struct {
	ID       string `json:"id"`
	Object   string `json:"object"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Arrives  int64  `json:"arrival_date"`
	Status   string `json:"status"`
	Known    string `json:"reconciliation_status"`
}

// inEuros is what one dollar, or another unit, is on the account, in thousandths.
var inEuros = map[string]int64{"eur": 1000, "usd": 900, "gbp": 1200}

func (s *Server) moves(category, source string, amount, fee int64, currency string, real bool) *entry {
	rate := inEuros[currency]
	if rate == 0 {
		rate = 1000
	}
	n := amount * rate / 1000
	e := &entry{ID: s.id("txn"), Object: "balance_transaction", Amount: n, Fee: fee, Net: n - fee, Currency: "eur", Category: category, Source: source, Created: s.now().Unix(), Real: real}
	s.entries = append(s.entries, e)
	return e
}

// feeOf is that for a card of Europe: 1.5% and 25 cents.
func feeOf(n int64) int64 { return (n*15+500)/1000 + 25 }

func (s *Server) moneys() {
	s.refunds, s.disputes, s.payouts, s.warnings = map[string]*refund{}, map[string]*dispute{}, map[string]*payout{}, map[string]*warning{}
	s.handle("GET /v1/balance", "balance_read", false, func(r *request) (any, error) {
		var available int64
		for _, e := range s.entries {
			if e.Real == r.real {
				available += e.Net
			}
		}
		// Some of it waits, which is another list.
		waits := available / 3
		return map[string]any{
			"object": "balance", "livemode": r.real, "available": []any{map[string]any{"amount": available - waits, "currency": "eur"}}, "pending": []any{map[string]any{"amount": waits, "currency": "eur"}},
		}, nil
	})
	s.handle("GET /v1/balance_transactions", "balance_read", false, s.listEntries)
	s.handle("POST /v1/refunds", "charge_write", false, s.makeRefund)
	s.handle("GET /v1/refunds", "charge_read", false, func(r *request) (any, error) {
		payment := r.str("payment_intent")
		r.str("limit")
		out := []any{}
		for _, x := range s.refunds {
			if x.Payment == payment {
				out = append(out, x)
			}
		}
		return map[string]any{"object": "list", "data": out, "has_more": false}, nil
	})
	one(s, "refunds", "refund", "charge_read", s.refunds)
	one(s, "disputes", "dispute", "dispute_read", s.disputes)
	one(s, "payouts", "payout", "payout_read", s.payouts)
	one(s, "radar/early_fraud_warnings", "radar.early_fraud_warning", "charge_read", s.warnings)
}

func one[T any](s *Server, plural, kind, right string, all map[string]*T) {
	s.handle("GET /v1/"+plural+"/{id}", right, false, func(r *request) (any, error) {
		if x := all[r.PathValue("id")]; x != nil {
			return x, nil
		}
		return nil, missing(kind, r.PathValue("id"))
	})
}

func (s *Server) listEntries(r *request) (any, error) {
	limit := 10
	if n, err := strconv.Atoi(r.str("limit")); err == nil {
		limit = n
	}
	from, before, after, of := r.str("created[gte]"), r.str("ending_before"), r.str("starting_after"), r.str("payout")
	all := []*entry{}
	for _, e := range slices.Backward(s.entries) { // the newest first
		if n, err := strconv.ParseInt(from, 10, 64); err == nil && e.Created < n || of != "" && e.payout != of || e.Real != r.real {
			continue
		}
		all = append(all, e)
	}
	find := func(id string) (int, error) {
		i := slices.IndexFunc(all, func(e *entry) bool { return e.ID == id })
		if i < 0 {
			return 0, invalid("resource_missing", "ending_before", "No such balance transaction: '"+id+"'")
		}
		return i, nil
	}
	more := false
	switch {
	case before != "":
		i, err := find(before)
		if err != nil {
			return nil, err
		}
		more = i > limit
		all = all[max(0, i-limit):i]
	default:
		if after != "" {
			i, err := find(after)
			if err != nil {
				return nil, err
			}
			all = all[i+1:]
		}
		if more = len(all) > limit; more {
			all = all[:limit]
		}
	}
	return map[string]any{"object": "list", "data": all, "has_more": more}, nil
}

func (s *Server) makeRefund(r *request) (any, error) {
	i := s.intents[r.str("payment_intent")]
	if i == nil || i.Real != r.real {
		return nil, missing("payment_intent", r.params.Get("payment_intent"))
	}
	n, err := r.number("amount")
	if err != nil {
		return nil, err
	}
	meta := r.metadata()
	if err := r.unknown(); err != nil {
		return nil, err
	}
	return s.refund(i, n, meta)
}

func (s *Server) refund(i *intent, n int64, meta map[string]string) (*refund, error) {
	if i.Status != "succeeded" {
		return nil, invalid("charge_not_refundable", "payment_intent", "This payment has not succeeded.")
	}
	left := i.Received
	for _, x := range s.refunds {
		if x.Payment == i.ID && x.Status != "failed" {
			left -= x.Amount
		}
	}
	for _, d := range s.disputes {
		if d.Payment == i.ID && d.Status != "won" {
			return nil, invalid("charge_disputed", "payment_intent", "This payment was charged back.")
		}
	}
	if n <= 0 || n > left {
		return nil, invalid("charge_already_refunded", "amount", "Refund amount is greater than unrefunded amount on charge.")
	}
	x := &refund{ID: s.id("re"), Object: "refund", Amount: n, Currency: i.Currency, Payment: i.ID, Status: "succeeded", Created: s.now().Unix(), Meta: meta}
	s.refunds[x.ID] = x
	if i.Charge != nil {
		i.Charge.Returned += n
	}
	s.moves("refund", x.ID, -n, 0, i.Currency, i.Real)
	s.tell("refund.created", x.ID)
	return x, nil
}

// RefundThere is a refund that the host makes at Stripe, and not here.
func (s *Server) RefundThere(payment string, n int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.refund(s.intents[payment], n, nil)
	return err
}

// Refunds returns the names of all refunds, the oldest first.
func (s *Server) Refunds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.refunds {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// FailRefund is what a bank does that does not take a refund: the money comes back.
func (s *Server) FailRefund(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.refunds[id]
	x.Status, x.Why = "failed", "expired_or_canceled_card"
	s.moves("refund_failure", x.ID, x.Amount, 0, x.Currency, s.intents[x.Payment].Real)
	s.tell("refund.failed", x.ID)
}

// Dispute has somebody take a payment back through their bank, for a fee of 20 euros, and
// returns Stripe's name for it. With ask, the bank only asks at first.
func (s *Server) Dispute(payment string, n int64, reason string, ask bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.intents[payment]
	d := &dispute{
		ID: s.id("du"), Object: "dispute", Amount: n, Currency: i.Currency, Payment: payment, Status: "warning_needs_response", Reason: reason, Created: s.now().Unix(), Moved: []*entry{},
		Evidence: map[string]any{"due_by": s.now().AddDate(0, 0, 14).Unix()},
	}
	s.disputes[d.ID] = d
	if !ask {
		s.takes(d)
	}
	s.tell("charge.dispute.created", d.ID)
	return d.ID
}

// warning is one of a bank that somebody else paid.
type warning struct {
	ID         string `json:"id"`
	Object     string `json:"object"`
	Actionable bool   `json:"actionable"`
	Charge     string `json:"charge"`
	Payment    string `json:"payment_intent"`
	Type       string `json:"fraud_type"`
	Created    int64  `json:"created"`
	Real       bool   `json:"livemode"`
}

// Warn has the bank say that somebody else made a payment, and returns the name of the warning.
func (s *Server) Warn(payment, why string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.intents[payment]
	w := &warning{ID: s.id("issfr"), Object: "radar.early_fraud_warning", Actionable: true, Charge: i.Charge.ID, Payment: payment, Type: why, Created: s.now().Unix(), Real: i.Real}
	s.warnings[w.ID] = w
	s.tell("radar.early_fraud_warning.created", w.ID)
	return w.ID
}

func (s *Server) takes(d *dispute) {
	d.Status = "needs_response"
	if s.intents[d.Payment].Method.Type == "sepa_debit" {
		d.Status, d.Evidence = "lost", map[string]any{"due_by": 0} // nobody can answer
	}
	d.Moved = append(d.Moved, s.moves("dispute", d.ID, -d.Amount, 2000, d.Currency, s.intents[d.Payment].Real))
}

// Escalate has the bank take the money that it only asked about.
func (s *Server) Escalate(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takes(s.disputes[id])
	s.tell("charge.dispute.funds_withdrawn", id)
}

// CloseDispute ends one. If the host wins, the money comes back, with the fee.
func (s *Server) CloseDispute(id string, won bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.disputes[id]
	d.Status = "lost"
	if won {
		d.Status = "won"
		d.Moved = append(d.Moved, s.moves("dispute_reversal", d.ID, d.Amount, -2000, d.Currency, s.intents[d.Payment].Real))
	}
	s.tell("charge.dispute.closed", id)
}

// Elsewhere is money that has nothing to do with Innkeeper: the host sells something else, too.
func (s *Server) Elsewhere(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moves("charge", s.id("ch"), n, feeOf(n), "eur", true)
}

// Foreign is a payment that the host's other shop made with the same account. It returns its name.
func (s *Server) Foreign(n int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().Unix()
	i := &intent{ID: s.id("pi"), Object: "payment_intent", Amount: n, Received: n, Currency: "eur", Real: true, Status: "succeeded", Meta: map[string]string{"order": "17"}, Created: now}
	i.Charge = &charge{ID: s.id("ch"), Object: "charge", Amount: n, Created: now, Paid: true, Status: "succeeded", Intent: i.ID}
	s.intents[i.ID] = i
	s.moves("charge", i.Charge.ID, n, feeOf(n), "eur", true)
	s.happened("payment_intent.succeeded", i)
	return i.ID
}

// Charge is a fee of Stripe's own, such as for a month.
func (s *Server) Charge(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moves("fee", "", -n, 0, "eur", true)
}

// Payout sends all that there is to the host's bank, and returns its name and the sum.
func (s *Server) Payout() (id string, sum int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = s.id("po")
	for _, e := range s.entries {
		if e.payout == "" && e.Real {
			e.payout, sum = id, sum+e.Net
		}
	}
	s.payouts[id] = &payout{ID: id, Object: "payout", Amount: sum, Currency: "eur", Arrives: s.now().AddDate(0, 0, 2).Unix(), Status: "in_transit", Known: "in_progress"}
	s.moves("payout", id, -sum, 0, "eur", true).payout = id
	s.tell("payout.created", id)
	return id, sum
}

// Reconcile has Stripe know what a payout is made of.
func (s *Server) Reconcile(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.payouts[id].Status, s.payouts[id].Known = "paid", "completed"
	s.tell("payout.reconciliation_completed", id)
}

// FailPayout is what a bank does that does not take a payout.
func (s *Server) FailPayout(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.payouts[id]
	p.Status = "failed"
	s.moves("payout_reversal", id, p.Amount, 0, "eur", true)
	s.tell("payout.failed", id)
}
