// SPDX-License-Identifier: AGPL-3.0-only

// Package leaving gives people what is kept about them, and lets them delete their account
// (ADR-0052, decisions 27 and 28).
package leaving

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// eventDeleted writes to whoever deleted their account. Its data has their address and what they
// read, as nothing else knows them any more.
const (
	eventDeleted = "leaving.deleted"
	dataEmail    = "email"
	dataLanguage = "language"
	dataBrand    = "brand"
)

// Config configures the service.
type Config struct {
	// PublicURL is the panel's address.
	PublicURL string
	// Emails says whether there is a relay for emails, and Send sends one.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	Send   func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// RemoveKeys removes SSH keys from their projects, as hosting.Service.RemoveKeys does.
	RemoveKeys func(ctx context.Context, tx pgx.Tx, q *db.Queries, keys []uuid.UUID, by uuid.UUID, ip *netip.Addr) error
	// Publish adds an event to a transaction.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	Now     func() time.Time
}

// Service implements innkeeper.identity.v1.LeavingService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ identityv1connect.LeavingServiceHandler = (*Service)(nil)

// New returns the service. Subscribe its Subscribers to the job runner.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	identityv1connect.RegisterLeavingServiceHandler(server, s)
}

// ReadMyData implements the LeavingService.
func (s *Service) ReadMyData(ctx context.Context, _ *identityv1.ReadMyDataRequest) (*identityv1.ReadMyDataResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.Queries().MyData(ctx, by.User)
	if err != nil {
		return nil, form.Fail(ctx, s.log, "read what is kept about somebody", err)
	}
	all := map[string][]json.RawMessage{}
	for _, r := range rows {
		all[r.About] = append(all[r.About], r.Content)
	}
	raw, err := json.Marshal(map[string]any{"from": brands.Address(ctx, s.cfg.PublicURL), "made_at": s.cfg.Now().UTC().Format(time.RFC3339), "kept_about_you": all})
	if err != nil {
		return nil, form.Fail(ctx, s.log, "write what is kept about somebody", err)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return nil, form.Fail(ctx, s.log, "write what is kept about somebody", err)
	}
	return &identityv1.ReadMyDataResponse{File: pretty.String() + "\n"}, nil
}

// left returns what stands in the way of deleting somebody's account, and what ends with it.
func left(ctx context.Context, q *db.Queries, user uuid.UUID) (*identityv1.ReadLeavingResponse, error) {
	out := &identityv1.ReadLeavingResponse{}
	role, err := q.HostRoleOf(ctx, user)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	out.Staff = err == nil
	if role.LastOwner {
		out.InTheWay = append(out.InTheWay, &identityv1.InTheWay{Kind: identityv1.InTheWayKind_IN_THE_WAY_KIND_HOST})
	}
	alone, err := q.OwnedAlone(ctx, user)
	if err != nil {
		return nil, err
	}
	for _, c := range alone {
		out.Closes = append(out.Closes, &identityv1.ClosingCustomer{Id: c.ID.String(), Name: c.Name, Others: uint32(c.Others)}) //nolint:gosec // few
		l, err := customers.WhatIsLeft(ctx, q, c.ID)
		if err != nil {
			return nil, err
		}
		add := func(kind identityv1.InTheWayKind, names []string, is bool) {
			if is {
				out.InTheWay = append(out.InTheWay, &identityv1.InTheWay{Kind: kind, CustomerId: c.ID.String(), CustomerName: c.Name, Names: names})
			}
		}
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_PRODUCTS, l.Products, len(l.Products) > 0)
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_PROJECTS, l.Projects, len(l.Projects) > 0)
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_ORDERS, l.Orders, len(l.Orders) > 0)
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_BILLS, nil, l.Bills)
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_CUSTOMERS, nil, l.Customers)
		add(identityv1.InTheWayKind_IN_THE_WAY_KIND_BOOKS, nil, l.Books)
	}
	return out, nil
}

// ReadLeaving implements the LeavingService.
func (s *Service) ReadLeaving(ctx context.Context, _ *identityv1.ReadLeavingRequest) (*identityv1.ReadLeavingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := left(ctx, s.store.Queries(), by.User)
	if err != nil {
		return nil, form.Fail(ctx, s.log, "see what stands in the way of deleting an account", err)
	}
	keys, err := s.store.Queries().AllKeysAddedBy(ctx, by.User)
	if err != nil {
		return nil, form.Fail(ctx, s.log, "list somebody's SSH keys", err)
	}
	for _, k := range keys {
		out.SshKeys = append(out.SshKeys, k.Name+" in "+k.Project)
	}
	return out, nil
}

var (
	errNotTyped = form.Invalid("enter your email address, as your account has it, to confirm")
	errInTheWay = connect.NewError(connect.CodeFailedPrecondition, "something stands in the way of deleting your account: load the page again to see what")
)

// DeleteAccount implements the LeavingService.
func (s *Service) DeleteAccount(ctx context.Context, req *identityv1.DeleteAccountRequest) (*identityv1.DeleteAccountResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if !strings.EqualFold(strings.TrimSpace(req.GetEmail()), p.Email) {
		return nil, errNotTyped
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The customers first, as everything that changes who is in them has it. In the order of
		// their IDs, so that two who leave at once do not wait for each other.
		alone, err := q.OwnedAlone(ctx, p.UserID)
		if err != nil {
			return err
		}
		for _, c := range alone {
			if err := q.LockOrganization(ctx, c.ID); err != nil {
				return err
			}
		}
		if err := q.LockUser(ctx, p.UserID); err != nil {
			return err
		}
		is, err := left(ctx, q, p.UserID)
		if err != nil {
			return err
		}
		// Whoever came to own something alone in the meantime looks at it first.
		if len(is.GetInTheWay()) > 0 || len(is.GetCloses()) != len(alone) {
			return errInTheWay
		}
		if !req.GetKeepSshKeys() {
			rows, err := q.AllKeysAddedBy(ctx, p.UserID)
			if err != nil {
				return err
			}
			keys := make([]uuid.UUID, len(rows))
			for i, k := range rows {
				keys[i] = k.ID
			}
			if err := s.cfg.RemoveKeys(ctx, tx, q, keys, p.UserID, &ip); err != nil {
				return err
			}
		}
		language, closed := "en", []string{}
		for _, c := range alone {
			if language, err = sales.LanguageOf(ctx, q, c.ID); err != nil {
				return err
			}
			if err := customers.Close(ctx, q, c.ID); err != nil {
				return err
			}
			closed = append(closed, c.ID.String())
		}
		email, err := q.AddressOnlyTheirs(ctx, p.UserID)
		if err != nil {
			return err
		}
		if err := q.ForgetQuestions(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.ForgetTicketsOf(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.ForgetNamesInTickets(ctx, db.ForgetNamesInTicketsParams{UserID: p.UserID, Email: email}); err != nil {
			return err
		}
		if err := q.ForgetElsewhereOf(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.ForgetUnsentFiles(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.ForgetEmailsToSupport(ctx, email); err != nil {
			return err
		}
		if err := q.ForgetWriter(ctx, email); err != nil {
			return err
		}
		if err := q.ForgetInvitationsOf(ctx, db.ForgetInvitationsOfParams{UserID: p.UserID, Email: email}); err != nil {
			return err
		}
		// No name here: the log keeps the number.
		details := map[string]string{"customers_closed": strconv.Itoa(len(closed))}
		if len(closed) > 0 {
			details["customers"] = strings.Join(closed, ", ")
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionAccountDeleted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "user", TargetID: p.UserID.String(), Details: details}); err != nil {
			return err
		}
		if n, err := q.DeleteUser(ctx, p.UserID); err != nil || n != 1 {
			return err
		}
		if emails, err := s.cfg.Emails(ctx, q); err != nil || !emails {
			return err
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventDeleted, Subject: p.UserID.String(), Data: map[string]string{dataEmail: p.Email, dataLanguage: language, dataBrand: brands.Here(ctx).ID.String()}})
	})
	if err != nil {
		return nil, form.Fail(ctx, s.log, "delete an account", err)
	}
	s.log.InfoContext(ctx, "somebody deleted their account", "user", p.UserID)
	return &identityv1.DeleteAccountResponse{}, nil
}

// Subscribers returns the job that writes to whoever deleted their account.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "leaving", Types: []string{eventDeleted}, Handle: func(ctx context.Context, e jobs.Event) error {
		language := e.Data[dataLanguage]
		w, ok := gone[language]
		if !ok {
			language, w = "en", gone["en"]
		}
		// Their account is gone, and one from before an update says nothing: then it was the first.
		brand, err := uuid.Parse(e.Data[dataBrand])
		if err != nil {
			brand = brands.First
		}
		return s.cfg.Send(ctx, brand, mailer.Email{To: e.Data[dataEmail], Subject: w[0], Text: strings.ReplaceAll(w[1], "{panel}", s.cfg.PublicURL), Language: language})
	}}}
}

// gone is the email, with its subject, by language.
var gone = map[string][2]string{
	"en": {
		"Your account is deleted",
		"Your account at {panel} is deleted, as you asked for. Nobody can sign in with it any more.\n\n" +
			"Bills stay for as long as the law wants. What was removed from projects before is in their backups until those are too old. Records of who did what have a number instead of your name.\n\n" +
			"If this was not you, tell whoever runs {panel} at once.\n",
	},
	"de": {
		"Ihr Konto ist gelöscht",
		"Ihr Konto auf {panel} ist gelöscht, wie Sie es wollten. Niemand kann sich mehr damit anmelden.\n\n" +
			"Rechnungen bleiben so lange, wie das Gesetz es verlangt. Was vorher aus Projekten entfernt wurde, ist in deren Sicherungen, bis diese zu alt sind. Aufzeichnungen darüber, wer was getan hat, haben eine Nummer statt Ihres Namens.\n\n" +
			"Wenn Sie das nicht waren, sagen Sie es sofort dem Anbieter von {panel}.\n",
	},
}
