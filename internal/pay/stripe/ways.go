// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pay"
)

// Payer implements pay.Service.
func (c *Client) Payer(ctx context.Context, who pay.Customer) (string, error) {
	params := url.Values{"metadata[" + metaCustomer + "]": {who.ID.String()}}
	if who.Email != "" {
		params.Set("email", who.Email) // it counts against fraud, and Stripe writes to it about debits
	}
	var made struct {
		ID string `json:"id"`
	}
	// The address is a part of the name: with another one, it is another call.
	if err := c.call(ctx, http.MethodPost, "/v1/customers", params, "payer:"+who.ID.String()+":"+uuid.NewSHA1(who.ID, []byte(who.Email)).String(), &made); err != nil {
		return "", err
	}
	if made.ID == "" {
		return "", errors.New("Stripe made a customer without a name") //nolint:staticcheck // Stripe is a name
	}
	return made.ID, nil
}

// ForgetPayer implements pay.Service.
func (c *Client) ForgetPayer(ctx context.Context, payer string) error {
	err := c.call(ctx, http.MethodDelete, path("customers", payer), nil, "forget:"+payer, &struct{}{})
	if errors.Is(err, pay.ErrGone) {
		return nil
	}
	return err
}

// Change implements pay.Service.
func (c *Client) Change(ctx context.Context, id, payer string, keep bool) (pay.Payment, error) {
	params := url.Values{"customer": {payer}, "setup_future_usage": {""}, "expand[]": everything}
	if keep {
		params.Set("setup_future_usage", "off_session")
	}
	return c.payment(ctx, http.MethodPost, path("payment_intents", id), params, "")
}

// Take implements pay.Service.
func (c *Client) Take(ctx context.Context, id, way string, attempt uuid.UUID) (pay.Payment, error) {
	params := url.Values{"payment_method": {way}, "off_session": {"true"}, "expand[]": everything}
	p, err := c.payment(ctx, http.MethodPost, path("payment_intents", id)+"/confirm", params, "take:"+attempt.String())
	var said *Error
	if errors.As(err, &said) && (said.Status == http.StatusPaymentRequired || said.Code == "payment_intent_unexpected_state") {
		// The bank refused, or it was paid already: the payment says it.
		return c.Look(ctx, id)
	}
	return p, err
}

// kept is a way to pay that is about to be kept (a SetupIntent).
type kept struct {
	ID      string        `json:"id"`
	Secret  string        `json:"client_secret"`
	Status  string        `json:"status"`
	Error   *Error        `json:"last_setup_error"`
	Method  whole[method] `json:"payment_method"`
	Attempt whole[struct {
		Details details `json:"payment_method_details"`
	}] `json:"latest_attempt"`
}

func (k *kept) kept() pay.Kept {
	out := pay.Kept{ID: k.ID, ForBrowser: k.Secret}
	if k.Status == "succeeded" {
		if a := k.Attempt.v; a != nil {
			out.Way = a.Details.debit()
		}
		if out.Way == nil {
			out.Way = k.Method.v.way()
		}
	} else if k.Error != nil {
		out.Refusal = k.Error.refusal()
	}
	return out
}

// Keep implements pay.Service.
func (c *Client) Keep(ctx context.Context, payer, once string) (pay.Kept, error) {
	var k kept
	err := c.call(ctx, http.MethodPost, "/v1/setup_intents", url.Values{"customer": {payer}, "usage": {"off_session"}, "automatic_payment_methods[enabled]": {"true"}}, "keep:"+once, &k)
	return k.kept(), err
}

// LookKept implements pay.Service.
func (c *Client) LookKept(ctx context.Context, id string) (pay.Kept, error) {
	var k kept
	err := c.call(ctx, http.MethodGet, path("setup_intents", id), url.Values{"expand[]": {"payment_method", "latest_attempt"}}, "", &k)
	return k.kept(), err
}

func (m method) name() string { return m.ID }

// WaysOf implements pay.Service.
func (c *Client) WaysOf(ctx context.Context, payer string) ([]pay.Way, error) {
	all, err := list[method](ctx, c, path("customers", payer)+"/payment_methods", url.Values{"type": {"card"}})
	if err != nil {
		return nil, err
	}
	var out []pay.Way
	for _, m := range all {
		if m.Customer == payer {
			out = append(out, *m.way())
		}
	}
	return out, nil
}

// LookWay implements pay.Service.
func (c *Client) LookWay(ctx context.Context, id string) (pay.Way, error) {
	var m method
	if err := c.call(ctx, http.MethodGet, path("payment_methods", id), nil, "", &m); err != nil {
		return pay.Way{}, err
	}
	if m.Customer == "" {
		return pay.Way{}, pay.ErrGone // it is there, and nobody can use it any more
	}
	return *m.way(), nil
}

// Forget implements pay.Service.
func (c *Client) Forget(ctx context.Context, way string) error {
	err := c.call(ctx, http.MethodPost, path("payment_methods", way)+"/detach", nil, "", &method{})
	if err == nil || errors.Is(err, pay.ErrGone) {
		return nil
	}
	if _, gone := c.LookWay(ctx, way); errors.Is(gone, pay.ErrGone) {
		return nil // it is kept for nobody already
	}
	return err
}
