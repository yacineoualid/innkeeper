// SPDX-License-Identifier: AGPL-3.0-only

// Package setup keeps the answers to the setup wizard and the setup
// profile, and finishes setup (ADR-0014). The first administrator is made
// by package identity; everything after that is here.
package setup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Names of the stored secrets.
const (
	SecretS3   = "s3_secret_key" //nolint:gosec // a name, not a credential
	SecretAI   = "ai_key"
	SecretSMTP = "smtp_password" //nolint:gosec // a name, not a credential
)

// Config configures the service. Nil functions mean the real system.
type Config struct {
	// PublicURL is the control plane's public URL; its host is offered as
	// the panel's domain.
	PublicURL string
	// Events receives EventChanged when the answers change or setup
	// finishes; nil publishes nothing.
	Events Publisher
	// Now is the clock.
	Now func() time.Time
	// Hostname returns the server's host name.
	Hostname func() (string, error)
	// InterfaceAddrs lists the server's interface addresses.
	InterfaceAddrs func() ([]net.Addr, error)
	// Resolver looks up DNS records for the email checks.
	Resolver Resolver
	// Dial opens connections for the email checks.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// TryBackups has the server try a place for backups before it is saved in
	// the console; its error is for people. Unless required is set, a server
	// that is not connected is no error. nil tries nothing.
	TryBackups func(ctx context.Context, b *setupv1.Backups, s3Secret string, required bool) error
	// TryWatchdog calls a watchdog once before its address is saved, and returns
	// what went wrong, for people.
	TryWatchdog func(ctx context.Context, address string) string
	// SendTestEmail sends a test email to an address, through the relay in the
	// settings; its error is for people.
	SendTestEmail func(ctx context.Context, address string) error
}

// Service implements the signed-in part of innkeeper.setup.v1.SetupService
// (see identity.Wizard) and the unattended answers.
// EventChanged is published, in the same transaction, when setup's answers
// change or setup finishes. Its subject is "setup"; Data["changed"] lists
// the top-level answers that changed.
const EventChanged = "setup.changed"

// Publisher adds events to a transaction; *jobs.Runner is one.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
}

// publish sends EventChanged, if there is anywhere to send it.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, changed []string) error {
	if s.cfg.Events == nil {
		return nil
	}
	return s.cfg.Events.Publish(ctx, tx, jobs.Event{
		Type: EventChanged, Subject: "setup", Data: map[string]string{"changed": strings.Join(changed, ",")},
	})
}

// ACMEEmail returns the contact email for certificate authorities from the
// stored answers; empty if there is none yet.
func ACMEEmail(ctx context.Context, q *db.Queries) (string, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	return a.GetIdentity().GetAcmeEmail(), nil
}

// Hostname returns the main server's host name from the stored answers; empty if
// it has none.
func Hostname(ctx context.Context, q *db.Queries) (string, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	return a.GetIdentity().GetHostname(), nil
}

// PublicAddresses returns the server's public addresses from the stored
// answers; each is empty if not given.
func PublicAddresses(ctx context.Context, q *db.Queries) (ipv4, ipv6 string, err error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return "", "", fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return "", "", fmt.Errorf("read the setup answers: %w", err)
	}
	return a.GetIdentity().GetPublicIpv4(), a.GetIdentity().GetPublicIpv6(), nil
}

// NameServers returns the names of the installation's own name servers, for the
// domains whose DNS is here (ADR-0036); none if it has none.
func NameServers(ctx context.Context, q *db.Queries) ([]string, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, fmt.Errorf("read the setup answers: %w", err)
	}
	if a.GetIdentity().GetNameservers() != setupv1.Nameservers_NAMESERVERS_OWN {
		return nil, nil
	}
	return a.GetIdentity().GetNameserverNames(), nil
}

// BackupAnswers returns the stored answers on backups; never nil.
func BackupAnswers(ctx context.Context, q *db.Queries) (*setupv1.Backups, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, fmt.Errorf("read the setup answers: %w", err)
	}
	if a.GetBackups() == nil {
		return &setupv1.Backups{}, nil
	}
	return a.GetBackups(), nil
}

// S3Secret opens the stored secret key of the bucket for backups; empty if
// there is none.
func S3Secret(ctx context.Context, q *db.Queries, keyring *secrets.Keyring) (string, error) {
	sealed, err := q.GetSettingsSecret(ctx, SecretS3)
	if store.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the bucket's secret key: %w", err)
	}
	b, err := keyring.Open(sealed, secretAAD(SecretS3))
	if err != nil {
		return "", fmt.Errorf("open the bucket's secret key: %w", err)
	}
	return string(b), nil
}

// AI returns the provider of AI in the stored answers, never nil, and its key; empty if
// there is none.
func AI(ctx context.Context, q *db.Queries, keyring *secrets.Keyring) (*setupv1.AISettings, string, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, "", fmt.Errorf("read the setup answers: %w", err)
	}
	ai := a.GetAi()
	if ai == nil {
		ai = &setupv1.AISettings{}
	}
	sealed, err := q.GetSettingsSecret(ctx, SecretAI)
	if store.IsNotFound(err) {
		return ai, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read the key of the provider of AI: %w", err)
	}
	b, err := keyring.Open(sealed, secretAAD(SecretAI))
	if err != nil {
		return nil, "", fmt.Errorf("open the key of the provider of AI: %w", err)
	}
	return ai, string(b), nil
}

// otherAI reports whether another provider, or the same at another address, is to be asked.
func otherAI(old, now *setupv1.AISettings) bool {
	return old.GetProvider() != now.GetProvider() || now.GetProvider() == setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE && old.GetBaseUrl() != now.GetBaseUrl()
}

type Service struct {
	store      *store.Store
	keyring    *secrets.Keyring
	cfg        Config
	log        *slog.Logger
	publicHost string
	checking   atomic.Bool
	sending    atomic.Bool
}

// New returns the service. keyring seals the secrets; it may be nil for
// commands that store no secret.
func New(st *store.Store, keyring *secrets.Keyring, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Hostname == nil {
		cfg.Hostname = os.Hostname
	}
	if cfg.InterfaceAddrs == nil {
		cfg.InterfaceAddrs = net.InterfaceAddrs
	}
	if cfg.Resolver == nil {
		cfg.Resolver = net.DefaultResolver
	}
	if cfg.Dial == nil {
		cfg.Dial = (&net.Dialer{}).DialContext
	}
	host := ""
	if u, err := url.Parse(cfg.PublicURL); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	return &Service{store: st, keyring: keyring, cfg: cfg, log: log, publicHost: host}
}

// panelName is the host name of the panel's address; empty if it has none, such
// as behind an SSH tunnel.
func (s *Service) panelName() string {
	if n, err := hostName("", s.publicHost); err == nil {
		return n
	}
	return ""
}

// Actor is who changes the answers, for the audit log.
type Actor struct {
	UserID *uuid.UUID
	IP     *netip.Addr
	// Source is "console" or "cli".
	Source string
}

func actorOf(ctx context.Context) (Actor, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return Actor{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	return Actor{UserID: &p.UserID, IP: &ip, Source: "console"}, nil
}

var (
	errFinished = connect.NewError(connect.CodeFailedPrecondition, "setup is already finished")
	errFixed    = connect.NewError(connect.CodeFailedPrecondition,
		"the purpose, the hosting model and this server's roles are fixed once setup is finished")
	errBusy = connect.NewError(connect.CodeAborted, "the email checks are already running; try again in a moment")
)

var answersJSON = protojson.MarshalOptions{UseProtoNames: true}

func readAnswers(b []byte) (*setupv1.SetupAnswers, error) {
	a := &setupv1.SetupAnswers{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, a); err != nil {
		return nil, err
	}
	return a, nil
}

// Business returns what the setup asked about the host's business.
func Business(ctx context.Context, q *db.Queries) (*setupv1.Business, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return nil, err
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, err
	}
	return a.GetBusiness(), nil
}

// GetInstallation returns the profile and its features.
func (s *Service) GetInstallation(ctx context.Context, _ *setupv1.GetInstallationRequest) (*setupv1.GetInstallationResponse, error) {
	row, err := s.store.Queries().GetInstallation(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read installation", err)
	}
	p := parseProfile(row.Profile)
	return &setupv1.GetInstallationResponse{
		Profile:       p,
		SetupFinished: row.SetupFinishedAt != nil,
		Features:      Features(p),
	}, nil
}

// GetSetup returns the state of the wizard.
func (s *Service) GetSetup(ctx context.Context, _ *setupv1.GetSetupRequest) (*setupv1.GetSetupResponse, error) {
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read setup", err)
	}
	return &setupv1.GetSetupResponse{Setup: st}, nil
}

// SaveSetup stores the answers of a signed-in administrator.
func (s *Service) SaveSetup(ctx context.Context, req *setupv1.SaveSetupRequest) (*setupv1.SaveSetupResponse, error) {
	who, err := actorOf(ctx)
	if err != nil {
		return nil, err
	}
	in := Input{Answers: req.GetAnswers(), Secrets: req.GetSecrets(), Step: req.GetStep()}
	if err := s.Save(ctx, who, in); err != nil {
		return nil, s.fail(ctx, "save setup", err)
	}
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read setup", err)
	}
	return &setupv1.SaveSetupResponse{Setup: st}, nil
}

// CheckEmail runs the email health checks.
func (s *Service) CheckEmail(ctx context.Context, _ *setupv1.CheckEmailRequest) (*setupv1.CheckEmailResponse, error) {
	if !s.checking.CompareAndSwap(false, true) {
		return nil, errBusy
	}
	defer s.checking.Store(false)
	row, err := s.store.Queries().GetInstallation(ctx)
	if err != nil {
		return nil, s.fail(ctx, "read installation", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, s.fail(ctx, "read answers", err)
	}
	return &setupv1.CheckEmailResponse{Checks: s.emailChecks(ctx, a, s.detect())}, nil
}

// state builds the wizard's state from the database.
func (s *Service) state(ctx context.Context, q *db.Queries) (*setupv1.Setup, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return nil, err
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return nil, err
	}
	if a.Identity == nil {
		a.Identity = &setupv1.ServerIdentity{}
	}
	a.Identity.PanelDomain = s.panelName()
	set, err := secretsSet(ctx, q)
	if err != nil {
		return nil, err
	}
	emails, err := q.GetEmailStatus(ctx)
	if err != nil {
		return nil, err
	}
	watchdog, err := q.GetWatchdogStatus(ctx)
	if err != nil {
		return nil, err
	}
	st := &setupv1.Setup{
		Answers:  a,
		Profile:  ProfileOf(a.GetPurpose(), a.GetHostingModel()),
		Detected: s.detect(),
		Secrets:  set,
		Issues:   issues(a, set),

		EmailStatus:    &setupv1.EmailStatus{Problem: emails.Problem},
		WatchdogStatus: &setupv1.WatchdogStatus{Problem: watchdog.Problem},
	}
	if watchdog.CalledAt != nil {
		st.WatchdogStatus.CalledAt = timestamppb.New(*watchdog.CalledAt)
	}
	if emails.SentAt != nil {
		st.EmailStatus.SentAt = timestamppb.New(*emails.SentAt)
	}
	if emails.FailedAt != nil && emails.Problem != "" {
		st.EmailStatus.FailedAt = timestamppb.New(*emails.FailedAt)
	}
	if row.SetupFinishedAt != nil {
		st.Profile = parseProfile(row.Profile)
		st.FinishedAt = timestamppb.New(*row.SetupFinishedAt)
	}
	servers, err := q.ControlNodes(ctx)
	if err != nil {
		return nil, err
	}
	if len(servers) > 0 {
		n := servers[0]
		st.LocalServer = &setupv1.LocalServer{
			Id:     n.ID.String(),
			Name:   n.Name,
			Roles:  nodes.RoleEnums(n.Roles),
			Online: n.LastSeenAt != nil && s.cfg.Now().Sub(*n.LastSeenAt) < nodes.OnlineWindow,
		}
	}
	return st, nil
}

func secretsSet(ctx context.Context, q *db.Queries) (*setupv1.SecretsSet, error) {
	names, err := q.ListSettingsSecretNames(ctx)
	if err != nil {
		return nil, err
	}
	return &setupv1.SecretsSet{
		S3SecretKey: slices.Contains(names, SecretS3),
		AiKey:       slices.Contains(names, SecretAI),

		SmtpPassword: slices.Contains(names, SecretSMTP),
	}, nil
}

// Input is what Save stores.
type Input struct {
	// Answers replace the stored ones.
	Answers *setupv1.SetupAnswers
	// Secrets that are set are stored; an empty one is removed.
	Secrets *setupv1.SetupSecrets
	// Step is added to the done steps, if set.
	Step setupv1.SetupStep
	// MarkComplete marks done every step whose answers are complete, for
	// the unattended file.
	MarkComplete bool
}

// Save checks and stores answers and secrets. Once setup is finished, the
// purpose, hosting model and roles cannot change. It returns a *FieldError
// for an answer that is not valid.
func (s *Service) Save(ctx context.Context, who Actor, in Input) error {
	a, err := clean(in.Answers)
	if err != nil {
		return err
	}
	step, sec := in.Step, in.Secrets
	if step != setupv1.SetupStep_SETUP_STEP_UNSPECIFIED {
		if err := checkEnum("step", step); err != nil {
			return err
		}
		if !slices.Contains(a.GetDone(), step) {
			a.Done = append(a.Done, step)
			slices.Sort(a.Done)
		}
	}
	type secret struct{ name, value string }
	var toStore []secret
	if sec != nil && sec.S3SecretKey != nil {
		v, err := cleanSecret("s3_secret_key", sec.GetS3SecretKey())
		if err != nil {
			return err
		}
		toStore = append(toStore, secret{SecretS3, v})
	}
	if sec != nil && sec.AiKey != nil {
		v, err := cleanSecret("ai_key", sec.GetAiKey())
		if err != nil {
			return err
		}
		toStore = append(toStore, secret{SecretAI, v})
	}
	if sec != nil && sec.SmtpPassword != nil {
		v, err := cleanSecret("smtp_password", sec.GetSmtpPassword())
		if err != nil {
			return err
		}
		toStore = append(toStore, secret{SecretSMTP, v})
	}
	if len(toStore) > 0 && s.keyring == nil {
		return errors.New("no key-encryption key to seal secrets with")
	}
	if who.Source == "console" {
		if err := s.tryBackups(ctx, a, sec); err != nil {
			return err
		}
		if err := s.tryWatchdog(ctx, a); err != nil {
			return err
		}
	}

	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		old, err := readAnswers(row.Answers)
		if err != nil {
			return err
		}
		if row.SetupFinishedAt != nil && (a.GetPurpose() != old.GetPurpose() ||
			a.GetHostingModel() != old.GetHostingModel() || !slices.Equal(a.GetRoles(), old.GetRoles())) {
			return errFixed
		}
		relayChanged := !proto.Equal(old.GetEmail(), a.GetEmail()) || sec != nil && sec.SmtpPassword != nil
		if relayChanged {
			set, err := secretsSet(ctx, q)
			if err != nil {
				return err
			}
			forget, err := checkPassword(old.GetEmail(), a.GetEmail(), sec, set)
			if err != nil {
				return err
			}
			if forget {
				toStore = append(slices.DeleteFunc(toStore, func(s secret) bool { return s.name == SecretSMTP }), secret{SecretSMTP, ""})
			}
			if err := q.ForgetEmailProblem(ctx); err != nil {
				return err
			}
		}
		if otherAI(old.GetAi(), a.GetAi()) && sec.GetAiKey() == "" {
			// A key goes only to the provider that it was entered for: whoever may change
			// the settings cannot read it, nor have it sent to a server of theirs.
			toStore = append(slices.DeleteFunc(toStore, func(s secret) bool { return s.name == SecretAI }), secret{SecretAI, ""})
		}
		event := func(action string, details map[string]string) error {
			details["source"] = who.Source
			_, err := audit.Append(ctx, q, now, audit.Event{
				Action: action, ActorUserID: who.UserID, ActorIP: who.IP,
				TargetType: "installation", TargetID: "setup", Details: details,
			})
			return err
		}
		for _, sc := range toStore {
			if sc.value == "" {
				n, err := q.DeleteSettingsSecret(ctx, sc.name)
				if err != nil {
					return err
				}
				if n > 0 {
					if err := event(audit.ActionSetupSecretCleared, map[string]string{"name": sc.name}); err != nil {
						return err
					}
				}
				continue
			}
			sealed, err := s.keyring.Seal([]byte(sc.value), secretAAD(sc.name))
			if err != nil {
				return err
			}
			if err := q.PutSettingsSecret(ctx, db.PutSettingsSecretParams{Name: sc.name, Sealed: sealed, Now: now}); err != nil {
				return err
			}
			if err := event(audit.ActionSetupSecretSet, map[string]string{"name": sc.name}); err != nil {
				return err
			}
		}
		if in.MarkComplete {
			set, err := secretsSet(ctx, q)
			if err != nil {
				return err
			}
			a.Done = completeSteps(a, set)
		}
		changed := changedAreas(old, a)
		if len(changed) == 0 {
			if relayChanged {
				// The mail servers need the new password.
				return s.publish(ctx, tx, []string{"email"})
			}
			return nil
		}
		if slices.Contains(changed, "watchdog_url") {
			if err := q.ForgetWatchdog(ctx); err != nil {
				return err
			}
		}
		b, err := answersJSON.Marshal(a)
		if err != nil {
			return err
		}
		profile := row.Profile
		if row.SetupFinishedAt == nil {
			profile = profileID(ProfileOf(a.GetPurpose(), a.GetHostingModel()))
		}
		if err := q.SaveSetupAnswers(ctx, db.SaveSetupAnswersParams{Answers: b, Profile: profile, Now: now}); err != nil {
			return err
		}
		if color := a.GetBusiness().GetBrandColor(); color != old.GetBusiness().GetBrandColor() {
			if err := q.SetColorOfHost(ctx, db.SetColorOfHostParams{Color: color, Now: now}); err != nil {
				return err
			}
		}
		details := map[string]string{"changed": strings.Join(changed, ","), "profile": profile}
		if step != setupv1.SetupStep_SETUP_STEP_UNSPECIFIED {
			details["step"] = stepID(step)
		}
		if slices.Contains(changed, "email") {
			details["email_relay"] = a.GetEmail().GetHost() // empty for none
		}
		if err := event(audit.ActionSetupAnswersSaved, details); err != nil {
			return err
		}
		return s.publish(ctx, tx, changed)
	})
}

// tryBackups has the server try the place for backups in new answers, if it is
// another one, or has another key.
func (s *Service) tryBackups(ctx context.Context, a *setupv1.SetupAnswers, sec *setupv1.SetupSecrets) error {
	if s.cfg.TryBackups == nil {
		return nil
	}
	q := s.store.Queries()
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return err
	}
	old, err := readAnswers(row.Answers)
	if err != nil {
		return err
	}
	was, is := proto.CloneOf(old.GetBackups()), proto.CloneOf(a.GetBackups())
	if was != nil {
		was.Keep = nil
	}
	if is != nil {
		is.Keep = nil
	}
	if proto.Equal(was, is) && (sec == nil || sec.S3SecretKey == nil) {
		return nil
	}
	secret := ""
	if is.GetTarget() == setupv1.BackupTarget_BACKUP_TARGET_S3 {
		if sec != nil && sec.S3SecretKey != nil {
			secret = strings.TrimSpace(sec.GetS3SecretKey())
		} else if s.keyring != nil {
			if secret, err = S3Secret(ctx, q, s.keyring); err != nil {
				return err
			}
		}
		if secret == "" {
			return nil // the answer is not whole yet
		}
	}
	if err := s.cfg.TryBackups(ctx, is, secret, row.SetupFinishedAt != nil); err != nil {
		return fieldError("backups.target", "this place cannot be used: %v", err)
	}
	return nil
}

// secretAAD binds a sealed secret to its name.
func secretAAD(name string) []byte { return []byte("innkeeper/settings/" + name) }

// changedAreas names the top-level answers that differ.
func changedAreas(old, a *setupv1.SetupAnswers) []string {
	var out []string
	m, n := old.ProtoReflect(), a.ProtoReflect()
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		if !m.Get(f).Equal(n.Get(f)) || m.Has(f) != n.Has(f) {
			out = append(out, string(f.Name()))
		}
	}
	return out
}

// stepID names a step in the audit log, such as "identity".
func stepID(s setupv1.SetupStep) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "SETUP_STEP_"))
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	var fe *FieldError
	if errors.As(err, &fe) {
		return connect.NewError(connect.CodeInvalidArgument, fe.ForPeople())
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// Summary describes the stored answers, for the command line.
func (s *Service) Summary(ctx context.Context) (string, error) {
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Stored the setup answers. Profile: %s.\n", profileName(st.GetProfile()))
	// What nobody has answered, and can wait.
	left := slices.DeleteFunc(stepsOf(st.GetAnswers()), func(step setupv1.SetupStep) bool {
		return slices.Contains(st.GetAnswers().GetDone(), step) ||
			slices.ContainsFunc(st.GetIssues(), func(i *setupv1.SetupIssue) bool { return i.GetStep() == step })
	})
	switch {
	case st.GetFinishedAt() != nil:
		b.WriteString("Setup is finished; the other answers are in Settings.\n")
	case len(st.GetIssues()) == 0 && len(left) == 0:
		b.WriteString("All of it is answered: sign in, look through the answers, and turn on the lights.\n")
	default:
		b.WriteString("Still to answer in the console:\n")
		for _, i := range st.GetIssues() {
			fmt.Fprintf(&b, "  - %s: %s\n", stepTitle(i.GetStep()), i.GetMessage())
		}
		for _, step := range left {
			fmt.Fprintf(&b, "  - %s: this can wait.\n", stepTitle(step))
		}
	}
	return b.String(), nil
}

// stepTitle is a step's title in the wizard.
func stepTitle(s setupv1.SetupStep) string {
	switch s {
	case setupv1.SetupStep_SETUP_STEP_PURPOSE:
		return "What it is for"
	case setupv1.SetupStep_SETUP_STEP_HOSTING_MODEL:
		return "How many servers"
	case setupv1.SetupStep_SETUP_STEP_ROLES:
		return "What this server does"
	case setupv1.SetupStep_SETUP_STEP_IDENTITY:
		return "What it is called"
	case setupv1.SetupStep_SETUP_STEP_EMAIL:
		return "Emails"
	case setupv1.SetupStep_SETUP_STEP_BACKUPS:
		return "Backups"
	case setupv1.SetupStep_SETUP_STEP_BUSINESS:
		return "Who sells"
	case setupv1.SetupStep_SETUP_STEP_AI:
		return "AI"
	default:
		return "Setup"
	}
}
