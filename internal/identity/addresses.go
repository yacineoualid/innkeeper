// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// Whose an email address is (ADR-0051, decision 20). Whoever orders in the shop makes their
// account on the page of the order, with the address that they entered. Nobody has shown then
// that it is theirs: they may have mistyped it, or it may be somebody else's. So it opens
// nothing, and keeps nobody else from it, until whoever is signed in opens a link that was sent
// there.

const (
	// AddressLinkTTL is how long the link of such an email can be used.
	AddressLinkTTL = 24 * time.Hour
	// addressesPerHour and addressesPerDay are how many of them somebody has sent.
	addressesPerHour = 3
	addressesPerDay  = 10

	// eventAddress is an email with a link that is to go out. Its subject is the request's ID, and
	// it has no data, as with eventRecovery.
	eventAddress = "identity.address"
	// EventAddressChanged is an account that has another address. Its subject is the user's ID. Its
	// data has the address from before (AddressBefore) and whether that was theirs (AddressWasTheirs).
	EventAddressChanged = "identity.address_changed"
	AddressBefore       = "before"
	AddressWasTheirs    = "confirmed"
)

var (
	errBadAddressLink   = errBadLink("confirmation")
	errLinkForOther     = connect.NewError(connect.CodePermissionDenied, "this link is for another account: sign in with the one that asked for it, and open it again")
	errAddressTaken     = connect.NewError(connect.CodeAlreadyExists, "another account has this address: sign in with that one, or use another address")
	errTooManyAddresses = connect.NewError(connect.CodeResourceExhausted, "you have had several of these emails: look for the newest one, or wait an hour")
	errSameAddress      = connect.NewError(connect.CodeInvalidArgument, "this is your address already")
	errNotTheirs        = connect.NewError(connect.CodeFailedPrecondition, "they have not shown yet that this address is theirs, so no link goes there. Whoever is root on the server can make one: innkeeper-core recovery-url")
)

// SendAddressLink implements the AccountService.
func (h accountHandler) SendAddressLink(ctx context.Context, _ *identityv1.SendAddressLinkRequest) (*identityv1.SendAddressLinkResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.s.askAddress(ctx, p.UserID, p.Email); err != nil {
		return nil, h.s.internal(ctx, "send an email to somebody's address", err)
	}
	return &identityv1.SendAddressLinkResponse{}, nil
}

// ChangeAddress implements the AccountService.
func (h accountHandler) ChangeAddress(ctx context.Context, req *identityv1.ChangeAddressRequest) (*identityv1.ChangeAddressResponse, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	email, err := CheckEmail(req.GetEmail())
	if err != nil {
		return nil, err
	}
	if email == p.Email {
		return nil, errSameAddress
	}
	if err := h.s.askAddress(ctx, p.UserID, email); err != nil {
		return nil, h.s.internal(ctx, "send an email to somebody's new address", err)
	}
	return &identityv1.ChangeAddressResponse{}, nil
}

// askAddress has an email sent to an address, with a link that shows that it is the user's.
func (s *Service) askAddress(ctx context.Context, user uuid.UUID, email string) error {
	if s.backIn == nil {
		return errNoEmails
	}
	now := s.now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if ok, err := s.backIn.mail.Emails(ctx, q); err != nil || !ok {
			return errors.Join(err, errNoEmails)
		}
		if err := q.LockUser(ctx, user); err != nil {
			return err
		}
		for _, most := range []struct {
			in   time.Duration
			many int64
		}{{time.Hour, addressesPerHour}, {24 * time.Hour, addressesPerDay}} {
			n, err := q.CountAddressRequests(ctx, db.CountAddressRequestsParams{UserID: user, Since: now.Add(-most.in)})
			if err != nil {
				return err
			}
			if n >= most.many {
				return errTooManyAddresses
			}
		}
		if err := q.DeleteOldAddressRequests(ctx, now.Add(-2*AddressLinkTTL)); err != nil {
			return err
		}
		id, err := q.InsertAddressRequest(ctx, db.InsertAddressRequestParams{UserID: user, Email: email, Now: now})
		if err != nil {
			return err
		}
		return s.backIn.mail.Events.Publish(ctx, tx, jobs.Event{Type: eventAddress, Subject: id.String()})
	})
}

// ConfirmAddress implements the AccountService.
func (h accountHandler) ConfirmAddress(ctx context.Context, req *identityv1.ConfirmAddressRequest) (*identityv1.ConfirmAddressResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	hash, ok := hashToken(req.GetToken())
	if !ok {
		return nil, errBadAddressLink
	}
	var email string
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var err error
		if email, err = s.linkOf(ctx, q, p.UserID, hash); err != nil {
			return err
		}
		return s.confirmAddress(ctx, tx, q, p.UserID, email)
	})
	if err != nil {
		return nil, s.internal(ctx, "confirm somebody's address", err)
	}
	return &identityv1.ConfirmAddressResponse{Email: email}, nil
}

// linkOf uses a link up, and returns the address to which it was sent.
func (s *Service) linkOf(ctx context.Context, q *db.Queries, user uuid.UUID, hash []byte) (string, error) {
	now := s.now()
	since := now.Add(-AddressLinkTTL)
	email, err := q.UseAddressRequest(ctx, db.UseAddressRequestParams{TokenHash: hash, UserID: user, Now: now, Since: since})
	if !store.IsNotFound(err) {
		return email, err
	}
	whose, err := q.AddressRequestOf(ctx, db.AddressRequestOfParams{TokenHash: hash, Since: since})
	if err == nil && whose != user {
		return "", errLinkForOther
	}
	if err == nil || !store.IsNotFound(err) {
		return "", errors.Join(err, errBadAddressLink) // there is a newer one
	}
	inv, err := q.InvitationToConfirm(ctx, db.InvitationToConfirmParams{TokenHash: hash, BrandID: brands.Here(ctx).ID, Now: now})
	switch {
	case store.IsNotFound(err):
		return "", errBadAddressLink
	case err != nil:
		return "", err
	case inv.AcceptedBy == nil || *inv.AcceptedBy != user:
		return "", errLinkForOther
	}
	return inv.Email, nil
}

// confirmAddress gives an account an address that is its own.
func (s *Service) confirmAddress(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, email string) error {
	now := s.now()
	was, err := q.ConfirmAddress(ctx, db.ConfirmAddressParams{ID: user, Email: email, Now: now})
	if store.IsUniqueViolation(err) {
		return errAddressTaken
	}
	if err != nil {
		return err
	}
	details := map[string]string{"email": email}
	changed := was.OldEmail != email
	if changed {
		details["before"] = was.OldEmail
		// Whoever reads the old mailbox gets in no more.
		if err := q.DeleteUnusedRecoveryTokens(ctx, user); err != nil {
			return err
		}
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionAddressConfirmed, ActorUserID: &user, ActorIP: callerOf(ctx).ip, TargetType: "user", TargetID: user.String(), Details: details,
	}); err != nil || !changed || s.backIn == nil {
		return err
	}
	data := map[string]string{AddressBefore: was.OldEmail}
	if was.OldConfirmedAt != nil {
		data[AddressWasTheirs] = "yes"
	}
	return s.backIn.mail.Events.Publish(ctx, tx, jobs.Event{Type: EventAddressChanged, Subject: user.String(), Data: data})
}

// addressLetters are the emails about an address.
type addressLetters struct {
	language string
	// link has the panel, the last moment, and the link. taken is the text if another account has
	// the address.
	subject, link, taken string
	// changed goes to the old address, with the panel and the new one.
	changedSubject, changed string
	// mine is the button that says so.
	mine string
}

// addressWords are the emails, by language.
var addressWords = map[string]addressLetters{
	"en": {
		language: "en",
		subject:  "Is this address yours?",
		link: "Somebody with an account at %[1]s says that this is their address.\n\nIf it was you, open this link in the browser in which you are signed in. It works once, until %[2]s:\n\n%[3]s\n\n" +
			"After that, this address lets you back in if you lose your passkeys.\n\nIf it was not you, ignore this email: nothing happens.\n",
		taken: "Somebody with an account at %[1]s says that this is their address. But another account there has it already, and an address can have only one.\n\n" +
			"If it was you, sign in with that other account, or use another address. If you have lost its passkeys, this lets you back in:\n\n%[1]s/recover\n\nIf it was not you, ignore this email: nothing happens.\n",
		mine:           "This is my address",
		changedSubject: "Your account has another email address",
		changed: "Your account at %[1]s now has another email address: %[2]s. Nothing more is sent to this one, and it no longer lets you back in.\n\n" +
			"If it was not you, somebody else is in your account. Sign in at once, change the address back under Your account, and remove the passkeys that are not yours. If you cannot, write to your host.\n",
	},
	"de": {
		language: "de",
		subject:  "Ist das Ihre Adresse?",
		link: "Jemand mit einem Zugang zu %[1]s gibt diese Adresse als die eigene an.\n\nWenn Sie das waren, öffnen Sie diesen Link in dem Browser, in dem Sie angemeldet sind. Er funktioniert einmal, bis %[2]s:\n\n%[3]s\n\n" +
			"Danach kommen Sie mit dieser Adresse wieder hinein, falls Sie Ihre Passkeys verlieren.\n\nWenn Sie es nicht waren, beachten Sie diese E-Mail nicht: Es passiert nichts.\n",
		taken: "Jemand mit einem Zugang zu %[1]s gibt diese Adresse als die eigene an. Sie gehört dort aber schon zu einem anderen Zugang, und jede Adresse kann nur zu einem gehören.\n\n" +
			"Wenn Sie das waren, melden Sie sich mit dem anderen Zugang an, oder nehmen Sie eine andere Adresse. Falls Sie dessen Passkeys verloren haben, kommen Sie hier wieder hinein:\n\n%[1]s/recover\n\nWenn Sie es nicht waren, beachten Sie diese E-Mail nicht: Es passiert nichts.\n",
		mine:           "Das ist meine Adresse",
		changedSubject: "Ihr Zugang hat eine andere E-Mail-Adresse",
		changed: "Ihr Zugang zu %[1]s hat jetzt eine andere E-Mail-Adresse: %[2]s. An diese hier schreiben wir nicht mehr, und mit ihr kommen Sie nicht mehr hinein.\n\n" +
			"Wenn Sie das nicht waren, ist jemand anderes in Ihrem Zugang. Melden Sie sich sofort an, ändern Sie die Adresse unter Your account zurück, und entfernen Sie die Passkeys, die nicht Ihre sind. Wenn das nicht geht, schreiben Sie Ihrem Anbieter.\n",
	},
}

// addressEmail sends what the events about addresses are for.
func (b *BackIn) addressEmail(ctx context.Context, e jobs.Event, id uuid.UUID) error {
	q := b.store.Queries()
	if e.Type == EventAddressChanged {
		if e.Data[AddressWasTheirs] == "" {
			return nil // nobody knows whose that one was
		}
		u, err := q.GetUser(ctx, id)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		w, err := wordsFor(ctx, q, id)
		if err != nil {
			return err
		}
		at, err := b.brands.Get(ctx, q, u.BrandID)
		if err != nil {
			return err
		}
		return b.mail.Send(ctx, at.ID, mailer.Email{To: e.Data[AddressBefore], Subject: w.changedSubject, Text: fmt.Sprintf(w.changed, at.URL, u.Email), Language: w.language})
	}
	r, err := q.GetAddressRequest(ctx, id)
	if store.IsNotFound(err) || err == nil && b.now().Sub(r.CreatedAt) >= recoveryLate {
		return nil
	}
	if err != nil {
		return err
	}
	w, err := wordsFor(ctx, q, r.UserID)
	if err != nil {
		return err
	}
	at, err := b.brands.Get(ctx, q, r.BrandID)
	if err != nil {
		return err
	}
	url := at.URL
	if r.Taken {
		return b.mail.Send(ctx, at.ID, mailer.Email{To: r.Email, Subject: w.subject, Text: fmt.Sprintf(w.taken, url), Language: w.language})
	}
	token, hash := NewToken()
	if err := q.SetAddressToken(ctx, db.SetAddressTokenParams{ID: id, TokenHash: hash}); err != nil {
		return err
	}
	link := url + "/confirm?language=" + w.language + "#token=" + token
	return b.mail.Send(ctx, at.ID, mailer.Email{
		To: r.Email, Subject: w.subject, Text: fmt.Sprintf(w.link, url, r.CreatedAt.Add(AddressLinkTTL).UTC().Format("2006-01-02, 15:04 UTC"), link), Language: w.language, Button: mailer.Button{Label: w.mine, URL: link},
	})
}

// wordsFor are the words for somebody: in the language of their bills, if they get any.
func wordsFor(ctx context.Context, q *db.Queries, user uuid.UUID) (addressLetters, error) {
	language, err := q.LanguageOfUser(ctx, user)
	if err != nil && !store.IsNotFound(err) {
		return addressWords["en"], err
	}
	if w, ok := addressWords[strings.ToLower(language)]; ok {
		return w, nil
	}
	return addressWords["en"], nil
}
