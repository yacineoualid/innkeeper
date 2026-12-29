// SPDX-License-Identifier: AGPL-3.0-only

package audit

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1/auditv1connect"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements innkeeper.audit.v1.AuditService. The interceptor in
// package auth checks the audit.read permission before every call.
type Service struct {
	store *store.Store
	log   *slog.Logger
}

// NewService returns an AuditService that reads from s.
func NewService(s *store.Store, log *slog.Logger) *Service {
	return &Service{store: s, log: log}
}

// Register adds the service to server.
func (s *Service) Register(server *connect.Server) {
	auditv1connect.RegisterAuditServiceHandler(server, s)
}

// ListEvents returns a page of events, newest first.
func (s *Service) ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	size := req.GetPageSize()
	switch {
	case size == 0:
		size = defaultPageSize
	case size < 0 || size > maxPageSize:
		return nil, connect.NewError(connect.CodeInvalidArgument, "page size must be between 1 and 200")
	}
	if req.GetBeforeId() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "before_id cannot be negative")
	}
	rows, err := s.store.Queries().ListAuditEventsNewestFirst(ctx, db.ListAuditEventsNewestFirstParams{
		BeforeID: req.GetBeforeId(),
		MaxCount: size,
	})
	if err != nil {
		s.log.ErrorContext(ctx, "list audit events", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "internal error")
	}
	res := &auditv1.ListEventsResponse{Events: make([]*auditv1.AuditEvent, 0, len(rows))}
	for _, r := range rows {
		res.Events = append(res.Events, eventMessage(r))
	}
	if int32(len(rows)) == size { //nolint:gosec // len(rows) <= size <= 200
		res.NextBeforeId = rows[len(rows)-1].ID
	}
	return res, nil
}

func eventMessage(r db.ListAuditEventsNewestFirstRow) *auditv1.AuditEvent {
	e := &auditv1.AuditEvent{
		Id:         r.ID,
		OccurredAt: timestamppb.New(r.OccurredAt),
		Action:     r.Action,
		TargetType: r.TargetType,
		TargetId:   r.TargetID,
	}
	if r.ActorUserID != nil {
		e.ActorUserId = r.ActorUserID.String()
	}
	if r.ActorName != nil {
		e.ActorName = *r.ActorName
	}
	if e.ActorIsProgram = r.ActorIsProgram; r.ActorEmail != nil && !r.ActorIsProgram {
		e.ActorEmail = *r.ActorEmail
	}
	if r.ActorIp != nil {
		e.ActorIp = r.ActorIp.String()
	}
	if r.OfReseller {
		// What it says is between them and their customers.
		e.Reseller = r.ResellerName
		return e
	}
	// Details are a JSON object of strings (see Event). Anything else is
	// left out rather than failing the whole page.
	var details map[string]string
	if json.Unmarshal(r.Details, &details) == nil {
		e.Details = details
	}
	return e
}

// VerifyLog checks the whole hash chain.
func (s *Service) VerifyLog(ctx context.Context, _ *auditv1.VerifyLogRequest) (*auditv1.VerifyLogResponse, error) {
	checked, err := Verify(ctx, s.store.Queries())
	var broken *BrokenChainError
	switch {
	case errors.As(err, &broken):
		s.log.WarnContext(ctx, "audit log verification failed", "event_id", broken.EventID, "reason", broken.Reason)
		return &auditv1.VerifyLogResponse{EventsChecked: checked, FirstBrokenId: broken.EventID, Reason: broken.Reason}, nil
	case err != nil:
		s.log.ErrorContext(ctx, "verify audit log", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "internal error")
	}
	return &auditv1.VerifyLogResponse{Intact: true, EventsChecked: checked}, nil
}
