// SPDX-License-Identifier: AGPL-3.0-only

package elsewhere

import (
	"context"
	"encoding/json"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	elsewherev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/elsewhere/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What the staff give to a program: projects that were here before it sold them, such as those
// that came from cPanel (ADR-0065, decision 15).

// ListSold implements the ElsewhereService.
func (s *Service) ListSold(ctx context.Context, req *elsewherev1.ListSoldRequest) (*elsewherev1.ListSoldResponse, error) {
	id, err := uuid.Parse(req.GetProgramId())
	if err != nil {
		return nil, errNoProgram
	}
	q := s.store.Queries()
	sold, err := q.ListSoldElsewhere(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "list what a program looks after", err)
	}
	free, err := q.ListFreeProjects(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the projects that no program looks after", err)
	}
	out := &elsewherev1.ListSoldResponse{}
	for _, r := range sold {
		m := &elsewherev1.Sold{ProjectId: r.ID.String(), ProjectName: r.Name, ClientNumber: r.ClientNumber, CustomerName: r.CustomerName}
		if r.Number != nil {
			m.Number = *r.Number
		}
		if r.GivenAt != nil {
			m.GivenAt = timestamppb.New(*r.GivenAt)
		}
		out.Sold = append(out.Sold, m)
	}
	for _, r := range free {
		out.Free = append(out.Free, &elsewherev1.FreeProject{Id: r.ID.String(), Name: r.Name, Domain: r.Domain, CustomerName: r.CustomerName, From: r.OldServer})
	}
	return out, nil
}

// person is a caller of the staff.
func staff(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p, auth.PeerAddr(ctx)}, nil
}

// locked returns a program of the host's, with its lock.
func locked(ctx context.Context, q *db.Queries, id uuid.UUID) (db.LockProgramRow, error) {
	r, err := q.LockProgram(ctx, id)
	if store.IsNotFound(err) || err == nil && (r.Program.CustomerID != nil || r.Program.ProjectID != nil) {
		return r, errNoProgram
	}
	return r, err
}

// GiveProjects implements the ElsewhereService.
func (s *Service) GiveProjects(ctx context.Context, req *elsewherev1.GiveProjectsRequest) (*elsewherev1.GiveProjectsResponse, error) {
	by, err := staff(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetProgramId())
	if err != nil {
		return nil, errNoProgram
	}
	if len(req.GetProjectIds()) > mostGiven {
		return nil, errTooMany
	}
	projects := make([]uuid.UUID, len(req.GetProjectIds()))
	for i, p := range req.GetProjectIds() {
		if projects[i], err = uuid.Parse(p); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "one of the projects' IDs is not valid")
		}
	}
	out := &elsewherev1.GiveProjectsResponse{}
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		r, err := locked(ctx, q, id)
		if err != nil {
			return err
		}
		may := map[string]auth.Level{}
		if err := json.Unmarshal(r.Program.May, &may); err != nil {
			return err
		}
		if may[area] < auth.Change {
			return errNotFor
		}
		now := s.cfg.Now()
		given, err := q.GiveElsewhere(ctx, db.GiveElsewhereParams{ProgramID: id, Now: &now, GivenBy: by.UserID, Projects: projects})
		if err != nil {
			return err
		}
		out.Given = uint32(len(given)) //nolint:gosec // at most mostGiven
		for _, p := range given {
			a, err := q.GetHostingAccount(ctx, p)
			if err != nil {
				return err
			}
			if err := s.record(ctx, q, by, audit.ActionProgramProjectGiven, "hosting_account", p, map[string]string{"name": a.Name, "program": r.Name}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "give projects to a program", err)
	}
	return out, nil
}

// TakeProject implements the ElsewhereService.
func (s *Service) TakeProject(ctx context.Context, req *elsewherev1.TakeProjectRequest) (*elsewherev1.TakeProjectResponse, error) {
	by, err := staff(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetProgramId())
	if err != nil {
		return nil, errNoProgram
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		r, err := locked(ctx, q, id)
		if err != nil {
			return err
		}
		a, err := q.LockHostingAccount(ctx, project)
		if err != nil {
			return errors404(err)
		}
		if err := q.KeepSuspended(ctx, db.KeepSuspendedParams{ProgramID: id, ProjectID: &project}); err != nil {
			return err
		}
		n, err := q.TakeElsewhere(ctx, db.TakeElsewhereParams{ProjectID: project, ProgramID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoProject
		}
		return s.record(ctx, q, by, audit.ActionProgramProjectTaken, "hosting_account", project, map[string]string{"name": a.Name, "program": r.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "take a project from a program", err)
	}
	return &elsewherev1.TakeProjectResponse{}, nil
}

func errors404(err error) error {
	if store.IsNotFound(err) {
		return errNoProject
	}
	return err
}
