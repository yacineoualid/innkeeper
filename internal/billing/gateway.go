// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// serviceStripe is the one payment service so far.
const serviceStripe = "stripe"

var (
	publicKeyLike = regexp.MustCompile(`^pk_(live|test)_[A-Za-z0-9]{8,250}$`)
	secretKeyLike = regexp.MustCompile(`^rk_(live|test)_[A-Za-z0-9]{8,250}$`)

	errNoGateway = connect.NewError(connect.CodeFailedPrecondition, "no payment service is connected")
)

// gatewayAAD binds a sealed key to its row.
func gatewayAAD(id uuid.UUID) []byte { return []byte("payment service " + id.String()) }

// service is the account with a payment service, with its key.
func (s *Service) service(p db.PaymentService) (pay.Service, error) {
	key, err := s.cfg.Keyring.Open(p.KeySealed, gatewayAAD(p.ID))
	if err != nil {
		return nil, err
	}
	return s.stripe(p.PublicKey, string(key)), nil
}

func (s *Service) stripe(public, secret string) pay.Service {
	return &stripe.Client{Key: secret, PublicKey: public, URL: s.cfg.StripeURL, Pause: s.pause}
}

// gateway returns the account of a seller that is connected, or errNoGateway.
func gateway(ctx context.Context, q *db.Queries, seller uuid.UUID) (db.GetPaymentServiceRow, error) {
	p, err := q.GetPaymentService(ctx, seller)
	if store.IsNotFound(err) {
		return p, errNoGateway
	}
	return p, err
}

// askedGateway is that of the seller whom somebody of the staff looks at.
func askedGateway(ctx context.Context, q *db.Queries) (db.GetPaymentServiceRow, error) {
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return db.GetPaymentServiceRow{}, err
	}
	return gateway(ctx, q, seller)
}

func gatewayMessage(r db.GetPaymentServiceRow) *billingv1.Gateway {
	p := r.PaymentService
	out := &billingv1.Gateway{
		Service: p.Service, AccountId: p.AccountID, AccountName: p.AccountName, Real: p.Real, PublicKey: p.PublicKey, KeyHint: p.KeyHint,
		ConnectedAt: timestamppb.New(p.ConnectedAt), CheckedAt: timestamppb.New(p.CheckedAt), Missing: p.Missing, Problem: p.Problem, TrialCustomerName: r.TrialCustomerName, NotShown: p.NotShown, CatchingUp: p.MissedSince != nil, SaysUsTaxes: p.SaysUsTaxes, UsStates: p.UsStates,
	}
	if p.ProblemSince != nil {
		out.ProblemSince = timestamppb.New(*p.ProblemSince)
	}
	if p.TrialCustomerID != nil {
		out.TrialCustomerId = p.TrialCustomerID.String()
	}
	return out
}

// ReadGateway implements the GatewayService.
func (s *Service) ReadGateway(ctx context.Context, _ *billingv1.ReadGatewayRequest) (*billingv1.ReadGatewayResponse, error) {
	out := &billingv1.ReadGatewayResponse{}
	for _, r := range stripe.Rights() {
		out.Rights = append(out.Rights, &billingv1.GatewayRight{Name: r.Name, Write: r.Write, Why: r.Why, Optional: r.Optional})
	}
	seller, err := sellers.AskedID(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	lost, err := s.store.Queries().ListLostPayments(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list the payments for bills that are gone", err)
	}
	out.Lost = lostMessages(lost)
	missing, err := s.store.Queries().ListTaxReportProblems(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list what is missing in the tax reports", err)
	}
	for _, r := range missing {
		m := &billingv1.MissingReport{InvoiceId: r.InvoiceID.String(), InvoiceNumber: r.Number, Problem: r.Problem}
		if r.CustomerID != nil {
			m.CustomerId = r.CustomerID.String()
		}
		out.MissingReports = append(out.MissingReports, m)
	}
	odd, err := s.store.Queries().OddAttempts(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list what was not booked", err)
	}
	for _, r := range odd {
		a := r.PaymentAttempt
		m := &billingv1.OddPayment{
			CustomerName: r.CustomerName, InvoiceId: a.InvoiceID.String(), InvoiceNumber: r.Number, Amount: units(a.Amount, a.Currency), Problem: a.Problem, At: timestamppb.New(*a.FinishedAt),
		}
		if a.PaymentID != nil {
			m.PaymentId = *a.PaymentID
		}
		if a.CustomerID != nil {
			m.CustomerId = a.CustomerID.String()
		}
		out.Odd = append(out.Odd, m)
	}
	p, err := askedGateway(ctx, s.store.Queries())
	if errors.Is(err, errNoGateway) {
		return out, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	out.Gateway = gatewayMessage(p)
	return out, nil
}

// parseKeys checks what somebody copied, and says whether real money moves with it.
func parseKeys(public, secret string) (pub, sec string, real bool, err error) {
	pub, sec = strings.TrimSpace(public), strings.TrimSpace(secret)
	if strings.HasPrefix(sec, "sk_") || strings.HasPrefix(pub, "sk_") {
		return "", "", false, form.Invalid("this is the secret key of the whole account, and whoever has it can take all money out. Make a restricted key at Stripe: it begins with rk_. Nothing was kept of this one")
	}
	if strings.HasPrefix(sec, "pk_") && strings.HasPrefix(pub, "rk_") {
		pub, sec = sec, pub // the wrong way round, and clear all the same
	}
	p, k := publicKeyLike.FindStringSubmatch(pub), secretKeyLike.FindStringSubmatch(sec)
	switch {
	case p == nil:
		return "", "", false, form.Invalid("the publishable key begins with pk_live_, or with pk_test_ for trying out")
	case k == nil:
		return "", "", false, form.Invalid("the restricted key begins with rk_live_, or with rk_test_ for trying out")
	case p[1] != k[1]:
		return "", "", false, form.Invalid("one of the keys is for real money, and the other one for trying out")
	}
	return pub, sec, p[1] == "live", nil
}

// ConnectGateway implements the GatewayService.
func (s *Service) ConnectGateway(ctx context.Context, req *billingv1.ConnectGatewayRequest) (*billingv1.ConnectGatewayResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetService() != serviceStripe {
		return nil, form.Invalid("Innkeeper does not know this payment service")
	}
	public, secret, real, err := parseKeys(req.GetPublicKey(), req.GetSecretKey())
	if err != nil {
		return nil, err
	}
	account, err := s.stripe(public, secret).Account(ctx)
	if err != nil {
		return nil, s.fail(ctx, "check the keys", keyProblem(err))
	}
	if account.Real != real {
		return nil, form.Invalid("Stripe says something else than the key does of whether this is real money")
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.Asked(ctx, q)
		if err == nil {
			seller, err = q.LockSeller(ctx, seller.ID)
		}
		if store.IsNotFound(err) {
			return errNoSeller
		}
		if err != nil {
			return err
		}
		// What moves there would be in the books of both.
		if taken, err := q.AccountOfAnother(ctx, db.AccountOfAnotherParams{SellerID: seller.ID, Service: serviceStripe, AccountID: account.ID}); err != nil {
			return err
		} else if taken {
			return connect.NewError(connect.CodeFailedPrecondition, "another firm here is connected with this account. Each needs one of its own at Stripe, as what moves there is in its books")
		}
		details := map[string]string{"service": serviceStripe, "account": account.ID, "key": hint(secret)}
		action := audit.ActionGatewayKeyReplaced
		var p db.PaymentService
		if r, err := q.GetPaymentService(ctx, seller.ID); err == nil {
			p = r.PaymentService
			if p.AccountID != account.ID || p.Real != real {
				return connect.NewError(connect.CodeFailedPrecondition, "another account is connected, or the other key was for trying out. Disconnect it first")
			}
		} else if store.IsNotFound(err) {
			// If it was connected before, what was paid through it goes on where it was.
			action = audit.ActionGatewayConnected
			p, err = q.FormerPaymentService(ctx, db.FormerPaymentServiceParams{SellerID: seller.ID, Service: serviceStripe, AccountID: account.ID, Real: real})
			if store.IsNotFound(err) {
				id := uuid.New()
				sealed, err := s.cfg.Keyring.Seal([]byte(secret), gatewayAAD(id))
				if err != nil {
					return err
				}
				if err := q.InsertPaymentService(ctx, db.InsertPaymentServiceParams{
					ID: id, SellerID: seller.ID, Service: serviceStripe, AccountID: account.ID, AccountName: account.Name, Country: account.Country, Real: real,
					PublicKey: public, KeySealed: sealed, KeyHint: hint(secret), Missing: nonNil(account.Missing), Now: now, By: &by.User,
				}); err != nil {
					return err
				}
				return by.Record(ctx, q, action, "payment_service", id, now, details)
			}
			if err != nil {
				return err
			}
		} else {
			return err
		}
		sealed, err := s.cfg.Keyring.Seal([]byte(secret), gatewayAAD(p.ID))
		if err != nil {
			return err
		}
		if err := q.ReplacePaymentServiceKey(ctx, db.ReplacePaymentServiceKeyParams{
			ID: p.ID, PublicKey: public, KeySealed: sealed, KeyHint: hint(secret), AccountName: account.Name, Country: account.Country, Missing: nonNil(account.Missing), Now: now,
		}); err != nil {
			return err
		}
		return by.Record(ctx, q, action, "payment_service", p.ID, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "connect the payment service", err)
	}
	// From now on, nothing new is missed. If it does not work, the next look does it.
	p, err := askedGateway(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	if err := s.ask(ctx, p.PaymentService, false); err != nil {
		s.log.InfoContext(ctx, "the payment service is connected, and does not say yet what is new", "error", err)
	}
	if p, err = askedGateway(ctx, s.store.Queries()); err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	return &billingv1.ConnectGatewayResponse{Gateway: gatewayMessage(p)}, nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// hint is what people know a key by.
func hint(key string) string { return key[max(0, len(key)-4):] }

// keyProblem says in plain words why a key does not work.
func keyProblem(err error) error {
	switch {
	case errors.Is(err, pay.ErrKey):
		return form.Invalid("Stripe does not take this key. Copy it again: Stripe shows it only once")
	case errors.Is(err, stripe.ErrAccount):
		return form.Invalid("Innkeeper cannot see whose key this is. Add the right Accounts (Read) to it at Stripe, and try again")
	case errors.Is(err, stripe.ErrOther):
		return form.Invalid("the two keys are not of the same account at Stripe")
	case errors.Is(err, pay.ErrLater):
		return connect.NewError(connect.CodeUnavailable, "Stripe does not answer now. Try again in a minute")
	}
	return err
}

// CheckGateway implements the GatewayService.
func (s *Service) CheckGateway(ctx context.Context, _ *billingv1.CheckGatewayRequest) (*billingv1.CheckGatewayResponse, error) {
	p, err := askedGateway(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	if err := s.check(ctx, p.PaymentService); err != nil && !errors.Is(err, pay.ErrKey) {
		return nil, s.fail(ctx, "check the key", keyProblem(err))
	}
	if p, err = askedGateway(ctx, s.store.Queries()); err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	return &billingv1.CheckGatewayResponse{Gateway: gatewayMessage(p)}, nil
}

// AskGateway implements the GatewayService.
func (s *Service) AskGateway(ctx context.Context, _ *billingv1.AskGatewayRequest) (*billingv1.AskGatewayResponse, error) {
	p, err := askedGateway(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	// What is wrong with the key is on the page.
	if err := s.ask(ctx, p.PaymentService, true); err != nil && !errors.Is(err, pay.ErrKey) && !errors.Is(err, pay.ErrRight) {
		return nil, s.fail(ctx, "ask the payment service what is new", keyProblem(err))
	}
	return &billingv1.AskGatewayResponse{}, nil
}

// check asks the service whether the key is still good, and notes the answer.
func (s *Service) check(ctx context.Context, p db.PaymentService) error {
	service, err := s.service(p)
	if err != nil {
		return err
	}
	account, err := service.Account(ctx)
	now := s.now()
	if err == nil {
		if err := s.store.Queries().NotePaymentServiceCheck(ctx, db.NotePaymentServiceCheckParams{ID: p.ID, AccountName: account.Name, Country: account.Country, Missing: nonNil(account.Missing), Now: now}); err != nil {
			return err
		}
		if err := s.readStates(ctx, service, p); err != nil {
			s.log.WarnContext(ctx, "the payment service does not say where the host is registered for taxes", "error", err)
		}
		if err := s.announce(ctx, service, p); err != nil {
			// People can pay in the other ways, and the next look tries it again.
			s.log.WarnContext(ctx, "the payment service does not know the page for paying", "error", err)
		}
		return nil
	}
	return errors.Join(err, s.noteProblem(ctx, p, err, now))
}

// readStates keeps in which states the host is registered, for the page.
func (s *Service) readStates(ctx context.Context, service pay.Service, p db.PaymentService) error {
	t, ok := service.(pay.Taxes)
	if !ok || !p.SaysUsTaxes {
		return nil
	}
	states, err := t.TaxStates(ctx)
	if err != nil {
		return err
	}
	return s.store.Queries().SetUsTaxes(ctx, db.SetUsTaxesParams{ID: p.ID, Says: true, States: states})
}

// announce has the service know the page for paying, without which it shows no Apple Pay there.
func (s *Service) announce(ctx context.Context, service pay.Service, p db.PaymentService) error {
	q := s.store.Queries()
	hosts, err := s.payHosts(ctx, q, p.SellerID)
	if err != nil || len(hosts) == 0 {
		return err
	}
	var notShown []string
	for i, host := range hosts {
		// One of another brand is told of once; what is said of the first is on the page.
		if i > 0 && slices.Contains(strings.Fields(p.Announced), host) {
			continue
		}
		not, err := service.Announce(ctx, host)
		if errors.Is(err, pay.ErrRight) {
			not, err = []string{"Apple Pay and Google Pay: the key lacks the right for it"}, nil
		}
		if err != nil {
			return err
		}
		if i == 0 {
			notShown = not
		}
	}
	return q.SetAnnounced(ctx, db.SetAnnouncedParams{ID: p.ID, Host: strings.Join(hosts, " "), NotShown: nonNil(notShown)})
}

// payHosts are the hosts of a seller's page for paying: one for each of its brands that has a name.
func (s *Service) payHosts(ctx context.Context, q *db.Queries, seller uuid.UUID) ([]string, error) {
	all, err := s.cfg.Brands.All(ctx, q)
	var out []string
	for _, b := range all {
		if host := payHost(b.URL); host != "" && b.Seller == seller {
			out = append(out, host)
		}
	}
	return out, err
}

// payHost is the host of the page for paying at an address, or nothing if that has no name.
func payHost(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || !strings.Contains(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil {
		return ""
	}
	return u.Hostname()
}

// noteProblem keeps why a service cannot be used, for the page, and has the staff told once.
// No answer now is not one: the next look may have it.
func (s *Service) noteProblem(ctx context.Context, p db.PaymentService, err error, now time.Time) error {
	if !errors.Is(err, pay.ErrKey) {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.NotePaymentServiceProblem(ctx, db.NotePaymentServiceProblemParams{ID: p.ID, Problem: "Stripe does not take the key any more. Make a new one there, and enter it here.", Now: &now})
		if err != nil || n == 0 {
			return err
		}
		return s.tell(ctx, tx, q, p.SellerID, "Nobody can pay by card", "Stripe does not take the key any more that Innkeeper has. Your customers can pay by bank transfer alone until you make a new key at Stripe and enter it here: "+s.cfg.PublicURL+"/console/sales/ways-to-pay\n")
	})
}

// SetTrialCustomer implements the GatewayService.
func (s *Service) SetTrialCustomer(ctx context.Context, req *billingv1.SetTrialCustomerRequest) (*billingv1.SetTrialCustomerResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	var customer *uuid.UUID
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, errNoCustomer
		}
		customer = &id
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		p, err := askedGateway(ctx, q)
		if err != nil {
			return err
		}
		if p.PaymentService.Real {
			return connect.NewError(connect.CodeFailedPrecondition, "the key is for real money, and all customers see the ways to pay")
		}
		details := map[string]string{"customer": ""}
		if customer != nil {
			org, err := lock(ctx, q, *customer)
			if err != nil {
				return err
			}
			if err := sellers.Theirs(ctx, q, p.PaymentService.SellerID, org); err != nil {
				return err
			}
			details["customer"] = org.Name
		}
		if err := q.SetTrialCustomer(ctx, db.SetTrialCustomerParams{ID: p.PaymentService.ID, CustomerID: customer}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionGatewayTrial, "payment_service", p.PaymentService.ID, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "say who tries the ways to pay", err)
	}
	return &billingv1.SetTrialCustomerResponse{}, nil
}

// DisconnectGateway implements the GatewayService.
func (s *Service) DisconnectGateway(ctx context.Context, _ *billingv1.DisconnectGatewayRequest) (*billingv1.DisconnectGatewayResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if p, err := askedGateway(ctx, s.store.Queries()); err == nil && p.PaymentService.SaysUsTaxes {
		return nil, errSaysTaxes
	}
	if err := s.endAll(ctx); err != nil && !errors.Is(err, pay.ErrKey) && !errors.Is(err, pay.ErrLater) {
		return nil, s.fail(ctx, "end the open payments", err)
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		p, err := askedGateway(ctx, q)
		if err != nil {
			return err
		}
		if p.PaymentService.SaysUsTaxes {
			return errSaysTaxes
		}
		if err := q.DisconnectPaymentService(ctx, db.DisconnectPaymentServiceParams{ID: p.PaymentService.ID, Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionGatewayDisconnected, "payment_service", p.PaymentService.ID, now, map[string]string{"service": p.PaymentService.Service, "account": p.PaymentService.AccountID})
	})
	if err != nil {
		return nil, s.fail(ctx, "disconnect the payment service", err)
	}
	return &billingv1.DisconnectGatewayResponse{}, nil
}

// endAll ends all payments that somebody could still make, before the key is gone. What is on
// its way stays: Innkeeper goes on with it once the same account is connected again.
func (s *Service) endAll(ctx context.Context) error {
	q := s.store.Queries()
	p, err := askedGateway(ctx, q)
	if err != nil {
		return err
	}
	all, err := q.AttemptsToEnd(ctx, p.PaymentService.ID)
	if err != nil {
		return err
	}
	for _, a := range all {
		if err := s.finish(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// usable says whether customers can pay with a service: its key is good, and has all rights
// that paying needs, and Innkeeper knows what was paid already.
func usable(p db.PaymentService) bool {
	return p.KeySealed != nil && p.Problem == "" && p.MissedSince == nil && !slices.ContainsFunc(stripe.Rights(), func(r pay.Right) bool { return !r.Optional && slices.Contains(p.Missing, r.Name) })
}
