// SPDX-License-Identifier: AGPL-3.0-only

// Package access knows whose project is whose (ADR-0034): which customer has
// it, who its people are, and who is let into one project only.
package access

import (
	"context"
	"time"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// kinds are the kinds of things in projects, as the query ProjectOf has them.
var kinds = map[optionsv1.Names]string{
	optionsv1.Names_NAMES_PROJECT:       "project",
	optionsv1.Names_NAMES_SITE:          "site",
	optionsv1.Names_NAMES_PROCESS:       "process",
	optionsv1.Names_NAMES_CONTAINER_APP: "container_app",
	optionsv1.Names_NAMES_DATABASE:      "database",
	optionsv1.Names_NAMES_DATABASE_USER: "database_user",
	optionsv1.Names_NAMES_SSH_KEY:       "ssh_key",
	optionsv1.Names_NAMES_BACKUP:        "backup",
}

// Service is the auth.Access of the installation.
type Service struct {
	store *store.Store
	now   func() time.Time
}

var _ auth.Access = (*Service)(nil)

// New returns the service. now is the clock; nil means time.Now.
func New(st *store.Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: st, now: now}
}

// ProjectOf implements auth.Access. A kind that is in no project, such as a
// server, is in none.
func (s *Service) ProjectOf(ctx context.Context, kind optionsv1.Names, id uuid.UUID) (uuid.UUID, bool, error) {
	k, ok := kinds[kind]
	if !ok {
		return uuid.Nil, false, nil
	}
	p, err := s.store.Queries().ProjectOf(ctx, db.ProjectOfParams{Kind: k, ID: id})
	if store.IsNotFound(err) {
		return uuid.Nil, false, nil
	}
	return p, err == nil, err
}

// May implements auth.Access.
func (s *Service) May(ctx context.Context, p *auth.Principal, project uuid.UUID, permission string) (bool, error) {
	if p.Can(permission) {
		return true, nil
	}
	rows, err := s.store.Queries().RolesInProject(ctx, db.RolesInProjectParams{UserID: p.UserID, AccountID: project})
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if auth.CustomerCan(r.Role, permission) {
			return true, nil
		}
	}
	return false, nil
}

// Still implements auth.Access.
func (s *Service) Still(ctx context.Context, p *auth.Principal, project uuid.UUID, permission string) (bool, error) {
	row, err := s.store.Queries().GetSessionNow(ctx, db.GetSessionNowParams{ID: p.SessionID, Now: s.now()})
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := &auth.Principal{UserID: row.UserID, SessionID: row.ID, Email: row.Email, Name: row.Name, Role: row.HostRole}
	return s.May(ctx, now, project, permission)
}
