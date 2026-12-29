// SPDX-License-Identifier: AGPL-3.0-only

package notices

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	noticev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/notice/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/notice/v1/noticev1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var _ noticev1connect.NoticeServiceHandler = (*Service)(nil)

// choices are the kinds that people can choose, in the order that they see: a
// customer's people the first five, and a reseller's also those about sales and tickets, which are the last.
var choices = []struct {
	kind Kind
	name noticev1.NoticeKind
}{
	{Sites, noticev1.NoticeKind_NOTICE_KIND_SITES},
	{Space, noticev1.NoticeKind_NOTICE_KIND_SPACE},
	{Limits, noticev1.NoticeKind_NOTICE_KIND_LIMITS},
	{Mail, noticev1.NoticeKind_NOTICE_KIND_MAIL},
	{Backups, noticev1.NoticeKind_NOTICE_KIND_BACKUPS},
	{Servers, noticev1.NoticeKind_NOTICE_KIND_SERVERS},
	{Updates, noticev1.NoticeKind_NOTICE_KIND_UPDATES},
	{Reports, noticev1.NoticeKind_NOTICE_KIND_REPORTS},
	{Billing, noticev1.NoticeKind_NOTICE_KIND_BILLING},
	{TicketsTrouble, noticev1.NoticeKind_NOTICE_KIND_TICKETS_TROUBLE},
	{TicketsBilling, noticev1.NoticeKind_NOTICE_KIND_TICKETS_BILLING},
	{TicketsOther, noticev1.NoticeKind_NOTICE_KIND_TICKETS_OTHER},
	{TicketsMine, noticev1.NoticeKind_NOTICE_KIND_TICKETS_MINE},
}

const (
	customersChoices = 5
	resellersChoices = 5
)

// forCustomers are the choices of a customer's people.
var forCustomers = slices.Concat(choices[:customersChoices], choices[len(choices)-resellersChoices:])

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	noticev1connect.RegisterNoticeServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

// ListNoticeChoices implements the NoticeService.
func (s *Service) ListNoticeChoices(ctx context.Context, _ *noticev1.ListNoticeChoicesRequest) (*noticev1.ListNoticeChoicesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	out := &noticev1.ListNoticeChoicesResponse{}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if out.Emails, err = s.Emails(ctx, q); err != nil {
			return err
		}
		customers, err := q.CustomersOf(ctx, p.UserID)
		if err != nil {
			return err
		}
		places := []*uuid.UUID{nil}
		for _, c := range customers {
			places = append(places, &c.ID)
		}
		for _, at := range places {
			people, err := s.people(ctx, q, at, p.UserID)
			if err != nil {
				return err
			}
			for _, me := range people {
				m, offered := &noticev1.NoticePlace{}, choices
				if at != nil {
					m.CustomerId, m.CustomerName, offered = at.String(), me.CustomerName, forCustomers
				}
				for _, c := range offered {
					if !me.hears(c.kind) {
						continue
					}
					m.Choices = append(m.Choices, &noticev1.NoticeChoice{Kind: c.name, Wanted: me.Wants(c.kind)})
				}
				out.Places = append(out.Places, m)
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "list what somebody wants to hear about", err)
	}
	return out, nil
}

// SetNoticeChoice implements the NoticeService.
func (s *Service) SetNoticeChoice(ctx context.Context, req *noticev1.SetNoticeChoiceRequest) (*noticev1.SetNoticeChoiceResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	var customer *uuid.UUID
	offered := choices
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, "you are not in this customer")
		}
		customer, offered = &id, forCustomers
	}
	var kind Kind
	for _, c := range offered {
		if c.name == req.GetKind() {
			kind = c.kind
		}
	}
	if kind == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "there are no such emails here")
	}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.NoticePeople(ctx, db.NoticePeopleParams{CustomerID: customer, StaffRoles: staffRoles, UserID: p.UserID})
		if err != nil {
			return err
		}
		if len(rows) == 0 || !(Person{Role: rows[0].Role, Customer: customer, Reseller: rows[0].Reseller, Sells: rows[0].Sells}).hears(kind) {
			return connect.NewError(connect.CodeNotFound, "you get no such emails: they go to those whom they are about")
		}
		return q.SetNoticeChoice(ctx, db.SetNoticeChoiceParams{
			UserID: p.UserID, OrganizationID: rows[0].OrganizationID, Kind: string(kind), Wanted: req.GetWanted(),
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "set what somebody wants to hear about", err)
	}
	return &noticev1.SetNoticeChoiceResponse{}, nil
}
