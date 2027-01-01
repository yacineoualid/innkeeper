// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"

	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// noShop says that the address is that of a reseller who sells nothing there. Whoever comes there learns
// nothing of the host.
func noShop(ctx context.Context) bool {
	here := brands.Here(ctx)
	return here.OfReseller && !here.Sells
}

// ReadFoot implements the ShopService.
func (s *Service) ReadFoot(ctx context.Context, req *shopv1.ReadFootRequest) (*shopv1.ReadFootResponse, error) {
	foot, err := s.Foot(ctx, s.store.Queries(), req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read what is at the foot", err)
	}
	return &shopv1.ReadFootResponse{Foot: foot}, nil
}

// Foot is what every page has around it that strangers see (ADR-0086), at the address at which it is asked for.
func (s *Service) Foot(ctx context.Context, q *db.Queries, language string) (*salesv1.Foot, error) {
	at, err := s.at(ctx, q)
	if err != nil && !errors.Is(err, errShut) {
		return nil, err
	}
	return s.foot(ctx, q, at, language, err == nil)
}

func (s *Service) foot(ctx context.Context, q *db.Queries, at place, language string, open bool) (*salesv1.Foot, error) {
	here, none := brands.Here(ctx).ID, noShop(ctx)
	// Nobody has to have said who they are. Then there is nothing to sell, and nothing to end.
	known := at.seller.ID != uuid.Nil
	out := &salesv1.Foot{Host: at.host(), Language: language, Shop: open}
	var err error
	if known {
		if out.Language, err = reads(ctx, q, at.seller.ID, language); err != nil {
			return nil, err
		}
	}
	if known && !none {
		texts, err := sales.Texts(ctx, q, at.seller.ID, out.GetLanguage(), s.cfg.Now())
		if err != nil {
			return nil, err
		}
		for _, t := range texts {
			out.Texts = append(out.Texts, &salesv1.FootText{Role: roles[t.Role], Name: t.Name, VersionId: t.Version.String()})
		}
		if out.Cancel, err = s.cfg.Billing.Cancels(ctx, q); err != nil {
			return nil, err
		}
		if out.Withdraw, err = s.cfg.Billing.Withdraws(ctx, q); err != nil {
			return nil, err
		}
	}
	if open {
		if out.Domains, err = s.sellsDomains(ctx, q, at); err != nil {
			return nil, err
		}
	}
	if s.cfg.Reports != nil {
		if out.Report, err = s.cfg.Reports(ctx, q); err != nil {
			return nil, err
		}
	}
	if out.HelpPages, err = q.AreThereHelpPages(ctx, here); err != nil {
		return nil, err
	}
	if out.News, err = q.IsThereNews(ctx, db.IsThereNewsParams{BrandID: here, Now: s.cfg.Now()}); err != nil {
		return nil, err
	}
	if s.cfg.StatusURL != nil {
		if out.StatusUrl, err = s.cfg.StatusURL(ctx, q); err != nil {
			return nil, err
		}
	}
	if !none {
		out.HelpEmail, err = q.AnswersGoTo(ctx, db.AnswersGoToParams{BrandID: here, Topic: "other"})
		if store.IsNotFound(err) {
			out.HelpEmail, err = at.seller.Email, nil
		}
	}
	return out, err
}
