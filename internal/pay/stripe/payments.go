// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

// What a payment carries, so that it can be found again: names of Innkeeper's, and nothing
// about people.
const (
	metaAttempt  = "innkeeper_attempt"
	metaInvoice  = "innkeeper_invoice"
	metaCustomer = "innkeeper_customer"
)

// intent is a payment as Stripe has it (a PaymentIntent).
type intent struct {
	ID       string            `json:"id"`
	Amount   int64             `json:"amount"`
	Received int64             `json:"amount_received"`
	Currency string            `json:"currency"`
	Secret   string            `json:"client_secret"`
	Real     bool              `json:"livemode"`
	Status   string            `json:"status"`
	Meta     map[string]string `json:"metadata"`
	Error    *Error            `json:"last_payment_error"`
	Future   string            `json:"setup_future_usage"`
	Text     string            `json:"description"`
	Created  int64             `json:"created"`
	// These two are whole only if one asks for them, and names otherwise.
	Method whole[method] `json:"payment_method"`
	Charge whole[charge] `json:"latest_charge"`
}

// whole is something in an answer that Stripe sends as a name, unless one asks for all of it.
// A name alone is as good as nothing.
type whole[T any] struct{ v *T }

func (w *whole[T]) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return nil
	}
	return json.Unmarshal(b, &w.v)
}

// method is a way to pay (a PaymentMethod).
type method struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Customer is for whom it is kept.
	Customer string `json:"customer"`
	Card     *struct {
		Brand string `json:"brand"`
		Last4 string `json:"last4"`
		Month int    `json:"exp_month"`
		Year  int    `json:"exp_year"`
	} `json:"card"`
	Debit *struct {
		Last4 string `json:"last4"`
	} `json:"sepa_debit"`
}

type charge struct {
	ID       string  `json:"id"`
	Created  int64   `json:"created"`
	Returned int64   `json:"amount_refunded"`
	Status   string  `json:"status"`
	Details  details `json:"payment_method_details"`
	Outcome  struct {
		Risk string `json:"risk_level"`
	} `json:"outcome"`
}

// seen is what Stripe and the bank think of it. Every account can read these words; only the
// number from 0 to 99 is for some.
func (c *charge) seen() pay.Seen {
	out := pay.Seen{Risky: c.Outcome.Risk == "elevated" || c.Outcome.Risk == "highest"}
	var card struct {
		Country string `json:"country"`
		Funding string `json:"funding"`
		Name    string `json:"fingerprint"`
		Checks  struct {
			Code     string `json:"cvc_check"`
			Postcode string `json:"address_postal_code_check"`
		} `json:"checks"`
	}
	if json.Unmarshal(c.Details["card"], &card) != nil {
		return out // it is something else
	}
	out.Card, out.Country, out.Prepaid = card.Name, card.Country, card.Funding == "prepaid"
	out.WrongCode, out.WrongPostcode = card.Checks.Code == "fail", card.Checks.Postcode == "fail"
	return out
}

// details are with what somebody paid.
type details map[string]json.RawMessage

// debit is the SEPA debit that Stripe keeps in the place of what cannot be used again, such as
// iDEAL. Nil for none.
func (d details) debit() *pay.Way {
	var kind string
	if json.Unmarshal(d["type"], &kind) != nil {
		return nil
	}
	var in struct {
		ID    string `json:"generated_sepa_debit"`
		Last4 string `json:"iban_last4"`
	}
	if json.Unmarshal(d[kind], &in) != nil || in.ID == "" {
		return nil
	}
	return &pay.Way{ID: in.ID, Kind: "sepa_debit", Last4: in.Last4}
}

func (m *method) way() *pay.Way {
	if m == nil {
		return nil
	}
	w := &pay.Way{ID: m.ID, Kind: m.Type}
	switch {
	case m.Card != nil:
		w.Brand, w.Last4, w.Month, w.Year = m.Card.Brand, m.Card.Last4, m.Card.Month, m.Card.Year
	case m.Debit != nil:
		w.Last4 = m.Debit.Last4
	}
	return w
}

// states are Stripe's words for how far a payment is.
var states = map[string]pay.State{
	"requires_payment_method": pay.Open, "requires_confirmation": pay.Open, "requires_action": pay.Asked, "processing": pay.Moving,
	"succeeded": pay.Paid, "canceled": pay.Cancelled,
}

func (i *intent) payment() (pay.Payment, error) {
	state, ok := states[i.Status]
	if !ok || i.ID == "" {
		return pay.Payment{}, errors.New("Stripe says of a payment that it is " + strconv.Quote(i.Status)) //nolint:staticcheck // Stripe is a name
	}
	out := pay.Payment{
		ID: i.ID, State: state, Amount: amountOf(i.Amount, i.Currency), Received: amountOf(i.Received, i.Currency), Real: i.Real, ForBrowser: i.Secret,
		Ref: pay.Ref{Attempt: idOf(i.Meta[metaAttempt]), Invoice: idOf(i.Meta[metaInvoice]), Customer: idOf(i.Meta[metaCustomer])}, Way: i.Method.v.way(),
		Number: i.Text, Began: time.Unix(i.Created, 0).UTC(),
	}
	if i.Error != nil && state != pay.Paid {
		out.Refusal = i.Error.refusal()
		if out.Way == nil {
			out.Way = i.Error.Method.way()
		}
	}
	if i.Future == "off_session" && (state == pay.Paid || state == pay.Moving) {
		if c := i.Charge.v; c != nil {
			out.Kept = c.Details.debit()
		}
		if m := i.Method.v; out.Kept == nil && m != nil && m.Customer != "" {
			out.Kept = m.way()
		}
	}
	if c := i.Charge.v; c != nil && (state == pay.Paid || state == pay.Moving) {
		out.Money, out.GivenBack, out.Seen = c.ID, c.Returned > 0, c.seen()
	}
	if c := i.Charge.v; state == pay.Paid && c != nil && c.Created > 0 {
		out.At = time.Unix(c.Created, 0).UTC()
	}
	return out, nil
}

// idOf reads an ID that Innkeeper wrote. What is none is the empty one, which fits nothing.
func idOf(text string) uuid.UUID {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil
	}
	return id
}

// never are the refusals after which the same way to pay is not tried again. Card companies
// take a fee for trying, or it cannot work.
var never = map[string]bool{
	"incorrect_number": true, "invalid_number": true, "lost_card": true, "stolen_card": true, "pickup_card": true, "restricted_card": true, "expired_card": true,
	"revocation_of_authorization": true, "revocation_of_all_authorizations": true, "stop_payment_order": true, "transaction_not_allowed": true, "highest_risk_level": true,
	"fraudulent": true, "merchant_blacklist": true, "do_not_try_again": true, "invalid_account": true, "card_not_supported": true, "currency_not_supported": true,
	"not_permitted": true, "service_not_allowed": true, "security_violation": true, "new_account_information_available": true, "no_action_taken": true,
	// Of debits and of wallets such as PayPal.
	"authorization_revoked": true, "debit_not_authorized": true, "account_closed": true, "payment_method_provider_decline": true, "invalid_billing_agreement": true,
	"invalid_authorization": true, "invalid_payment_information": true, "compliance_violation": true, "partner_action_not_supported": true,
}

func (e *Error) refusal() *pay.Refusal {
	code := cmp.Or(e.DeclineCode, e.Code, e.Type)
	r := &pay.Refusal{Code: code, Text: e.Message, Next: pay.Again}
	switch {
	case e.Code == "authentication_required", code == "authentication_required", code == "authentication_not_handled", e.Code == "payment_intent_authentication_failure":
		r.Next = pay.See
	case never[code], e.AdviceCode == "do_not_try_again", e.AdviceCode == "confirm_card_data":
		r.Next = pay.Another
	}
	return r
}

// onStatement is what stands on a card's statement after the name of the host. Stripe takes
// ten letters for sure: "INV-2027-0004" is "INV 0004".
func onStatement(number string) string {
	letters := ""
	for _, r := range number {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			break
		}
		if letters += strings.ToUpper(string(r)); len(letters) == 3 {
			break
		}
	}
	digits := ""
	for i := len(number) - 1; i >= 0 && len(digits) < 6 && number[i] >= '0' && number[i] <= '9'; i-- {
		digits = string(number[i]) + digits
	}
	return strings.TrimSpace(cmp.Or(letters, "NO") + " " + digits)
}

// Begin implements pay.Service.
func (c *Client) Begin(ctx context.Context, o pay.Order) (pay.Payment, error) {
	n, currency, err := count(o.Amount)
	if err != nil {
		return pay.Payment{}, err
	}
	params := url.Values{
		"amount": {strconv.FormatInt(n, 10)}, "currency": {currency}, "automatic_payment_methods[enabled]": {"true"},
		"description": {o.Number}, "statement_descriptor_suffix": {onStatement(o.Number)},
		"metadata[" + metaAttempt + "]": {o.Attempt.String()}, "metadata[" + metaInvoice + "]": {o.Invoice.String()}, "metadata[" + metaCustomer + "]": {o.Customer.String()},
	}
	if o.Payer != "" {
		params.Set("customer", o.Payer)
		if o.Keep {
			params.Set("setup_future_usage", "off_session")
		}
	}
	return c.payment(ctx, http.MethodPost, "/v1/payment_intents", params, "begin:"+o.Attempt.String())
}

func (c *Client) payment(ctx context.Context, method, path string, params url.Values, once string) (pay.Payment, error) {
	var i intent
	if err := c.call(ctx, method, path, params, once, &i); err != nil {
		return pay.Payment{}, err
	}
	return i.payment()
}

// everything has Stripe send what belongs to a payment with it.
var everything = []string{"latest_charge", "payment_method"}

func path(kind, id string) string { return "/v1/" + kind + "/" + url.PathEscape(id) }

// Look implements pay.Service.
func (c *Client) Look(ctx context.Context, id string) (pay.Payment, error) {
	return c.payment(ctx, http.MethodGet, path("payment_intents", id), url.Values{"expand[]": everything}, "")
}

// Cancel implements pay.Service.
func (c *Client) Cancel(ctx context.Context, id string) (pay.Payment, error) {
	p, err := c.payment(ctx, http.MethodPost, path("payment_intents", id)+"/cancel", url.Values{"cancellation_reason": {"abandoned"}, "expand[]": everything}, "cancel:"+id)
	var said *Error
	if errors.As(err, &said) && said.Code == "payment_intent_unexpected_state" {
		return c.Look(ctx, id) // it is over, or somebody was faster
	}
	return p, err
}

// Checkout implements pay.Service.
func (c *Client) Checkout(a money.Amount) (pay.Checkout, error) {
	n, currency, err := count(a)
	return pay.Checkout{Service: "stripe", Script: c.script(), Key: c.PublicKey, Amount: n, Currency: currency}, err
}

func (c *Client) script() string {
	if c.URL != "" {
		return strings.TrimSuffix(c.URL, "/") + strings.TrimPrefix(Script, "https://js.stripe.com")
	}
	return Script
}

// Sources is what Stripe's program needs from the browser, with Link, which is Stripe's wallet
// (docs.stripe.com/security/guide). The address is for tests, as that of a Client; empty is
// Stripe's own.
func Sources(address string) pay.Sources {
	if address != "" {
		own := []string{strings.TrimSuffix(address, "/")}
		return pay.Sources{Scripts: own, Frames: own, Calls: own}
	}
	return pay.Sources{
		Scripts: []string{"https://js.stripe.com", "https://*.js.stripe.com"},
		Frames:  []string{"https://js.stripe.com", "https://*.js.stripe.com", "https://hooks.stripe.com", "https://link.com", "https://*.link.com"},
		Calls:   []string{API, "https://link.com", "https://*.link.com"},
		Images:  []string{"https://*.link.com"},
	}
}

// about are the kinds of news that Innkeeper wants to hear, by the kind of thing.
var about = []string{
	"payment_intent.succeeded", "payment_intent.payment_failed", "payment_intent.processing", "payment_intent.canceled", "payment_intent.requires_action",
	"payment_method.automatically_updated", "payment_method.updated", "payment_method.detached",
	"refund.created", "refund.updated", "refund.failed",
	"charge.dispute.created", "charge.dispute.updated", "charge.dispute.closed", "charge.dispute.funds_withdrawn", "charge.dispute.funds_reinstated",
	"payout.created", "payout.failed", "payout.reconciliation_completed",
	"radar.early_fraud_warning.created",
}

func topic(kind string) pay.Topic {
	for prefix, t := range map[string]pay.Topic{
		"payment_method.": pay.AboutWay, "refund.": pay.AboutRefund, "charge.dispute.": pay.AboutDispute, "payout.": pay.AboutPayout,
		"radar.early_fraud_warning.": pay.AboutWarning,
	} {
		if strings.HasPrefix(kind, prefix) {
			return t
		}
	}
	return pay.AboutPayment
}

type events struct {
	Data []event `json:"data"`
	More bool    `json:"has_more"`
}

type event struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object struct {
			ID   string            `json:"id"`
			Meta map[string]string `json:"metadata"`
		} `json:"object"`
	} `json:"data"`
}

func (e event) news() pay.News {
	n := pay.News{About: topic(e.Type), ID: e.Data.Object.ID}
	n.Ours = n.About == pay.AboutPayment && e.Data.Object.Meta[metaAttempt] != ""
	return n
}

// Refusals implements pay.Service. Each try is a charge.
func (c *Client) Refusals(ctx context.Context, id string) (int, error) {
	var got struct {
		Data []charge `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/charges", url.Values{"payment_intent": {id}, "limit": {strconv.Itoa(page)}}, "", &got); err != nil {
		return 0, err
	}
	n := 0
	for _, x := range got.Data {
		if x.Status == "failed" {
			n++
		}
	}
	return n, nil
}

// Since implements pay.Service.
func (c *Client) Since(ctx context.Context, from time.Time, do func(pay.Payment) error) error {
	params := url.Values{"created[gte]": {strconv.FormatInt(from.Unix(), 10)}, "limit": {strconv.Itoa(page)}, "expand[]": {"data.latest_charge", "data.payment_method"}}
	for {
		var got struct {
			Data []intent `json:"data"`
			More bool     `json:"has_more"`
		}
		if err := c.call(ctx, http.MethodGet, "/v1/payment_intents", params, "", &got); err != nil {
			return err
		}
		for _, i := range got.Data {
			if i.Meta[metaAttempt] == "" {
				continue // of something else
			}
			p, err := i.payment()
			if err != nil {
				return err
			}
			if p.State != pay.Paid && p.State != pay.Moving {
				continue
			}
			if err := do(p); err != nil {
				return err
			}
		}
		if !got.More || len(got.Data) == 0 {
			return nil
		}
		params.Set("starting_after", got.Data[len(got.Data)-1].ID)
	}
}

// News implements pay.Service. What an event says of a payment is of the time of the event,
// and in an older version perhaps. So only the name is read.
func (c *Client) News(ctx context.Context, last string) (news []pay.News, next string, err error) {
	if last == "" {
		var e events
		if err := c.call(ctx, http.MethodGet, "/v1/events", url.Values{"limit": {"1"}, "types[]": about}, "", &e); err != nil || len(e.Data) == 0 {
			return nil, "", err
		}
		return []pay.News{e.Data[0].news()}, e.Data[0].ID, nil
	}
	seen := map[string]bool{}
	next = last
	// More than 10,000 since the last look are no news: whoever asks comes again.
	for range pages {
		var e events
		if err := c.call(ctx, http.MethodGet, "/v1/events", url.Values{"limit": {strconv.Itoa(page)}, "ending_before": {next}, "types[]": about}, "", &e); err != nil {
			return news, next, err
		}
		for i := len(e.Data) - 1; i >= 0; i-- { // the newest are first
			next = e.Data[i].ID
			if id := e.Data[i].Data.Object.ID; !seen[id] {
				seen[id] = true
				news = append(news, e.Data[i].news())
			}
		}
		if !e.More || len(e.Data) == 0 {
			break
		}
	}
	return news, next, nil
}
