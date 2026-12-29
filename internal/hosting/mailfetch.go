// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Mail of mailboxes on other servers (ADR-0061, decisions 12 to 24). The servers do the
// work. What is to be fetched stands here, with the password, sealed, for at most 14 days.

const (
	// fetchFor is how long a password is kept, and mail fetched each hour.
	fetchFor = 14 * 24 * time.Hour
	// saidFor is how long it is said afterwards what came, and from where.
	saidFor = 30 * 24 * time.Hour
	// fetchEvery is the time between two fetches, from the end of one on.
	fetchEvery = time.Hour
	// fetchesAtOnce is how many go on on a server, as its agent has it.
	fetchesAtOnce = 2
	// fetchLostAfter is how long a server may say nothing of one. Its agent ends each
	// after 12 hours.
	fetchLostAfter = 13 * time.Hour
	// followFetches is the time between looks while something goes on.
	followFetches, lookForFetches = 2 * time.Second, time.Minute
)

func mailFetchAAD(mailbox uuid.UUID) []byte { return []byte("mail-fetch/" + mailbox.String()) }

var mailFetchStates = map[string]hostingv1.MailFetchState{
	"waiting": hostingv1.MailFetchState_MAIL_FETCH_STATE_WAITING, "fetching": hostingv1.MailFetchState_MAIL_FETCH_STATE_FETCHING, "done": hostingv1.MailFetchState_MAIL_FETCH_STATE_DONE,
	"failed": hostingv1.MailFetchState_MAIL_FETCH_STATE_FAILED, "ended": hostingv1.MailFetchState_MAIL_FETCH_STATE_ENDED,
}

func mailFetchMessage(f db.MailFetch) *hostingv1.MailFetch {
	at := func(t *time.Time) *timestamppb.Timestamp {
		if t == nil {
			return nil
		}
		return timestamppb.New(*t)
	}
	m := &hostingv1.MailFetch{
		State: mailFetchStates[f.State], Host: f.Host, Port: uint32(f.Port), Username: f.Username, Hourly: f.Hourly, Problem: f.Problem, Bytes: uint64(f.BytesRead), Placing: f.At == "placing", //nolint:gosec // checked by the database
		FetchedAt: at(f.FetchedAt), Messages: uint64(f.Messages), There: uint64(f.There), Same: f.Same, Brought: uint64(f.Brought), //nolint:gosec // counts
	}
	if f.PasswordSealed != nil {
		m.ForgetAt = timestamppb.New(f.ForgetAt)
	}
	if f.State == "done" || f.State == "failed" {
		m.NextAt = at(f.NextAt)
	}
	return m
}

// source is where mail is fetched from, as somebody entered it.
type source struct {
	host, user, password string
	port                 uint32
	hourly               bool
}

// checked puts a source into its form, or says what is wrong with it. The user is the
// mailbox's address if nobody says another.
func (f source) checked(address string) (source, error) {
	f.host, f.user = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(f.host)), "."), strings.TrimSpace(f.user)
	if f.user == "" {
		f.user = address
	}
	if f.port == 0 {
		f.port = post.PortTLS
	}
	return f, post.CheckSource(f.host, f.port, f.user, f.password)
}

// saveFetch writes down that mail is to be fetched into a mailbox.
func (h mailHandler) saveFetch(ctx context.Context, q *db.Queries, mailbox uuid.UUID, f source, by uuid.UUID, now time.Time) error {
	sealed, err := containerHandler(h).seal(f.password, mailFetchAAD(mailbox))
	if err != nil {
		return err
	}
	return q.SaveMailFetch(ctx, db.SaveMailFetchParams{
		MailboxID: mailbox, Host: f.host, Port: int32(f.port), Username: f.user, PasswordSealed: sealed, ForgetAt: now.Add(fetchFor), Hourly: f.hourly, CreatedBy: &by, Now: &now, //nolint:gosec // one of two
	})
}

// FetchMail implements hostingv1connect.MailServiceHandler.
func (h mailHandler) FetchMail(ctx context.Context, req *hostingv1.FetchMailRequest) (*hostingv1.FetchMailResponse, error) {
	m, err := h.changeMailbox(ctx, "fetch mail from another server", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		address := b.Name + "@" + c.domain.Name
		f, err := source{host: req.GetHost(), user: req.GetUsername(), password: req.GetPassword(), port: req.GetPort(), hourly: req.GetHourly()}.checked(address)
		if err != nil {
			return audit.Event{}, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if err := h.saveFetch(ctx, c.q, b.ID, f, c.by, c.now); err != nil {
			return audit.Event{}, err
		}
		return audit.Event{Action: audit.ActionMailFetchStarted, Details: map[string]string{"address": address, "from": f.user + " at " + f.host}}, nil
	})
	if err != nil {
		return nil, err
	}
	h.s.wakeFetches()
	return &hostingv1.FetchMailResponse{Fetch: m.GetFetch()}, nil
}

// FetchMailAgain implements hostingv1connect.MailServiceHandler.
func (h mailHandler) FetchMailAgain(ctx context.Context, req *hostingv1.FetchMailAgainRequest) (*hostingv1.FetchMailAgainResponse, error) {
	m, err := h.changeMailbox(ctx, "fetch mail again", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		f, err := c.q.GetMailFetch(ctx, b.ID)
		if err != nil && !store.IsNotFound(err) {
			return audit.Event{}, err
		}
		if f.PasswordSealed == nil || !f.ForgetAt.After(c.now) {
			return audit.Event{}, connect.NewError(connect.CodeFailedPrecondition, "the password of the old mailbox is not kept any more: enter it again")
		}
		_, err = c.q.MailFetchAgain(ctx, db.MailFetchAgainParams{MailboxID: b.ID, Now: &c.now})
		return audit.Event{}, err // nothing that the log needs: it was allowed before
	})
	if err != nil {
		return nil, err
	}
	h.s.wakeFetches()
	return &hostingv1.FetchMailAgainResponse{Fetch: m.GetFetch()}, nil
}

// StopFetchingMail implements hostingv1connect.MailServiceHandler.
func (h mailHandler) StopFetchingMail(ctx context.Context, req *hostingv1.StopFetchingMailRequest) (*hostingv1.StopFetchingMailResponse, error) {
	var a db.HostingAccount
	m, err := h.changeMailbox(ctx, "stop fetching mail", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		a = c.project
		n, err := c.q.EndMailFetch(ctx, db.EndMailFetchParams{MailboxID: b.ID, Now: c.now})
		if err != nil || n == 0 {
			return audit.Event{}, err
		}
		return audit.Event{Action: audit.ActionMailFetchEnded, Details: map[string]string{"address": b.Name + "@" + c.domain.Name}}, nil
	})
	if err != nil {
		return nil, err
	}
	// If the server does not answer, it does not fetch either, or its result counts for
	// nothing any more. What it has beside the mailbox goes by itself.
	if _, err := h.s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFetch{
		EndFetch: &agentv1.EndFetchRequest{Account: a.Name, Mailbox: req.GetMailboxId(), Forget: true},
	}}, 0); err != nil {
		h.s.log.InfoContext(ctx, "a server was not told that mail is not fetched any more", "project", a.Name, "error", err)
	}
	return &hostingv1.StopFetchingMailResponse{Fetch: m.GetFetch()}, nil
}

func (s *Service) wakeFetches() {
	select {
	case s.newFetch <- struct{}{}:
	default:
	}
}

// watchFetches follows what the servers fetch, until ctx ends.
func (s *Service) watchFetches(ctx context.Context) {
	for {
		on, err := s.stepFetches(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look at the mail that is fetched", "error", err)
		}
		wait := lookForFetches
		if on {
			wait = followFetches
		}
		select {
		case <-ctx.Done():
			return
		case <-s.newFetch:
		case <-time.After(wait):
		}
	}
}

// stepFetches asks the servers for what is new, and has them begin with what waits. It
// reports whether something goes on.
func (s *Service) stepFetches(ctx context.Context) (bool, error) {
	q, now := s.store.Queries(), s.cfg.Now()
	if _, err := q.ForgetMailFetches(ctx, now); err != nil {
		return false, err
	}
	if err := q.RemoveMailFetches(ctx, now.Add(-saidFor)); err != nil {
		return false, err
	}
	open, err := q.OpenMailFetches(ctx, &now)
	if err != nil {
		return false, err
	}
	var errs []error
	nodes, projects := map[uuid.UUID]int{}, map[uuid.UUID]bool{}
	for _, f := range open { // what goes on comes first
		if f.MailFetch.State == "fetching" {
			nodes[f.NodeID]++
			projects[f.AccountID] = true
			errs = append(errs, s.followFetch(ctx, f))
			continue
		}
		if nodes[f.NodeID] >= fetchesAtOnce || projects[f.AccountID] {
			continue
		}
		began, err := s.beginFetch(ctx, f)
		errs = append(errs, err)
		projects[f.AccountID] = true // another of it would hear the same
		if began {
			nodes[f.NodeID]++
		}
	}
	return len(open) > 0, errors.Join(errs...)
}

// nextFetch is when mail is fetched again after a time, or nil.
func nextFetch(f db.MailFetch, now time.Time) *time.Time {
	next := now.Add(fetchEvery)
	if !f.Hourly || !next.Before(f.ForgetAt) {
		return nil
	}
	return &next
}

func (s *Service) fetchFailed(ctx context.Context, f db.MailFetch, why string) error {
	_, err := s.store.Queries().MailFetchFailed(ctx, db.MailFetchFailedParams{MailboxID: f.MailboxID, Attempt: f.Attempt, Problem: sentenceOf(why), NextAt: nextFetch(f, s.cfg.Now())})
	return err
}

func sentenceOf(s string) string {
	if s = strings.TrimSpace(s); s != "" && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "…") {
		s += "."
	}
	// A server's name begins as it is.
	if first, _, _ := strings.Cut(s, " "); first != "" && !strings.Contains(strings.TrimRight(first, ".:,"), ".") {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

const oldFetchAgent = "The server's agent is too old for this: update it"

func (s *Service) beginFetch(ctx context.Context, r db.OpenMailFetchesRow) (began bool, err error) {
	q, f := s.store.Queries(), r.MailFetch
	if f.State != "waiting" {
		if f.Attempt, err = q.MailFetchBegins(ctx, f.MailboxID); err != nil {
			if store.IsNotFound(err) {
				return false, nil // somebody was faster
			}
			return false, err
		}
	}
	if s.cfg.Keyring == nil {
		return false, errors.New("no key-encryption key to open passwords with")
	}
	password, err := s.cfg.Keyring.Open(f.PasswordSealed, mailFetchAAD(f.MailboxID))
	if err != nil {
		return false, errors.Join(err, s.fetchFailed(ctx, f, "The password cannot be read any longer: enter it again"))
	}
	resp, err := s.ask(ctx, r.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartFetch{StartFetch: &agentv1.StartFetchRequest{
		Id: f.Attempt.String(), Account: r.Project, Mailbox: f.MailboxID.String(), Host: f.Host, Port: uint32(f.Port), User: f.Username, Password: string(password), //nolint:gosec // one of two
	}}}, 0)
	if err != nil {
		return false, nil //nolint:nilerr // the server is off, or busy: it is asked again
	}
	switch bad := resp.GetError(); {
	case bad.GetCode() == agentv1.AgentError_CODE_BUSY:
		return false, nil
	case bad.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
		return false, s.fetchFailed(ctx, f, oldFetchAgent)
	case bad != nil:
		return false, s.fetchFailed(ctx, f, bad.GetMessage())
	case resp.GetStartFetch() == nil:
		return false, nil
	}
	now := s.cfg.Now()
	return true, q.MailFetchBegan(ctx, db.MailFetchBeganParams{MailboxID: f.MailboxID, Attempt: f.Attempt, Now: &now})
}

func (s *Service) followFetch(ctx context.Context, r db.OpenMailFetchesRow) error {
	q, f, now := s.store.Queries(), r.MailFetch, s.cfg.Now()
	if f.BeganAt != nil && now.Sub(*f.BeganAt) > fetchLostAfter {
		return s.fetchFailed(ctx, f, "The server did not say what became of it")
	}
	resp, err := s.ask(ctx, r.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadFetch{ReadFetch: &agentv1.ReadFetchRequest{Id: f.Attempt.String()}}}, 0)
	if err != nil {
		return nil //nolint:nilerr // as above
	}
	got := resp.GetReadFetch()
	switch {
	case resp.GetError().GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		// Its agent began anew. Dovecot goes on where it was.
		return q.MailFetchLost(ctx, db.MailFetchLostParams{MailboxID: f.MailboxID, Attempt: f.Attempt, Now: &now})
	case got == nil:
		return nil
	case got.GetResult() == nil:
		return q.SetMailFetchProgress(ctx, db.SetMailFetchProgressParams{MailboxID: f.MailboxID, Attempt: f.Attempt, At: got.GetAt(), BytesRead: int64(got.GetBytes())}) //nolint:gosec // a size
	case got.GetResult().GetProblem() != "":
		s.log.InfoContext(ctx, "mail could not be fetched", "project", r.Project, "mailbox", f.MailboxID, "problem", got.GetResult().GetProblem())
		return s.fetchFailed(ctx, f, got.GetResult().GetProblem())
	}
	res := got.GetResult()
	_, err = q.MailFetchDone(ctx, db.MailFetchDoneParams{
		MailboxID: f.MailboxID, Attempt: f.Attempt, NextAt: nextFetch(f, now), Now: &now, Messages: int64(res.GetMessages()), There: int64(res.GetThere()), Same: res.GetSame(), //nolint:gosec // counts
	})
	return err
}
