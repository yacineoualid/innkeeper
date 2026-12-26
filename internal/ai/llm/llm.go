// SPDX-License-Identifier: AGPL-3.0-only

// Package llm asks language models (ADR-0042, decisions 2 and 3): Claude by Anthropic's own
// interface, and all others by the one that OpenAI began and most understand.
//
// Nothing but package ai uses it, which takes secrets out of what is asked, keeps the
// budget, and writes all of it down.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Kind is whose models they are.
type Kind string

// The kinds.
const (
	Anthropic Kind = "anthropic"
	OpenAI    Kind = "openai"
	Google    Kind = "google"
	Mistral   Kind = "mistral"
	// Compatible is any other address that understands OpenAI's interface, such as
	// Ollama's on one's own machine.
	Compatible Kind = "compatible"
)

// bases are where the providers answer.
var bases = map[Kind]string{
	OpenAI:  "https://api.openai.com/v1",
	Google:  "https://generativelanguage.googleapis.com/v1beta/openai",
	Mistral: "https://api.mistral.ai/v1",
}

// Config is which provider to ask.
type Config struct {
	Kind Kind
	Key  string
	// Base is the address of a Compatible one. Tests set it for the others, too.
	Base string
}

// Provider answers.
type Provider interface {
	// Models lists the models that one can choose, the newest first.
	Models(ctx context.Context) ([]Model, error)
	// Ask has a model answer. text gets the answer as it is written. With an error, the
	// reply still has what was used until then, if any of it is known; it may be nil.
	Ask(ctx context.Context, r Request, text func(string)) (*Reply, error)
}

// Model is one that one can choose.
type Model struct {
	ID, Name string
	Since    time.Time
}

// Tool is something that a model may ask for.
type Tool struct {
	Name, Description string
	// Fields is a JSON schema for each field.
	Fields   map[string]any
	Required []string
}

// Request is what a model is asked.
type Request struct {
	Model  string
	System string
	Tools  []Tool
	// Messages are the conversation so far. What was asked once stays as it was, and new
	// messages come after it: providers remember the beginning, and Claude insists on it.
	Messages  []Message
	MaxTokens int64
	// Answer is a JSON schema that the answer has to fit, where the provider knows how. The
	// caller has to check that itself.
	Answer map[string]any
}

// Message is one of a conversation: a question, what a model replied, or what came of the
// calls in the reply before it.
type Message struct {
	Question string
	Reply    *Reply
	Results  []Result
}

// Call is what a model wants to be done.
type Call struct {
	ID, Name string
	// Input is a JSON object, and may be anything if the model made a mistake.
	Input json.RawMessage
	// extra is what the provider wants back with it.
	extra json.RawMessage
}

// Result is what came of a call.
type Result struct {
	ID, Text string
	Failed   bool
}

// Stop is why a model stopped.
type Stop int

// The reasons.
const (
	// Broken is an answer that nobody should use.
	Broken Stop = iota
	Done
	// Calls says that the model waits for what its calls bring.
	Calls
	// CutOff says that the answer has an end that is not its own.
	CutOff
	// Refused says that the provider lets no model answer that.
	Refused
)

// Usage is what a reply took, in tokens.
type Usage struct {
	// In are those that were read, but for those that the provider remembered (CacheRead)
	// or was to remember (CacheWrite).
	In, CacheRead, CacheWrite int64
	Out                       int64
}

func (u Usage) add(o Usage) Usage {
	return Usage{In: u.In + o.In, CacheRead: u.CacheRead + o.CacheRead, CacheWrite: u.CacheWrite + o.CacheWrite, Out: u.Out + o.Out}
}

// Reply is what a model answered.
type Reply struct {
	Text  string
	Calls []Call
	Stop  Stop
	Usage Usage
	// raw is the reply as the provider wants it back.
	raw any
}

// Reason is why there is no reply.
type Reason int

// The reasons.
const (
	Other Reason = iota
	BadKey
	NoMoney
	NoModel
	TooOften
	Busy
	TooLong
	Unreachable
	NotAllowed
)

var reasons = map[Reason]string{
	Other:       "the provider could not answer",
	BadKey:      "the provider does not accept the key",
	NoMoney:     "the provider wants to be paid first, or a limit that is set there is reached",
	NoModel:     "the provider does not have this model, or not for this key",
	TooOften:    "the provider was asked too often; try again in a minute",
	Busy:        "the provider has too much to do; try again in a minute",
	TooLong:     "the conversation is too long for this model; begin a new one",
	Unreachable: "the provider could not be reached",
	NotAllowed:  "the provider refused the request",
}

// Error is why there is no reply.
type Error struct {
	Reason Reason
	// Detail is what the provider said.
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return reasons[e.Reason]
	}
	return reasons[e.Reason] + ": " + e.Detail
}

// failed makes an Error of what a provider answered.
func failed(status int, kind, detail string) *Error {
	e := &Error{Detail: short(detail)}
	switch {
	case status == http.StatusUnauthorized, status == http.StatusBadRequest && strings.Contains(strings.ToLower(detail), "valid api key"): // Google
		e.Reason = BadKey
	case status == http.StatusPaymentRequired, kind == "insufficient_quota", kind == "billing_error":
		e.Reason = NoMoney
	case status == http.StatusNotFound, kind == "model_not_found":
		e.Reason = NoModel
	case status == http.StatusTooManyRequests:
		e.Reason = TooOften
	case status == http.StatusRequestEntityTooLarge, kind == "context_length_exceeded", kind == "request_too_large":
		e.Reason = TooLong
	case status == http.StatusBadRequest, status == http.StatusForbidden, status == http.StatusUnprocessableEntity:
		e.Reason = NotAllowed
	case status >= 500:
		e.Reason = Busy
	}
	return e
}

// unreachable makes an Error of what went wrong on the way.
func unreachable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err // without the address, which may have more in it than one wants to see
	}
	return &Error{Reason: Unreachable, Detail: short(err.Error())}
}

func short(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

// New returns a provider.
func New(c Config) (Provider, error) {
	plain := false
	if c.Kind == Compatible || c.Base != "" {
		u, err := CheckBase(c.Base)
		if err != nil {
			return nil, err
		}
		plain = u.Scheme == "http"
	}
	if c.Kind == Anthropic {
		return newClaude(c, client(plain)), nil
	}
	if c.Base == "" {
		c.Base = bases[c.Kind]
	}
	if c.Base == "" {
		return nil, fmt.Errorf("unknown provider %q", c.Kind)
	}
	return &chat{base: strings.TrimRight(c.Base, "/"), key: c.Key, kind: c.Kind, http: client(plain)}, nil
}

// CheckBase checks the address of a provider.
func CheckBase(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the address must look like https://ai.example.com/v1")
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if a, err := netip.ParseAddr(u.Hostname()); err == nil && !private(a) {
			return nil, errNotPrivate
		}
		return u, nil
	}
	return nil, errors.New("the address must begin with https://, or http:// for a machine of your own")
}

var errNotPrivate = errors.New("without HTTPS, only a machine with a private address can be asked: anybody on the way could read it")

func private(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
}

// client returns what asks. Without HTTPS, it only goes to private addresses, whatever a
// name leads to.
func client(plain bool) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: 20 * time.Second}
	t.ResponseHeaderTimeout = 3 * time.Minute // a model of one's own may have to be loaded
	if plain {
		t.Proxy = nil
		d.Control = func(_, address string, _ syscall.RawConn) error {
			if ap, err := netip.ParseAddrPort(address); err != nil || !private(ap.Addr()) {
				return errNotPrivate
			}
			return nil
		}
	}
	t.DialContext = d.DialContext
	// The key is for this address, and for no other.
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
