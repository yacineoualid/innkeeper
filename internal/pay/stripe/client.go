// SPDX-License-Identifier: AGPL-3.0-only

// Package stripe is the payment service Stripe (ADR-0049). It knows the few calls that
// Innkeeper needs, in one version of Stripe's interface: a new one is a change that somebody
// makes on purpose, after the scenarios in stripetest ran against a real test account.
package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// Version is that of Stripe's interface. The script for browsers is of the same train.
	Version = "2026-12-16.endive"
	// API is where Stripe answers, and Script what the page for paying loads.
	API    = "https://api.stripe.com"
	Script = "https://js.stripe.com/endive/stripe.js"

	// tries is how often a call is made at most, if the answer is missing or says that a
	// later one can work.
	tries = 3
	// largest is more than any answer has.
	largest = 8 << 20
)

// Client is an account at Stripe, with a restricted key of it.
type Client struct {
	// Key is secret, and PublicKey is the one that browsers get.
	Key, PublicKey string
	// URL is for tests; empty is API.
	URL string
	// HTTP asks; nil means one with a limit of its own.
	HTTP *http.Client
	// Pause waits before another try; nil means as long as it says.
	Pause func(ctx context.Context, d time.Duration) error
}

var _ pay.Service = (*Client)(nil)

// Error is what Stripe says when it does not do something.
type Error struct {
	Status      int    `json:"-"`
	Type        string `json:"type"`
	Code        string `json:"code"`
	DeclineCode string `json:"decline_code"`
	AdviceCode  string `json:"advice_code"`
	Param       string `json:"param"`
	Message     string `json:"message"`
	// Method is the way to pay that it is about, if there is one.
	Method *method `json:"payment_method"`
}

func (e *Error) Error() string {
	text := "Stripe says " + strconv.Itoa(e.Status)
	for _, s := range []string{e.Type, e.Code, e.Param} {
		if s != "" {
			text += " " + s
		}
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

// Is lets others ask what an error means without knowing Stripe.
func (e *Error) Is(target error) bool {
	switch target {
	case pay.ErrLater:
		return e.later()
	case pay.ErrKey:
		return e.Status == http.StatusUnauthorized
	case pay.ErrRight:
		return e.Status == http.StatusForbidden
	case pay.ErrGone:
		return e.Status == http.StatusNotFound || e.Code == "resource_missing"
	case pay.ErrAmount:
		return e.Code == "amount_too_small" || e.Code == "amount_too_large" || e.Code == "currency_not_supported"
	}
	return false
}

// later says whether the same call can work another time.
func (e *Error) later() bool {
	return e.Status >= http.StatusInternalServerError || e.Status == http.StatusTooManyRequests || e.Status == http.StatusConflict
}

// call makes a call, and once more if there was no answer. Whoever changes something says
// with once what it is about: Stripe then does it one time at most, however often it is
// asked for within a day.
func (c *Client) call(ctx context.Context, method, path string, params url.Values, once string, out any) error {
	pause := 500 * time.Millisecond
	for try := 1; ; try++ {
		err := c.ask(ctx, method, path, params, once, out)
		if err == nil || try == tries || !errors.Is(err, pay.ErrLater) || method != http.MethodGet && once == "" {
			return err
		}
		if err := c.wait(ctx, pause+rand.N(pause)); err != nil { //nolint:gosec // to spread calls, and no secret
			return err
		}
		pause *= 2
	}
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.Pause != nil {
		return c.Pause(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (c *Client) ask(ctx context.Context, method, path string, params url.Values, once string, out any) error {
	base, client := c.URL, c.HTTP
	if base == "" {
		base = API
	}
	if client == nil {
		// Stripe takes its time with a bank that does.
		client = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	var body io.Reader
	address := strings.TrimSuffix(base, "/") + path
	if method == http.MethodGet {
		if len(params) > 0 {
			address += "?" + params.Encode()
		}
	} else {
		body = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Stripe-Version", Version)
	req.Header.Set("User-Agent", "Innkeeper/"+version.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if once != "" {
		req.Header.Set("Idempotency-Key", once)
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%w)", pay.ErrLater, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, largest))
	if err != nil {
		return fmt.Errorf("%w (%w)", pay.ErrLater, err)
	}
	if res.StatusCode != http.StatusOK {
		var said struct {
			Error Error `json:"error"`
		}
		_ = json.Unmarshal(b, &said) // without words, the status says enough
		said.Error.Status = res.StatusCode
		return &said.Error
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%w: its answer to %s %s is no JSON (%w)", pay.ErrLater, method, path, err)
	}
	return nil
}
