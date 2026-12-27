// SPDX-License-Identifier: AGPL-3.0-only

// Package form reads the requests about what is sold and billed, and refuses what is wrong
// with them in words for people.
package form

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ErrClosed is the answer where nothing is sold.
var ErrClosed = connect.NewError(connect.CodeFailedPrecondition, "nothing is sold here: this installation is not a commercial hosting service")

// Opened refuses where nothing is sold (decision 21).
func Opened(profile string) error {
	if !setup.Has(profile, setup.FeatureCommerce) {
		return ErrClosed
	}
	return nil
}

// Open is Opened for whoever only reads.
func Open(ctx context.Context, q *db.Queries) error {
	i, err := q.GetInstallation(ctx)
	if err != nil {
		return err
	}
	return Opened(i.Profile)
}

// KeepOpen is Opened for whoever changes something: it stays so until the transaction
// ends.
func KeepOpen(ctx context.Context, q *db.Queries) error {
	profile, err := q.ShareProfile(ctx)
	if err != nil {
		return err
	}
	return Opened(profile)
}

// Fail returns err as it is if it is for people, and otherwise logs it.
func Fail(ctx context.Context, log *slog.Logger, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

// Invalid is the error for what a request has wrong, for people.
func Invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
}

// Caller is who calls, and from where.
type Caller struct {
	User uuid.UUID
	IP   netip.Addr
}

// CallerOf returns who calls.
func CallerOf(ctx context.Context) (Caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return Caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return Caller{p.UserID, auth.PeerAddr(ctx)}, nil
}

// Record writes to the audit log what somebody did.
func (c Caller) Record(ctx context.Context, q *db.Queries, action, kind string, id uuid.UUID, now time.Time, details map[string]string) error {
	_, err := audit.Append(ctx, q, now, audit.Event{
		Action: action, ActorUserID: &c.User, ActorIP: &c.IP, TargetType: kind, TargetID: id.String(), Details: details,
	})
	return err
}

// Line makes a text of a request's fit into a line, and checks its length.
func Line(what, text string, least, most int) (string, error) {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	return text, fits(what, text, least, most)
}

// Paragraphs is Line for a text that may have several.
func Paragraphs(what, text string, most int) (string, error) {
	text = strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) && !unicode.IsSpace(r) || r == '\r' {
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
	text = strings.TrimSpace(text)
	return text, fits(what, text, 0, most)
}

func fits(what, text string, least, most int) error {
	switch n := utf8.RuneCountInString(text); {
	case n < least:
		return Invalid("enter %s", what)
	case n > most:
		return Invalid("%s has more than %d characters", what, most)
	}
	return nil
}

// Amount checks an amount of a request's.
func Amount(m *salesv1.Money) (money.Amount, error) {
	c, ok := money.CurrencyOf(m.GetCurrency())
	if !ok {
		return money.Amount{}, Invalid("%.10q is no currency: use a code such as EUR", m.GetCurrency())
	}
	if m.Decimals != nil && int64(m.GetDecimals()) != int64(c.Decimals) {
		// Whoever takes yen for a currency with cents would be off by a factor of 100.
		return money.Amount{}, Invalid("%s has %d digits after the point, and not %d", c.Code, c.Decimals, m.GetDecimals())
	}
	return money.New(m.GetUnits(), c.Code)
}

// Message is an amount as the contract has it.
func Message(units int64, currency string) *salesv1.Money {
	c, _ := money.CurrencyOf(currency)
	decimals := uint32(c.Decimals) //nolint:gosec // up to 3
	return &salesv1.Money{Units: units, Currency: currency, Decimals: &decimals}
}
