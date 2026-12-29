// SPDX-License-Identifier: AGPL-3.0-only

// Package hooks tells programs of others what happened (ADR-0057, decisions 19 to 26): they ask for a
// list, or have an address called, which is a webhook. Triggers of the database write what happened,
// in the transaction of the change itself.
package hooks

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1/programv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	mostHooks   = 20
	longestName = 60
	longestURL  = 1000
	// usualEvents and mostEvents are how many events a program gets at once.
	usualEvents, mostEvents = 100, 1000
	deliveriesOnPage        = 25
	// secretBefore is how a secret begins, by Standard Webhooks, and secretBytes how long it is.
	secretBefore = "whsec_"
	secretBytes  = 32
	// bothSecrets is for how long the old one counts, too.
	bothSecrets = 24 * time.Hour
	// rememberFor is how long programs can ask for what happened.
	rememberFor = 30 * 24 * time.Hour
)

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// PublicURL is the panel's address.
	PublicURL string
	// Keyring seals the secrets.
	Keyring *secrets.Keyring
	// Tell has an email sent to the owners, or to those of a reseller, as notices.Service.TellOwners does.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error)
	// Reach says what can be called; nil for what is right for a server on the internet. Tests have
	// their own.
	Reach Reach
	// Trust is whose certificates count; nil for the system's.
	Trust *tls.Config
	// Patience is how long a try can take; 0 for 15 seconds.
	Patience time.Duration
}

// Service serves the EventService and the HookService, and sends what happened.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger

	mu sync.Mutex
	// busy are the addresses to which something is sent now.
	busy map[uuid.UUID]bool
}

var (
	_ programv1connect.EventServiceHandler = (*Service)(nil)
	_ programv1connect.HookServiceHandler  = (*Service)(nil)
)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Reach == nil {
		cfg.Reach = inside.Reach
	}
	if cfg.Patience == 0 {
		cfg.Patience = longestTry
	}
	return &Service{store: st, cfg: cfg, log: log, busy: map[uuid.UUID]bool{}}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	programv1connect.RegisterEventServiceHandler(server, s)
	programv1connect.RegisterHookServiceHandler(server, s)
}

var (
	errNoHook     = connect.NewError(connect.CodeNotFound, "there is no such webhook")
	errNoDelivery = connect.NewError(connect.CodeNotFound, "it is not there any more: what was sent is kept for 30 days")
	errNoEvent    = connect.NewError(connect.CodeNotFound, "the event with this ID is not there any more, so you may have missed some: they are kept for 30 days. Look anew at what you follow, and ask without an ID")
	errName       = connect.NewError(connect.CodeInvalidArgument, "give it a name of at most 60 letters")
	errTaken      = connect.NewError(connect.CodeAlreadyExists, "another webhook has this name")
	errHostOnly   = connect.NewError(connect.CodePermissionDenied, "only an owner of the installation looks after its webhooks")
	errInside     = connect.NewError(connect.CodePermissionDenied, "your webhook has to be on the internet: only your host can have one in the network of this server")
	errStopped    = connect.NewError(connect.CodePermissionDenied, "your host has turned off programs for its customers, and with them your webhooks")
	errMost       = connect.NewError(connect.CodeFailedPrecondition, "there are 20 webhooks already")
	errURL        = connect.NewError(connect.CodeInvalidArgument, "write the whole address, such as https://books.example.com/innkeeper. It has to begin with https://")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

func (s *Service) record(ctx context.Context, q *db.Queries, action string, h db.Hook, details map[string]string) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if details == nil {
		details = map[string]string{}
	}
	details["name"] = h.Name
	ip := auth.PeerAddr(ctx)
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hook", TargetID: h.ID.String(), Details: details})
	return err
}

// caller returns who calls, if they look after the webhooks of a reseller, or of the host. That they do for a
// reseller was checked before the call came here.
func caller(ctx context.Context, reseller *uuid.UUID) (*auth.Principal, error) {
	p, ok := auth.PrincipalFrom(ctx)
	switch {
	case !ok:
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	case reseller == nil && !p.Can(auth.PermStaffManage):
		return nil, errHostOnly
	}
	return p, nil
}

// resellerOf reads the ID of a reseller in a request; nil for the host.
func resellerOf(id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	r, err := uuid.Parse(id)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	}
	return &r, nil
}

func at(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func text(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func event(h db.Happening) *programv1.Event {
	return &programv1.Event{Id: h.ID.String(), Type: h.Kind, Timestamp: timestamppb.New(h.At), Data: &programv1.EventData{Id: h.SubjectID.String(), CustomerId: text(h.CustomerID), ProjectId: text(h.ProjectID)}}
}

// ReadEvents implements the EventService.
func (s *Service) ReadEvents(ctx context.Context, req *programv1.ReadEventsRequest) (*programv1.ReadEventsResponse, error) {
	reseller, err := resellerOf(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	q, after := s.store.Queries(), int64(0)
	if req.GetAfter() != "" {
		id, err := uuid.Parse(req.GetAfter())
		if err != nil {
			return nil, errNoEvent
		}
		last, err := q.GetHappening(ctx, id)
		if store.IsNotFound(err) {
			return nil, errNoEvent
		} else if err != nil {
			return nil, s.fail(ctx, "find an event", err)
		}
		after = last.N.Int64
	}
	most := int32(usualEvents)
	if req.GetMost() > 0 {
		most = int32(min(req.GetMost(), mostEvents)) //nolint:gosec // bounded
	}
	rows, err := q.ListHappenings(ctx, db.ListHappeningsParams{After: after, ResellerID: reseller, Most: most + 1})
	if err != nil {
		return nil, s.fail(ctx, "list events", err)
	}
	out := &programv1.ReadEventsResponse{More: len(rows) > int(most)}
	for _, h := range rows[:min(len(rows), int(most))] {
		out.Events = append(out.Events, event(h))
	}
	return out, nil
}

var stops = map[string]programv1.HookStop{"staff": programv1.HookStop_HOOK_STOP_STAFF, "failed": programv1.HookStop_HOOK_STOP_FAILED, "gone": programv1.HookStop_HOOK_STOP_GONE}

func (s *Service) message(r db.ListHooksRow) *programv1.Hook {
	h := r.Hook
	out := &programv1.Hook{
		Id: h.ID.String(), Name: h.Name, Url: h.Url, Types: h.Kinds, Inside: h.Inside, MadeAt: timestamppb.New(h.CreatedAt), MadeBy: r.Maker,
		WorkedAt: at(h.WorkedAt), FailingSince: at(h.FailingSince), Stop: stops[h.StoppedFor], StoppedAt: at(h.StoppedAt),
		Waiting: uint32(r.Waiting), Failed: uint32(r.Failed), //nolint:gosec // counts
	}
	if h.OldUntil != nil && h.OldUntil.After(s.cfg.Now()) {
		out.OldSecretUntil = timestamppb.New(*h.OldUntil)
	}
	return out
}

// ListHooks implements the HookService.
func (s *Service) ListHooks(ctx context.Context, req *programv1.ListHooksRequest) (*programv1.ListHooksResponse, error) {
	reseller, err := resellerOf(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	if _, err := caller(ctx, reseller); err != nil {
		return nil, err
	}
	rows, err := s.store.Queries().ListHooks(ctx, db.ListHooksParams{ResellerID: reseller})
	if err != nil {
		return nil, s.fail(ctx, "list webhooks", err)
	}
	out := &programv1.ListHooksResponse{Most: mostHooks}
	for _, r := range rows {
		out.Hooks = append(out.Hooks, s.message(r))
	}
	for _, k := range kinds {
		out.Types = append(out.Types, &programv1.EventType{Id: k.ID, About: k.About})
	}
	return out, nil
}

// one returns a webhook as the API has it.
func (s *Service) one(ctx context.Context, q *db.Queries, id uuid.UUID) (*programv1.Hook, error) {
	rows, err := q.ListHooks(ctx, db.ListHooksParams{ID: &id})
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, errNoHook
	}
	return s.message(rows[0]), nil
}

// wish is what somebody wants of a webhook.
type wish struct {
	name, url string
	kinds     []string
}

func wished(req interface {
	GetName() string
	GetUrl() string
	GetTypes() []string
},
) (wish, error) {
	w := wish{name: strings.Join(strings.Fields(req.GetName()), " "), url: strings.TrimSpace(req.GetUrl()), kinds: []string{}}
	if w.name == "" || !utf8.ValidString(w.name) || utf8.RuneCountInString(w.name) > longestName || strings.ContainsFunc(w.name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return w, errName
	}
	u, err := url.Parse(w.url)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Fragment != "" || len(w.url) > longestURL || !strings.HasPrefix(w.url, "https://") || strings.ContainsFunc(w.url, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return w, errURL
	}
	if u.User != nil {
		return w, connect.NewError(connect.CodeInvalidArgument, "leave out the password in the address: the secret says that it is us")
	}
	for _, k := range req.GetTypes() {
		if !isKind(k) {
			return w, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("there is no event %q", k))
		}
		if !slices.Contains(w.kinds, k) {
			w.kinds = append(w.kinds, k)
		}
	}
	return w, nil
}

// host is what the audit log has of an address: the rest can be a secret, as with many services.
func host(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Host
}

func about(id uuid.UUID) []byte { return []byte("webhook secret " + id.String()) }

func (s *Service) newSecret(id uuid.UUID) (shown string, sealed []byte, err error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	sealed, err = s.cfg.Keyring.Seal(b, about(id))
	return secretBefore + base64.StdEncoding.EncodeToString(b), sealed, err
}

// CreateHook implements the HookService.
func (s *Service) CreateHook(ctx context.Context, req *programv1.CreateHookRequest) (*programv1.CreateHookResponse, error) {
	w, err := wished(req)
	if err != nil {
		return nil, err
	}
	reseller, err := resellerOf(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	p, err := caller(ctx, reseller)
	if err != nil {
		return nil, err
	}
	if reseller != nil && req.GetInside() {
		return nil, errInside
	}
	out := &programv1.CreateHookResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if reseller != nil {
			// Two at once wait for each other here.
			if _, err := q.LockReseller(ctx, *reseller); err != nil {
				return err
			}
			if can, err := q.CustomersHavePrograms(ctx); err != nil || !can {
				return errors.Join(err, errStopped)
			}
		}
		n, err := q.CountHooks(ctx, reseller)
		if err != nil {
			return err
		}
		if n >= mostHooks {
			return errMost
		}
		id := uuid.New()
		secret, sealed, err := s.newSecret(id)
		if err != nil {
			return err
		}
		h, err := q.InsertHook(ctx, db.InsertHookParams{ID: id, Name: w.name, Url: w.url, Kinds: w.kinds, Inside: req.GetInside(), ResellerID: reseller, Secret: sealed, CreatedBy: &p.UserID, Now: s.cfg.Now()})
		if store.IsUniqueViolation(err) {
			return errTaken
		} else if err != nil {
			return err
		}
		if err := s.record(ctx, q, audit.ActionHookCreated, h, details(h)); err != nil {
			return err
		}
		out.Secret = secret
		out.Hook, err = s.one(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "make a webhook", err)
	}
	return out, nil
}

func details(h db.Hook) map[string]string {
	d := map[string]string{"to": host(h.Url), "events": "all"}
	if len(h.Kinds) > 0 {
		d["events"] = strings.Join(h.Kinds, ", ")
	}
	if h.Inside {
		d["private_network"] = "allowed"
	}
	return d
}

// change does something with a webhook, and returns it as it is then.
func (s *Service) change(ctx context.Context, doing, id string, f func(q *db.Queries, h db.Hook) error) (*programv1.Hook, error) {
	var out *programv1.Hook
	which, err := uuid.Parse(id)
	if err != nil {
		return nil, errNoHook
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		h, err := q.LockHook(ctx, which)
		if store.IsNotFound(err) {
			return errNoHook
		} else if err != nil {
			return err
		}
		if _, err := caller(ctx, h.ResellerID); err != nil {
			return err
		}
		if err := f(q, h); err != nil {
			return err
		}
		out, err = s.one(ctx, q, which)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, doing, err)
	}
	return out, nil
}

// ChangeHook implements the HookService.
func (s *Service) ChangeHook(ctx context.Context, req *programv1.ChangeHookRequest) (*programv1.ChangeHookResponse, error) {
	w, err := wished(req)
	if err != nil {
		return nil, err
	}
	h, err := s.change(ctx, "change a webhook", req.GetId(), func(q *db.Queries, h db.Hook) error {
		if h.Name == w.name && h.Url == w.url && slices.Equal(h.Kinds, w.kinds) && h.Inside == req.GetInside() {
			return nil
		}
		if h.ResellerID != nil && req.GetInside() {
			return errInside
		}
		if err := q.ChangeHook(ctx, db.ChangeHookParams{ID: h.ID, Name: w.name, Url: w.url, Kinds: w.kinds, Inside: req.GetInside()}); store.IsUniqueViolation(err) {
			return errTaken
		} else if err != nil {
			return err
		}
		h.Name, h.Url, h.Kinds, h.Inside = w.name, w.url, w.kinds, req.GetInside()
		return s.record(ctx, q, audit.ActionHookChanged, h, details(h))
	})
	if err != nil {
		return nil, err
	}
	return &programv1.ChangeHookResponse{Hook: h}, nil
}

// NewHookSecret implements the HookService.
func (s *Service) NewHookSecret(ctx context.Context, req *programv1.NewHookSecretRequest) (*programv1.NewHookSecretResponse, error) {
	out := &programv1.NewHookSecretResponse{}
	h, err := s.change(ctx, "give a webhook another secret", req.GetId(), func(q *db.Queries, h db.Hook) error {
		secret, sealed, err := s.newSecret(h.ID)
		if err != nil {
			return err
		}
		if err := q.SetHookSecret(ctx, db.SetHookSecretParams{ID: h.ID, Secret: sealed, OldUntil: s.cfg.Now().Add(bothSecrets)}); err != nil {
			return err
		}
		out.Secret = secret
		return s.record(ctx, q, audit.ActionHookSecret, h, nil)
	})
	if err != nil {
		return nil, err
	}
	out.Hook = h
	return out, nil
}

// StopHook implements the HookService.
func (s *Service) StopHook(ctx context.Context, req *programv1.StopHookRequest) (*programv1.StopHookResponse, error) {
	h, err := s.change(ctx, "stop a webhook", req.GetId(), func(q *db.Queries, h db.Hook) error {
		if n, err := q.StopHook(ctx, db.StopHookParams{ID: h.ID, Now: s.cfg.Now(), Why: "staff"}); err != nil || n == 0 {
			return err
		}
		return s.record(ctx, q, audit.ActionHookStopped, h, nil)
	})
	if err != nil {
		return nil, err
	}
	return &programv1.StopHookResponse{Hook: h}, nil
}

// LetHookGoOn implements the HookService.
func (s *Service) LetHookGoOn(ctx context.Context, req *programv1.LetHookGoOnRequest) (*programv1.LetHookGoOnResponse, error) {
	h, err := s.change(ctx, "let a webhook go on", req.GetId(), func(q *db.Queries, h db.Hook) error {
		if n, err := q.LetHookGoOn(ctx, h.ID); err != nil || n == 0 {
			return err
		}
		return s.record(ctx, q, audit.ActionHookGoesOn, h, nil)
	})
	if err != nil {
		return nil, err
	}
	return &programv1.LetHookGoOnResponse{Hook: h}, nil
}

// RemoveHook implements the HookService.
func (s *Service) RemoveHook(ctx context.Context, req *programv1.RemoveHookRequest) (*programv1.RemoveHookResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoHook
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		h, err := q.LockHook(ctx, id)
		if store.IsNotFound(err) {
			return errNoHook
		} else if err != nil {
			return err
		}
		if _, err := caller(ctx, h.ResellerID); err != nil {
			return err
		}
		if err := q.RemoveHook(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, q, audit.ActionHookRemoved, h, map[string]string{"to": host(h.Url)})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a webhook", err)
	}
	return &programv1.RemoveHookResponse{}, nil
}
