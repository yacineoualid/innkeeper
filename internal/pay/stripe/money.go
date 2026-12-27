// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

const metaRefund = "innkeeper_refund"

// page is how many things a list has at most, and pages how many of them are read at once.
const (
	page  = 100
	pages = 100
)

// list reads all pages of a list, the newest first, as Stripe has them.
func list[T interface{ name() string }](ctx context.Context, c *Client, path string, params url.Values) ([]T, error) {
	params.Set("limit", strconv.Itoa(page))
	var all []T
	for range pages {
		var got struct {
			Data []T  `json:"data"`
			More bool `json:"has_more"`
		}
		if err := c.call(ctx, http.MethodGet, path, params, "", &got); err != nil {
			return nil, err
		}
		all = append(all, got.Data...)
		if !got.More || len(got.Data) == 0 {
			return all, nil
		}
		params.Set("starting_after", got.Data[len(got.Data)-1].name())
	}
	return nil, fmt.Errorf("Stripe has more than %d things at %s", page*pages, path) //nolint:staticcheck // Stripe is a name
}

type refund struct {
	ID       string            `json:"id"`
	Amount   int64             `json:"amount"`
	Currency string            `json:"currency"`
	Payment  string            `json:"payment_intent"`
	Status   string            `json:"status"`
	Why      string            `json:"failure_reason"`
	Created  int64             `json:"created"`
	Meta     map[string]string `json:"metadata"`
}

func (r refund) name() string { return r.ID }

func (r refund) refund() pay.Refund {
	out := pay.Refund{ID: r.ID, Ref: idOf(r.Meta[metaRefund]), Payment: r.Payment, Amount: amountOf(r.Amount, r.Currency), At: time.Unix(r.Created, 0).UTC()}
	if r.Status == "failed" || r.Status == "canceled" {
		out.Failed, out.Problem = true, strings.ReplaceAll(cmp.Or(r.Why, r.Status), "_", " ")
	}
	return out
}

// GiveBack implements pay.Service.
func (c *Client) GiveBack(ctx context.Context, id uuid.UUID, payment string, a money.Amount) (pay.Refund, error) {
	// The least that Stripe takes is for payments: it gives any part of one back.
	n, _, err := scaled(a)
	if err != nil {
		return pay.Refund{}, err
	}
	var r refund
	if err := c.call(ctx, http.MethodPost, "/v1/refunds", url.Values{
		"payment_intent": {payment}, "amount": {strconv.FormatInt(n, 10)}, "metadata[" + metaRefund + "]": {id.String()},
	}, "refund:"+id.String(), &r); err != nil {
		return pay.Refund{}, err
	}
	return r.refund(), nil
}

// FindRefund implements pay.Service.
func (c *Client) FindRefund(ctx context.Context, id uuid.UUID, payment string) (pay.Refund, error) {
	all, err := list[refund](ctx, c, "/v1/refunds", url.Values{"payment_intent": {payment}})
	if err != nil {
		return pay.Refund{}, err
	}
	i := slices.IndexFunc(all, func(r refund) bool { return r.Meta[metaRefund] == id.String() })
	if i < 0 {
		return pay.Refund{}, pay.ErrGone
	}
	return all[i].refund(), nil
}

// LookRefund implements pay.Service.
func (c *Client) LookRefund(ctx context.Context, id string) (pay.Refund, error) {
	var r refund
	err := c.call(ctx, http.MethodGet, path("refunds", id), nil, "", &r)
	return r.refund(), err
}

// disputes are Stripe's words for how far one is.
var disputes = map[string]pay.DisputeState{
	"warning_needs_response": pay.DisputeAsked, "warning_under_review": pay.DisputeAsked, "warning_closed": pay.DisputeWon,
	"needs_response": pay.DisputeOpen, "under_review": pay.DisputeWaiting, "appeal_needs_response": pay.DisputeOpen, "appeal_under_review": pay.DisputeWaiting,
	"won": pay.DisputeWon, "lost": pay.DisputeLost, "prevented": pay.DisputeLost,
}

// LookDispute implements pay.Service.
func (c *Client) LookDispute(ctx context.Context, id string) (pay.Dispute, error) {
	var d struct {
		ID       string  `json:"id"`
		Amount   int64   `json:"amount"`
		Currency string  `json:"currency"`
		Payment  string  `json:"payment_intent"`
		Status   string  `json:"status"`
		Reason   string  `json:"reason"`
		Created  int64   `json:"created"`
		Moved    []entry `json:"balance_transactions"`
		Evidence struct {
			By int64 `json:"due_by"`
		} `json:"evidence_details"`
	}
	if err := c.call(ctx, http.MethodGet, path("disputes", id), nil, "", &d); err != nil {
		return pay.Dispute{}, err
	}
	state, ok := disputes[d.Status]
	if !ok {
		return pay.Dispute{}, fmt.Errorf("Stripe says of a dispute that it is %.40q", d.Status) //nolint:staticcheck // Stripe is a name
	}
	out := pay.Dispute{ID: d.ID, Payment: d.Payment, Amount: amountOf(d.Amount, d.Currency), State: state, Reason: d.Reason, Fraud: d.Reason == "fraudulent", At: time.Unix(d.Created, 0).UTC()}
	for _, m := range d.Moved {
		out.Taken = out.Taken || m.Amount < 0
		out.Returned = out.Returned || m.Amount > 0
	}
	if by := d.Evidence.By; by > 0 && state == pay.DisputeOpen || by > 0 && state == pay.DisputeAsked {
		out.AnswerBy = time.Unix(by, 0).UTC()
	}
	return out, nil
}

// LookWarning implements pay.Service. The right to charges is enough for it.
func (c *Client) LookWarning(ctx context.Context, id string) (pay.Warning, error) {
	var w struct {
		ID      string `json:"id"`
		Payment string `json:"payment_intent"`
		Type    string `json:"fraud_type"`
		Created int64  `json:"created"`
	}
	err := c.call(ctx, http.MethodGet, path("radar/early_fraud_warnings", id), nil, "", &w)
	return pay.Warning{ID: w.ID, Payment: w.Payment, Reason: w.Type, At: time.Unix(w.Created, 0).UTC()}, err
}

// entry is something that moved on the account (a balance transaction).
type entry struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Fee      int64  `json:"fee"`
	Currency string `json:"currency"`
	Category string `json:"reporting_category"`
	Source   string `json:"source"`
	Created  int64  `json:"created"`
}

func (e entry) name() string { return e.ID }

// kinds are Stripe's words for why something moved. Whatever else there is, is another.
var kinds = map[string]pay.EntryKind{
	"charge": pay.EntryPayment, "charge_failure": pay.EntryPaymentFailed, "refund": pay.EntryRefund, "refund_failure": pay.EntryRefundFailed, "dispute": pay.EntryDispute,
	"dispute_reversal": pay.EntryDisputeWon, "payout": pay.EntryPayout, "payout_reversal": pay.EntryPayoutFailed, "fee": pay.EntryFee, "network_cost": pay.EntryFee, "tax": pay.EntryFee,
}

func (e entry) entry() (pay.Entry, error) {
	out := pay.Entry{ID: e.ID, Kind: kinds[e.Category], Amount: amountOf(e.Amount, e.Currency), Fee: amountOf(e.Fee, e.Currency), Source: e.Source, At: time.Unix(e.Created, 0).UTC()}
	if out.Kind == "" {
		out.Kind = pay.EntryOther
	}
	if e.ID == "" || out.Amount.Currency() == "" || out.Fee.Currency() == "" {
		return out, fmt.Errorf("Stripe's statement has the entry %q over %d and %d %q, which Innkeeper cannot read", e.ID, e.Amount, e.Fee, e.Currency) //nolint:staticcheck // Stripe is a name
	}
	return out, nil
}

// entriesOf turns a list around: the oldest first.
func entriesOf(all []entry) ([]pay.Entry, error) {
	out := make([]pay.Entry, len(all))
	for i, e := range all {
		var err error
		if out[len(all)-1-i], err = e.entry(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Statement implements pay.Service.
func (c *Client) Statement(ctx context.Context, last string, since time.Time) (entries []pay.Entry, next string, err error) {
	const from = "/v1/balance_transactions"
	if last == "" {
		all, err := list[entry](ctx, c, from, url.Values{"created[gte]": {strconv.FormatInt(since.Unix(), 10)}})
		if err != nil || len(all) == 0 {
			return nil, "", err
		}
		out, err := entriesOf(all)
		return out, all[0].ID, err
	}
	next = last
	for range pages {
		var got struct {
			Data []entry `json:"data"`
			More bool    `json:"has_more"`
		}
		if err := c.call(ctx, http.MethodGet, from, url.Values{"limit": {strconv.Itoa(page)}, "ending_before": {next}}, "", &got); err != nil {
			return entries, next, err
		}
		if len(got.Data) == 0 {
			break
		}
		more, err := entriesOf(got.Data)
		if err != nil {
			return entries, next, err
		}
		entries, next = append(entries, more...), got.Data[0].ID
		if !got.More {
			break
		}
	}
	return entries, next, nil
}

// payout is what goes to the bank.
type payout struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Arrives  int64  `json:"arrival_date"`
	Status   string `json:"status"`
	Known    string `json:"reconciliation_status"`
}

// LookPayout implements pay.Service.
func (c *Client) LookPayout(ctx context.Context, id string) (pay.Payout, error) {
	var p payout
	if err := c.call(ctx, http.MethodGet, path("payouts", id), nil, "", &p); err != nil {
		return pay.Payout{}, err
	}
	return pay.Payout{ID: p.ID, Amount: amountOf(p.Amount, p.Currency), Arrives: time.Unix(p.Arrives, 0).UTC(), Failed: p.Status == "failed" || p.Status == "canceled"}, nil
}

// PartsOf implements pay.Service.
func (c *Client) PartsOf(ctx context.Context, id string) ([]pay.Entry, error) {
	var p payout
	if err := c.call(ctx, http.MethodGet, path("payouts", id), nil, "", &p); err != nil {
		return nil, err
	}
	if p.Known != "completed" {
		return nil, fmt.Errorf("%w: what the payout %s is made of is %s", pay.ErrLater, id, p.Known)
	}
	all, err := list[entry](ctx, c, "/v1/balance_transactions", url.Values{"payout": {id}})
	if err != nil {
		return nil, err
	}
	// The list has the payout itself, too.
	return entriesOf(slices.DeleteFunc(all, func(e entry) bool { return e.Source == id }))
}

// Balance implements pay.Service.
func (c *Client) Balance(ctx context.Context) ([]money.Amount, error) {
	type sum struct {
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	var b struct {
		Available []sum `json:"available"`
		Pending   []sum `json:"pending"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/balance", nil, "", &b); err != nil {
		return nil, err
	}
	var out []money.Amount
	for _, s := range append(b.Available, b.Pending...) {
		a := amountOf(s.Amount, s.Currency)
		if a.Currency() == "" {
			return nil, fmt.Errorf("Stripe has %d %q, which Innkeeper cannot read", s.Amount, s.Currency) //nolint:staticcheck // Stripe is a name
		}
		i := slices.IndexFunc(out, func(o money.Amount) bool { return o.Currency() == a.Currency() })
		if i < 0 {
			out = append(out, a)
			continue
		}
		both, err := out[i].Add(a)
		if err != nil {
			return nil, err
		}
		out[i] = both
	}
	return out, nil
}
