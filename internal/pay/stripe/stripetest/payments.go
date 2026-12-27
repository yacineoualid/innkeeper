// SPDX-License-Identifier: AGPL-3.0-only

package stripetest

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// intent is a payment.
type intent struct {
	ID         string            `json:"id"`
	Object     string            `json:"object"`
	Amount     int64             `json:"amount"`
	Received   int64             `json:"amount_received"`
	Currency   string            `json:"currency"`
	Secret     string            `json:"client_secret"`
	Real       bool              `json:"livemode"`
	Status     string            `json:"status"`
	Meta       map[string]string `json:"metadata"`
	Error      map[string]any    `json:"last_payment_error"`
	Method     *method           `json:"-"`
	Charge     *charge           `json:"-"`
	Text       string            `json:"description"`
	Suffix     string            `json:"statement_descriptor_suffix"`
	NextAction map[string]any    `json:"next_action"`
	Customer   string            `json:"customer,omitempty"`
	Future     string            `json:"setup_future_usage,omitempty"`
	Created    int64             `json:"created"`
}

// method is a way to pay.
type method struct {
	ID     string         `json:"id"`
	Object string         `json:"object"`
	Type   string         `json:"type"`
	Card   map[string]any `json:"card,omitempty"`
	Debit  map[string]any `json:"sepa_debit,omitempty"`
	Real   bool           `json:"livemode"`
	// Customer is for whom it is kept, and seen says that the bank has seen them.
	Customer string `json:"customer,omitempty"`
	seen     bool

	// does is what happens when somebody pays with it.
	does behaviour
}

type charge struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Amount  int64  `json:"amount"`
	Created int64  `json:"created"`
	Paid    bool   `json:"paid"`
	Status  string `json:"status"`
	Intent  string `json:"payment_intent"`
	Details any    `json:"payment_method_details"`
	Outcome any    `json:"outcome"`
	// Returned is what went back of it.
	Returned int64 `json:"amount_refunded"`
	real     bool
}

type event struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Type    string         `json:"type"`
	Created int64          `json:"created"`
	Data    map[string]any `json:"data"`
}

// behaviour is what a way to pay does. Its name is that of Stripe's test cards and accounts.
type behaviour struct {
	// decline is why the bank refuses, and advice what it says to do.
	decline, advice string
	// asks says that the bank wants to see the customer: once, or always.
	asks, always bool
	// later is why the bank refuses if the customer is not there; empty if it does not.
	later string
	// slow says that it takes days.
	slow bool
	// fails is why a slow one fails in the end; empty for none.
	fails string
	// country is that of the card's bank, "DE" if it is empty, and prepaid says that there is no
	// account behind it. risk is what Stripe thinks of it, "normal" if it is empty. wrongCode and
	// wrongPostcode say that the bank has others.
	country, risk            string
	prepaid                  bool
	wrongCode, wrongPostcode bool
}

// numbers are those that whoever pays can enter, as Stripe has them for tests.
var numbers = map[string]behaviour{
	"4242424242424242":       {},
	"4000000000009995":       {decline: "insufficient_funds"},
	"4000000000009987":       {decline: "lost_card"},
	"4000000000000002":       {decline: "generic_decline"},
	"4000002500003155":       {asks: true},
	"4000002760003184":       {asks: true, always: true},
	"4000000000000341":       {later: "generic_decline"},
	"4000000000000069":       {later: "expired_card"},
	"4000000000009235":       {risk: "elevated"},
	"4000000000000101":       {wrongCode: true},
	"4000000000000036":       {wrongPostcode: true},
	"4000001240000000":       {country: "CA"},
	"5105105105105100":       {country: "US", prepaid: true},
	"IDEAL":                  {},
	"DE89370400440532013000": {slow: true},
	"DE62370400440532013001": {slow: true, fails: "debit_not_authorized"},
}

func (s *Server) payments() {
	s.intents, s.methods = map[string]*intent{}, map[string]*method{}
	s.handle("POST /v1/payment_intents", "payment_intent_write", false, s.makeIntent)
	s.handle("POST /v1/payment_intents/{id}", "payment_intent_write", false, s.changeIntent)
	s.handle("GET /v1/payment_intents", "payment_intent_read", false, s.listIntents)
	s.handle("GET /v1/payment_intents/{id}", "payment_intent_read", true, func(r *request) (any, error) {
		r.list("expand[]")
		i, err := s.intentOf(r)
		if err != nil {
			return nil, err
		}
		return s.show(i, r), nil
	})
	s.handle("POST /v1/payment_intents/{id}/cancel", "payment_intent_write", false, s.cancelIntent)
	s.handle("POST /v1/payment_intents/{id}/confirm", "payment_intent_write", true, s.confirmIntent)
	s.handle("GET /v1/charges", "charge_read", false, func(r *request) (any, error) {
		payment := r.str("payment_intent")
		r.str("limit")
		out := []*charge{}
		for _, c := range slices.Backward(s.charges) {
			if c.Intent == payment && c.real == r.real {
				out = append(out, c)
			}
		}
		return map[string]any{"object": "list", "data": out, "has_more": false}, nil
	})
	s.handle("GET /v1/events", "event_read", false, s.listEvents)
}

func (s *Server) makeIntent(r *request) (any, error) {
	n, err := r.number("amount")
	if err != nil {
		return nil, err
	}
	currency := r.str("currency")
	switch {
	case currency == "" || currency != strings.ToLower(currency):
		return nil, invalid("parameter_invalid", "currency", "Invalid currency: "+currency)
	case currency == "eur" && n < 50, n <= 0:
		return nil, invalid("amount_too_small", "amount", "Amount must be at least €0.50 eur")
	case !r.flag("automatic_payment_methods[enabled]"):
		return nil, invalid("parameter_missing", "automatic_payment_methods", "This made-up Stripe wants automatic payment methods.")
	}
	i := &intent{
		ID: s.id("pi"), Object: "payment_intent", Amount: n, Currency: currency, Real: r.real, Status: "requires_payment_method", Meta: r.metadata(),
		Text: r.str("description"), Suffix: r.str("statement_descriptor_suffix"), Created: s.now().Unix(),
	}
	if err := s.whose(r, i); err != nil {
		return nil, err
	}
	if len(i.Suffix) > 22 || i.Suffix != "" && !strings.ContainsFunc(i.Suffix, func(c rune) bool { return c >= 'A' && c <= 'Z' }) {
		return nil, invalid("parameter_invalid", "statement_descriptor_suffix", "The statement descriptor suffix needs a letter, and 22 at most.")
	}
	i.Secret = i.ID + "_secret_madeup"
	if err := r.unknown(); err != nil {
		return nil, err
	}
	s.intents[i.ID] = i
	s.happened("payment_intent.created", i)
	return s.show(i, r), nil
}

// whose reads for whom a payment is, and whether the way to pay is to be kept.
func (s *Server) whose(r *request, i *intent) error {
	customer, future := r.str("customer"), r.str("setup_future_usage")
	switch {
	case customer != "" && s.customers[customer] == nil:
		return refuse(http.StatusBadRequest, "invalid_request_error", "resource_missing", "No such customer: '"+customer+"'", "param", "customer")
	case future != "" && future != "off_session" && future != "on_session":
		return invalid("parameter_invalid", "setup_future_usage", "Invalid setup_future_usage")
	}
	if customer != "" {
		i.Customer = customer
	}
	i.Future = future
	return nil
}

func (s *Server) changeIntent(r *request) (any, error) {
	i, err := s.intentOf(r)
	if err != nil {
		return nil, err
	}
	r.list("expand[]")
	if !payable(i) {
		return nil, unexpected("update", i)
	}
	if err := s.whose(r, i); err != nil {
		return nil, err
	}
	return s.show(i, r), nil
}

func (s *Server) intentOf(r *request) (*intent, error) {
	i := s.intents[r.PathValue("id")]
	secret := r.str("client_secret")
	if i == nil || i.Real != r.real || r.public && (secret != i.Secret || r.Header.Get("Authorization") == "Bearer "+OtherPublic) {
		return nil, missing("payment_intent", r.PathValue("id"))
	}
	return i, nil
}

// show is a payment as an answer has it: other things in it are names, unless somebody asked
// for them.
func (s *Server) show(i *intent, r *request) any {
	out := struct {
		*intent
		Method any `json:"payment_method"`
		Charge any `json:"latest_charge"`
	}{intent: i}
	whole := func(what string) bool { return r != nil && slices.Contains(r.params["expand[]"], what) }
	if m := i.Method; m != nil {
		out.Method = m.ID
		if whole("payment_method") {
			out.Method = m
		}
	}
	if c := i.Charge; c != nil {
		out.Charge = c.ID
		if whole("latest_charge") {
			out.Charge = c
		}
	}
	return out
}

// listIntents lists them, the newest first. It counts by their names, which go up.
func (s *Server) listIntents(r *request) (any, error) {
	limit, err := r.number("limit")
	if err != nil {
		return nil, err
	}
	from, err := r.number("created[gte]")
	if err != nil {
		return nil, err
	}
	after, expand := r.str("starting_after"), r.list("expand[]")
	var all []*intent
	for _, i := range s.intents {
		if i.Created >= from && i.Real == r.real && (after == "" || i.ID < after) {
			all = append(all, i)
		}
	}
	slices.SortFunc(all, func(a, b *intent) int { return strings.Compare(b.ID, a.ID) })
	more := int64(len(all)) > limit
	if more {
		all = all[:limit]
	}
	// The parts of each are asked for as those of a list.
	r.params["expand[]"] = nil
	for _, e := range expand {
		r.params["expand[]"] = append(r.params["expand[]"], strings.TrimPrefix(e, "data."))
	}
	data := make([]any, len(all))
	for n, i := range all {
		data[n] = s.show(i, r)
	}
	return map[string]any{"object": "list", "data": data, "has_more": more}, nil
}

func (s *Server) cancelIntent(r *request) (any, error) {
	i, err := s.intentOf(r)
	if err != nil {
		return nil, err
	}
	r.list("expand[]")
	if why := r.str("cancellation_reason"); !slices.Contains([]string{"", "duplicate", "fraudulent", "requested_by_customer", "abandoned"}, why) {
		return nil, invalid("parameter_invalid", "cancellation_reason", "Invalid cancellation_reason")
	}
	if i.Status == "succeeded" || i.Status == "canceled" || i.Status == "processing" {
		return nil, unexpected("cancel", i)
	}
	i.Status, i.NextAction = "canceled", nil
	s.happened("payment_intent.canceled", i)
	return s.show(i, r), nil
}

func unexpected(what string, i *intent) error {
	return refuse(http.StatusBadRequest, "invalid_request_error", "payment_intent_unexpected_state", "You cannot "+what+" this PaymentIntent because it has a status of "+i.Status+".")
}

func (s *Server) confirmIntent(r *request) (any, error) {
	i, err := s.intentOf(r)
	if err != nil {
		return nil, err
	}
	r.str("return_url")
	r.list("expand[]")
	m := s.methods[r.str("payment_method")]
	away := r.flag("off_session")
	switch {
	case away && r.public:
		return nil, refuse(http.StatusForbidden, "invalid_request_error", "secret_key_required", "off_session needs the secret key.")
	case m != nil && m.Customer != "" && m.Customer != i.Customer:
		return nil, invalid("payment_method_unexpected_state", "payment_method", "The PaymentMethod belongs to another customer.")
	case m != nil && away && m.Customer == "":
		return nil, invalid("payment_method_unexpected_state", "payment_method", "Off-session needs a PaymentMethod that is attached to a customer.")
	case m == nil || m.Real != i.Real:
		return nil, missing("PaymentMethod", r.params.Get("payment_method"))
	case !payable(i):
		return nil, unexpected("confirm", i)
	}
	if err := r.unknown(); err != nil {
		return nil, err
	}
	do := s.pay
	if away {
		do = s.payAway
	}
	if err := do(i, m, false); err != nil {
		return nil, err
	}
	return s.show(i, r), nil
}

// payAway pays while the customer is not there.
func (s *Server) payAway(i *intent, m *method, _ bool) error {
	d := m.does
	switch {
	case d.always || d.asks && !m.seen:
		err := s.declined(i, m, "authentication_required", "")
		i.Error["code"] = "authentication_required"
		return err
	case d.later != "":
		return s.declined(i, m, d.later, "")
	}
	return s.pay(i, m, true)
}

// attach keeps a way for the customer of a payment, if that was said.
func (s *Server) attach(i *intent) {
	if i.Customer != "" && i.Future == "off_session" && i.Method.Type != "ideal" {
		i.Method.Customer = i.Customer
	}
}

func payable(i *intent) bool {
	return i.Status == "requires_payment_method" || i.Status == "requires_confirmation" || i.Status == "requires_action"
}

// pay has somebody pay with a way. seen says that the bank has seen the customer.
func (s *Server) pay(i *intent, m *method, seen bool) error {
	i.Method, i.NextAction, i.Error = m, nil, nil
	m.seen = m.seen || seen
	d := m.does
	switch {
	case d.decline != "":
		return s.declined(i, m, d.decline, d.advice)
	case d.asks && !seen:
		i.Status, i.NextAction = "requires_action", map[string]any{"type": "use_stripe_sdk"}
		s.happened("payment_intent.requires_action", i)
	case d.slow:
		i.Status = "processing"
		s.attach(i)
		s.happened("payment_intent.processing", i)
	default:
		s.succeeded(i)
	}
	return nil
}

func (s *Server) succeeded(i *intent) {
	i.Status, i.Received = "succeeded", i.Amount
	s.attach(i)
	s.charge(i, "succeeded")
	i.Charge.Paid, i.Charge.Details = true, s.detailsOf(i)
	s.moves("charge", i.Charge.ID, i.Amount, feeOf(i.Amount), i.Currency, i.Real)
	s.happened("payment_intent.succeeded", i)
}

// declined is what a bank says that does not pay. The payment is open again, and the way to
// pay is no longer on it.
func (s *Server) declined(i *intent, m *method, code, advice string) error {
	p := refuse(http.StatusPaymentRequired, "card_error", "card_declined", "Your card was declined.", "decline_code", code)
	if advice != "" {
		p.fields["advice_code"] = advice
	}
	if m.Type != "card" {
		p.fields["type"], p.fields["code"], p.fields["message"] = "invalid_request_error", code, "The customer's bank refused."
		delete(p.fields, "decline_code")
	}
	p.fields["payment_method"] = m
	i.Error = map[string]any{}
	for k, v := range p.fields {
		i.Error[k] = v
	}
	i.Status, i.Method = "requires_payment_method", nil
	s.charge(i, "failed")
	s.happened("payment_intent.payment_failed", i)
	return p
}

// charge is a try to pay.
func (s *Server) charge(i *intent, status string) {
	risk := "normal"
	if m := i.Method; m != nil && m.does.risk != "" {
		risk = m.does.risk
	}
	i.Charge = &charge{ID: s.id("ch"), Object: "charge", Amount: i.Amount, Created: s.now().Unix(), Status: status, Intent: i.ID, Outcome: map[string]any{"risk_level": risk, "type": "authorized"}, real: i.Real}
	s.charges = append(s.charges, i.Charge)
}

func (s *Server) happened(kind string, i *intent) {
	s.tell(kind, i.ID)
	s.events[len(s.events)-1].Data["object"] = map[string]any{"id": i.ID, "object": "payment_intent", "metadata": i.Meta}
}

// tell adds something to what Stripe says happened.
func (s *Server) tell(kind, id string) {
	object := kind[:strings.LastIndex(kind, ".")]
	s.events = append(s.events, event{ID: s.id("evt"), Object: "event", Type: kind, Created: s.now().Unix(), Data: map[string]any{"object": map[string]any{"id": id, "object": object}}})
}

// detailsOf is with what somebody paid. iDEAL cannot be used again, and leaves a debit that
// can.
func (s *Server) detailsOf(i *intent) any {
	m := i.Method
	if m.Type == "card" {
		card := map[string]any{"checks": map[string]any{"cvc_check": passes(!m.does.wrongCode), "address_postal_code_check": passes(!m.does.wrongPostcode), "address_line1_check": nil}, "three_d_secure": nil}
		maps.Copy(card, m.Card)
		return map[string]any{"type": "card", "card": card}
	}
	if m.Type != "ideal" {
		return map[string]any{"type": m.Type}
	}
	in := map[string]any{"bank": "ing", "iban_last4": "5264", "generated_sepa_debit": nil}
	if i.Customer != "" && i.Future == "off_session" {
		in["generated_sepa_debit"] = s.debitFor(i.Customer, m.Real)
	}
	return map[string]any{"type": "ideal", "ideal": in}
}

func passes(ok bool) string {
	if ok {
		return "pass"
	}
	return "fail"
}

func (s *Server) debitFor(customer string, real bool) string {
	m := &method{ID: s.id("pm"), Object: "payment_method", Type: "sepa_debit", Debit: map[string]any{"last4": "5264", "country": "NL"}, Real: real, Customer: customer, does: behaviour{slow: true}}
	s.methods[m.ID] = m
	return m.ID
}

// kept is how long Stripe lists what happened.
const kept = 30 * 24 * 60 * 60

func (s *Server) listEvents(r *request) (any, error) {
	limit := 10
	if text := r.str("limit"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > 100 {
			return nil, invalid("parameter_invalid_integer", "limit", "This value must be from 1 to 100.")
		}
		limit = n
	}
	kinds, before := r.list("types[]"), r.str("ending_before")
	if len(kinds) > 20 {
		return nil, invalid("parameter_invalid", "types", "20 types at most.")
	}
	from := 0
	if before != "" {
		at := slices.IndexFunc(s.events, func(e event) bool { return e.ID == before })
		if at < 0 || s.now().Unix()-s.events[at].Created > kept {
			return nil, invalid("resource_missing", "ending_before", "No such event: '"+before+"'")
		}
		from = at + 1
	}
	var all []event
	for _, e := range s.events[from:] {
		if s.now().Unix()-e.Created <= kept && (len(kinds) == 0 || slices.Contains(kinds, e.Type)) {
			all = append(all, e)
		}
	}
	// With one to end before, it is those right after it; else the newest. The newest is
	// always the first.
	more := len(all) > limit
	if more && before != "" {
		all = all[:limit]
	} else if more {
		all = all[len(all)-limit:]
	}
	slices.Reverse(all)
	if all == nil {
		all = []event{}
	}
	return map[string]any{"object": "list", "data": all, "has_more": more}, nil
}

// methodFor makes a way to pay of what somebody enters: a card's number, or an account's.
func (s *Server) methodFor(number string, real bool) (*method, error) {
	number = strings.ToUpper(strings.ReplaceAll(number, " ", ""))
	does, ok := numbers[number]
	if !ok {
		return nil, refuse(http.StatusPaymentRequired, "card_error", "incorrect_number", "Your card number is incorrect.", "param", "number")
	}
	m := &method{ID: s.id("pm"), Object: "payment_method", Type: "card", Real: real, does: does}
	last := number[len(number)-4:]
	if number == "IDEAL" {
		m.Type = "ideal"
	} else if number[0] >= 'A' {
		m.Type, m.Debit = "sepa_debit", map[string]any{"last4": last, "country": number[:2], "bank_code": number[4:12]}
	} else {
		m.Card = map[string]any{"brand": "visa", "last4": last, "exp_month": 12, "exp_year": s.now().Year() + 3, "country": cmp.Or(does.country, "DE"), "funding": "credit", "fingerprint": fmt.Sprintf("%x", sha256.Sum256([]byte(number)))[:16]}
		if does.prepaid {
			m.Card["funding"] = "prepaid"
		}
	}
	s.methods[m.ID] = m
	return m, nil
}

// Pay does what a customer does in the browser: it pays a payment with a number, such as
// 4242424242424242. seen says that the customer confirms it if the bank asks. The error is
// what the page shows.
func (s *Server) Pay(id, number string, seen bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.intents[id]
	if !payable(i) {
		return unexpected("confirm", i)
	}
	m, err := s.methodFor(number, i.Real)
	if err != nil {
		return err
	}
	if err := s.pay(i, m, false); err != nil || i.Status != "requires_action" {
		return err
	}
	if !seen {
		return nil
	}
	return s.pay(i, m, true)
}

// Arrive ends what is on its way: the money comes, or the bank refuses after days.
func (s *Server) Arrive(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.intents[id]; i.Status == "processing" {
		if why := i.Method.does.fails; why != "" {
			_ = s.declined(i, i.Method, why, "")
			return
		}
		s.succeeded(i)
	}
}

// Change changes a payment behind Innkeeper's back.
func (s *Server) Change(id string, amount, received int64, currency string, meta map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.intents[id]
	i.Amount, i.Received, i.Currency = amount, received, currency
	for k, v := range meta {
		i.Meta[k] = v
	}
}

// Payments returns the names of all payments, the oldest first.
func (s *Server) Payments() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.intents {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
