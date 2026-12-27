// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"context"
	"fmt"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ProfilePersonalServer is the name in the database of the profile that has
// neither customers nor plans.
const ProfilePersonalServer = "personal_server"

// LetCustomersIn turns a personal server into a personal shared one, or back
// (ADR-0035, decision 20). What the projects may have stays the same.
func (s *Service) LetCustomersIn(ctx context.Context, req *setupv1.LetCustomersInRequest) (*setupv1.LetCustomersInResponse, error) {
	who, err := actorOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	model := setupv1.HostingModel_HOSTING_MODEL_SINGLE
	if req.GetLetIn() {
		model = setupv1.HostingModel_HOSTING_MODEL_SHARED
	}
	want := profileID(ProfileOf(setupv1.Purpose_PURPOSE_OWN, model))
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if row.SetupFinishedAt == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "finish setup first: it asks for this")
		}
		if row.Profile == want {
			return nil
		}
		a, err := readAnswers(row.Answers)
		if err != nil {
			return err
		}
		if a.GetPurpose() != setupv1.Purpose_PURPOSE_OWN {
			return connect.NewError(connect.CodeFailedPrecondition, "a commercial hosting service always lets customers in")
		}
		details := map[string]string{"from": row.Profile, "to": want, "source": who.Source}
		if !req.GetLetIn() {
			n, err := q.CountCustomers(ctx)
			if err != nil {
				return err
			}
			if n > 0 {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("remove the customers first: there are %d", n))
			}
			if err := q.KeepPlansLimits(ctx); err != nil {
				return err
			}
			left, err := q.LeavePlans(ctx)
			if err != nil {
				return err
			}
			if left > 0 {
				details["left_plans"] = strconv.FormatInt(left, 10)
			}
		}
		a.HostingModel = model
		b, err := answersJSON.Marshal(a)
		if err != nil {
			return err
		}
		if err := q.SaveSetupAnswers(ctx, db.SaveSetupAnswersParams{Answers: b, Profile: want, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSetupProfileChanged, ActorUserID: who.UserID, ActorIP: who.IP,
			TargetType: "installation", TargetID: "setup", Details: details,
		}); err != nil {
			return err
		}
		return s.publish(ctx, tx, []string{"hosting_model"})
	})
	if err != nil {
		return nil, s.fail(ctx, "change the profile", err)
	}
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read setup", err)
	}
	return &setupv1.LetCustomersInResponse{Setup: st}, nil
}

// SellFromHere turns an installation with customers into a commercial one, or back
// (ADR-0045, decision 21).
func (s *Service) SellFromHere(ctx context.Context, req *setupv1.SellFromHereRequest) (*setupv1.SellFromHereResponse, error) {
	who, err := actorOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if row.SetupFinishedAt == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "finish setup first: it asks for this")
		}
		if Has(row.Profile, FeatureCommerce) == req.GetSell() {
			return nil
		}
		if row.Profile == ProfilePersonalServer {
			return connect.NewError(connect.CodeFailedPrecondition, "let customers in first: whoever sells has some")
		}
		a, err := readAnswers(row.Answers)
		if err != nil {
			return err
		}
		a.Purpose, a.HostingModel = setupv1.Purpose_PURPOSE_COMMERCIAL, setupv1.HostingModel_HOSTING_MODEL_SHARED
		if !req.GetSell() {
			n, err := q.CountLivingSubscriptions(ctx)
			if err != nil {
				return err
			}
			if n > 0 {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("customers have products (%d): end them first", n))
			}
			// Without the shop, nobody would find them any more (ADR-0047).
			if there, err := q.HasIssuedInvoices(ctx); err != nil {
				return err
			} else if there {
				return connect.NewError(connect.CodeFailedPrecondition, "there are bills, which the law wants to be kept for years, and only the pages of the shop show them. Take your products off sale instead")
			}
			a.Purpose = setupv1.Purpose_PURPOSE_OWN
		}
		want := profileID(ProfileOf(a.GetPurpose(), a.GetHostingModel()))
		b, err := answersJSON.Marshal(a)
		if err != nil {
			return err
		}
		if err := q.SaveSetupAnswers(ctx, db.SaveSetupAnswersParams{Answers: b, Profile: want, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSetupProfileChanged, ActorUserID: who.UserID, ActorIP: who.IP,
			TargetType: "installation", TargetID: "setup", Details: map[string]string{"from": row.Profile, "to": want, "source": who.Source},
		}); err != nil {
			return err
		}
		return s.publish(ctx, tx, []string{"purpose"})
	})
	if err != nil {
		return nil, s.fail(ctx, "change the profile", err)
	}
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read setup", err)
	}
	return &setupv1.SellFromHereResponse{Setup: st}, nil
}
