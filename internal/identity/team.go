// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	teamv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errUnknownRole = connect.NewError(connect.CodeInvalidArgument, "choose one of the listed roles")
	errNotMember   = connect.NewError(connect.CodeNotFound, "this person is not on the staff")
	errOwnRole     = connect.NewError(connect.CodeFailedPrecondition,
		"you cannot change your own role; ask another owner")
	errRemoveSelf = connect.NewError(connect.CodeFailedPrecondition,
		"you cannot remove yourself; ask another owner")
	errLastOwner = connect.NewError(connect.CodeFailedPrecondition,
		"the installation needs at least one owner; make someone else an owner first")
	errInvitationNotFound = connect.NewError(connect.CodeNotFound, "no such pending invitation")
)

// teamHandler implements innkeeper.team.v1.TeamService for the host
// organisation (ADR-0010).
type teamHandler struct{ s *Service }

// hostOrganization returns the organisation that runs the installation.
func (s *Service) hostOrganization(ctx context.Context, q *db.Queries) (db.Organization, error) {
	org, err := q.GetHostOrganization(ctx)
	if store.IsNotFound(err) {
		return org, connect.NewError(connect.CodeFailedPrecondition, "this installation is not set up yet")
	}
	return org, err
}

func memberMessage(id uuid.UUID, email, name, role string, joined time.Time, lastActive *time.Time) *teamv1.Member {
	m := &teamv1.Member{
		User:     userMessage(id.String(), email, name),
		Role:     role,
		JoinedAt: timestamppb.New(joined),
	}
	if lastActive != nil {
		m.LastActiveAt = timestamppb.New(*lastActive)
	}
	return m
}

// lastActivity returns when each of the users last used a session.
func lastActivity(ctx context.Context, q *db.Queries, users []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	rows, err := q.LastActivity(ctx, users)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]time.Time, len(rows))
	for _, r := range rows {
		out[r.UserID] = r.LastActiveAt
	}
	return out, nil
}

func (h teamHandler) member(ctx context.Context, q *db.Queries, org, user uuid.UUID) (*teamv1.Member, error) {
	m, err := q.GetMember(ctx, db.GetMemberParams{OrganizationID: org, UserID: user})
	if store.IsNotFound(err) {
		return nil, errNotMember
	}
	if err != nil {
		return nil, err
	}
	active, err := lastActivity(ctx, q, []uuid.UUID{user})
	if err != nil {
		return nil, err
	}
	var last *time.Time
	if t, ok := active[user]; ok {
		last = &t
	}
	return memberMessage(m.ID, m.Email, m.Name, m.Role, m.JoinedAt, last), nil
}

func (h teamHandler) ListRoles(context.Context, *teamv1.ListRolesRequest) (*teamv1.ListRolesResponse, error) {
	roles := auth.Roles()
	res := &teamv1.ListRolesResponse{Roles: make([]*teamv1.Role, 0, len(roles))}
	for _, r := range roles {
		res.Roles = append(res.Roles, &teamv1.Role{Id: r.ID, Name: r.Name, Description: r.Description, Permissions: r.Permissions})
	}
	return res, nil
}

func (h teamHandler) ListMembers(ctx context.Context, _ *teamv1.ListMembersRequest) (*teamv1.ListMembersResponse, error) {
	s := h.s
	q := s.store.Queries()
	org, err := s.hostOrganization(ctx, q)
	if err != nil {
		return nil, s.internal(ctx, "find host organisation", err)
	}
	rows, err := q.ListMembers(ctx, org.ID)
	if err != nil {
		return nil, s.internal(ctx, "list members", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	active, err := lastActivity(ctx, q, ids)
	if err != nil {
		return nil, s.internal(ctx, "read last activity", err)
	}
	res := &teamv1.ListMembersResponse{Members: make([]*teamv1.Member, 0, len(rows))}
	for _, r := range rows {
		var last *time.Time
		if t, ok := active[r.ID]; ok {
			last = &t
		}
		res.Members = append(res.Members, memberMessage(r.ID, r.Email, r.Name, r.Role, r.JoinedAt, last))
	}
	return res, nil
}

func invitationMessage(id uuid.UUID, email, role string, created, expires time.Time, inviter *uuid.UUID, inviterEmail, inviterName *string) *teamv1.Invitation {
	m := &teamv1.Invitation{
		Id:        id.String(),
		Email:     email,
		Role:      role,
		CreatedAt: timestamppb.New(created),
		ExpiresAt: timestamppb.New(expires),
	}
	if inviter != nil && inviterEmail != nil && inviterName != nil {
		m.Inviter = userMessage(inviter.String(), *inviterEmail, *inviterName)
	}
	return m
}

func (h teamHandler) ListInvitations(ctx context.Context, _ *teamv1.ListInvitationsRequest) (*teamv1.ListInvitationsResponse, error) {
	s := h.s
	q := s.store.Queries()
	org, err := s.hostOrganization(ctx, q)
	if err != nil {
		return nil, s.internal(ctx, "find host organisation", err)
	}
	rows, err := q.ListOpenInvitations(ctx, db.ListOpenInvitationsParams{OrganizationID: org.ID, Now: s.now()})
	if err != nil {
		return nil, s.internal(ctx, "list invitations", err)
	}
	res := &teamv1.ListInvitationsResponse{Invitations: make([]*teamv1.Invitation, 0, len(rows))}
	for _, r := range rows {
		res.Invitations = append(res.Invitations,
			invitationMessage(r.ID, r.Email, r.Role, r.CreatedAt, r.ExpiresAt, r.InvitedBy, r.InviterEmail, r.InviterName))
	}
	return res, nil
}

// InvitationURL returns what gives the address of the invitation page for a token, at the panel's
// address for a brand.
func InvitationURL(book *brands.Book) func(ctx context.Context, q *db.Queries, brand uuid.UUID, token string) (string, error) {
	return func(ctx context.Context, q *db.Queries, brand uuid.UUID, token string) (string, error) {
		at, err := book.Get(ctx, q, brand)
		return at.URL + "/invite#token=" + token, err
	}
}

func (h teamHandler) CreateInvitation(ctx context.Context, req *teamv1.CreateInvitationRequest) (*teamv1.CreateInvitationResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	email, err := CheckEmail(req.GetEmail())
	if err != nil {
		return nil, err
	}
	if _, ok := auth.RoleByID(req.GetRole()); !ok {
		return nil, errUnknownRole
	}
	token, hash := NewToken()
	now := s.now()
	from := callerOf(ctx)
	var inv db.Invitation
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := s.hostOrganization(ctx, q)
		if err != nil {
			return err
		}
		same, err := q.PeopleWithEmail(ctx, db.PeopleWithEmailParams{BrandID: org.BrandID, Email: email})
		if err != nil {
			return err
		}
		for _, u := range same {
			if _, err := q.GetMember(ctx, db.GetMemberParams{OrganizationID: org.ID, UserID: u.ID}); err == nil {
				return connect.NewError(connect.CodeAlreadyExists, email+" is already on the staff")
			} else if !store.IsNotFound(err) {
				return err
			}
		}
		if err := q.RevokeOpenInvitationsForEmail(ctx, db.RevokeOpenInvitationsForEmailParams{
			Now: now, OrganizationID: org.ID, Email: email,
		}); err != nil {
			return err
		}
		inv, err = q.InsertInvitation(ctx, db.InsertInvitationParams{
			OrganizationID: org.ID,
			Email:          email,
			Role:           req.GetRole(),
			TokenHash:      hash,
			InvitedBy:      &p.UserID,
			Now:            now,
			ExpiresAt:      now.Add(InvitationTTL),
		})
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionInvitationCreated,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "invitation",
			TargetID:    inv.ID.String(),
			Details:     map[string]string{"email": email, "role": inv.Role},
		})
		return err
	})
	var url string
	if err == nil {
		url, err = InvitationURL(s.brands)(ctx, s.store.Queries(), brands.First, token)
	}
	if err != nil {
		return nil, s.internal(ctx, "create invitation", err)
	}
	return &teamv1.CreateInvitationResponse{
		Invitation: invitationMessage(inv.ID, inv.Email, inv.Role, inv.CreatedAt, inv.ExpiresAt, &p.UserID, &p.Email, &p.Name),
		Url:        url,
	}, nil
}

func (h teamHandler) RevokeInvitation(ctx context.Context, req *teamv1.RevokeInvitationRequest) (*teamv1.RevokeInvitationResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errInvitationNotFound
	}
	now := s.now()
	from := callerOf(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := s.hostOrganization(ctx, q)
		if err != nil {
			return err
		}
		n, err := q.RevokeInvitation(ctx, db.RevokeInvitationParams{Now: now, ID: id, OrganizationID: org.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errInvitationNotFound
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionInvitationRevoked,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "invitation",
			TargetID:    id.String(),
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "revoke invitation", err)
	}
	return &teamv1.RevokeInvitationResponse{}, nil
}

// lockedMember locks the organisation's memberships and returns a member,
// for a change that must keep at least one owner.
func lockedMember(ctx context.Context, q *db.Queries, org, user uuid.UUID) (db.GetMemberRow, error) {
	if err := q.LockOrganization(ctx, org); err != nil {
		return db.GetMemberRow{}, err
	}
	m, err := q.GetMember(ctx, db.GetMemberParams{OrganizationID: org, UserID: user})
	if store.IsNotFound(err) {
		return m, errNotMember
	}
	return m, err
}

// checkKeepsOwner fails if a change to member m would leave no owner.
func checkKeepsOwner(ctx context.Context, q *db.Queries, org uuid.UUID, m db.GetMemberRow) error {
	if m.Role != auth.RoleOwner {
		return nil
	}
	owners, err := q.CountMembersWithRole(ctx, db.CountMembersWithRoleParams{OrganizationID: org, Role: auth.RoleOwner})
	if err != nil {
		return err
	}
	if owners <= 1 {
		return errLastOwner
	}
	return nil
}

func (h teamHandler) UpdateMemberRole(ctx context.Context, req *teamv1.UpdateMemberRoleRequest) (*teamv1.UpdateMemberRoleResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, errNotMember
	}
	role := req.GetRole()
	if _, ok := auth.RoleByID(role); !ok {
		return nil, errUnknownRole
	}
	if user == p.UserID {
		return nil, errOwnRole
	}
	now := s.now()
	from := callerOf(ctx)
	var res *teamv1.Member
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := s.hostOrganization(ctx, q)
		if err != nil {
			return err
		}
		m, err := lockedMember(ctx, q, org.ID, user)
		if err != nil {
			return err
		}
		if m.Role != role {
			if role != auth.RoleOwner {
				if err := checkKeepsOwner(ctx, q, org.ID, m); err != nil {
					return err
				}
			}
			if _, err := q.UpdateMembershipRole(ctx, db.UpdateMembershipRoleParams{
				Role: role, OrganizationID: org.ID, UserID: user,
			}); err != nil {
				return err
			}
			if _, err := audit.Append(ctx, q, now, audit.Event{
				Action:      audit.ActionMemberRoleChanged,
				ActorUserID: &p.UserID,
				ActorIP:     from.ip,
				TargetType:  "user",
				TargetID:    user.String(),
				Details:     map[string]string{"from": m.Role, "to": role},
			}); err != nil {
				return err
			}
		}
		res, err = h.member(ctx, q, org.ID, user)
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "change role", err)
	}
	return &teamv1.UpdateMemberRoleResponse{Member: res}, nil
}

func (h teamHandler) RemoveMember(ctx context.Context, req *teamv1.RemoveMemberRequest) (*teamv1.RemoveMemberResponse, error) {
	s := h.s
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, errNotMember
	}
	if user == p.UserID {
		return nil, errRemoveSelf
	}
	now := s.now()
	from := callerOf(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := s.hostOrganization(ctx, q)
		if err != nil {
			return err
		}
		m, err := lockedMember(ctx, q, org.ID, user)
		if err != nil {
			return err
		}
		if err := checkKeepsOwner(ctx, q, org.ID, m); err != nil {
			return err
		}
		if _, err := q.DeleteMembership(ctx, db.DeleteMembershipParams{OrganizationID: org.ID, UserID: user}); err != nil {
			return err
		}
		ended, err := q.RevokeAllSessions(ctx, db.RevokeAllSessionsParams{Now: now, UserID: user})
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionMemberRemoved,
			ActorUserID: &p.UserID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    user.String(),
			Details:     map[string]string{"role": m.Role, "sessions_ended": strconv.FormatInt(ended, 10)},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "remove member", err)
	}
	return &teamv1.RemoveMemberResponse{}, nil
}
