// SPDX-License-Identifier: AGPL-3.0-only

// Package updates tells of newer releases of Innkeeper, and has the servers
// install them (ADR-0033). Once a day the control plane asks GitHub which
// releases there are. The question has nothing in it about the installation.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	updatev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1/updatev1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/updates/release"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// lookEvery is how often releases are asked for, and againAfter how long
	// after a question without an answer.
	lookEvery  = 24 * time.Hour
	againAfter = time.Hour
	// tick is how often it is seen whether it is time.
	tick = 5 * time.Minute
	// notBefore is the least time between two questions, whoever asks.
	notBefore = 10 * time.Second
	// remindAfter is when an email tells again of the same release.
	remindAfter = 7 * 24 * time.Hour

	topic = "updates"
	pages = "https://github.com/" + release.Repository + "/releases"
)

// Config configures the service.
type Config struct {
	// Version is the one that runs.
	Version string
	// API is where releases are listed, as GitHub's interface does, and
	// Downloads where their files are, in a folder for each tag. Empty means
	// GitHub.
	API, Downloads string
	// Client asks; nil means one with a limit of its own.
	Client *http.Client
	// Now is the clock.
	Now func() time.Time
	// Notify writes to those of the staff who want to hear of updates once tx
	// commits, and reports false if it has no way to; nil never does.
	Notify func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error)
	// PublicURL is the panel's address, for links in what it writes.
	PublicURL string

	// Ask asks a server; nil if no update is to be installed from here.
	Ask func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)
	// BackedUp reports whether Innkeeper has a place for its backups. BackUp
	// adds a backup of itself, or returns the one that goes on; nil without a
	// place. BackupEnded reports whether that is over, and what went wrong.
	BackedUp    func(ctx context.Context, q *db.Queries) (bool, error)
	BackUp      func(ctx context.Context, q *db.Queries, by uuid.UUID) (*uuid.UUID, error)
	BackupEnded func(ctx context.Context, id uuid.UUID) (ended bool, problem string, err error)
	WakeBackups func()
	// Also is done when somebody has the releases looked for now: to ask for what else comes from there. It may be nil.
	Also func(ctx context.Context) error
	// Changing is a file that is there while this server is being updated;
	// empty for never.
	Changing string
}

// Service serves innkeeper.update.v1.UpdateService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// asking is held while releases are asked for.
	asking sync.Mutex

	wake chan struct{} // there is a run
	// awaited is the server that is to connect for its turn, since when.
	awaited      uuid.UUID
	awaitedSince time.Time
}

var _ updatev1connect.UpdateServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.API == "" {
		cfg.API = "https://api.github.com/repos/" + release.Repository + "/releases?per_page=30"
	}
	if cfg.Downloads == "" {
		cfg.Downloads = pages + "/download"
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.WakeBackups == nil {
		cfg.WakeBackups = func() {}
	}
	return &Service{store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1)}
}

// Register adds the service to a server.
func (s *Service) Register(server *connect.Server) {
	updatev1connect.RegisterUpdateServiceHandler(server, s)
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

// Run asks for releases once a day, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	// Not all installations at once, such as after an update.
	wait := time.Minute + rand.N(9*time.Minute) //nolint:gosec // no secret
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = tick
		if err := s.Turn(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look for updates", "error", err)
		}
	}
}

// Turn asks for releases if it is time to, and writes an email if one mends a
// security problem.
func (s *Service) Turn(ctx context.Context) error {
	u, err := s.store.Queries().GetUpdates(ctx)
	if err != nil {
		return err
	}
	if s.due(u) {
		if err := s.look(ctx); err != nil {
			return err
		}
	}
	return s.tell(ctx)
}

func (s *Service) due(u db.Update) bool {
	switch {
	case !u.Daily:
		return false
	case u.AskedAt == nil:
		return true
	case u.Problem != "" || u.LookedAt == nil:
		return s.now().Sub(*u.AskedAt) >= againAfter
	}
	return s.now().Sub(*u.LookedAt) >= lookEvery
}

// look asks for releases and writes down what it found, or why it did not.
func (s *Service) look(ctx context.Context) error {
	s.asking.Lock()
	defer s.asking.Unlock()
	q := s.store.Queries()
	u, err := q.GetUpdates(ctx)
	if err != nil {
		return err
	}
	if u.AskedAt != nil && s.now().Sub(*u.AskedAt).Abs() < notBefore {
		return nil // somebody has just asked
	}
	newest, err := s.find(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var why *problem
	if errors.As(err, &why) {
		s.log.WarnContext(ctx, "could not look for updates", "problem", why.text, "error", why.cause)
		return q.SetUpdatesFailed(ctx, db.SetUpdatesFailedParams{Now: s.now(), Problem: why.text})
	}
	if err != nil {
		return err
	}
	var data []byte
	if newest != nil {
		if data, err = json.Marshal(newest); err != nil {
			return err
		}
	}
	return q.SetUpdatesFound(ctx, db.SetUpdatesFoundParams{Now: s.now(), Newest: data})
}

// newer returns the release that was found, if it is newer than what runs: an
// update may have been installed since.
func (s *Service) newer(u db.Update) (*release.Release, error) {
	if len(u.Newest) == 0 {
		return nil, nil
	}
	r := &release.Release{}
	if err := json.Unmarshal(u.Newest, r); err != nil {
		return nil, fmt.Errorf("read the newest release: %w", err)
	}
	if !newerThan(r.Version, s.cfg.Version) {
		return nil, nil
	}
	return r, nil
}

// Waiting returns the version that waits to be installed; empty for none. mends says that
// it closes a hole in what runs.
func (s *Service) Waiting(ctx context.Context) (version string, mends bool, err error) {
	u, err := s.store.Queries().GetUpdates(ctx)
	if err != nil {
		return "", false, err
	}
	r, err := s.newer(u)
	if err != nil || r == nil {
		return "", false, err
	}
	return r.Version, len(r.Mends(s.cfg.Version)) > 0, nil
}

// newerThan reports whether a release comes after what runs. Anything does
// after a build that has no version.
func newerThan(r, runs string) bool {
	if !version.Valid(runs) {
		return version.Valid(r)
	}
	c, err := version.Compare(r, runs)
	return err == nil && c > 0
}

// tell writes an email once about a release that mends a security problem of
// what runs, and again every week until it is installed.
func (s *Service) tell(ctx context.Context) error {
	if s.cfg.Notify == nil {
		return nil
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		u, err := q.LockUpdates(ctx)
		if err != nil {
			return err
		}
		r, err := s.newer(u)
		if err != nil || r == nil {
			return err
		}
		mends := r.Mends(s.cfg.Version)
		if len(mends) == 0 {
			return nil
		}
		n, err := q.LockNotice(ctx, db.LockNoticeParams{Topic: topic})
		if err != nil {
			return err
		}
		now := s.now()
		if u.Told == r.Version && n.ToldAt != nil && now.Sub(*n.ToldAt) < remindAfter {
			return nil
		}
		subject, text := s.write(r, mends)
		sent, err := s.cfg.Notify(ctx, tx, q, subject, text)
		if err != nil || !sent {
			return err // without a relay, it is told once there is one
		}
		if err := q.SetUpdatesTold(ctx, r.Version); err != nil {
			return err
		}
		return q.SetNotice(ctx, db.SetNoticeParams{Topic: topic, ToldAt: &now})
	})
}

// write writes the email.
func (s *Service) write(r *release.Release, mends []string) (subject, text string) {
	what := "a security problem"
	if len(mends) > 1 {
		what = fmt.Sprintf("%d security problems", len(mends))
	}
	subject = fmt.Sprintf("Update Innkeeper: version %s fixes %s", r.Version, what)
	var b strings.Builder
	fmt.Fprintf(&b, "Innkeeper %s is available. It fixes %s that your version, %s, has:\n\n", r.Version, what, s.cfg.Version)
	for _, m := range mends {
		b.WriteString("- " + m + "\n")
	}
	fmt.Fprintf(&b, "\nWhat else it changes, and how to update: %s/console/updates\n\n"+
		"You get one email a week until you have updated.\n", s.cfg.PublicURL)
	return subject, b.String()
}

// GetUpdates says which version runs, and whether there is a newer one.
func (s *Service) GetUpdates(ctx context.Context, _ *updatev1.GetUpdatesRequest) (*updatev1.GetUpdatesResponse, error) {
	u, err := s.updates(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read the updates", err)
	}
	return &updatev1.GetUpdatesResponse{Updates: u}, nil
}

// LookForUpdates asks for the releases now.
func (s *Service) LookForUpdates(ctx context.Context, _ *updatev1.LookForUpdatesRequest) (*updatev1.LookForUpdatesResponse, error) {
	if err := s.look(ctx); err != nil {
		return nil, s.fail(ctx, "look for updates", err)
	}
	if s.cfg.Also != nil {
		// It is not worth a long wait, and not lost if the page is closed.
		also, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err := s.cfg.Also(also); err != nil {
			s.log.WarnContext(ctx, "could not ask for what else comes with releases", "error", err)
		}
	}
	u, err := s.updates(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read the updates", err)
	}
	return &updatev1.LookForUpdatesResponse{Updates: u}, nil
}

// SetDailyLook has the control plane ask for releases once a day, or not.
func (s *Service) SetDailyLook(ctx context.Context, req *updatev1.SetDailyLookRequest) (*updatev1.SetDailyLookResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.SetUpdatesDaily(ctx, req.GetDaily()); store.IsNotFound(err) {
			return nil // it is so already
		} else if err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionDailyLookChanged, ActorUserID: &p.UserID, ActorIP: &ip, Details: map[string]string{"daily": fmt.Sprint(req.GetDaily())},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "change the daily look for updates", err)
	}
	u, err := s.updates(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read the updates", err)
	}
	return &updatev1.SetDailyLookResponse{Updates: u}, nil
}

var kinds = map[string]updatev1.ChangeKind{
	release.Breaking: updatev1.ChangeKind_CHANGE_KIND_BREAKING, release.Feature: updatev1.ChangeKind_CHANGE_KIND_FEATURE,
	release.Fix: updatev1.ChangeKind_CHANGE_KIND_FIX,
}

func (s *Service) updates(ctx context.Context) (*updatev1.Updates, error) {
	u, err := s.store.Queries().GetUpdates(ctx)
	if err != nil {
		return nil, err
	}
	out := &updatev1.Updates{Version: s.cfg.Version, Daily: u.Daily, Problem: u.Problem}
	if u.LookedAt != nil {
		out.LookedAt = timestamppb.New(*u.LookedAt)
	}
	if err := s.addRun(ctx, out); err != nil {
		return nil, err
	}
	r, err := s.newer(u)
	if err != nil || r == nil {
		return out, err
	}
	out.Newer = &updatev1.Release{
		Version: r.Version, Date: r.Date, Url: pages + "/tag/v" + r.Version, Mends: r.Mends(s.cfg.Version),
		From: r.From, TooFar: r.From != "" && newerThan(r.From, s.cfg.Version) && version.Valid(s.cfg.Version),
	}
	for _, c := range r.Changes {
		out.Newer.Changes = append(out.Newer.Changes, &updatev1.Change{Kind: kinds[c.Kind], Text: c.Text})
	}
	return out, nil
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return err
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
