// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// got is a call that a receiver had.
type got struct {
	header http.Header
	body   string
}

// receiver is a program of others that hears of what happens.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []got
	answer func(w http.ResponseWriter, r *http.Request)
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{}
	r.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.calls = append(r.calls, got{req.Header.Clone(), string(b)})
		answer := r.answer
		r.mu.Unlock()
		if answer != nil {
			answer(w, req)
		}
	}))
	t.Cleanup(r.Close)
	r.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	return r
}

// answers sets what it answers from now on; nil for that all is well.
func (r *receiver) answers(f http.HandlerFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = f
}

func (r *receiver) status(code int) {
	r.answers(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
}

// took returns what it had since the last time.
func (r *receiver) took() []got {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

type harness struct {
	*testing.T
	st    *store.Store
	s     *Service
	now   time.Time
	ctx   context.Context
	olive uuid.UUID
	told  []string
	trust *x509.CertPool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{T: t, st: storetest.New(t), now: time.Now().UTC().Truncate(time.Second), trust: x509.NewCertPool()}
	keyring, _, err := secrets.LoadOrCreate(t.TempDir() + "/key")
	if err != nil {
		t.Fatal(err)
	}
	h.s = New(h.st, Config{
		Now: func() time.Time { return h.now }, PublicURL: "https://panel.example.com/", Keyring: keyring, Patience: 2 * time.Second,
		// The receivers of these tests are on this machine, where nothing else is reached.
		Reach: func(to netip.AddrPort, _ bool) error {
			if to.Addr().IsLoopback() {
				return nil
			}
			return errNever
		},
		Trust: &tls.Config{RootCAs: h.trust, MinVersion: tls.VersionTLS12},
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
			if customer != nil {
				t.Error("a customer is told")
			}
			h.told = append(h.told, subject+"\n"+text)
			return true, nil
		},
	}, slog.New(slog.NewTextHandler(t.Output(), nil)))
	h.olive = h.one(`INSERT INTO users (name, email, webauthn_handle) VALUES ('Olive', 'olive@example.com', '\\x01') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.olive, Name: "Olive", Role: auth.RoleOwner})
	return h
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(&id); err != nil {
		h.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) customer(name string) uuid.UUID {
	h.Helper()
	return h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
}

func (h *harness) ok(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

func (h *harness) refuses(what string, err error, code connect.Code, says string) {
	h.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), says) {
		h.Errorf("%s: %v", what, err)
	}
}

// makes adds a webhook that leads to a receiver.
func (h *harness) makes(name string, to *receiver, types ...string) (id, secret string) {
	h.Helper()
	h.trust.AddCert(to.Certificate())
	res, err := h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: name, Url: to.URL + "/in?token=abc", Types: types})
	h.ok(err)
	return res.GetHook().GetId(), res.GetSecret()
}

// looks has everything sent that is due.
func (h *harness) looks() {
	h.Helper()
	var all sync.WaitGroup
	h.ok(h.s.Look(h.Context(), &all))
	all.Wait()
}

// after lets time go by, and looks.
func (h *harness) after(d time.Duration) {
	h.Helper()
	h.now = h.now.Add(d)
	h.looks()
}

func (h *harness) hook(id string) *programv1.Hook {
	h.Helper()
	l, err := h.s.ListHooks(h.ctx, &programv1.ListHooksRequest{})
	h.ok(err)
	i := slices.IndexFunc(l.GetHooks(), func(k *programv1.Hook) bool { return k.GetId() == id })
	if i < 0 {
		h.Fatal("the webhook is not there")
	}
	return l.GetHooks()[i]
}

func (h *harness) sent(id string) []*programv1.Delivery {
	h.Helper()
	l, err := h.s.ListDeliveries(h.ctx, &programv1.ListDeliveriesRequest{HookId: id})
	h.ok(err)
	return l.GetDeliveries()
}

func (h *harness) events(after string) []*programv1.Event {
	h.Helper()
	l, err := h.s.ReadEvents(h.ctx, &programv1.ReadEventsRequest{After: after})
	h.ok(err)
	return l.GetEvents()
}

// verified checks a call as a receiver does that goes by Standard Webhooks, with nothing of ours.
func verified(c got, secret string, now time.Time) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) != 32 {
		return fmt.Errorf("the secret is %q", secret)
	}
	at, err := strconv.ParseInt(c.header.Get("webhook-timestamp"), 10, 64)
	if err != nil || at != now.Unix() {
		return fmt.Errorf("the time is %q", c.header.Get("webhook-timestamp"))
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(c.header.Get("webhook-id") + "." + c.header.Get("webhook-timestamp") + "." + c.body))
	for _, s := range strings.Split(c.header.Get("webhook-signature"), " ") {
		v, sum, _ := strings.Cut(s, ",")
		b, err := base64.StdEncoding.DecodeString(sum)
		if v == "v1" && err == nil && hmac.Equal(b, m.Sum(nil)) {
			return nil
		}
	}
	return fmt.Errorf("not signed with it: %q", c.header.Get("webhook-signature"))
}

// TestEvents asks for what happened, as a program does.
func TestEvents(t *testing.T) {
	h := newHarness(t)
	tulips := h.customer("Tulips")
	if n := len(h.events("")); n != 0 {
		t.Errorf("%d events that have no place yet", n)
	}
	h.looks()
	first := h.events("")
	if len(first) != 1 || first[0].GetType() != "customer.created" || first[0].GetData().GetId() != tulips.String() || first[0].GetData().GetCustomerId() != tulips.String() || first[0].GetData().GetProjectId() != "" || time.Since(first[0].GetTimestamp().AsTime()) > time.Minute {
		t.Fatalf("the first: %v", first)
	}
	// One change begins first and is done last. Whoever has asked in between does not miss it.
	tx, err := h.st.Pool().Begin(t.Context())
	h.ok(err)
	defer func() { _ = tx.Rollback(t.Context()) }()
	_, err = tx.Exec(t.Context(), `INSERT INTO organizations (name, kind) VALUES ('Slow', 'customer')`)
	h.ok(err)
	h.customer("Fast")
	h.looks()
	second := h.events(first[0].GetId())
	if len(second) != 1 {
		t.Fatalf("before it is done: %v", second)
	}
	h.ok(tx.Commit(t.Context()))
	h.looks()
	if third := h.events(second[0].GetId()); len(third) != 1 || third[0].GetType() != "customer.created" {
		t.Errorf("the slow one is missed: %v", third)
	}
	// What did not happen is not there.
	_ = h.st.TxPgx(t.Context(), func(tx pgx.Tx, _ *db.Queries) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO organizations (name, kind) VALUES ('Nobody', 'customer')`)
		h.ok(err)
		return errNever
	})
	h.looks()
	all := h.events("")
	if len(all) != 3 {
		t.Errorf("all: %v", all)
	}
	page, err := h.s.ReadEvents(h.ctx, &programv1.ReadEventsRequest{Most: 2})
	if err != nil || len(page.GetEvents()) != 2 || !page.GetMore() || !proto.Equal(page.GetEvents()[1], all[1]) {
		t.Errorf("two of three: %v, %v", page, err)
	}
	page, err = h.s.ReadEvents(h.ctx, &programv1.ReadEventsRequest{Most: 3})
	if err != nil || page.GetMore() {
		t.Errorf("three of three: %v, %v", page, err)
	}
	for _, id := range []string{"x", uuid.NewString()} {
		_, err = h.s.ReadEvents(h.ctx, &programv1.ReadEventsRequest{After: id})
		h.refuses("after one that is not there", err, connect.CodeNotFound, "you may have missed some")
	}

	// They are there for 30 days, and the last one for longer: whoever knows it knows them all.
	h.now = h.now.Add(31 * 24 * time.Hour)
	h.ok(h.s.forget(t.Context()))
	left := h.events("")
	if len(left) != 1 || left[0].GetId() != all[2].GetId() || len(h.events(all[2].GetId())) != 0 {
		t.Errorf("after a month: %v", left)
	}
	h.customer("Later")
	h.looks()
	if n := h.events(all[2].GetId()); len(n) != 1 {
		t.Errorf("what came then: %v", n)
	}
}

// TestSends sends what happened, and looks at it with the eyes of whoever gets it.
func TestSends(t *testing.T) {
	h := newHarness(t)
	all, few := newReceiver(t), newReceiver(t)
	h.customer("Before")
	id, secret := h.makes("Books", all)
	some, _ := h.makes("Bills", few, "bill.issued", "customer.removed", "customer.removed")
	if k := h.hook(some); !slices.Equal(k.GetTypes(), []string{"bill.issued", "customer.removed"}) || k.GetMadeBy() != "Olive" || k.GetWorkedAt() != nil || k.GetStop() != 0 {
		t.Errorf("made: %v", k)
	}
	tulips := h.customer("Tulips")
	h.one(`UPDATE organizations SET name = 'Tulip' WHERE id = $1 RETURNING id`, tulips)
	h.one(`DELETE FROM organizations WHERE id = $1 RETURNING id`, tulips)
	h.looks()
	// What happened before there was a webhook goes to it as well if nobody had looked yet, and that is
	// a second.
	calls, events := all.took(), h.events("")
	if len(calls) != 4 || len(events) != 4 {
		t.Fatalf("%d calls for %d events", len(calls), len(events))
	}
	for i, c := range calls {
		if err := verified(c, secret, h.now); err != nil {
			t.Error(err)
		}
		var e programv1.Event
		h.ok(protojson.Unmarshal([]byte(c.body), &e))
		if !proto.Equal(&e, events[i]) || c.header.Get("webhook-id") != e.GetId() || c.header.Get("Content-Type") != "application/json" || !strings.HasPrefix(c.header.Get("User-Agent"), "Innkeeper/") {
			t.Errorf("it got %s with %v, and the list has %v", c.body, c.header, events[i])
		}
		if strings.Contains(c.body, "Tulip") {
			t.Errorf("a name is in it: %s", c.body)
		}
	}
	if c := few.took(); len(c) != 1 || !strings.Contains(c[0].body, `"type":"customer.removed"`) {
		t.Errorf("it wanted to hear of few: %v", c)
	}
	h.after(time.Hour)
	if n := len(all.took()) + len(few.took()); n != 0 {
		t.Errorf("%d came again", n)
	}
	if d := h.sent(id); len(d) != 4 || d[0].GetState() != programv1.DeliveryState_DELIVERY_STATE_DONE || d[0].GetBody() != calls[3].body || d[0].GetStatus() != 200 || d[0].GetTries() != 1 || d[0].GetEvent().GetType() != "customer.removed" {
		t.Errorf("the page has %v", d)
	}
	if k := h.hook(id); k.GetWorkedAt() == nil || k.GetWaiting() != 0 || k.GetFailed() != 0 {
		t.Errorf("all is well: %v", k)
	}

	// Another secret: for a day, a receiver can go by either.
	res, err := h.s.NewHookSecret(h.ctx, &programv1.NewHookSecretRequest{Id: id})
	h.ok(err)
	for _, late := range []bool{false, true} {
		if late {
			h.now = h.now.Add(25 * time.Hour)
		}
		h.customer(fmt.Sprint("One more, late: ", late))
		h.looks()
		c := all.took()
		if len(c) != 1 || verified(c[0], res.GetSecret(), h.now) != nil || (verified(c[0], secret, h.now) == nil) == late || (h.hook(id).GetOldSecretUntil() == nil) != late {
			t.Errorf("a day later (%t): %v", late, c)
		}
	}
	var inPlain int
	h.ok(h.st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM hooks WHERE position(decode($1, 'base64') in secret) > 0`, strings.TrimPrefix(res.GetSecret(), "whsec_")).Scan(&inPlain))
	if inPlain != 0 {
		t.Error("the secret can be read in the database")
	}
}

// TestTriesAgain has a receiver fail, for longer and longer.
func TestTriesAgain(t *testing.T) {
	h := newHarness(t)
	r, other := newReceiver(t), newReceiver(t)
	id, _ := h.makes("Books", r)
	h.makes("Other", other)
	r.answers(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("out of \x00\xffcoffee\n" + strings.Repeat("ü", 4000)))
	})
	h.customer("Tulips")
	h.looks()
	if len(r.took()) != 1 || len(other.took()) != 1 {
		t.Fatal("the first try")
	}
	d := h.sent(id)[0]
	if d.GetState() != programv1.DeliveryState_DELIVERY_STATE_WAITS || d.GetStatus() != 500 || !strings.HasPrefix(d.GetAnswer(), "out of coffee\nüü") || len(d.GetAnswer()) > 1024 || d.GetProblem() != "It answered 500 Internal Server Error." || d.GetNextAt().AsTime() != h.now.Add(5*time.Second) {
		t.Errorf("the page has %v", d)
	}
	if k := h.hook(id); k.GetFailingSince().AsTime() != h.now || k.GetWaiting() != 1 {
		t.Errorf("it says %v", k)
	}
	// While it fails, it gets one try at a time, of whatever, and no more.
	for i := range 5 {
		h.customer(fmt.Sprint("More ", i))
	}
	h.looks()
	if n := len(r.took()); n != 0 {
		t.Errorf("%d at once", n)
	}
	h.after(5 * time.Second)
	if c := r.took(); len(c) != 1 || len(other.took()) != 5 {
		t.Errorf("after five seconds: %d", len(c))
	}
	// Once it works, it gets all, in their order.
	r.answers(nil)
	h.after(5 * time.Minute)
	c := r.took()
	events := h.events("")
	if len(c) != 6 || len(events) != 6 {
		t.Fatalf("then it got %d", len(c))
	}
	for i := range c {
		if c[i].header.Get("webhook-id") != events[i].GetId() {
			t.Errorf("the %d. is another one", i)
		}
	}
	if k := h.hook(id); k.GetFailingSince() != nil || k.GetWaiting() != 0 {
		t.Errorf("it works again: %v", k)
	}

	// We were away ourselves for a week, and it failed twice only: that is no reason to stop.
	r.status(http.StatusBadGateway)
	h.customer("Bikes")
	h.looks()
	h.after(7 * 24 * time.Hour)
	if k := h.hook(id); len(r.took()) != 2 || k.GetStop() != 0 {
		t.Errorf("after two tries: %v", k)
	}
	r.answers(nil)
	h.after(time.Hour)
	r.took()

	// Ten tries within three days and some hours, and then no more.
	r.status(http.StatusBadGateway)
	began := h.now
	h.customer("Never")
	h.looks()
	tries := len(r.took())
	for looks := 0; looks < 20 && h.sent(id)[0].GetState() == programv1.DeliveryState_DELIVERY_STATE_WAITS; looks++ {
		h.after(h.sent(id)[0].GetNextAt().AsTime().Sub(h.now))
		tries += len(r.took())
	}
	if d := h.now.Sub(began); tries != 10 || d < 72*time.Hour || d > 80*time.Hour {
		t.Errorf("%d tries within %v", tries, d)
	}
	if k := h.hook(id); k.GetFailed() != 1 || k.GetStop() != 0 || len(h.told) != 0 {
		t.Errorf("it goes on: %v, %q", k, h.told)
	}
	// It has failed for five days, and often: nobody calls there any more, and the owners hear of it.
	h.customer("Never either")
	h.after(48 * time.Hour)
	if k := h.hook(id); k.GetStop() != programv1.HookStop_HOOK_STOP_FAILED || len(h.told) != 1 || !strings.Contains(h.told[0], "“Books” is stopped") || !strings.Contains(h.told[0], "It answered 502 Bad Gateway.") || !strings.Contains(h.told[0], "https://panel.example.com/console/programs/webhooks") || strings.Contains(h.told[0], "token") {
		t.Errorf("after five days: %v, %q", k, h.told)
	}
	r.took()
	r.answers(nil)
	h.customer("While it is stopped")
	h.after(time.Hour)
	if n := len(r.took()); n != 0 {
		t.Errorf("%d while it is stopped", n)
	}
	_, err := h.s.LetHookGoOn(h.ctx, &programv1.LetHookGoOnRequest{Id: id})
	h.ok(err)
	h.looks()
	if c := r.took(); len(c) != 1 || h.hook(id).GetStop() != 0 {
		t.Errorf("what still waited: %v", c)
	}
}

// TestAnswers has a receiver answer in ways that are not meant to be.
func TestAnswers(t *testing.T) {
	h := newHarness(t)
	r, elsewhere := newReceiver(t), newReceiver(t)
	id, _ := h.makes("Books", r)
	try := func() *programv1.Delivery {
		t.Helper()
		res, err := h.s.TryHook(h.ctx, &programv1.TryHookRequest{Id: id})
		h.ok(err)
		return res.GetDelivery()
	}
	if d := try(); d.GetState() != programv1.DeliveryState_DELIVERY_STATE_DONE || d.GetEvent().GetType() != "trial" || !strings.Contains(d.GetBody(), `"type":"trial"`) {
		t.Errorf("a trial: %v", d)
	}
	if c := r.took(); len(c) != 1 || !strings.Contains(c[0].body, `"data":{"id":"","customerId":"","projectId":""}`) {
		t.Errorf("a trial: %v", c)
	}
	r.answers(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, elsewhere.URL+"/x", http.StatusTemporaryRedirect)
	})
	if d := try(); d.GetStatus() != 307 || !strings.Contains(d.GetProblem(), "It sends us to "+elsewhere.URL+"/x, where we do not go") || len(elsewhere.took()) != 0 {
		t.Errorf("somewhere else: %v", d)
	}
	r.answers(func(_ http.ResponseWriter, req *http.Request) {
		select {
		case <-req.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	began := time.Now()
	if d := try(); d.GetStatus() != 0 || d.GetProblem() != "It did not answer in time." || time.Since(began) > 5*time.Second {
		t.Errorf("no answer: %v after %v", d, time.Since(began))
	}
	r.answers(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	if d := try(); d.GetStatus() != 0 || d.GetProblem() != "It could not be reached: EOF." {
		t.Errorf("it hung up: %v", d)
	}
	// Trials do not count against it.
	if k := h.hook(id); k.GetFailingSince() != nil || k.GetFailed() != 0 {
		t.Errorf("it says %v", k)
	}
	r.answers(func(w http.ResponseWriter, req *http.Request) {
		for req.Context().Err() == nil {
			if _, err := w.Write([]byte(strings.Repeat("x", 1<<16))); err != nil {
				return
			}
		}
	})
	began = time.Now()
	if d := try(); d.GetState() != programv1.DeliveryState_DELIVERY_STATE_DONE || len(d.GetAnswer()) != 1024 || time.Since(began) > time.Second {
		t.Errorf("an answer without an end: %d letters after %v, %v", len(d.GetAnswer()), time.Since(began), d.GetProblem())
	}

	// It asks for time.
	r.answers(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7200")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	h.customer("Tulips")
	h.looks()
	r.took()
	h.customer("Roses")
	h.after(time.Hour)
	if n := len(r.took()); n != 0 {
		t.Errorf("%d after an hour", n)
	}
	r.answers(nil)
	h.after(time.Hour)
	if n := len(r.took()); n != 2 {
		t.Errorf("%d after two hours", n)
	}
	// It is gone, and says so.
	r.status(http.StatusGone)
	h.customer("Bikes")
	h.looks()
	if k := h.hook(id); k.GetStop() != programv1.HookStop_HOOK_STOP_GONE || k.GetWaiting() != 0 || len(h.told) != 1 || !strings.Contains(h.told[0], "it says that it is gone") {
		t.Errorf("gone: %v, %q", k, h.told)
	}
	// Once more, by hand: also while it is stopped.
	r.answers(nil)
	r.took()
	last := h.sent(id)[0]
	again, err := h.s.SendAgain(h.ctx, &programv1.SendAgainRequest{Id: last.GetId()})
	h.ok(err)
	if c := r.took(); len(c) != 1 || c[0].body != last.GetBody() || again.GetDelivery().GetState() != programv1.DeliveryState_DELIVERY_STATE_DONE || again.GetDelivery().GetTries() != 2 {
		t.Errorf("again: %v, %v", c, again)
	}
	r.status(http.StatusTeapot)
	again, err = h.s.SendAgain(h.ctx, &programv1.SendAgainRequest{Id: last.GetId()})
	if err != nil || again.GetDelivery().GetState() != programv1.DeliveryState_DELIVERY_STATE_DONE || again.GetDelivery().GetStatus() != 418 {
		t.Errorf("what had arrived is still there: %v, %v", again, err)
	}
	_, err = h.s.SendAgain(h.ctx, &programv1.SendAgainRequest{Id: uuid.NewString()})
	h.refuses("one that is none", err, connect.CodeNotFound, "not there any more")
	_, err = h.s.TryHook(h.ctx, &programv1.TryHookRequest{Id: uuid.NewString()})
	h.refuses("a webhook that is none", err, connect.CodeNotFound, "no such webhook")
	failed, err := h.s.ListDeliveries(h.ctx, &programv1.ListDeliveriesRequest{HookId: id, OnlyFailed: true})
	if err != nil || len(failed.GetDeliveries()) != 3 {
		t.Errorf("only what failed: %v, %v", failed, err)
	}
	h.now = h.now.Add(31 * 24 * time.Hour)
	h.customer("Later")
	h.looks()
	h.ok(h.s.forget(t.Context()))
	if d := h.sent(id); len(d) != 0 {
		t.Errorf("after a month: %v", d)
	}
}

// TestNotReached is about addresses that lead nowhere, and those that must not lead anywhere.
func TestNotReached(t *testing.T) {
	h := newHarness(t)
	r := newReceiver(t)
	try := func(url string) string {
		t.Helper()
		made, err := h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: url, Url: url})
		h.ok(err)
		res, err := h.s.TryHook(h.ctx, &programv1.TryHookRequest{Id: made.GetHook().GetId()})
		h.ok(err)
		if res.GetDelivery().GetState() == programv1.DeliveryState_DELIVERY_STATE_DONE || len(r.took()) != 0 {
			t.Errorf("%s was reached", url)
		}
		return res.GetDelivery().GetProblem()
	}
	port := strings.TrimPrefix(r.URL, "https://127.0.0.1:")
	if p := try(r.URL); !strings.HasPrefix(p, "Its certificate is not good: ") {
		t.Errorf("a certificate of nobody's: %s", p)
	}
	if p := try("https://127.0.0.1:1/"); p != "Nobody listens there." {
		t.Errorf("a door without anybody: %s", p)
	}
	if p := try("https://no.such.name.invalid/?token=abc"); strings.Contains(p, "abc") || p == "" {
		t.Errorf("a name that nobody has: %s", p)
	}
	h.trust.AddCert(r.Certificate())
	h.s.cfg.Reach = outside
	for _, url := range []string{r.URL + "/", "https://localhost:" + port, "https://[::1]:" + port + "/", "https://[::ffff:127.0.0.1]:" + port, "https://2130706433:" + port} {
		if p := try(url); !strings.HasPrefix(p, "This is the server itself") && !strings.HasPrefix(p, "Nobody knows the name") && !strings.HasPrefix(p, "It could not be reached: lookup") && !strings.Contains(p, "address family not supported") {
			t.Errorf("%s: %s", url, p)
		}
	}
	if p := try("https://169.254.169.254/latest/meta-data/"); p != "Nothing is sent to an address like this one." {
		t.Errorf("what clouds tell a server: %s", p)
	}
	if p := try("https://192.168.77.77/"); p != "This is a machine in a private network: say that it may be one." {
		t.Errorf("a machine inside: %s", p)
	}
}

func TestReach(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("5.9.1.2"), netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("2a01:4f8::2")}
	for to, want := range map[string][2]error{ // without a word about private networks, and with it
		"9.9.9.9:443":              {},
		"9.9.9.9:8443":             {},
		"[2620:fe::fe]:443":        {},
		"[64:ff9b::909:909]:443":   {},
		"5.9.1.2:443":              {},
		"5.9.1.2:5432":             {errHere, errHere},
		"[::ffff:5.9.1.2]:8443":    {errHere, errHere},
		"[2a01:4f8::2]:22":         {errHere, errHere},
		"[2a01:4f8::2]:443":        {},
		"10.0.0.5:443":             {errInside, nil},
		"10.0.0.5:8443":            {errHere, errHere},
		"10.0.0.6:8443":            {errInside, nil},
		"192.168.1.10:443":         {errInside, nil},
		"100.64.0.9:443":           {errInside, nil},
		"[fd12:3456::1]:443":       {errInside, nil},
		"[64:ff9b::a00:6]:443":     {errInside, nil},
		"127.0.0.1:443":            {errHere, errHere},
		"127.8.8.8:443":            {errHere, errHere},
		"[::1]:443":                {errHere, errHere},
		"[::ffff:127.0.0.1]:443":   {errHere, errHere},
		"[64:ff9b::7f00:1]:443":    {errHere, errHere},
		"169.254.169.254:443":      {errNever, errNever},
		"[64:ff9b::a9fe:a9fe]:443": {errNever, errNever},
		"[fd00:ec2::254]:443":      {errNever, errNever},
		"100.100.100.200:443":      {errNever, errNever},
		"168.63.129.16:443":        {errNever, errNever},
		"[fe80::1%eth0]:443":       {errNever, errNever},
		"0.0.0.0:443":              {errNever, errNever},
		"0.1.2.3:443":              {errNever, errNever},
		"[::]:443":                 {errNever, errNever},
		"224.0.0.1:443":            {errNever, errNever},
		"255.255.255.255:443":      {errNever, errNever},
		"240.0.0.1:443":            {errNever, errNever},
		"[ff02::1]:443":            {errNever, errNever},
		"[2002:7f00:1::]:443":      {errNever, errNever},
		"[2001:0:a00:1::]:443":     {errNever, errNever},
		"192.0.2.1:443":            {errNever, errNever},
		"[64:ff9b:1::7f00:1]:443":  {errNever, errNever},
		"[2001:db8::1]:443":        {errNever, errNever},
	} {
		for i, private := range []bool{false, true} {
			if got := reach(netip.MustParseAddrPort(to), private, own); got != want[i] { //nolint:errorlint // the very one
				t.Errorf("%s, %t: %v, want %v", to, private, got, want[i])
			}
		}
	}
	if mine, err := ownAddresses(); err != nil || !slices.Contains(mine, netip.MustParseAddr("127.0.0.1")) {
		t.Errorf("this machine has %v, %v", mine, err)
	}
}

// TestHooksList is about making webhooks, changing them and taking them away.
func TestHooksList(t *testing.T) {
	h := newHarness(t)
	for says, req := range map[string]*programv1.CreateHookRequest{
		"give it a name":       {Name: " ", Url: "https://example.com"},
		"has to begin with":    {Name: "x", Url: "http://example.com"},
		"write the whole":      {Name: "x", Url: "example.com/x"},
		"such as https":        {Name: "x", Url: "https://"},
		"It has to begin":      {Name: "x", Url: "https://example.com/#part"},
		"address, such":        {Name: "x", Url: "https://example.com/a b"},
		"the whole address":    {Name: "x", Url: "https://example.com/" + strings.Repeat("x", 1000)},
		"leave out the":        {Name: "x", Url: "https://me:pass@example.com/"},
		`no event "bill.paid"`: {Name: "x", Url: "https://example.com", Types: []string{"bill.issued", "bill.paid"}},
		`no event "trial"`:     {Name: "x", Url: "https://example.com", Types: []string{"trial"}},
	} {
		_, err := h.s.CreateHook(h.ctx, req)
		h.refuses(req.String(), err, connect.CodeInvalidArgument, says)
	}
	for i := range 20 {
		_, err := h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: fmt.Sprint("n", i), Url: "https://example.com/secret"})
		h.ok(err)
	}
	_, err := h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: "x", Url: "https://example.com"})
	h.refuses("one too many", err, connect.CodeFailedPrecondition, "20 webhooks")
	l, err := h.s.ListHooks(h.ctx, &programv1.ListHooksRequest{})
	h.ok(err)
	if len(l.GetHooks()) != 20 || len(l.GetTypes()) != len(kinds) || l.GetMost() != 20 {
		t.Fatalf("the list: %v", l)
	}
	id := l.GetHooks()[0].GetId()
	_, err = h.s.RemoveHook(h.ctx, &programv1.RemoveHookRequest{Id: l.GetHooks()[19].GetId()})
	h.ok(err)
	_, err = h.s.CreateHook(h.ctx, &programv1.CreateHookRequest{Name: "N3", Url: "https://example.com"})
	h.refuses("a name that is taken", err, connect.CodeAlreadyExists, "this name")
	_, err = h.s.ChangeHook(h.ctx, &programv1.ChangeHookRequest{Id: id, Name: "n3", Url: "https://example.com"})
	h.refuses("a name that is taken, later", err, connect.CodeAlreadyExists, "this name")
	res, err := h.s.ChangeHook(h.ctx, &programv1.ChangeHookRequest{Id: id, Name: "Books", Url: "https://books.example.com/secret", Types: []string{"bill.issued"}, Inside: true})
	h.ok(err)
	if k := res.GetHook(); k.GetName() != "Books" || k.GetUrl() != "https://books.example.com/secret" || !k.GetInside() || len(k.GetTypes()) != 1 {
		t.Errorf("changed: %v", k)
	}
	for range 2 {
		_, err = h.s.StopHook(h.ctx, &programv1.StopHookRequest{Id: id})
		h.ok(err)
	}
	if h.hook(id).GetStop() != programv1.HookStop_HOOK_STOP_STAFF {
		t.Error("it goes on")
	}
	for range 2 {
		_, err = h.s.LetHookGoOn(h.ctx, &programv1.LetHookGoOnRequest{Id: id})
		h.ok(err)
	}
	for _, none := range []string{"", uuid.NewString()} {
		_, err = h.s.StopHook(h.ctx, &programv1.StopHookRequest{Id: none})
		h.refuses("none", err, connect.CodeNotFound, "no such webhook")
		_, err = h.s.RemoveHook(h.ctx, &programv1.RemoveHookRequest{Id: none})
		h.refuses("none", err, connect.CodeNotFound, "no such webhook")
		_, err = h.s.ListDeliveries(h.ctx, &programv1.ListDeliveriesRequest{HookId: none})
		h.refuses("none", err, connect.CodeNotFound, "no such webhook")
	}
	// The audit log says what was done, once each, and nothing of the address but where it leads.
	var log string
	h.ok(h.st.Pool().QueryRow(t.Context(), `SELECT string_agg(action || ' ' || details::text, E'\n' ORDER BY id) FROM audit_events WHERE target_id = $1`, id).Scan(&log))
	want := `programs.hook_created {"to": "example.com", "name": "n0", "events": "all"}
programs.hook_changed {"to": "books.example.com", "name": "Books", "events": "bill.issued", "private_network": "allowed"}
programs.hook_stopped {"name": "Books"}
programs.hook_goes_on {"name": "Books"}`
	if log != want {
		t.Errorf("the audit log says\n%s", log)
	}
}
