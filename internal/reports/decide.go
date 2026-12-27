// SPDX-License-Identifier: AGPL-3.0-only

package reports

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	reportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/report/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var outcomes = map[reportv1.ReportOutcome]string{
	reportv1.ReportOutcome_REPORT_OUTCOME_SUSPENDED: "suspended", reportv1.ReportOutcome_REPORT_OUTCOME_DEALT_WITH: "dealt_with", reportv1.ReportOutcome_REPORT_OUTCOME_NOTHING: "nothing",
}

func message(r db.Report, by string, about []db.ReportedProjectsRow) *reportv1.Report {
	out := &reportv1.Report{
		Id: r.ID.String(), Number: r.Number, ReceivedAt: timestamppb.New(r.ReceivedAt), Kind: kindOf(r.Kind), Addresses: r.Addresses, NotHere: r.NotHere,
		Why: r.Why, Name: r.Name, Email: r.Email, Language: r.Language, DecidedBy: by, Note: r.Note,
	}
	if r.Work != "" {
		out.Copyright = &reportv1.CopyrightClaim{Work: r.Work, Address: r.Postal, Phone: r.Phone, NotAllowed: true, MayAct: true, Signature: r.Signature}
	}
	if r.DecidedAt != nil {
		out.DecidedAt = timestamppb.New(*r.DecidedAt)
	}
	for k, n := range outcomes {
		if n == r.Outcome {
			out.Outcome = k
		}
	}
	for _, p := range about {
		if p.ReportID != r.ID {
			continue
		}
		m := &reportv1.ReportedProject{
			Name: p.Name, CustomerName: p.CustomerName, Suspended: p.Suspended,
			OtherReports: uint32(p.Others), LedToSuspension: uint32(p.Led), Waiting: uint32(p.Waiting), //nolint:gosec // few
		}
		if !p.Removed {
			m.Id = p.ID.String()
		}
		if p.CustomerID != nil {
			m.CustomerId = p.CustomerID.String()
		}
		if p.NewUntil != nil {
			m.CustomerNewUntil = timestamppb.New(*p.NewUntil)
		}
		out.Projects = append(out.Projects, m)
	}
	return out
}

// ListReports implements the ReportService.
func (s *Service) ListReports(ctx context.Context, req *reportv1.ListReportsRequest) (*reportv1.ListReportsResponse, error) {
	out := &reportv1.ListReportsResponse{}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		var rows []db.Report
		by := map[uuid.UUID]string{}
		if req.GetDecided() {
			decided, err := q.DecidedReports(ctx, s.cfg.Now().Add(-decidedShown))
			if err != nil {
				return err
			}
			for _, d := range decided {
				rows, by[d.Report.ID] = append(rows, d.Report), d.ByName
			}
		} else {
			var err error
			if rows, err = q.WaitingReports(ctx); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		about, err := q.ReportedProjects(ctx, ids)
		if err != nil {
			return err
		}
		out.Reports = nil
		for _, r := range rows {
			out.Reports = append(out.Reports, message(r, by[r.ID], about))
		}
		n, err := q.CountWaitingReports(ctx)
		if err != nil {
			return err
		}
		out.Waiting = uint32(n) //nolint:gosec // few
		out.Emails, err = s.cfg.Emails(ctx, q)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "list the reports", err)
	}
	return out, nil
}

var (
	errNoReport = connect.NewError(connect.CodeNotFound, "no report has this ID")
	errDecided  = connect.NewError(connect.CodeFailedPrecondition, "somebody has decided about this report already: load the page again")
)

// DecideReport implements the ReportService.
func (s *Service) DecideReport(ctx context.Context, req *reportv1.DecideReportRequest) (*reportv1.DecideReportResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoReport
	}
	outcome := outcomes[req.GetOutcome()]
	if outcome == "" {
		return nil, form.Invalid("choose what comes of it")
	}
	note, err := form.Paragraphs("what you want to say to whoever sent it", req.GetNote(), maxNote)
	if err != nil {
		return nil, err
	}
	if req.GetOthersToo() && outcome == "nothing" {
		return nil, form.Invalid("look at each of the reports: that there is nothing to do about one says nothing about the others")
	}
	var why suspend.Why
	var stop []uuid.UUID
	if outcome == "suspended" && len(req.GetSuspendProjectIds()) > 0 {
		if why, err = suspend.WhyFrom(req.GetReason(), req.GetGrounds()); err != nil {
			return nil, err
		}
		for _, p := range req.GetSuspendProjectIds() {
			project, err := uuid.Parse(p)
			if err != nil {
				return nil, form.Invalid("choose which projects to suspend")
			}
			stop = append(stop, project)
		}
		// Always in the same order, so that two who decide at once do not wait for each other.
		slices.SortFunc(stop, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		stop = slices.Compact(stop)
	}
	now := s.cfg.Now()
	out := &reportv1.DecideReportResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		out.Reset()
		r, err := q.LockReport(ctx, id)
		if store.IsNotFound(err) {
			return errNoReport
		}
		if err != nil {
			return err
		}
		if r.Outcome != "" {
			return errDecided
		}
		about, err := q.ReportedProjects(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		// projects are all that the report is about, and still those that nobody can open now.
		var projects, still []uuid.UUID
		for _, p := range about {
			projects = append(projects, p.ID)
			if p.Suspended || p.Removed {
				still = append(still, p.ID)
			}
		}
		for _, p := range stop {
			if !slices.Contains(projects, p) {
				return form.Invalid("this report is not about the project that you want to suspend")
			}
			told, err := s.cfg.Hosting.SuspendFor(ctx, tx, q, p, why, by.User, by.IP, false, now)
			if err != nil {
				return err
			}
			out.OwnersTold, still = out.GetOwnersTold() || told, append(still, p)
		}
		if outcome == "suspended" {
			if len(still) == 0 {
				return form.Invalid("choose which project to suspend: none that this report is about is suspended")
			}
			projects = still // of the others, only whoever reported nothing else hears the same
		}
		emails, err := s.cfg.Emails(ctx, q)
		if err != nil {
			return err
		}
		all := []uuid.UUID{id}
		if req.GetOthersToo() && len(projects) > 0 {
			others, err := q.OtherReportsAbout(ctx, db.OtherReportsAboutParams{ID: id, AccountIds: projects})
			if err != nil {
				return err
			}
			all = append(all, others...)
		}
		for _, one := range all {
			if one != id {
				if r, err = q.GetReport(ctx, one); err != nil {
					return err
				}
			}
			if err := q.DecideReport(ctx, db.DecideReportParams{ID: one, Outcome: outcome, Note: note, Now: now, By: &by.User}); err != nil {
				return err
			}
			if r.Email != "" && emails {
				out.Told = true
				if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventDecided, Subject: one.String()}); err != nil {
					return err
				}
			}
			if err := by.Record(ctx, q, audit.ActionReportDecided, "report", one, now, map[string]string{"number": r.Number, "kind": r.Kind, "outcome": outcome}); err != nil {
				return err
			}
		}
		out.Decided = uint32(len(all)) //nolint:gosec // few
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "decide about a report", err)
	}
	return out, nil
}
