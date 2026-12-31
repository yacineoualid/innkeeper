// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider"
	"github.com/yacineoualid/innkeeper/internal/registrar/opensrs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	kindOpenprovider = "openprovider"
	kindOpenSRS      = "opensrs"
	// maxUsername and maxSecret are more than any registrar gives out.
	maxUsername, maxSecret = 200, 500
)

var (
	errNoRegistrar = connect.NewError(connect.CodeNotFound, "no account with a registrar has this ID, or it was disconnected")
	errNoSeller    = connect.NewError(connect.CodeFailedPrecondition, "say first who sells here, under Seller and taxes")
	errOther       = connect.NewError(connect.CodeFailedPrecondition, "another account with this registrar is connected. Disconnect it first")

	kinds = map[domainv1.RegistrarKind]string{
		domainv1.RegistrarKind_REGISTRAR_KIND_OPENPROVIDER: kindOpenprovider, domainv1.RegistrarKind_REGISTRAR_KIND_OPENSRS: kindOpenSRS,
	}
	names = map[string]string{kindOpenprovider: "Openprovider", kindOpenSRS: "OpenSRS"}
)

func kindMessage(name string) domainv1.RegistrarKind {
	for k, n := range kinds {
		if n == name {
			return k
		}
	}
	return domainv1.RegistrarKind_REGISTRAR_KIND_UNSPECIFIED
}

// registrarAAD binds a sealed secret to its row.
func registrarAAD(id uuid.UUID) []byte { return []byte("registrar " + id.String()) }

// dial returns a registrar's client. It has not asked anything yet.
func (s *Service) dial(kind, username, secret string, trial bool) (registrar.Registrar, error) {
	switch kind {
	case kindOpenprovider:
		return &openprovider.Client{Username: username, Password: secret, Trial: trial, URL: s.cfg.OpenproviderURL, Now: s.cfg.Now}, nil
	case kindOpenSRS:
		return &opensrs.Client{Username: username, Key: secret, Trial: trial, URL: s.cfg.OpenSRSURL}, nil
	}
	return nil, form.Invalid("Innkeeper does not know this registrar")
}

// registrarOf returns the client of an account that is connected. It is the same one each
// time, so that it stays signed in.
func (s *Service) registrarOf(r db.Registrar) (registrar.Registrar, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	of := r.Username + "\x00" + string(r.SecretSealed)
	if c, ok := s.clients[r.ID]; ok && c.of == of {
		return c, nil
	}
	secret, err := s.cfg.Keyring.Open(r.SecretSealed, registrarAAD(r.ID))
	if err != nil {
		return nil, err
	}
	c, err := s.dial(r.Kind, r.Username, string(secret), r.Trial)
	if err != nil {
		return nil, err
	}
	s.clients[r.ID] = client{c, of}
	return c, nil
}

func registrarMessage(r db.Registrar, soon need) *domainv1.Registrar {
	m := &domainv1.Registrar{
		Id: r.ID.String(), Kind: kindMessage(r.Kind), AccountId: r.AccountID, AccountName: r.AccountName, Trial: r.Trial, Username: r.Username, Balance: form.Message(r.Balance, r.Currency),
		ConnectedAt: timestamppb.New(r.ConnectedAt), CheckedAt: timestamppb.New(r.CheckedAt), Problem: r.Problem,
	}
	if r.ProblemSince != nil {
		m.ProblemSince = timestamppb.New(*r.ProblemSince)
	}
	m.Renews = uint32(soon.domains) //nolint:gosec // counted
	if soon.sum != nil {
		m.RenewsFor = form.Message(soon.sum.Units(), soon.sum.Currency())
	}
	return m
}

// Only the first seller of the host sells domains (ADR-0069): the accounts are its own, and so is what it
// has said of them.

func registrarsOf(ctx context.Context, q *db.Queries) ([]db.Registrar, error) {
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return nil, err
	}
	return q.ListRegistrars(ctx, seller)
}

func renewsUnpaid(ctx context.Context, q *db.Queries) (bool, error) {
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return false, err
	}
	return q.RenewUnpaidDomains(ctx, seller)
}

func heldAfterRestore(ctx context.Context, q *db.Queries) (bool, error) {
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return false, err
	}
	return q.HeldAfterRestore(ctx, seller)
}

// ListRegistrars implements the RegistrarService.
func (s *Service) ListRegistrars(ctx context.Context, _ *domainv1.ListRegistrarsRequest) (*domainv1.ListRegistrarsResponse, error) {
	all, err := registrarsOf(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "list the registrars", err)
	}
	soon, err := s.renewsSoon(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "add up what has to be renewed", err)
	}
	out := &domainv1.ListRegistrarsResponse{}
	for _, r := range all {
		out.Registrars = append(out.Registrars, registrarMessage(r, soon[r.ID]))
	}
	return out, nil
}

// ownProblem says what is wrong with an account, if it is something that the staff have to
// see to. Empty for all else, such as no answer.
func ownProblem(kind string, err error) string {
	name := names[kind]
	switch {
	case errors.Is(err, registrar.ErrAddress) && kind == kindOpenSRS:
		return name + " takes no calls from this server. Add the server's address there, under Account Settings, API access rules."
	case errors.Is(err, registrar.ErrAddress):
		return name + " takes no calls from this server. Allow the server's address there, for the contact person with this name. If it is allowed, ask Openprovider: too many calls can have it closed, too."
	case errors.Is(err, registrar.ErrKey) && kind == kindOpenSRS:
		return name + " does not take this name and key. The key is there under Account Settings, API settings. The one for trying out is another one."
	case errors.Is(err, registrar.ErrKey):
		return name + " does not take this name and password, or its interface is not turned on for them: there, under Account overview, Contact persons, API."
	}
	return ""
}

// whyNot says in words for people why nobody can sign in.
func whyNot(kind string, err error) error {
	if p := ownProblem(kind, err); p != "" {
		return form.Invalid("%s", strings.TrimSuffix(p, "."))
	}
	if errors.Is(err, registrar.ErrLater) {
		return connect.NewError(connect.CodeUnavailable, names[kind]+" does not answer now. Try again in a minute")
	}
	if errors.Is(err, registrar.ErrRefused) {
		return form.Invalid("%s", err.Error())
	}
	return err
}

// ConnectRegistrar implements the RegistrarService.
func (s *Service) ConnectRegistrar(ctx context.Context, req *domainv1.ConnectRegistrarRequest) (*domainv1.ConnectRegistrarResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	kind := kinds[req.GetKind()]
	if kind == "" {
		return nil, form.Invalid("choose a registrar")
	}
	username, err := form.Line("the name", req.GetUsername(), 1, maxUsername)
	if err != nil {
		return nil, err
	}
	// People copy a key with what stands around it. Neither registrar allows a space in one.
	secret := strings.TrimSpace(req.GetSecret())
	if secret == "" || len(secret) > maxSecret {
		return nil, form.Invalid("enter the password or the key")
	}
	c, err := s.dial(kind, username, secret, req.GetTrial())
	if err != nil {
		return nil, err
	}
	account, err := c.Account(ctx)
	if err != nil {
		return nil, s.fail(ctx, "sign in at the registrar", whyNot(kind, err))
	}
	now := s.now()
	var id uuid.UUID
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.First(ctx, q)
		if err == nil {
			seller, err = q.LockSeller(ctx, seller.ID)
		}
		if store.IsNotFound(err) {
			return errNoSeller
		}
		if err != nil {
			return err
		}
		action := audit.ActionRegistrarSecretReplaced
		r, err := q.RegistrarOfKind(ctx, db.RegistrarOfKindParams{SellerID: seller.ID, Kind: kind})
		if err == nil && (r.AccountID != account.ID || r.Trial != req.GetTrial()) {
			return errOther
		}
		if store.IsNotFound(err) {
			// If it was connected before, its domains go on where they were.
			action = audit.ActionRegistrarConnected
			r, err = q.FormerRegistrar(ctx, db.FormerRegistrarParams{SellerID: seller.ID, Kind: kind, AccountID: account.ID, Trial: req.GetTrial()})
		}
		details := map[string]string{"registrar": kind, "account": account.ID, "trial": fmt.Sprint(req.GetTrial())}
		if store.IsNotFound(err) {
			id = uuid.New()
			sealed, err := s.cfg.Keyring.Seal([]byte(secret), registrarAAD(id))
			if err != nil {
				return err
			}
			if err := q.InsertRegistrar(ctx, db.InsertRegistrarParams{
				ID: id, SellerID: seller.ID, Kind: kind, AccountID: account.ID, AccountName: account.Name, Trial: req.GetTrial(), Username: username, SecretSealed: sealed,
				Currency: account.Balance.Currency(), Balance: account.Balance.Units(), Now: now, By: &by.User,
			}); err != nil {
				return err
			}
			return by.Record(ctx, q, action, "registrar", id, now, details)
		}
		if err != nil {
			return err
		}
		id = r.ID
		sealed, err := s.cfg.Keyring.Seal([]byte(secret), registrarAAD(id))
		if err != nil {
			return err
		}
		if err := q.ReplaceRegistrarSecret(ctx, db.ReplaceRegistrarSecretParams{
			ID: id, Username: username, SecretSealed: sealed, AccountName: account.Name, Currency: account.Balance.Currency(), Balance: account.Balance.Units(), Now: now,
		}); err != nil {
			return err
		}
		return by.Record(ctx, q, action, "registrar", id, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "connect the registrar", err)
	}
	select {
	case s.connected <- struct{}{}:
	default:
	}
	r, err := s.store.Queries().GetRegistrar(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read the registrar", err)
	}
	soon, err := s.renewsSoon(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "add up what has to be renewed", err)
	}
	return &domainv1.ConnectRegistrarResponse{Registrar: registrarMessage(r, soon[r.ID])}, nil
}

func (s *Service) registrarByID(ctx context.Context, q *db.Queries, id string) (db.Registrar, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return db.Registrar{}, errNoRegistrar
	}
	r, err := q.GetRegistrar(ctx, parsed)
	if store.IsNotFound(err) {
		return r, errNoRegistrar
	}
	return r, err
}

// CheckRegistrar implements the RegistrarService.
func (s *Service) CheckRegistrar(ctx context.Context, req *domainv1.CheckRegistrarRequest) (*domainv1.CheckRegistrarResponse, error) {
	r, err := s.registrarByID(ctx, s.store.Queries(), req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read the registrar", err)
	}
	// What the staff have to see to is on the page then.
	if err := s.check(ctx, r); err != nil && ownProblem(r.Kind, err) == "" {
		return nil, s.fail(ctx, "look at the account with the registrar", whyNot(r.Kind, err))
	}
	if r, err = s.registrarByID(ctx, s.store.Queries(), req.GetId()); err != nil {
		return nil, s.fail(ctx, "read the registrar", err)
	}
	soon, err := s.renewsSoon(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "add up what has to be renewed", err)
	}
	return &domainv1.CheckRegistrarResponse{Registrar: registrarMessage(r, soon[r.ID])}, nil
}

// CheckRegistrars looks at all accounts, and notes what it sees.
func (s *Service) CheckRegistrars(ctx context.Context) error {
	all, err := registrarsOf(ctx, s.store.Queries())
	if err != nil {
		return err
	}
	for _, r := range all {
		if e := s.check(ctx, r); e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", names[r.Kind], e))
		}
	}
	return err
}

// check signs in at a registrar, and notes how much money is there, or what is wrong. The staff
// hear of it once.
func (s *Service) check(ctx context.Context, r db.Registrar) error {
	c, err := s.registrarOf(r)
	if err != nil {
		return err
	}
	account, err := c.Account(ctx)
	now := s.now()
	if err == nil {
		return s.store.Queries().NoteRegistrarCheck(ctx, db.NoteRegistrarCheckParams{ID: r.ID, AccountName: account.Name, Currency: account.Balance.Currency(), Balance: account.Balance.Units(), Now: now})
	}
	problem := ownProblem(r.Kind, err)
	if problem == "" {
		return err
	}
	return errors.Join(err, s.noteProblem(ctx, r, problem, now))
}

func (s *Service) noteProblem(ctx context.Context, r db.Registrar, problem string, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.NoteRegistrarProblem(ctx, db.NoteRegistrarProblemParams{ID: r.ID, Problem: problem, Now: &now})
		if err != nil || n == 0 || s.cfg.Tell == nil {
			return err
		}
		_, err = s.cfg.Tell(ctx, tx, q, "Innkeeper cannot reach your account at "+names[r.Kind],
			problem+"\n\nUntil then, nobody can order a domain, and none is renewed. See to it here: "+s.cfg.PublicURL+"/console/sales/domains\n")
		return err
	})
}

// DisconnectRegistrar implements the RegistrarService.
func (s *Service) DisconnectRegistrar(ctx context.Context, req *domainv1.DisconnectRegistrarRequest) (*domainv1.DisconnectRegistrarResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		r, err := s.registrarByID(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		n, err := q.DisconnectRegistrar(ctx, db.DisconnectRegistrarParams{ID: r.ID, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoRegistrar
		}
		s.forget(r.ID)
		return by.Record(ctx, q, audit.ActionRegistrarDisconnected, "registrar", r.ID, now, map[string]string{"registrar": r.Kind, "account": r.AccountID})
	})
	if err != nil {
		return nil, s.fail(ctx, "disconnect the registrar", err)
	}
	return &domainv1.DisconnectRegistrarResponse{}, nil
}

func (s *Service) forget(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, id)
}
