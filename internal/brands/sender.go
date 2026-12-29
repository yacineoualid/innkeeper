// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The address from which the emails of a brand come, and the relay that takes them (ADR-0067, decision
// 19). Without them, they have the brand's name, and the address and the relay of the installation.

const maxPassword = 1000

func senderAAD(brand uuid.UUID) []byte { return []byte("brand-relay:" + brand.String()) }

// Relay returns the relay for the emails of a brand, where main is that of the installation. own says
// that somebody entered something for this brand.
func Relay(ctx context.Context, q *db.Queries, keyring *secrets.Keyring, main mailer.Relay, brand uuid.UUID) (r mailer.Relay, own bool, err error) {
	row, err := q.GetBrandSender(ctx, brand)
	if store.IsNotFound(err) {
		return main, false, nil
	}
	if err != nil {
		return main, false, fmt.Errorf("read the sender of a brand: %w", err)
	}
	r = main
	r.Sender = row.Address
	if row.Host == "" {
		return r, true, nil
	}
	r.Host, r.Port, r.User, r.Password = row.Host, int(row.Port), row.Username, ""
	if row.ResellerID != nil {
		// Whoever entered it does not stand where this server does.
		r.Control = inside.Control
	}
	if row.PasswordSealed != nil {
		if keyring == nil {
			return r, true, errors.New("no key-encryption key to open the password of a brand's relay with")
		}
		b, err := keyring.Open(row.PasswordSealed, senderAAD(brand))
		if err != nil {
			return r, true, fmt.Errorf("open the password of a brand's relay: %w", err)
		}
		r.Password = string(b)
	}
	return r, true, nil
}

func senderMessage(s db.BrandSender) *brandv1.Sender {
	out := &brandv1.Sender{
		Address: s.Address, Host: s.Host, Port: uint32(s.Port), User: s.Username, HasPassword: s.PasswordSealed != nil, Problem: s.Problem, //nolint:gosec // checked by the database
	}
	if s.SentAt != nil {
		out.SentAt = timestamppb.New(*s.SentAt)
	}
	if s.FailedAt != nil {
		out.FailedAt = timestamppb.New(*s.FailedAt)
	}
	return out
}

// SetSender implements the BrandService.
func (s *Service) SetSender(ctx context.Context, req *brandv1.SetSenderRequest) (*brandv1.SetSenderResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	if id == First {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the emails of the first brand go out as the settings of the installation say, under Email")
	}
	in := req.GetSender()
	row := db.SetBrandSenderParams{BrandID: id, Address: in.GetAddress(), Host: in.GetHost(), Port: int32(min(in.GetPort(), 1<<20)), Username: in.GetUser(), Now: s.cfg.Now()} //nolint:gosec // cut off
	if row.Host == "" {
		// The relay stays, and its form needs a host.
		if row.Address, err = checkEmail(row.Address); err == nil && row.Address == "" && (row.Username != "" || in.GetPort() != 0) {
			err = connect.NewError(connect.CodeInvalidArgument, "enter the address that the emails are from")
		}
		row.Port, row.Username = 0, ""
	} else {
		var r *setupv1.EmailRelay
		if r, err = setup.CleanRelay(&setupv1.EmailRelay{Host: row.Host, Port: in.GetPort(), Sender: row.Address, User: row.Username}); err == nil {
			row.Address, row.Host, row.Port, row.Username = r.GetSender(), r.GetHost(), int32(r.GetPort()), r.GetUser() //nolint:gosec // checked
			if row.Port == 0 {
				row.Port = mailer.DefaultPort
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if len(req.GetPassword()) > maxPassword {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the password is too long")
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		b, err := q.LockBrand(ctx, id)
		if store.IsNotFound(err) {
			return errNoBrand
		}
		if err != nil {
			return err
		}
		if b.ResellerID != nil {
			if err := checkSender(*b.Host, row); err != nil {
				return err
			}
		}
		was, err := q.GetBrandSender(ctx, id)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		details := map[string]string{"name": b.Name, "from": row.Address, "relay": row.Host}
		if row.Address == "" {
			if n, err := q.DeleteBrandSender(ctx, id); err != nil || n == 0 {
				return err
			}
			return s.record(ctx, q, by, audit.ActionBrandSender, id, details)
		}
		switch {
		case row.Username == "":
		case req.GetPassword() != "":
			if s.cfg.Keyring == nil {
				return errors.New("no key-encryption key to seal a password with")
			}
			if row.PasswordSealed, err = s.cfg.Keyring.Seal([]byte(req.GetPassword()), senderAAD(id)); err != nil {
				return err
			}
		case was.PasswordSealed == nil:
			return connect.NewError(connect.CodeInvalidArgument, "enter the password that goes with the user name")
		case was.Host != row.Host || was.Port != row.Port || was.Username != row.Username:
			// It goes only to the relay for which it was entered: whoever may change this cannot
			// read it, nor have it sent to a server of theirs.
			return connect.NewError(connect.CodeInvalidArgument, "enter the password again, as the relay or the user name is another one")
		default:
			row.PasswordSealed = was.PasswordSealed
		}
		if err := q.SetBrandSender(ctx, row); err != nil {
			return err
		}
		if row.Port != 0 {
			details["port"] = strconv.Itoa(int(row.Port))
		}
		return s.record(ctx, q, by, audit.ActionBrandSender, id, details)
	})
	var b *brandv1.Brand
	if err == nil {
		b, err = s.message(ctx, id)
	}
	if err != nil {
		return nil, s.fail(ctx, "change the sender of a brand", err)
	}
	return &brandv1.SetSenderResponse{Brand: b}, nil
}

// SendTest implements the BrandService.
func (s *Service) SendTest(ctx context.Context, req *brandv1.SendTestRequest) (*brandv1.SendTestResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	if !s.sending.CompareAndSwap(false, true) {
		return nil, connect.NewError(connect.CodeAborted, "a test email is on its way already; try again in a moment")
	}
	defer s.sending.Store(false)
	at, err := s.Get(ctx, s.store.Queries(), id)
	if err == nil && at.ID != id {
		return nil, errNoBrand
	}
	if err == nil {
		err = s.cfg.SendTest(ctx, at, p.Email)
	}
	if err != nil {
		return nil, s.fail(ctx, "send a test email", err)
	}
	return &brandv1.SendTestResponse{Address: p.Email}, nil
}
