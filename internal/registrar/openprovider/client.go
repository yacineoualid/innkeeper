// SPDX-License-Identifier: AGPL-3.0-only

// Package openprovider is the registrar Openprovider (ADR-0053). It knows the few calls that
// Innkeeper needs, as their reference has them: https://developer.openprovider.com/.
package openprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// Live is where Openprovider answers, and Sandbox where it does for trying out.
	Live    = "https://api.openprovider.eu"
	Sandbox = "https://api.sandbox.openprovider.nl"

	// tokenLasts is for how long a token is used. It is good for 48 hours.
	tokenLasts = 40 * time.Hour
	// tries is how often something is looked up at most, if there is no answer.
	tries = 3
	// largest is more than any answer has.
	largest = 16 << 20
)

// Client is a reseller's account. It keeps the token with which it is signed in, so there is
// one for each account.
type Client struct {
	Username, Password string
	// Trial says that it is an account for trying out.
	Trial bool
	// URL is for tests; empty is Live or Sandbox.
	URL string
	// HTTP asks; nil means one with a limit of its own.
	HTTP *http.Client
	// Pause waits before another try; nil means as long as it says.
	Pause func(ctx context.Context, d time.Duration) error
	// Now is the time; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	token   string
	tokenAt time.Time
}

var _ registrar.Registrar = (*Client)(nil)

// Error is what Openprovider says when it does not do something.
type Error struct {
	Code int
	Text string
}

func (e *Error) Error() string { return fmt.Sprintf("Openprovider says %d: %s", e.Code, e.Text) }

// Unwrap lets others ask what an error means without knowing Openprovider.
func (e *Error) Unwrap() error {
	switch e.Code {
	case codeSignIn, 197, 10002, 10004, 10006, 10007, 10008, 10009:
		return registrar.ErrKey
	case 10005:
		return registrar.ErrAddress
	case 310, 920:
		return registrar.ErrMoney
	case 311, 350, 362:
		return registrar.ErrTaken
	case 320, 363, 365:
		return registrar.ErrGone
	case 317, 318, 352, 358:
		return registrar.ErrCode
	case 328, 369, 1540, 19004:
		return registrar.ErrStays
	case 325, 342:
		return registrar.ErrRenewed
	case 324, 19307:
		return registrar.ErrEarly
	case 319, 321, 322, 329, 376, 891, 25003:
		return registrar.ErrCannot
	case 379, 19000, 19008:
		return registrar.ErrPremium
	case 10, 11, 15, 17, 50, 199, 340, 341, 4004, 4005, 4007:
		return registrar.ErrLater
	}
	low := strings.ToLower(e.Text)
	if strings.Contains(low, "maintenance") || strings.Contains(low, "temporarily") || strings.Contains(low, "try again later") {
		return registrar.ErrLater
	}
	return registrar.ErrRefused
}

// codeSignIn says that the name, the password or the token is not good.
const codeSignIn = 196

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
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

// signIn returns the token, and gets one if there is none that is still good. Old is one that
// was refused just now.
func (c *Client) signIn(ctx context.Context, old string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != old && c.now().Before(c.tokenAt.Add(tokenLasts)) {
		return c.token, nil
	}
	c.token = ""
	var out struct {
		Token string `json:"token"`
	}
	in := map[string]string{"username": c.Username, "password": c.Password, "ip": "0.0.0.0"}
	at := c.now()
	if err := c.ask(ctx, "", http.MethodPost, "/auth/login", nil, in, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", fmt.Errorf("%w: it gives no token", registrar.ErrLater)
	}
	c.token, c.tokenAt = out.Token, at
	return c.token, nil
}

// look looks something up, and once more if there was no answer.
func (c *Client) look(ctx context.Context, path string, query url.Values, out any) error {
	pause := time.Second
	for try := 1; ; try++ {
		err := c.do(ctx, http.MethodGet, path, query, nil, out)
		if err == nil || try == tries || !errors.Is(err, registrar.ErrLater) {
			return err
		}
		if said := new(Error); errors.As(err, &said) && (said.Code == 50 || said.Code == 4007) {
			return err // it was asked too often: asking again makes it worse
		}
		if err := c.wait(ctx, pause); err != nil {
			return err
		}
		pause *= 2
	}
}

// do makes a call once. If the token is not good any more, nothing has happened, and it gets
// another one.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	token, err := c.signIn(ctx, "")
	if err != nil {
		return err
	}
	err = c.ask(ctx, token, method, path, query, in, out)
	if said := new(Error); errors.As(err, &said) && said.Code == codeSignIn {
		if token, err = c.signIn(ctx, token); err != nil {
			return err
		}
		return c.ask(ctx, token, method, path, query, in, out)
	}
	return err
}

func (c *Client) ask(ctx context.Context, token, method, path string, query url.Values, in, out any) error {
	address, client := c.URL, c.HTTP
	switch {
	case address != "":
	case c.Trial:
		address = Sandbox
	default:
		address = Live
	}
	address += "/v1" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	if client == nil {
		// Some registries take their time, and Openprovider waits for them.
		client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Innkeeper/"+version.Version)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%w)", registrar.ErrLater, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, largest))
	if err != nil {
		return fmt.Errorf("%w (%w)", registrar.ErrLater, err)
	}
	// The reference does not say with which status an error comes. Its code is in the answer.
	var said struct {
		Code *int            `json:"code"`
		Desc string          `json:"desc"`
		Data json.RawMessage `json:"data"`
		Down bool            `json:"maintenance"`
	}
	if err := json.Unmarshal(b, &said); err != nil || said.Code == nil {
		return fmt.Errorf("%w (Openprovider answers with status %d, and without a code)", registrar.ErrLater, res.StatusCode)
	}
	if *said.Code != 0 {
		if said.Down {
			return fmt.Errorf("%w (%w)", registrar.ErrLater, &Error{Code: *said.Code, Text: words(said.Desc)})
		}
		return &Error{Code: *said.Code, Text: words(said.Desc)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(said.Data, out); err != nil {
		return fmt.Errorf("%w: its answer to %s %s is not as its reference says (%w)", registrar.ErrLater, method, path, err)
	}
	return nil
}

func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func number(n int) string { return strconv.Itoa(n) }
