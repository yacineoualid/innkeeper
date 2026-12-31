// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// lookEvery is how often it looks for what happened, and tidyEvery how often it forgets.
	lookEvery = time.Second
	tidyEvery = time.Hour
	// stopAfter is how long nothing works before it stops, if it was tried this often in that time.
	stopAfter      = 5 * 24 * time.Hour
	stopAfterTries = 10
	// longestPause is how long an address that does not work waits at most between two tries, of
	// whatever, and longestWait for how long it can ask us to wait.
	firstPause, longestPause = 5 * time.Second, 5 * time.Minute
	longestWait              = 24 * time.Hour
	atOnce                   = 1000
)

// waits are how long an event waits after each try that failed, as Standard Webhooks has it. So there
// are ten tries within a little more than three days.
var waits = []time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// Run sends what happened, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	var senders sync.WaitGroup
	defer senders.Wait()
	var tidied time.Time
	for {
		if err := s.Look(ctx, &senders); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "could not send what happened", "error", err)
		}
		if now := s.cfg.Now(); now.Sub(tidied) >= tidyEvery {
			tidied = now
			if err := s.forget(ctx); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "could not forget what happened long ago", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) forget(ctx context.Context) error {
	q, before := s.store.Queries(), s.cfg.Now().Add(-rememberFor)
	return errors.Join(q.ForgetHappenings(ctx, before), q.ForgetTrials(ctx, before))
}

// Look gives what is new its place in the list, and has a sender begin for each address for which
// there is something to do. An address has one sender at a time, so one that is slow holds up nobody
// else, and gets things in their order.
func (s *Service) Look(ctx context.Context, senders *sync.WaitGroup) error {
	for {
		n, err := s.number(ctx)
		if err != nil {
			return err
		}
		if n < atOnce {
			break
		}
	}
	due, err := s.store.Queries().HooksWithWork(ctx, s.cfg.Now())
	if err != nil {
		return err
	}
	for _, id := range due {
		s.mu.Lock()
		begins := !s.busy[id]
		s.busy[id] = true
		s.mu.Unlock()
		if !begins {
			continue
		}
		senders.Go(func() {
			defer func() {
				s.mu.Lock()
				delete(s.busy, id)
				s.mu.Unlock()
			}()
			if err := s.send(ctx, id); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "could not send to a webhook", "hook", id, "error", err)
			}
		})
	}
	return nil
}

// number gives what is new its place, and each address its part of it.
func (s *Service) number(ctx context.Context) (int, error) {
	n := 0
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.LockHappenings(ctx); err != nil {
			return err
		}
		got, err := q.NumberHappenings(ctx)
		if err != nil || len(got) == 0 {
			return err
		}
		n = len(got)
		numbers := make([]int64, n)
		for i, x := range got {
			numbers[i] = x.Int64
		}
		_, err = q.DeliverHappenings(ctx, db.DeliverHappeningsParams{Now: s.cfg.Now(), Numbers: numbers})
		return err
	})
	return n, err
}

// send sends to an address what it is to get, one after the other, until there is nothing left or
// something does not work.
func (s *Service) send(ctx context.Context, id uuid.UUID) error {
	var c *http.Client
	var private bool
	stop := func() {}
	defer func() { stop() }()
	for {
		d, err := s.store.Queries().NextDelivery(ctx, db.NextDeliveryParams{HookID: id, Now: s.cfg.Now()})
		if store.IsNotFound(err) {
			return nil
		} else if err != nil {
			return err
		}
		if c == nil || private != d.Hook.Inside {
			stop()
			private = d.Hook.Inside
			c, stop = client(s.cfg, private)
		}
		o := s.try(ctx, c, db.GetDeliveryRow(d))
		if ctx.Err() != nil {
			return nil // it was us who gave up: it comes again, with the same ID
		}
		if err := s.keep(ctx, d, o); err != nil || !o.ok {
			return err
		}
	}
}

// outcome is what came of a try.
type outcome struct {
	ok, gone bool
	// status is the number of the answer; 0 for none.
	status          int
	answer, problem string
	took            time.Duration
	// wait is for how long it asks us to wait.
	wait time.Duration
}

// body is what is sent of a delivery: the same as the list has, and the same each time.
func body(d db.GetDeliveryRow) (id string, message *programv1.Event, b []byte, err error) {
	if d.HappeningID == nil {
		message = &programv1.Event{Id: d.DeliveryID.String(), Type: trial, Timestamp: timestamppb.New(d.CreatedAt), Data: &programv1.EventData{}}
	} else {
		message = event(db.Happening{ID: *d.HappeningID, Kind: *d.Kind, At: *d.At, SubjectID: *d.SubjectID, CustomerID: d.CustomerID, ProjectID: d.ProjectID})
	}
	b, err = protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(message)
	if err != nil {
		return "", nil, nil, err
	}
	var tidy bytes.Buffer // protojson puts in blanks by chance
	err = json.Compact(&tidy, b)
	return message.GetId(), message, tidy.Bytes(), err
}

// sign signs a message with a secret, as Standard Webhooks has it.
func sign(secret []byte, id, at string, body []byte) string {
	m := hmac.New(sha256.New, secret)
	fmt.Fprintf(m, "%s.%s.%s", id, at, body)
	return "v1," + base64.StdEncoding.EncodeToString(m.Sum(nil))
}

// try sends a delivery once.
func (s *Service) try(ctx context.Context, c *http.Client, d db.GetDeliveryRow) outcome {
	id, _, b, err := body(d)
	if err != nil {
		return outcome{problem: "It could not be written."}
	}
	now := strconv.FormatInt(s.cfg.Now().Unix(), 10)
	secrets := [][]byte{d.Hook.Secret}
	if d.Hook.OldUntil != nil && d.Hook.OldUntil.After(s.cfg.Now()) {
		secrets = append(secrets, d.Hook.OldSecret)
	}
	var signatures []string
	for _, sealed := range secrets {
		secret, err := s.cfg.Keyring.Open(sealed, about(d.Hook.ID))
		if err != nil {
			s.log.ErrorContext(ctx, "could not open the secret of a webhook", "hook", d.Hook.ID, "error", err)
			return outcome{problem: "Its secret cannot be read here. Make a new one."}
		}
		signatures = append(signatures, sign(secret, id, now, b))
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Hook.Url, bytes.NewReader(b))
	if err != nil {
		return outcome{problem: "Its address cannot be read."}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Innkeeper/"+version.Version)
	req.Header.Set("Webhook-Id", id)
	req.Header.Set("Webhook-Timestamp", now)
	req.Header.Set("Webhook-Signature", strings.Join(signatures, " "))
	began := time.Now()
	res, err := c.Do(req) //nolint:gosec // the staff wrote the address, and reach looks at where it leads
	if err == nil && ctx.Err() != nil {
		// Its time was over, and we were hanging up. Some answer to that as if all were well,
		// and Go still hands it on: nobody took what we sent.
		_ = res.Body.Close()
		err = &url.Error{Op: "Post", URL: d.Hook.Url, Err: ctx.Err()}
	}
	if err != nil {
		return outcome{problem: why(err), took: time.Since(began)}
	}
	defer func() { _ = res.Body.Close() }()
	begin, _ := io.ReadAll(io.LimitReader(res.Body, longestAnswer))
	o := outcome{status: res.StatusCode, answer: readable(begin), took: time.Since(began), wait: retryAfter(res.Header.Get("Retry-After"), s.cfg.Now())}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		o.ok = true
	case res.StatusCode >= 300 && res.StatusCode < 400:
		o.problem = "It sends us somewhere else, where we do not go."
		if to, err := res.Location(); err == nil {
			o.problem = fmt.Sprintf("It sends us to %.200s, where we do not go. If that is right, write that address here.", to.Redacted())
		}
	case res.StatusCode == http.StatusGone:
		o.gone = true
		o.problem = "It says that it is gone."
	default:
		o.problem = strings.TrimSpace(fmt.Sprintf("It answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))) + "."
	}
	return o
}

// readable is an answer as the page shows it. The end can be in the middle of a letter.
func readable(b []byte) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(string(b), ""))
}

// why says for people why nothing came back.
func why(err error) string {
	for _, known := range []error{inside.ErrHere, inside.ErrInside, inside.ErrNever} {
		if errors.Is(err, known) {
			text := known.Error()
			return strings.ToUpper(text[:1]) + text[1:] + "."
		}
	}
	var name *net.DNSError
	var cert *tls.CertificateVerificationError
	var in *url.Error
	switch {
	case errors.As(err, &name) && name.IsNotFound:
		return fmt.Sprintf("Nobody knows the name %.200s.", name.Name)
	case errors.As(err, &cert):
		return fmt.Sprintf("Its certificate is not good: %.300s.", cert.Err)
	case errors.Is(err, syscall.ECONNREFUSED):
		return "Nobody listens there."
	case errors.As(err, &in) && in.Timeout():
		return "It did not answer in time."
	case errors.As(err, &in):
		err = in.Err // without the address, which can have a secret in it
	}
	return fmt.Sprintf("It could not be reached: %.300s.", err)
}

// retryAfter reads for how long somebody asks us to wait.
func retryAfter(said string, now time.Time) time.Duration {
	var d time.Duration
	if n, err := strconv.ParseUint(said, 10, 31); err == nil {
		d = time.Duration(n) * time.Second //nolint:gosec // 31 bits
	} else if t, err := http.ParseTime(said); err == nil {
		d = t.Sub(now)
	}
	return min(max(d, 0), longestWait)
}

// keep writes down what came of a try, and what follows of it.
func (s *Service) keep(ctx context.Context, d db.NextDeliveryRow, o outcome) error {
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if o.ok {
			if err := q.HookWorked(ctx, db.HookWorkedParams{ID: d.Hook.ID, Now: now}); err != nil {
				return err
			}
			return q.RecordTry(ctx, tried(d.DeliveryID, "done", nil, o, now))
		}
		state, next := "failed", (*time.Time)(nil)
		if n := int(d.Tries); n < len(waits) && !o.gone {
			t := now.Add(max(waits[n], o.wait))
			state, next = "waits", &t
		}
		if err := q.RecordTry(ctx, tried(d.DeliveryID, state, next, o, now)); err != nil {
			return err
		}
		// One that failed ten times waits as long as one that failed seven times.
		pause := min(firstPause<<min(d.Hook.Failures, 10), longestPause)
		h, err := q.HookFailed(ctx, db.HookFailedParams{ID: d.Hook.ID, Now: now, PauseUntil: now.Add(max(pause, o.wait))})
		if store.IsNotFound(err) {
			return nil // somebody has removed it
		} else if err != nil {
			return err
		}
		reason := ""
		switch {
		case o.gone:
			reason = "gone"
		case h.Failures >= stopAfterTries && !h.FailingSince.After(now.Add(-stopAfter)):
			reason = "failed"
		default:
			return nil
		}
		n, err := q.StopHook(ctx, db.StopHookParams{ID: h.ID, Now: now, Why: reason})
		if err != nil || n == 0 {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionHookStopped, TargetType: "hook", TargetID: h.ID.String(), Details: map[string]string{"name": h.Name, "why": o.problem}}); err != nil {
			return err
		}
		_, err = s.cfg.Tell(ctx, tx, q, h.ResellerID, fmt.Sprintf("The webhook “%s” is stopped", h.Name), s.stoppedText(h, reason, o.problem))
		return err
	})
}

func tried(id uuid.UUID, state string, next *time.Time, o outcome, now time.Time) db.RecordTryParams {
	p := db.RecordTryParams{ID: id, State: state, NextAt: next, Now: now, Problem: o.problem, Answer: o.answer, TookMs: int32(o.took.Milliseconds())} //nolint:gosec // seconds
	if o.status > 0 {
		p.Status.Int32, p.Status.Valid = int32(o.status), true //nolint:gosec // three digits
	}
	return p
}

// stoppedText is what the owners read once nothing is sent any more.
func (s *Service) stoppedText(h db.Hook, reason, problem string) string {
	begin := fmt.Sprintf("We told %s what happens here, and it has taken nothing for five days. So we have stopped.", host(h.Url))
	if reason == "gone" {
		begin = fmt.Sprintf("We told %s what happens here. Now it says that it is gone, and wants nothing more. So we have stopped.", host(h.Url))
	}
	return fmt.Sprintf("%s\n\nWhat came last: %s\n\nIf you still need it, mend it, try it, and let it go on: %s/console/programs/webhooks\n\n"+
		"What happened in the meantime is not sent then. Programs can ask for the last 30 days with a key.\n", begin, cmp.Or(problem, "nothing"), strings.TrimRight(s.cfg.PublicURL, "/"))
}

var states = map[string]programv1.DeliveryState{"waits": programv1.DeliveryState_DELIVERY_STATE_WAITS, "done": programv1.DeliveryState_DELIVERY_STATE_DONE, "failed": programv1.DeliveryState_DELIVERY_STATE_FAILED}

// ListDeliveries implements the HookService.
func (s *Service) ListDeliveries(ctx context.Context, req *programv1.ListDeliveriesRequest) (*programv1.ListDeliveriesResponse, error) {
	id, err := uuid.Parse(req.GetHookId())
	if err != nil {
		return nil, errNoHook
	}
	q := s.store.Queries()
	if err := s.mine(ctx, q, id); err != nil {
		return nil, err
	}
	rows, err := q.ListDeliveries(ctx, db.ListDeliveriesParams{HookID: id, OnlyFailed: req.GetOnlyFailed(), Most: deliveriesOnPage + 1, Skip: int32(min(req.GetPage(), 1<<20)) * deliveriesOnPage}) //nolint:gosec // bounded
	if err != nil {
		return nil, s.fail(ctx, "list what was sent", err)
	}
	out := &programv1.ListDeliveriesResponse{More: len(rows) > deliveriesOnPage}
	for _, r := range rows[:min(len(rows), deliveriesOnPage)] {
		d, err := delivery(r)
		if err != nil {
			return nil, s.fail(ctx, "read what was sent", err)
		}
		out.Deliveries = append(out.Deliveries, d)
	}
	return out, nil
}

// mine says no if there is no such webhook, or if it is not for whoever calls to look after.
func (s *Service) mine(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	h, err := q.GetHook(ctx, id)
	if store.IsNotFound(err) {
		return errNoHook
	} else if err != nil {
		return s.fail(ctx, "find a webhook", err)
	}
	_, err = caller(ctx, h.ResellerID)
	return err
}

func delivery(r db.ListDeliveriesRow) (*programv1.Delivery, error) {
	_, message, b, err := body(db.GetDeliveryRow{DeliveryID: r.ID, CreatedAt: r.CreatedAt, HappeningID: r.HappeningID, Kind: r.Kind, At: r.At, SubjectID: r.SubjectID, CustomerID: r.CustomerID, ProjectID: r.ProjectID})
	if err != nil {
		return nil, err
	}
	return &programv1.Delivery{
		Id: r.ID.String(), Event: message, Body: string(b), State: states[r.State], Tries: uint32(r.Tries), TriedAt: at(r.TriedAt), NextAt: at(r.NextAt), //nolint:gosec // a count
		Status: uint32(r.Status.Int32), Answer: r.Answer, Problem: r.Problem, TookMs: uint32(r.TookMs.Int32), //nolint:gosec // not below zero
	}, nil
}

// TryHook implements the HookService.
func (s *Service) TryHook(ctx context.Context, req *programv1.TryHookRequest) (*programv1.TryHookResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoHook
	}
	q := s.store.Queries()
	if err := s.mine(ctx, q, id); err != nil {
		return nil, err
	}
	made, err := q.InsertTrial(ctx, db.InsertTrialParams{HookID: id, Now: s.cfg.Now()})
	if err != nil {
		return nil, s.fail(ctx, "try a webhook", err)
	}
	d, err := s.byHand(ctx, made)
	if err != nil {
		return nil, err
	}
	return &programv1.TryHookResponse{Delivery: d}, nil
}

// SendAgain implements the HookService.
func (s *Service) SendAgain(ctx context.Context, req *programv1.SendAgainRequest) (*programv1.SendAgainResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoDelivery
	}
	d, err := s.byHand(ctx, id)
	if err != nil {
		return nil, err
	}
	return &programv1.SendAgainResponse{Delivery: d}, nil
}

// byHand sends something at once, as somebody asked for it, also to an address that is stopped. If it
// fails, that does not count against the address, and what waits goes on waiting for its turn.
func (s *Service) byHand(ctx context.Context, id uuid.UUID) (*programv1.Delivery, error) {
	q := s.store.Queries()
	d, err := q.GetDelivery(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoDelivery
	} else if err != nil {
		return nil, s.fail(ctx, "find what was sent", err)
	}
	if _, err := caller(ctx, d.Hook.ResellerID); err != nil {
		return nil, err
	}
	c, stop := client(s.cfg, d.Hook.Inside)
	defer stop()
	o := s.try(ctx, c, d)
	if err := ctx.Err(); err != nil {
		return nil, s.fail(ctx, "send something again", err)
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if !o.ok {
			return q.RecordTryByHand(ctx, db.RecordTryByHandParams{ID: id, Now: now, Status: tried(id, "", nil, o, now).Status, Problem: o.problem, Answer: o.answer, TookMs: tried(id, "", nil, o, now).TookMs})
		}
		if err := q.HookWorked(ctx, db.HookWorkedParams{ID: d.Hook.ID, Now: now}); err != nil {
			return err
		}
		return q.RecordTry(ctx, tried(id, "done", nil, o, now))
	})
	if err != nil {
		return nil, s.fail(ctx, "write down what was sent", err)
	}
	r, err := q.ShowDelivery(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read what was sent", err)
	}
	out, err := delivery(db.ListDeliveriesRow(r))
	if err != nil {
		return nil, s.fail(ctx, "read what was sent", err)
	}
	return out, nil
}
