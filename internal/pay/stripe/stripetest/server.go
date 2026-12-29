// SPDX-License-Identifier: AGPL-3.0-only

// Package stripetest is a Stripe of our own, for tests (ADR-0049). It answers as the real one
// does, and refuses what the real one refuses: a setting that it does not know, a call
// without the version, a key that lacks a right. It can also be told to go wrong, such as to
// move the money and give no answer. It listens where a test says, and never on its own.
package stripetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The keys of the made-up account. The real ones move money there, and the trial ones do not.
const (
	RealKey     = "rk_live_madeupmadeupmadeup1"
	RealPublic  = "pk_live_madeupmadeupmadeup1"
	TrialKey    = "rk_test_madeupmadeupmadeup1"
	TrialPublic = "pk_test_madeupmadeupmadeup1"
	// OtherPublic is of another account.
	OtherPublic = "pk_live_otherotherotherother"
	// Account is the ID of the account.
	Account = "acct_1MadeUpHost0001"

	version = "2026-12-16.endive"
)

// Those of a second made-up account, for an installation with two firms.
const (
	SecondKey     = "rk_live_madeupmadeupmadeup2"
	SecondPublic  = "pk_live_madeupmadeupmadeup2"
	SecondAccount = "acct_1MadeUpHost0002"
)

// Fault is something that goes wrong with a call.
type Fault struct {
	// Call is such as "POST /v1/payment_intents", with * for any part of the path.
	Call string
	// After says that what was asked for happens first, and that only the answer is lost.
	After bool
	// Status is what comes in place of the answer; 0 cuts the line.
	Status int
	// Code goes with the status, such as "lock_timeout".
	Code string
}

// Server is the made-up Stripe. Its zero value is not ready: use New.
type Server struct {
	mu  sync.Mutex
	now func() time.Time
	mux *http.ServeMux

	// account is the ID of the one whose keys these are, and public the one that is for browsers.
	account, public string
	keys            []string

	n       int
	lacks   []string
	revoked bool
	faults  []Fault
	once    map[string]*answer
	calls   []string
	state
}

// answer is one that was given for an idempotency key.
type answer struct {
	params string
	status int
	body   []byte
	at     time.Time
}

// New returns one that has the time from now; nil is that of the computer.
func New(now func() time.Time) *Server {
	if now == nil {
		now = time.Now
	}
	s := &Server{now: now, mux: http.NewServeMux(), once: map[string]*answer{}, account: Account, public: RealPublic, keys: []string{RealKey, TrialKey, RealPublic, TrialPublic, OtherPublic}}
	s.routes()
	return s
}

// NewSecond returns one with the second account. It has the same IDs for what is made there as the first.
func NewSecond(now func() time.Time) *Server {
	s := New(now)
	s.account, s.public, s.keys = SecondAccount, SecondPublic, []string{SecondKey, SecondPublic}
	return s
}

// Both passes each call on to the one whose key it has.
func Both(first, second *Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); slices.Contains(second.keys, key) {
			second.ServeHTTP(w, r)
			return
		}
		first.ServeHTTP(w, r)
	})
}

// Lack has the keys lack rights from now on, such as "payment_intent_write".
func (s *Server) Lack(rights ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lacks = rights
}

// Revoke has the account take none of its keys any more, or take them again.
func (s *Server) Revoke(gone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoked = gone
}

// Fail has the next call that fits go wrong, once for each fault.
func (s *Server) Fail(faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults = append(s.faults, faults...)
}

// Calls returns what was asked since the last time, such as "GET /v1/account".
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.calls
	s.calls = nil
	return out
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// request is a call that the server knows, with its key and its settings.
type request struct {
	*http.Request
	// real says that it is about real money, and public that a browser asks.
	real, public bool
	params       url.Values
	read         map[string]bool
}

// problem is an answer that is an error.
type problem struct {
	status int
	// fields are those of the error object.
	fields map[string]any
}

func (p *problem) Error() string { return fmt.Sprint(p.status, p.fields) }

func refuse(status int, kind, code, message string, more ...string) *problem {
	f := map[string]any{"type": kind, "message": message}
	if code != "" {
		f["code"] = code
	}
	for i := 0; i+1 < len(more); i += 2 {
		f[more[i]] = more[i+1]
	}
	return &problem{status, f}
}

func invalid(code, param, message string) *problem {
	return refuse(http.StatusBadRequest, "invalid_request_error", code, message, "param", param)
}

func missing(kind, id string) *problem {
	return refuse(http.StatusNotFound, "invalid_request_error", "resource_missing", "No such "+kind+": '"+id+"'", "param", "id")
}

// str reads a setting; whatever is not read by the end is one that the call does not know.
func (r *request) str(name string) string {
	r.read[name] = true
	return r.params.Get(name)
}

func (r *request) list(name string) []string {
	r.read[name] = true
	return r.params[name]
}

func (r *request) number(name string) (int64, error) {
	text := r.str(name)
	if text == "" {
		return 0, invalid("parameter_missing", name, "Missing required param: "+name+".")
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, invalid("parameter_invalid_integer", name, "Invalid integer: "+text)
	}
	return n, nil
}

func (r *request) flag(name string) bool { return r.str(name) == "true" }

// metadata reads all settings such as metadata[bill].
func (r *request) metadata() map[string]string {
	out := map[string]string{}
	for k, v := range r.params {
		if name, ok := strings.CutPrefix(k, "metadata["); ok {
			r.read[k] = true
			if v[0] != "" {
				out[strings.TrimSuffix(name, "]")] = v[0]
			}
		}
	}
	return out
}

// unknown is about a setting that nobody read.
func (r *request) unknown() error {
	for k := range r.params {
		if !r.read[k] {
			return invalid("parameter_unknown", k, "Received unknown parameter: "+k)
		}
	}
	return nil
}

// handle adds a call. right is what a key needs for it, and empty for a call that every key
// may make. Those that browsers make say so with public.
func (s *Server) handle(call, right string, public bool, do func(r *request) (any, error)) {
	s.mux.HandleFunc(call, func(w http.ResponseWriter, hr *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		name := hr.Method + " " + hr.URL.Path
		s.calls = append(s.calls, name)
		fault, found := s.fault(name)
		if found && !fault.After {
			s.wrong(w, fault)
			return
		}
		status, body := s.answer(hr, right, public, do)
		if found {
			s.wrong(w, fault)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body) //nolint:gosec // JSON, and for tests
	})
}

func (s *Server) fault(call string) (Fault, bool) {
	for i, f := range s.faults {
		if fits(f.Call, call) {
			s.faults = slices.Delete(s.faults, i, i+1)
			return f, true
		}
	}
	return Fault{}, false
}

func fits(pattern, call string) bool {
	p, c := strings.Split(pattern, "/"), strings.Split(call, "/")
	if len(p) != len(c) {
		return false
	}
	for i := range p {
		if p[i] != "*" && p[i] != c[i] {
			return false
		}
	}
	return true
}

func (s *Server) wrong(w http.ResponseWriter, f Fault) {
	if f.Status == 0 {
		panic(http.ErrAbortHandler) // the line is cut
	}
	kind := "api_error"
	if f.Status < http.StatusInternalServerError {
		kind = "invalid_request_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.Status)
	_, _ = w.Write(encode(map[string]any{"error": refuse(f.Status, kind, f.Code, "Something went wrong on our end.").fields}))
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // all of it is made here
	}
	return b
}

func (s *Server) answer(hr *http.Request, right string, public bool, do func(r *request) (any, error)) (int, []byte) {
	r, err := s.parse(hr, right, public)
	key := hr.Header.Get("Idempotency-Key")
	if err == nil && key != "" && hr.Method == http.MethodPost {
		if was, ok := s.once[key]; ok && s.now().Sub(was.at) < 24*time.Hour {
			if was.params != hr.URL.Path+"?"+r.params.Encode() {
				return reply(refuse(http.StatusBadRequest, "idempotency_error", "", "Keys for idempotent requests can only be used with the same parameters they were first used with."))
			}
			return was.status, was.body
		}
	}
	var out any
	if err == nil {
		if out, err = do(r); err == nil {
			err = r.unknown()
		}
	}
	status, body := reply(err)
	if err == nil {
		status, body = http.StatusOK, encode(out)
	}
	// What was refused because of its settings was not carried out, and is not kept.
	if key != "" && hr.Method == http.MethodPost && r != nil && (status == http.StatusOK || status == http.StatusPaymentRequired || status >= 500) {
		s.once[key] = &answer{hr.URL.Path + "?" + r.params.Encode(), status, body, s.now()}
	}
	return status, body
}

func reply(err error) (int, []byte) {
	if err == nil {
		return http.StatusOK, nil
	}
	p, ok := err.(*problem) //nolint:errorlint // nobody wraps them here
	if !ok {
		p = refuse(http.StatusInternalServerError, "api_error", "", err.Error())
	}
	return p.status, encode(map[string]any{"error": p.fields})
}

func (s *Server) parse(hr *http.Request, right string, public bool) (*request, error) {
	key, ok := strings.CutPrefix(hr.Header.Get("Authorization"), "Bearer ")
	r := &request{Request: hr, read: map[string]bool{}}
	switch {
	case !ok:
		return nil, refuse(http.StatusUnauthorized, "invalid_request_error", "", "You did not provide an API key.")
	case s.revoked || !slices.Contains(s.keys, key):
		return nil, refuse(http.StatusUnauthorized, "invalid_request_error", "api_key_expired", "Invalid API Key provided: "+key[:min(8, len(key))]+"****")
	case hr.Header.Get("Stripe-Version") != version:
		return nil, invalid("", "", "This made-up Stripe wants the version "+version+", and not "+strconv.Quote(hr.Header.Get("Stripe-Version")))
	}
	r.public = strings.HasPrefix(key, "pk_")
	r.real = strings.Contains(key, "_live_")
	if r.public && !public {
		return nil, refuse(http.StatusForbidden, "invalid_request_error", "secret_key_required", "This API call cannot be made with a publishable API key.")
	}
	if !r.public && slices.Contains(s.lacks, right) {
		return nil, refuse(http.StatusForbidden, "invalid_request_error", "more_permissions_required", "The provided key does not have the required permissions for this endpoint on account '"+s.account+"'. Having the '"+right+"' permission would allow this request to continue.")
	}
	if err := hr.ParseForm(); err != nil {
		return nil, invalid("", "", err.Error())
	}
	r.params = hr.Form
	return r, nil
}

// id makes a name such as "pi_3MadeUp0007".
func (s *Server) id(prefix string) string {
	s.n++
	return fmt.Sprintf("%s_3MadeUp%04d", prefix, s.n)
}
