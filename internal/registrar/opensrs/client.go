// SPDX-License-Identifier: AGPL-3.0-only

// Package opensrs is the registrar OpenSRS (ADR-0053). It knows the few commands that
// Innkeeper needs, as their reference has them: https://domains.opensrs.guide/docs/overview.
package opensrs

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // OpenSRS wants it: see sign
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// Live is where OpenSRS answers, and Horizon where it does for trying out.
	Live    = "https://rr-n1-tor.opensrs.net:55443"
	Horizon = "https://horizon.opensrs.net:55443"

	// tries is how often something is looked up at most, if there is no answer.
	tries = 3
	// largest is more than any answer has.
	largest = 8 << 20
)

// Client is a reseller's account.
type Client struct {
	// Username is the reseller's, and Key the secret one for the interface.
	Username, Key string
	// Trial says that it is an account for trying out.
	Trial bool
	// URL is for tests; empty is Live or Horizon.
	URL string
	// HTTP asks; nil means one with a limit of its own.
	HTTP *http.Client
	// Pause waits before another try; nil means as long as it says.
	Pause func(ctx context.Context, d time.Duration) error
}

var _ registrar.Registrar = (*Client)(nil)

// Error is what OpenSRS says when it does not do something.
type Error struct {
	Code, Text string
	// means is what it is about, for errors.Is.
	means error
}

func (e *Error) Error() string { return "OpenSRS says " + e.Code + ": " + e.Text }

// Unwrap lets others ask what an error means without knowing OpenSRS.
func (e *Error) Unwrap() error { return e.means }

// meaning reads an answer's code, and its words where one code has many reasons.
func meaning(code, text string) error {
	low := strings.ToLower(text)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch code {
	case "410", "401":
		return registrar.ErrKey
	case "440":
		return registrar.ErrMoney
	case "487", "552":
		return registrar.ErrStays
	case "541", "555":
		return registrar.ErrRenewed
	case "300", "310", "350", "404", "436", "437", "486", "702", "703", "704", "705", "720", "":
		return registrar.ErrLater
	case "701":
		return registrar.ErrCannot
	}
	switch {
	case has("invalid ip"):
		return registrar.ErrAddress
	case has("already renewed", "already been successfully renewed"):
		return registrar.ErrRenewed
	case has("domain taken", "domain already registered"):
		return registrar.ErrTaken
	case has("not owned by", "not owner", "domain not found", "does not belong"):
		return registrar.ErrGone
	case has("not supported", "not enabled", "not allowed for"):
		return registrar.ErrCannot
	case has("auth code", "authcode", "auth info", "auth_info", "authorization code"):
		return registrar.ErrCode
	case has("internal server error", "please retry", "timed out"):
		return registrar.ErrLater
	}
	return registrar.ErrRefused
}

// sign makes the signature of what is sent: MD5 of it with the key, and again with the key.
func sign(body []byte, key string) string {
	sum := func(b []byte) string {
		x := md5.Sum(append(bytes.Clone(b), key...)) //nolint:gosec // it is their protocol. The connection is what keeps it safe
		return hex.EncodeToString(x[:])
	}
	return sum([]byte(sum(body)))
}

// look looks something up, and once more if there was no answer.
func (c *Client) look(ctx context.Context, action, object, domain string, attributes assoc) (assoc, error) {
	pause := time.Second
	for try := 1; ; try++ {
		out, err := c.do(ctx, action, object, domain, attributes)
		if err == nil || try == tries || !errors.Is(err, registrar.ErrLater) {
			return out, err
		}
		if err := c.wait(ctx, pause); err != nil {
			return nil, err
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

// do sends a command once, and returns the whole answer: its attributes are in it.
func (c *Client) do(ctx context.Context, action, object, domain string, attributes assoc) (assoc, error) {
	command := assoc{"protocol": "XCP", "action": action, "object": object, "attributes": attributes}
	if domain != "" {
		// Their examples have it here for some commands, and in the attributes for others.
		command["domain"] = domain
		attributes["domain"] = domain
	}
	body := encode(command)
	address, client := c.URL, c.HTTP
	switch {
	case address != "":
	case c.Trial:
		address = Horizon
	default:
		address = Live
	}
	if client == nil {
		// Some registries take their time, and OpenSRS waits for them.
		client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml")
	req.Header.Set("User-Agent", "Innkeeper/"+version.Version)
	req.Header.Set("X-Username", c.Username)
	req.Header.Set("X-Signature", sign(body, c.Key))
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w (%w)", registrar.ErrLater, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w (OpenSRS answers with status %d)", registrar.ErrLater, res.StatusCode)
	}
	out, err := decode(io.LimitReader(res.Body, largest))
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", registrar.ErrLater, err)
	}
	if out.yes("is_success") {
		return out, nil
	}
	said := &Error{Code: out.text("response_code"), Text: strings.Join(strings.Fields(out.text("response_text")), " ")}
	// Why an order failed is in its attributes, sometimes.
	if more := out.in("attributes").text("error"); more != "" && more != said.Text {
		said.Text += ": " + strings.Join(strings.Fields(more), " ")
	}
	said.means = meaning(said.Code, said.Text)
	return out, said
}
