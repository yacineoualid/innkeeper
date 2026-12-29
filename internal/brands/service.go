// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"context"
	"crypto/rand"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1/brandv1connect"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands/look"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventChanged is published when a brand is new, gone, or has another address.
const EventChanged = "brands.changed"

const (
	maxName = 60
	// maxBrands is how many there can be. Each is an address for which the edge gets a
	// certificate.
	maxBrands = 1000
	// lookEvery is how often Innkeeper looks where the addresses of brands lead.
	lookEvery = 10 * time.Minute
)

// Domains is what the service has to know of the domains here, as hosting.Service does.
type Domains interface {
	// MayBePanel refuses a name for a panel that stands in somebody's way. Its error is for
	// people. The caller is in a transaction.
	MayBePanel(ctx context.Context, q *db.Queries, host string) error
	// PanelAddresses are those of the server that serves the panel.
	PanelAddresses(ctx context.Context, q *db.Queries) ([]netip.Addr, error)
	// PanelLeads looks where a name leads. The problem is why nobody knows; it is empty otherwise.
	PanelLeads(ctx context.Context, host string, want []netip.Addr) (leads bool, found []string, problem string, err error)
	// LookAtNames says to which of the name servers here each name has to lead, and whether it does.
	// Its error is for people.
	LookAtNames(ctx context.Context, q *db.Queries, names []string) ([]*hostingv1.NameServer, error)
}

// Config configures the service.
type Config struct {
	Now    func() time.Time
	Events interface {
		Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	}
	Domains Domains
	// Emails reports whether there is a relay for emails, as notices.Service does.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	// Keyring seals the passwords of relays.
	Keyring *secrets.Keyring
	// SendTest sends a test email to an address, as one of a brand. Its error is for people.
	SendTest func(ctx context.Context, at Brand, address string) error
	// SendBackIn has an email with a way in sent to somebody, as identity.BackIn.Ask does.
	SendBackIn func(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, by *uuid.UUID, from *netip.Addr) error
	// Goes has a customer, whom the transaction has locked, buy from whoever sells at another brand, as
	// sellers.Goes does. Without it, nobody goes from one firm to another.
	Goes func(ctx context.Context, q *db.Queries, customer db.Organization, to uuid.UUID, now time.Time) error
	// Moves limits how often a reseller's people choose another address, as each time an email goes to
	// all their customers. Nil is three at once, and one more a day.
	Moves *auth.Limiter
}

// Service manages the brands, for the staff.
type Service struct {
	*Book
	cfg Config
	// sending says that a test email is on its way.
	sending atomic.Bool
}

var _ brandv1connect.BrandServiceHandler = (*Service)(nil)

// New returns the service for a book.
func New(book *Book, cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Moves == nil {
		cfg.Moves = auth.NewLimiter(3, 24*time.Hour, cfg.Now)
	}
	return &Service{Book: book, cfg: cfg}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	brandv1connect.RegisterBrandServiceHandler(server, s)
}

var (
	errNoBrand    = connect.NewError(connect.CodeNotFound, "no brand has this ID")
	errNoCustomer = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errTaken      = connect.NewError(connect.CodeAlreadyExists, "another brand has this name, or this address")
	errFirst      = connect.NewError(connect.CodeFailedPrecondition, "the first brand is this installation itself: it stays")
	errFirstHost  = connect.NewError(connect.CodeInvalidArgument, "the address of the first brand comes from the installer: the guide says how to change it")
	errPeople     = connect.NewError(connect.CodeFailedPrecondition, "it has customers, or people with an account: give them another brand first")
	errOrdering   = connect.NewError(connect.CodeFailedPrecondition, "somebody is ordering at its address: see to the orders that wait, and try it again tomorrow")
	errResellers  = connect.NewError(connect.CodeFailedPrecondition, "a reseller looks after this customer, who has the brand that goes with that")
	errMailboxes  = connect.NewError(connect.CodeFailedPrecondition, "its customers write to a mailbox of the support: disconnect that first, or give it to another brand")
	errNoName     = connect.NewError(connect.CodeFailedPrecondition, "your own panel has no name yet, such as panel.example.com, and so no other one can have any: run the installer again on the server with --domain")
	errTooMany    = connect.NewError(connect.CodeResourceExhausted, "there are 1,000 brands already")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

type caller struct {
	id uuid.UUID
	ip netip.Addr
}

func callerOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p.UserID, auth.PeerAddr(ctx)}, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action string, id uuid.UUID, details map[string]string) error {
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: action, ActorUserID: &by.id, ActorIP: &by.ip, TargetType: "brand", TargetID: id.String(), Details: details,
	})
	return err
}

// checkName checks what a brand is to be called: it is in the subjects of emails, and in the
// question that a browser asks for a passkey.
func checkName(name string, first bool) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" && first {
		return "", nil
	}
	if n := utf8.RuneCountInString(name); n == 0 || n > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter a name of up to 60 characters")
	}
	return name, nil
}

func checkEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", nil
	}
	at := strings.LastIndexByte(email, '@')
	if at < 1 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>,;\"") {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter an email address, such as hello@example.net")
	}
	if _, err := site.CleanHost(email[at+1:]); err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter an email address, such as hello@example.net")
	}
	return email, nil
}

func checkHost(host string) (string, error) {
	host, err := site.CleanHost(strings.TrimSpace(host))
	if err != nil || strings.Count(host, ".") < 1 {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter a full host name for its panel, such as panel.example.net")
	}
	return host, nil
}

// ListBrands implements the BrandService.
func (s *Service) ListBrands(ctx context.Context, req *brandv1.ListBrandsRequest) (*brandv1.ListBrandsResponse, error) {
	of, err := s.resellerOf(ctx, req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, "list the brands", err)
	}
	q := s.store.Queries()
	all, err := s.messages(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list the brands", err)
	}
	here, err := s.cfg.Domains.PanelAddresses(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the addresses of the panel", err)
	}
	out := &brandv1.ListBrandsResponse{}
	for _, a := range here {
		out.Addresses = append(out.Addresses, a.String())
	}
	for _, b := range all {
		if of == nil || b.GetResellerId() == of.String() {
			out.Brands = append(out.Brands, b)
		}
	}
	return out, nil
}

func (s *Service) messages(ctx context.Context, q *db.Queries) ([]*brandv1.Brand, error) {
	rows, err := q.ListBrands(ctx)
	if err != nil {
		return nil, err
	}
	addresses, err := s.cfg.Domains.PanelAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	known, err := s.All(ctx, q)
	if err != nil {
		return nil, err
	}
	senders, err := q.BrandSenders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*brandv1.Brand, len(rows))
	for i, r := range rows {
		b := s.brand(r.ID, r.Name, r.Host, r.Email)
		out[i] = &brandv1.Brand{
			Id: r.ID.String(), First: b.IsFirst(), Name: r.Name, NameEntered: r.OwnName != "", Host: b.Host, Url: b.URL, Email: r.Email, Customers: r.Customers, People: r.People,
			ResellerName: r.ResellerName,
			CreatedAt:    timestamppb.New(r.CreatedAt), LeadsHere: r.LeadsHere || b.IsFirst(), Found: r.Found, Problem: r.Problem, Face: Pick(known, r.ID).Face(), NameServers: r.NameServers, ShopOpen: r.ShopOpen || b.IsFirst(),
		}
		if n := slices.IndexFunc(senders, func(x db.BrandSender) bool { return x.BrandID == r.ID }); n >= 0 {
			out[i].Sender = senderMessage(senders[n])
		}
		if r.LookedAt != nil {
			out[i].LookedAt = timestamppb.New(*r.LookedAt)
		}
		if r.ResellerID != nil {
			out[i].ResellerId = r.ResellerID.String()
		}
		if b.IsFirst() {
			continue
		}
		for _, a := range addresses {
			kind := "A"
			if a.Is6() {
				kind = "AAAA"
			}
			out[i].Records = append(out[i].Records, &hostingv1.DnsRecord{Name: b.Host, Type: kind, Value: a.String()})
		}
	}
	return out, nil
}

func (s *Service) message(ctx context.Context, id uuid.UUID) (*brandv1.Brand, error) {
	all, err := s.messages(ctx, s.store.Queries())
	if err != nil {
		return nil, err
	}
	for _, b := range all {
		if b.GetId() == id.String() {
			return b, nil
		}
	}
	return nil, errNoBrand
}

// CreateBrand implements the BrandService.
func (s *Service) CreateBrand(ctx context.Context, req *brandv1.CreateBrandRequest) (*brandv1.CreateBrandResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	name, err1 := checkName(req.GetName(), false)
	host, err2 := checkHost(req.GetHost())
	email, err3 := checkEmail(req.GetEmail())
	for _, err := range []error{err1, err2, err3} {
		if err != nil {
			return nil, err
		}
	}
	if !s.named() {
		return nil, errNoName
	}
	of, err := s.resellerOf(ctx, req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, "add a brand", err)
	}
	if of != nil {
		if err := s.checkResellers(ctx, *of, name, host, email, true); err != nil {
			return nil, s.fail(ctx, "look where the address of a brand leads", err)
		}
	}
	out := &brandv1.CreateBrandResponse{}
	var id uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockDomains(ctx); err != nil {
			return err
		}
		if there, err := q.ListBrands(ctx); err != nil {
			return err
		} else if len(there) >= maxBrands {
			return errTooMany
		} else if of != nil && slices.ContainsFunc(there, func(b db.ListBrandsRow) bool { return b.ResellerID != nil && *b.ResellerID == *of }) {
			return errHasBrand
		}
		details := map[string]string{"name": name, "host": host, "email": email}
		if of != nil {
			r, err := mayHaveOne(ctx, q, *of)
			if err != nil {
				return err
			}
			details["reseller"] = r.Name
		}
		if err := s.mayBePanel(ctx, q, host); err != nil {
			return err
		}
		// Whoever sells at the first one sells here, too, as long as nobody says otherwise. At that of a
		// reseller, only they do, and until then nobody.
		seller, err := q.SellerOfBrand(ctx, First)
		if err == nil && of != nil {
			if theirs, ferr := q.SellerOfReseller(ctx, *of); ferr == nil {
				seller = theirs // they have sold at another one before
			} else if !store.IsNotFound(ferr) {
				err = ferr
			}
		}
		if err != nil {
			return err
		}
		if id, err = q.InsertBrand(ctx, db.InsertBrandParams{SellerID: seller.ID, Name: name, Host: host, Email: email, ResellerID: of, Now: s.cfg.Now()}); store.IsUniqueViolation(err) {
			return errTaken
		} else if err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionBrandCreated, id, details); err != nil {
			return err
		}
		if of != nil {
			if out.NewPasskeys, err = s.giveAll(ctx, tx, q, *of, id); err != nil {
				return err
			}
		}
		return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "add a brand", err)
	}
	out.Brand, err = s.seen(ctx, id)
	return out, err
}

// seen reads the brands anew, looks where the address of one leads, and returns that one. That
// it could not look is no reason to say that nothing was saved.
func (s *Service) seen(ctx context.Context, id uuid.UUID) (*brandv1.Brand, error) {
	err := s.Reload(ctx)
	if err == nil {
		if err := s.lookAt(ctx, id); err != nil {
			s.log.WarnContext(ctx, "could not look where the address of a brand leads", "brand", id, "error", err)
		}
	}
	var b *brandv1.Brand
	if err == nil {
		b, err = s.message(ctx, id)
	}
	if err != nil {
		return nil, s.fail(ctx, "read a brand", err)
	}
	return b, nil
}

// ChangeBrand implements the BrandService.
func (s *Service) ChangeBrand(ctx context.Context, req *brandv1.ChangeBrandRequest) (*brandv1.ChangeBrandResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	first := id == First
	name, err1 := checkName(req.GetName(), first)
	email, err2 := checkEmail(req.GetEmail())
	var host string
	if !first {
		host, err = checkHost(req.GetHost())
	} else if req.GetHost() != "" && !strings.EqualFold(strings.TrimSpace(req.GetHost()), s.brand(First, "", nil, "").Host) {
		err = errFirstHost
	}
	for _, err := range []error{err1, err, err2} {
		if err != nil {
			return nil, err
		}
	}
	of, err := s.store.Queries().ResellerOfBrand(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoBrand
	}
	if err != nil {
		return nil, s.fail(ctx, "change a brand", err)
	}
	if of != nil {
		now, err := s.Get(ctx, s.store.Queries(), id)
		if err == nil {
			err = s.checkResellers(ctx, *of, name, host, email, now.Host != host)
		}
		if err != nil {
			return nil, s.fail(ctx, "look where the address of a brand leads", err)
		}
	}
	out := &brandv1.ChangeBrandResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockDomains(ctx); err != nil {
			return err
		}
		old, err := q.LockBrand(ctx, id)
		if store.IsNotFound(err) {
			return errNoBrand
		}
		if err != nil {
			return err
		}
		p := db.UpdateBrandParams{ID: id, Name: name, Email: email, Now: s.cfg.Now()}
		was := ""
		if old.Host != nil {
			was, p.Host = *old.Host, &host
		}
		if was == host && old.Name == name && old.Email == email {
			return nil
		}
		if was != host {
			if err := s.mayBePanel(ctx, q, host); err != nil {
				return err
			}
		}
		if err := q.UpdateBrand(ctx, p); store.IsUniqueViolation(err) {
			return errTaken
		} else if err != nil {
			return err
		}
		details := map[string]string{"name": name, "host": host, "email": email}
		if was != host {
			details["host_was"] = was
			people, err := q.PeopleOfBrand(ctx, id)
			if err != nil {
				return err
			}
			all := make([]person, len(people))
			for i, u := range people {
				all[i] = person{u.ID, u.Email, u.EmailConfirmedAt != nil}
			}
			if out.NewPasskeys, err = s.letInAnew(ctx, tx, q, by, all); err != nil {
				return err
			}
		}
		if err := s.record(ctx, q, by, audit.ActionBrandChanged, id, details); err != nil {
			return err
		}
		return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a brand", err)
	}
	out.Brand, err = s.seen(ctx, id)
	return out, err
}

type person struct {
	id        uuid.UUID
	email     string
	confirmed bool
}

// letInAnew ends the sessions of people whose passkeys are for another address, and has a link sent to
// each of them with which they make a new one.
func (s *Service) letInAnew(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, all []person) (*brandv1.NewPasskeys, error) {
	out := &brandv1.NewPasskeys{}
	ids := make([]uuid.UUID, len(all))
	for i, u := range all {
		ids[i] = u.id
	}
	if err := q.EndSessionsOf(ctx, db.EndSessionsOfParams{Users: ids, Now: s.cfg.Now()}); err != nil {
		return nil, err
	}
	can, err := s.cfg.Emails(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, u := range all {
		if !can || !u.confirmed {
			out.NotReached = append(out.NotReached, u.email)
			continue
		}
		err := s.cfg.SendBackIn(ctx, tx, q, u.id, &by.id, &by.ip)
		var known *connect.Error
		if errors.As(err, &known) { // such as three emails in an hour
			out.NotReached = append(out.NotReached, u.email)
			continue
		}
		if err != nil {
			return nil, err
		}
		out.Emailed++
	}
	return out, nil
}

// RemoveBrand implements the BrandService.
func (s *Service) RemoveBrand(ctx context.Context, req *brandv1.RemoveBrandRequest) (*brandv1.RemoveBrandResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	if id == First {
		return nil, errFirst
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		old, err := q.LockBrand(ctx, id)
		if store.IsNotFound(err) {
			return errNoBrand
		}
		if err != nil {
			return err
		}
		if old.ResellerID != nil {
			if err := s.leave(ctx, tx, q, id, *old.ResellerID); err != nil {
				return err
			}
		}
		if has, err := q.BrandHasPeople(ctx, id); err != nil {
			return err
		} else if has.People && old.ResellerID != nil {
			return errRemains
		} else if has.People {
			return errPeople
		} else if has.Ordering {
			return errOrdering
		} else if has.Mailboxes {
			return errMailboxes
		}
		if _, err := q.DeleteBrandSender(ctx, id); err != nil {
			return err
		}
		if err := q.RemoveBrand(ctx, db.RemoveBrandParams{ID: id, Now: s.cfg.Now()}); err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionBrandRemoved, id, map[string]string{"name": old.Name, "host": *old.Host}); err != nil {
			return err
		}
		return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventChanged, Subject: id.String()})
	})
	if err == nil {
		err = s.Reload(ctx)
	}
	if err != nil {
		return nil, s.fail(ctx, "remove a brand", err)
	}
	return &brandv1.RemoveBrandResponse{}, nil
}

// TryColor implements the BrandService.
func (*Service) TryColor(_ context.Context, req *brandv1.TryColorRequest) (*brandv1.TryColorResponse, error) {
	l, err := look.Of(req.GetColor())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	of := func(c look.Colours) *brandv1.Colors {
		return &brandv1.Colors{Primary: c.Primary, PrimaryHover: c.PrimaryHover, OnPrimary: c.OnPrimary, PrimaryText: c.PrimaryText, Accent: c.Accent, OnAccent: c.OnAccent, Focus: c.Focus}
	}
	return &brandv1.TryColorResponse{Color: l.Colour, Light: of(l.Light), Dark: of(l.Dark), NearDanger: l.NearDanger}, nil
}

// restyle changes something of how a brand looks, and returns the brand as it is then.
func (s *Service) restyle(ctx context.Context, id string, change func(q *db.Queries, b db.Brand) (map[string]string, error)) (*brandv1.Brand, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	brand, err := uuid.Parse(id)
	if err != nil {
		return nil, errNoBrand
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		b, err := q.LockBrand(ctx, brand)
		if store.IsNotFound(err) {
			return errNoBrand
		}
		if err != nil {
			return err
		}
		details, err := change(q, b)
		if err != nil || details == nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionBrandChanged, brand, details)
	})
	if err == nil {
		err = s.Reload(ctx)
	}
	var out *brandv1.Brand
	if err == nil {
		out, err = s.message(ctx, brand)
	}
	if err != nil {
		return nil, s.fail(ctx, "change how a brand looks", err)
	}
	return out, nil
}

// SetLook implements the BrandService.
func (s *Service) SetLook(ctx context.Context, req *brandv1.SetLookRequest) (*brandv1.SetLookResponse, error) {
	color := ""
	if strings.TrimSpace(req.GetColor()) != "" {
		l, err := look.Of(req.GetColor())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		color = l.Colour
	}
	b, err := s.restyle(ctx, req.GetId(), func(q *db.Queries, b db.Brand) (map[string]string, error) {
		if b.Color == color && b.SaysInnkeeper == req.GetSaysInnkeeper() {
			return nil, nil //nolint:nilnil // nothing to write down
		}
		return map[string]string{"color": color, "says_innkeeper": strconv.FormatBool(req.GetSaysInnkeeper())},
			q.SetLook(ctx, db.SetLookParams{ID: b.ID, Color: color, SaysInnkeeper: req.GetSaysInnkeeper(), Now: s.cfg.Now()})
	})
	return &brandv1.SetLookResponse{Brand: b}, err
}

// OpenShop implements the BrandService.
func (s *Service) OpenShop(ctx context.Context, req *brandv1.OpenShopRequest) (*brandv1.OpenShopResponse, error) {
	b, err := s.restyle(ctx, req.GetId(), func(q *db.Queries, b db.Brand) (map[string]string, error) {
		if b.ID == First {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the shop itself is opened under Sales")
		}
		if b.ResellerID != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "a reseller sells to their customers themselves: there is no shop of yours at their address")
		}
		if b.ShopOpen == req.GetOpen() {
			return nil, nil //nolint:nilnil // nothing to write down
		}
		return map[string]string{"open": strconv.FormatBool(req.GetOpen())}, q.SetBrandShop(ctx, db.SetBrandShopParams{ID: b.ID, Open: req.GetOpen(), Now: s.cfg.Now()})
	})
	return &brandv1.OpenShopResponse{Brand: b}, err
}

// SetPicture implements the BrandService.
func (s *Service) SetPicture(ctx context.Context, req *brandv1.SetPictureRequest) (*brandv1.SetPictureResponse, error) {
	kind := map[brandv1.PictureKind]string{
		brandv1.PictureKind_PICTURE_KIND_LOGO: kindLogo, brandv1.PictureKind_PICTURE_KIND_LOGO_DARK: kindLogoDark, brandv1.PictureKind_PICTURE_KIND_ICON: kindIcon,
	}[req.GetKind()]
	if kind == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "say which picture it is")
	}
	p := db.SetPictureParams{Kind: kind, Now: s.cfg.Now()}
	if len(req.GetContent()) > 0 {
		content, width, height, err := written(kind, req.GetContent())
		if err != nil {
			return nil, s.fail(ctx, "write a picture", err)
		}
		p.Content, p.Width, p.Height = content, int32(width), int32(height) //nolint:gosec // at most 960
	}
	b, err := s.restyle(ctx, req.GetId(), func(q *db.Queries, b db.Brand) (map[string]string, error) {
		if p.Content == nil {
			n, err := q.DeletePicture(ctx, db.DeletePictureParams{BrandID: b.ID, Kind: kind})
			if err != nil || n == 0 {
				return nil, err
			}
			return map[string]string{"picture": kind, "is": "gone"}, nil
		}
		p.BrandID = b.ID
		_, err := q.SetPicture(ctx, p)
		return map[string]string{"picture": kind, "is": "new"}, err
	})
	return &brandv1.SetPictureResponse{Brand: b}, err
}

// FaceFor is how the panel looks to a customer.
func (b *Book) FaceFor(ctx context.Context, q *db.Queries, customer uuid.UUID) (*brandv1.Face, error) {
	at, err := b.OfCustomer(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	return at.Face(), nil
}

// LookAtBrand implements the BrandService.
func (s *Service) LookAtBrand(ctx context.Context, req *brandv1.LookAtBrandRequest) (*brandv1.LookAtBrandResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	if err := s.lookAt(ctx, id); err != nil {
		return nil, s.fail(ctx, "look where the address of a brand leads", err)
	}
	b, err := s.message(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read a brand", err)
	}
	return &brandv1.LookAtBrandResponse{Brand: b}, nil
}

func (s *Service) lookAt(ctx context.Context, id uuid.UUID) error {
	b, err := s.Get(ctx, s.store.Queries(), id)
	if err != nil {
		return err
	}
	return s.look(ctx, b)
}

// look sees where the address of a brand leads. The first one's came from the installer, which
// looked.
func (s *Service) look(ctx context.Context, b Brand) error {
	if b.IsFirst() {
		return nil
	}
	q := s.store.Queries()
	want, err := s.cfg.Domains.PanelAddresses(ctx, q)
	if err != nil {
		return err
	}
	leads, found, problem, err := s.cfg.Domains.PanelLeads(ctx, b.Host, want)
	if err != nil {
		return err
	}
	if found == nil {
		found = []string{}
	}
	_, err = q.BrandLookedAt(ctx, db.BrandLookedAtParams{ID: b.ID, Host: b.Host, LeadsHere: leads, Found: found, Problem: problem, Now: s.cfg.Now()})
	return err
}

// Run looks every now and then where the addresses lead, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		all, err := s.All(ctx, s.store.Queries())
		if err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look where the addresses of brands lead", "error", err)
		}
		for _, b := range all {
			if err := s.look(ctx, b); err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "could not look where the address of a brand leads", "brand", b.Host, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// GiveCustomer implements the BrandService.
func (s *Service) GiveCustomer(ctx context.Context, req *brandv1.GiveCustomerRequest) (*brandv1.GiveCustomerResponse, error) {
	id, err1 := uuid.Parse(req.GetCustomerId())
	to, err2 := uuid.Parse(req.GetBrandId())
	if err1 != nil || err2 != nil {
		return nil, errNoCustomer
	}
	out := &brandv1.GiveCustomerResponse{}
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := q.LockCustomer(ctx, id)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		if org.ResellerID != nil {
			return errResellers
		}
		// The customers of a reseller know the host by the same name, unless the reseller has one.
		theirs, err := q.LockCustomersOf(ctx, org.ID)
		if err != nil {
			return err
		}
		theirs = slices.DeleteFunc(theirs, func(c db.Organization) bool { return c.BrandID != org.BrandID })
		if out.NewPasskeys, err = s.Give(ctx, tx, q, org, to); err != nil {
			return err
		}
		for _, c := range theirs {
			more, err := s.Give(ctx, tx, q, c, to)
			if err != nil {
				return err
			}
			if more != nil {
				if out.NewPasskeys == nil {
					out.NewPasskeys = &brandv1.NewPasskeys{}
				}
				out.NewPasskeys.Emailed += more.GetEmailed()
				out.NewPasskeys.NotReached = append(out.NewPasskeys.NotReached, more.GetNotReached()...)
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "give a customer another brand", err)
	}
	return out, nil
}

// Give has a customer, whom the transaction has locked, belong to a brand from now on, and its people
// with it. It returns what becomes of their passkeys; nil if it belongs there already.
func (s *Service) Give(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, to uuid.UUID) (*brandv1.NewPasskeys, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	if b, err := q.LockBrand(ctx, to); store.IsNotFound(err) {
		return nil, errNoBrand
	} else if err != nil || org.BrandID == to {
		return nil, err
	} else if b.ResellerID != nil && (org.ResellerID == nil || *org.ResellerID != *b.ResellerID) {
		return nil, errTheirs
	}
	brands, err := s.All(ctx, q)
	if err != nil {
		return nil, err
	}
	if s.cfg.Goes != nil {
		if err := s.cfg.Goes(ctx, q, org, to, s.cfg.Now()); err != nil {
			return nil, err
		}
	} else if Pick(brands, org.BrandID).Seller != Pick(brands, to).Seller {
		return nil, errors.New("nobody can say whether a customer can go to another firm")
	}
	people, err := q.PeopleOfBrandMove(ctx, db.PeopleOfBrandMoveParams{CustomerID: org.ID, BrandID: to})
	if err != nil {
		return nil, err
	}
	if err := q.SetBrandOfCustomer(ctx, db.SetBrandOfCustomerParams{ID: org.ID, BrandID: to}); err != nil {
		return nil, err
	}
	all := make([]person, 0, len(people))
	for _, u := range people {
		p, err := s.goOver(ctx, q, u, org.ID, to)
		if err != nil {
			return nil, err
		}
		if p != nil {
			all = append(all, *p)
		}
	}
	out, err := s.letInAnew(ctx, tx, q, by, all)
	if err != nil {
		return nil, err
	}
	_, err = audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: audit.ActionCustomerBrand, ActorUserID: &by.id, ActorIP: &by.ip, TargetType: "customer", TargetID: org.ID.String(),
		Details: map[string]string{"customer": org.Name, "to": Pick(brands, to).Name, "from": Pick(brands, org.BrandID).Name},
	})
	if err != nil {
		return nil, err
	}
	return out, s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventCustomer, Subject: org.ID.String()})
}

// EventCustomer is published when a customer belongs to another brand. Its subject is the
// customer's ID.
const EventCustomer = "brands.customer"

// goOver has one person of a customer go to another brand with it, and returns them if they need a
// new passkey there. Whoever is with somebody else besides keeps that account, and gets one there.
func (s *Service) goOver(ctx context.Context, q *db.Queries, u db.PeopleOfBrandMoveRow, customer, to uuid.UUID) (*person, error) {
	switch {
	case u.There != nil:
		// They are there already, with a passkey of their own.
		return nil, q.HandRolesOver(ctx, db.HandRolesOverParams{FromUser: u.ID, ToUser: *u.There, CustomerID: customer})
	case !u.Elsewhere:
		if err := q.SetBrandOfUser(ctx, db.SetBrandOfUserParams{ID: u.ID, BrandID: to}); err != nil {
			return nil, err
		}
		return &person{u.ID, u.Email, u.EmailConfirmedAt != nil}, nil
	}
	added, err := q.InsertUser(ctx, db.InsertUserParams{BrandID: to, Email: u.Email, ConfirmedAt: u.EmailConfirmedAt, Name: u.Name, WebauthnHandle: newHandle(), Now: s.cfg.Now()})
	if err != nil {
		return nil, err
	}
	return &person{added.ID, added.Email, added.EmailConfirmedAt != nil}, q.HandRolesOver(ctx, db.HandRolesOverParams{FromUser: u.ID, ToUser: added.ID, CustomerID: customer})
}

// newHandle makes up what passkeys know an account by.
func newHandle() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // it never fails
	return b
}
