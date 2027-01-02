// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// EmailedRecoveryTTL is how long a recovery link that came by email stays
	// valid.
	EmailedRecoveryTTL = 30 * time.Minute
	// recoveriesPerHour is how many emails with a way back in somebody gets.
	recoveriesPerHour = 3
	// recoveryLate is after how long nobody waits for the email any longer.
	recoveryLate = time.Hour
	// maxAsked is how many addresses wait to be looked up.
	maxAsked = 100

	// eventRecovery is a way back in that is to go out by email. Its subject is
	// the request's ID, and it has no data: the link lets somebody in, so it is
	// made only when the email is sent.
	eventRecovery = "identity.recovery"
	// eventRecovered is an account that was opened with a recovery link. Its
	// subject is the user's ID; its data has the address from which it was.
	eventRecovered = "identity.recovered"
)

var (
	errTooManyRecoveries = connect.NewError(connect.CodeResourceExhausted, "they have had three emails in the last hour: look for the newest one, or wait")
	errNoEmails          = connect.NewError(connect.CodeFailedPrecondition, "no emails can be sent here: ask whoever runs this server")
)

// Mail is how BackIn sends emails, as notices.Service does.
type Mail struct {
	Events interface {
		Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	}
	// Emails reports whether there is a relay for emails, and Send sends one.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	Send   func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
}

// BackIn lets people back in who have lost their passkeys, with a link sent to
// their address (ADR-0034, decision 16). Staff only learn from it how to get a
// link on the server: a mailbox must not open all of that.
type BackIn struct {
	store  *store.Store
	mail   Mail
	brands *brands.Book
	now    func() time.Time
	log    *slog.Logger
	// asked are the addresses that people entered. They are looked up later, so
	// that the answer takes as long for one that is unknown.
	asked chan asked
}

type asked struct {
	brand uuid.UUID
	email string
	from  *netip.Addr
}

// NewBackIn returns the service. Subscribe its Subscribers to the job runner,
// and have it run. A link leads to the address of the brand that somebody's account belongs to.
func NewBackIn(st *store.Store, book *brands.Book, mail Mail, now func() time.Time, log *slog.Logger) *BackIn {
	if now == nil {
		now = time.Now
	}
	return &BackIn{store: st, mail: mail, brands: book, now: now, log: log, asked: make(chan asked, maxAsked)}
}

// LetBackIn has the service offer ways back in by email. Call it before
// Register.
func (s *Service) LetBackIn(b *BackIn) { s.backIn = b }

// Subscribers returns the job that sends the emails.
func (b *BackIn) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "recovery", Types: []string{eventRecovery, eventRecovered, eventAddress, EventAddressChanged}, Handle: b.deliver}}
}

// Run looks up the addresses that people enter, until ctx ends.
func (b *BackIn) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-b.asked:
			if err := b.lookUp(ctx, a); err != nil && ctx.Err() == nil {
				b.log.ErrorContext(ctx, "could not look up an address for a way back in", "error", err)
			}
		}
	}
}

// lookUp has an email sent if an address is somebody's who can sign in.
func (b *BackIn) lookUp(ctx context.Context, a asked) error {
	err := b.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// Whoever only said that the address is theirs comes last, and reads why it does not help.
		all, err := q.PeopleWithEmail(ctx, db.PeopleWithEmailParams{BrandID: a.brand, Email: a.email})
		if err != nil || len(all) == 0 || all[0].DisabledAt != nil {
			return err
		}
		return b.Ask(ctx, tx, q, all[0].ID, nil, a.from)
	})
	if errors.Is(err, errTooManyRecoveries) {
		return nil
	}
	return err
}

// Ask has an email with a way back in sent to somebody once tx commits. by is
// who sends it, who may do so; nil if somebody entered the address. Its error
// is for people.
func (b *BackIn) Ask(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, by *uuid.UUID, from *netip.Addr) error {
	if ok, err := b.mail.Emails(ctx, q); err != nil || !ok {
		return errors.Join(err, errNoEmails)
	}
	if err := q.LockUser(ctx, user); err != nil {
		return err
	}
	if by != nil {
		if u, err := q.GetUser(ctx, user); err != nil {
			return err
		} else if u.EmailConfirmedAt == nil {
			return errNotTheirs
		}
	}
	now := b.now()
	n, err := q.CountRecoveryRequests(ctx, db.CountRecoveryRequestsParams{UserID: user, Since: now.Add(-time.Hour)})
	if err != nil {
		return err
	}
	if n >= recoveriesPerHour {
		return errTooManyRecoveries
	}
	if err := q.DeleteOldRecoveryRequests(ctx, now.Add(-24*time.Hour)); err != nil {
		return err
	}
	id, err := q.InsertRecoveryRequest(ctx, db.InsertRecoveryRequestParams{UserID: user, AskedBy: by, Now: now})
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionRecoveryRequested, ActorUserID: by, ActorIP: from, TargetType: "user", TargetID: user.String(),
	}); err != nil {
		return err
	}
	return b.mail.Events.Publish(ctx, tx, jobs.Event{Type: eventRecovery, Subject: id.String()})
}

// tell has somebody told that their account was opened with a recovery link,
// once tx commits. Without a relay, or on the command line, nobody is told.
func (b *BackIn) tell(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, from *netip.Addr) error {
	if b == nil {
		return nil
	}
	if ok, err := b.mail.Emails(ctx, q); err != nil || !ok {
		return err
	}
	data := map[string]string{}
	if from != nil {
		data["ip"] = from.String()
	}
	return b.mail.Events.Publish(ctx, tx, jobs.Event{Type: eventRecovered, Subject: user.String(), Data: data})
}

func (b *BackIn) deliver(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	if e.Type == eventAddress || e.Type == EventAddressChanged {
		return b.addressEmail(ctx, e, id)
	}
	q := b.store.Queries()
	if e.Type == eventRecovered {
		u, err := q.GetUser(ctx, id)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		at, err := b.brands.Get(ctx, q, u.BrandID)
		if err != nil {
			return err
		}
		return b.mail.Send(ctx, at.ID, mailer.Email{To: u.Email, Subject: "Your account was opened with a recovery link", Text: b.recovered(e, at.URL), Language: "en"})
	}
	r, err := q.GetRecoveryRequest(ctx, id)
	if store.IsNotFound(err) || err == nil && b.now().Sub(r.CreatedAt) >= recoveryLate {
		return nil
	}
	if err != nil {
		return err
	}
	text, link, err := b.wayBack(ctx, q, r)
	if err != nil {
		return err
	}
	return b.mail.Send(ctx, r.BrandID, mailer.Email{
		To: r.Email, Subject: "A way back into your account", Text: text, Language: "en", Button: mailer.Button{Label: "Make a new passkey", URL: link},
	})
}

// wayBack writes what somebody gets who has lost their passkeys: a link, which is returned, too, or
// whom to ask.
func (b *BackIn) wayBack(ctx context.Context, q *db.Queries, r db.GetRecoveryRequestRow) (text, link string, err error) {
	at, err := b.brands.Get(ctx, q, r.BrandID)
	if err != nil {
		return "", "", err
	}
	url := at.URL
	who, ignore := "Somebody asked for a way back into your account at "+url+", because the passkeys are lost.",
		"If this was not you, ignore this email: nothing happens.\n"
	if r.AskedByName != nil {
		who = PlainName(r.AskedByName) + " sends you a way back into your account at " + url + ", because your passkeys are lost."
	}
	if r.EmailConfirmedAt == nil {
		return who + "\n\nNobody has shown yet that this address belongs to the account, so it does not open it. Write to your host, who can let you back in.\n\n" + ignore, "", nil
	}
	staff, err := q.IsStaff(ctx, r.UserID)
	if err != nil {
		return "", "", err
	}
	if staff {
		return who + "\n\nYou work for the host, and a mailbox must not open a whole server. Only whoever is root on the server can let you back in, with:\n\n" +
			"    sudo -u innkeeper innkeeper-core recovery-url --email " + r.Email + "\n\n" + ignore, "", nil
	}
	if r.AskedByName == nil {
		closed, err := q.CustomersWithoutEmailRecovery(ctx, r.UserID)
		if err != nil {
			return "", "", err
		}
		if len(closed) > 0 {
			return fmt.Sprintf("%s\n\n%s has decided that nobody gets back in by email alone. Ask one of its owners to have a link sent to you, on the page People. If you are its owner, ask your host.\n\n%s",
				who, closed[0].Name, ignore), "", nil
		}
	}
	token, hash := NewToken()
	now := b.now()
	ends := now.Add(EmailedRecoveryTTL)
	if err := q.InsertRecoveryToken(ctx, db.InsertRecoveryTokenParams{TokenHash: hash, UserID: r.UserID, Now: now, ExpiresAt: ends, Emailed: true}); err != nil {
		return "", "", err
	}
	link = url + recoverPath + token
	return fmt.Sprintf("%s\n\nOpen this link to make a new passkey. It works once, until %s:\n\n%s\n\n"+
		"Whoever has the link gets into your account: do not pass it on. It signs you out everywhere else.\n\n%s",
		who, ends.UTC().Format("15:04 UTC"), link, ignore), link, nil
}

// recovered writes what somebody gets whose account was opened.
func (b *BackIn) recovered(e jobs.Event, url string) string {
	from := ""
	if ip := e.Data["ip"]; ip != "" {
		from = ", from the address " + ip
	}
	return fmt.Sprintf("On %s%s, somebody opened your account at %s with a recovery link, and made a new passkey. All other sessions were ended.\n\n"+
		"If this was you, all is well.\n\n"+
		"If it was not, somebody else reads your emails:\n\n"+
		"1. Change the password of your mailbox.\n"+
		"2. Sign in with a passkey that you still have, or ask for a new link at %s/recover. A new link signs the other one out.\n"+
		"3. Under Your account, remove the passkeys that are not yours, and end the other sessions.\n"+
		"4. Tell your host, or whoever runs this server.\n",
		e.At.UTC().Format("2 January 2006 at 15:04 UTC"), from, url, url)
}

// linkLike finds what a mail program may make a link of.
var linkLike = regexp.MustCompile(`(?i)://|www\.|[a-z0-9]\.[a-z]{2,}`)

// PlainName returns somebody's name for an email to somebody else, or
// "Somebody". Anybody can choose their name: one that a mail program makes a
// link of would send people elsewhere, with the host's word for it.
func PlainName(name *string) string {
	if name == nil || linkLike.MatchString(*name) {
		return "Somebody"
	}
	return *name
}

// GetRecoveryOptions implements the RecoveryService.
func (h recoveryHandler) GetRecoveryOptions(ctx context.Context, _ *identityv1.GetRecoveryOptionsRequest) (*identityv1.GetRecoveryOptionsResponse, error) {
	b := h.s.backIn
	if b == nil {
		return &identityv1.GetRecoveryOptionsResponse{}, nil
	}
	ok, err := b.mail.Emails(ctx, h.s.store.Queries())
	if err != nil {
		return nil, h.s.internal(ctx, "look for an email relay", err)
	}
	return &identityv1.GetRecoveryOptionsResponse{Emails: ok}, nil
}

// RequestRecovery implements the RecoveryService.
func (h recoveryHandler) RequestRecovery(ctx context.Context, req *identityv1.RequestRecoveryRequest) (*identityv1.RequestRecoveryResponse, error) {
	email, err := CheckEmail(req.GetEmail())
	if err != nil {
		return nil, err
	}
	can, err := h.GetRecoveryOptions(ctx, &identityv1.GetRecoveryOptionsRequest{})
	if err != nil {
		return nil, err
	}
	if !can.GetEmails() {
		return nil, errNoEmails
	}
	// Whether anybody has the address is looked up later: neither the answer
	// nor the time it takes says anything of it.
	select {
	case h.s.backIn.asked <- asked{brands.Here(ctx).ID, email, callerOf(ctx).ip}:
		return &identityv1.RequestRecoveryResponse{}, nil
	default:
		return nil, connect.NewError(connect.CodeResourceExhausted, "too many people ask at once: try again in a minute")
	}
}
