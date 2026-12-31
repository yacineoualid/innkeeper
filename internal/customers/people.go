// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// How many invitations a customer can have open, with those to its projects,
// and send in a day: they go out as the host's emails, to any address.
const (
	maxOpen = 20
	maxSent = 50
)

var (
	errNotThere = connect.NewError(connect.CodeNotFound, "this person is not here")
	errNoRole   = connect.NewError(connect.CodeInvalidArgument, "choose one of the listed roles")
	errOwnRole  = connect.NewError(connect.CodeFailedPrecondition, "you cannot change your own role: ask another owner")
	errSelf     = connect.NewError(connect.CodeFailedPrecondition, "you cannot remove yourself: leave instead")
	errLast     = connect.NewError(connect.CodeFailedPrecondition, "somebody has to be the owner: make another person one first")
	errNoInvite = connect.NewError(connect.CodeNotFound, "no such invitation, or it is not open any longer")
	errWhere    = connect.NewError(connect.CodeInvalidArgument, "name a customer or a project, one of the two")
)

// place is where people are: in a customer, or as guests in one project, which
// may be a customer's or the host's own.
type place struct {
	// org is the customer, or whoever has the project.
	org     db.Organization
	project *db.HostingAccount
}

func (p place) scope() auth.Scope {
	if p.project != nil {
		return auth.InProject(p.project.ID)
	}
	return auth.InCustomer(p.org.ID)
}

// projectID is for queries: nil for a customer as a whole.
func (p place) projectID() *uuid.UUID {
	if p.project == nil {
		return nil
	}
	return &p.project.ID
}

// name is for people and for the audit log.
func (p place) name() string {
	if p.project != nil {
		return p.project.Name
	}
	return p.org.Name
}

func (p place) roles() []auth.Role {
	if p.project != nil {
		return auth.GuestRoles()
	}
	return auth.CustomerRoles()
}

// target is what the audit log says that an event is about.
func (p place) target() (kind string, id uuid.UUID) {
	if p.project != nil {
		return "hosting_account", p.project.ID
	}
	return "customer", p.org.ID
}

// where returns the place that a request names. With lock, nobody changes who
// is there until the transaction ends.
func where(ctx context.Context, q *db.Queries, customer, project string, lock bool) (place, error) {
	switch {
	case (customer == "") == (project == ""):
		return place{}, errWhere
	case customer != "":
		if lock {
			org, err := lockCustomer(ctx, q, customer)
			return place{org: org}, err
		}
		id, err := uuid.Parse(customer)
		if err != nil {
			return place{}, errNoCustomer
		}
		org, err := q.GetCustomer(ctx, id)
		if store.IsNotFound(err) {
			return place{}, errNoCustomer
		}
		return place{org: org}, err
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return place{}, errNoProject
	}
	get := q.GetHostingAccount
	if lock {
		get = q.LockHostingAccount
	}
	a, err := get(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return place{}, errNoProject
	}
	if err != nil {
		return place{}, err
	}
	var org db.Organization
	if a.CustomerID != nil {
		org, err = q.GetCustomer(ctx, *a.CustomerID)
	} else {
		org, err = q.GetHostOrganization(ctx)
	}
	return place{org: org, project: &a}, err
}

// person is somebody at a place.
type person struct {
	id          uuid.UUID
	email, name string
	role        string
	joined      time.Time
	// theirs says that they have shown that the address is theirs.
	theirs bool
}

func (p place) people(ctx context.Context, q *db.Queries) ([]person, error) {
	var out []person
	if p.project != nil {
		rows, err := q.ListGuests(ctx, p.project.ID)
		for _, r := range rows {
			out = append(out, person{r.ID, r.Email, r.Name, r.Role, r.JoinedAt, r.EmailConfirmedAt != nil})
		}
		return out, err
	}
	rows, err := q.ListMembers(ctx, p.org.ID)
	for _, r := range rows {
		out = append(out, person{r.ID, r.Email, r.Name, r.Role, r.JoinedAt, r.EmailConfirmedAt != nil})
	}
	return out, err
}

func (p place) person(ctx context.Context, q *db.Queries, user uuid.UUID) (person, error) {
	var (
		out person
		err error
	)
	if p.project != nil {
		var r db.GetGuestRow
		r, err = q.GetGuest(ctx, db.GetGuestParams{AccountID: p.project.ID, UserID: user})
		out = person{r.ID, r.Email, r.Name, r.Role, r.JoinedAt, r.EmailConfirmedAt != nil}
	} else {
		var r db.GetMemberRow
		r, err = q.GetMember(ctx, db.GetMemberParams{OrganizationID: p.org.ID, UserID: user})
		out = person{r.ID, r.Email, r.Name, r.Role, r.JoinedAt, r.EmailConfirmedAt != nil}
	}
	if store.IsNotFound(err) {
		return person{}, errNotThere
	}
	return out, err
}

// remove takes somebody's role away.
func (p place) remove(ctx context.Context, q *db.Queries, user uuid.UUID) error {
	if p.project != nil {
		_, err := q.DeleteGuest(ctx, db.DeleteGuestParams{AccountID: p.project.ID, UserID: user})
		return err
	}
	_, err := q.DeleteMembership(ctx, db.DeleteMembershipParams{OrganizationID: p.org.ID, UserID: user})
	return err
}

// keepsOwner fails if somebody who goes, or gets another role, is the last
// owner of a customer.
func (p place) keepsOwner(ctx context.Context, q *db.Queries, who person) error {
	if p.project != nil || who.role != auth.CustomerOwner {
		return nil
	}
	n, err := q.CountMembersWithRole(ctx, db.CountMembersWithRoleParams{OrganizationID: p.org.ID, Role: auth.CustomerOwner})
	if err == nil && n <= 1 {
		return errLast
	}
	return err
}

// ListPeople implements the PeopleService.
func (s *Service) ListPeople(ctx context.Context, req *customerv1.ListPeopleRequest) (*customerv1.ListPeopleResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.list(ctx, by, req)
	if err != nil {
		return nil, s.fail(ctx, "list people", err)
	}
	return out, nil
}

func (s *Service) list(ctx context.Context, by caller, req *customerv1.ListPeopleRequest) (*customerv1.ListPeopleResponse, error) {
	q := s.store.Queries()
	at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), false)
	if err != nil {
		return nil, err
	}
	people, err := at.people(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &customerv1.ListPeopleResponse{Roles: rolesFor(at.roles())}
	if at.org.Kind == "customer" {
		out.CustomerName = at.org.Name
	}
	out.EmailRecovery = at.org.Kind != "customer" || at.org.EmailRecovery
	if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(people))
	for i, p := range people {
		ids[i] = p.id
	}
	var guests []db.ListGuestsOfCustomerRow
	if at.project == nil {
		out.GuestRoles = rolesFor(auth.GuestRoles())
		if guests, err = q.ListGuestsOfCustomer(ctx, at.org.ID); err != nil {
			return nil, err
		}
		for _, r := range guests {
			ids = append(ids, r.ID)
		}
	}
	active := map[uuid.UUID]time.Time{}
	seen, err := q.LastActivity(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range seen {
		active[r.UserID] = r.LastActiveAt
	}
	// Invitations have addresses, and keys are for those who remove people.
	manages, err := s.cfg.Access.May(ctx, by.Principal, at.scope(), auth.PermPeopleManage)
	if err != nil {
		return nil, err
	}
	keys := map[uuid.UUID][]*customerv1.AddedKey{}
	if manages {
		if keys, err = addedKeys(ctx, q, at, ids); err != nil {
			return nil, err
		}
		rows, err := q.OpenInvitationsOf(ctx, db.OpenInvitationsOfParams{OrganizationID: at.org.ID, AccountID: at.projectID(), Now: s.cfg.Now()})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out.Invitations = append(out.Invitations, invitationFrom(r))
		}
	}
	listed := func(p person, keys []*customerv1.AddedKey) *customerv1.Person {
		m := &customerv1.Person{
			User: &identityv1.User{Id: p.id.String(), Email: p.email, Name: p.name}, Role: p.role, JoinedAt: timestamppb.New(p.joined), SshKeys: keys, EmailConfirmed: p.theirs,
		}
		if t, ok := active[p.id]; ok {
			m.LastActiveAt = timestamppb.New(t)
		}
		return m
	}
	for _, p := range people {
		out.People = append(out.People, listed(p, keys[p.id]))
	}
	if at.project != nil {
		return out, nil
	}

	in := map[uuid.UUID]*customerv1.ProjectGuests{}
	project := func(id uuid.UUID, name string) *customerv1.ProjectGuests {
		if in[id] == nil {
			in[id] = &customerv1.ProjectGuests{ProjectId: id.String(), Project: name}
			out.Guests = append(out.Guests, in[id])
		}
		return in[id]
	}
	for _, r := range guests {
		g := project(r.AccountID, r.AccountName)
		// They leave this project only, so only what they added to it is in question.
		var theirs []*customerv1.AddedKey
		for _, k := range keys[r.ID] {
			if k.GetProjectId() == g.GetProjectId() {
				theirs = append(theirs, k)
			}
		}
		g.People = append(g.People, listed(person{r.ID, r.Email, r.Name, r.Role, r.JoinedAt, r.EmailConfirmedAt != nil}, theirs))
	}
	if manages {
		rows, err := q.OpenGuestInvitationsOf(ctx, db.OpenGuestInvitationsOfParams{OrganizationID: at.org.ID, Now: s.cfg.Now()})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			g := project(r.AccountID, r.AccountName)
			g.Invitations = append(g.Invitations, invitationFrom(db.OpenInvitationsOfRow{
				ID: r.ID, Email: r.Email, Role: r.Role, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, EmailedAt: r.EmailedAt, EmailProblem: r.EmailProblem, InviterName: r.InviterName,
			}))
		}
		slices.SortStableFunc(out.Guests, func(a, b *customerv1.ProjectGuests) int { return strings.Compare(a.GetProject(), b.GetProject()) })
	}
	return out, nil
}

func rolesFor(roles []auth.Role) []*customerv1.PersonRole {
	out := make([]*customerv1.PersonRole, len(roles))
	for i, r := range roles {
		out[i] = &customerv1.PersonRole{Id: r.ID, Name: r.Name, Description: r.Description}
	}
	return out
}

func invitationFrom(r db.OpenInvitationsOfRow) *customerv1.PersonInvitation {
	m := &customerv1.PersonInvitation{
		Id: r.ID.String(), Email: r.Email, Role: r.Role, CreatedAt: timestamppb.New(r.CreatedAt), ExpiresAt: timestamppb.New(r.ExpiresAt), EmailProblem: r.EmailProblem,
	}
	if r.InviterName != nil {
		m.Inviter = *r.InviterName
	}
	if r.EmailedAt != nil {
		m.EmailedAt = timestamppb.New(*r.EmailedAt)
	}
	return m
}

// addedKeys returns the SSH keys that people added to the projects of a place.
func addedKeys(ctx context.Context, q *db.Queries, at place, people []uuid.UUID) (map[uuid.UUID][]*customerv1.AddedKey, error) {
	params := db.KeysAddedByParams{Users: people, AccountID: at.projectID()}
	if at.project == nil {
		params.CustomerID = &at.org.ID
	}
	rows, err := q.KeysAddedBy(ctx, params)
	out := map[uuid.UUID][]*customerv1.AddedKey{}
	for _, r := range rows {
		out[*r.CreatedBy] = append(out[*r.CreatedBy], &customerv1.AddedKey{Id: r.ID.String(), Name: r.Name, ProjectId: r.AccountID.String(), Project: r.AccountName})
	}
	return out, err
}

// InvitePerson implements the PeopleService.
func (s *Service) InvitePerson(ctx context.Context, req *customerv1.InvitePersonRequest) (*customerv1.InvitePersonResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out := &customerv1.InvitePersonResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), true)
		if err != nil {
			return err
		}
		out.Invitation, out.Url, err = s.invite(ctx, tx, q, by, at, req.GetEmail(), req.GetRole())
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "invite somebody", err)
	}
	return out, nil
}

// invite adds an invitation to a place. It goes out by email if there is a
// relay; otherwise url is its link.
func (s *Service) invite(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, at place, address, role string) (inv *customerv1.PersonInvitation, url string, err error) {
	email, err := identity.CheckEmail(address)
	if err != nil {
		return nil, "", err
	}
	if !slices.ContainsFunc(at.roles(), func(r auth.Role) bool { return r.ID == role }) {
		return nil, "", errNoRole
	}
	same, err := q.PeopleWithEmail(ctx, db.PeopleWithEmailParams{BrandID: at.org.BrandID, Email: email})
	if err != nil {
		return nil, "", err
	}
	here := []place{at}
	if at.project != nil && at.org.Kind == "customer" {
		here = append(here, place{org: at.org}) // who may touch all of its projects
	}
	for _, u := range same {
		for _, p := range here {
			if _, err := p.person(ctx, q, u.ID); err == nil {
				return nil, "", connect.NewError(connect.CodeAlreadyExists, email+" is here already")
			} else if connect.CodeOf(err) != connect.CodeNotFound {
				return nil, "", err
			}
		}
	}
	now := s.cfg.Now()
	if err := q.RevokeOpenInvitationsTo(ctx, db.RevokeOpenInvitationsToParams{OrganizationID: at.org.ID, AccountID: at.projectID(), Email: email, Now: now}); err != nil {
		return nil, "", err
	}
	// The host's own staff are not held up.
	if at.org.Kind == "customer" && by.Role == "" {
		n, err := q.CountInvitations(ctx, db.CountInvitationsParams{OrganizationID: at.org.ID, Now: now, Since: now.Add(-24 * time.Hour)})
		if err != nil {
			return nil, "", err
		}
		if n.Open >= maxOpen {
			return nil, "", connect.NewError(connect.CodeResourceExhausted, strconv.Itoa(maxOpen)+" invitations are open already: cancel one, or wait until somebody accepts")
		}
		if n.Sent >= maxSent {
			return nil, "", connect.NewError(connect.CodeResourceExhausted, "there were "+strconv.Itoa(maxSent)+" invitations within a day: try again tomorrow")
		}
	}
	emails, err := s.cfg.Emails(ctx, q)
	if err != nil {
		return nil, "", err
	}
	token, hash := identity.NewToken()
	row, err := q.InsertPersonInvitation(ctx, db.InsertPersonInvitationParams{
		OrganizationID: at.org.ID, AccountID: at.projectID(), Email: email, Role: role, TokenHash: hash, InvitedBy: &by.UserID,
		// A customer who sees the link could use it themselves, with anybody's address.
		Proves: emails || by.Role != "",
		Now:    now, ExpiresAt: now.Add(identity.InvitationTTL),
	})
	if err != nil {
		return nil, "", err
	}
	kind, _ := at.target()
	if err := s.record(ctx, q, by, audit.ActionPersonInvited, "invitation", row.ID, map[string]string{"email": email, "role": role, "to": at.name(), "kind": kind}); err != nil {
		return nil, "", err
	}
	if emails {
		// Only which one: the Jobs page shows an event to administrators, and
		// the link lets somebody in.
		err = s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: eventInvitation, Subject: row.ID.String()})
	} else {
		url, err = s.cfg.InvitationURL(ctx, q, at.org.BrandID, token)
	}
	return &customerv1.PersonInvitation{
		Id: row.ID.String(), Email: email, Role: role, Inviter: by.Name, CreatedAt: timestamppb.New(row.CreatedAt), ExpiresAt: timestamppb.New(row.ExpiresAt),
	}, url, err
}

// CancelInvitation implements the PeopleService.
func (s *Service) CancelInvitation(ctx context.Context, req *customerv1.CancelInvitationRequest) (*customerv1.CancelInvitationResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoInvite
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// The staff's own invitations have a service of their own.
		if in, err := q.InvitationScope(ctx, id); store.IsNotFound(err) || err == nil && in.Kind == "host" && in.AccountID == nil {
			return errNoInvite
		} else if err != nil {
			return err
		}
		row, err := q.RevokeInvitationByID(ctx, db.RevokeInvitationByIDParams{ID: id, Now: s.cfg.Now()})
		if store.IsNotFound(err) {
			return errNoInvite
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionInvitationRevoked, "invitation", id, map[string]string{"email": row.Email})
	})
	if err != nil {
		return nil, s.fail(ctx, "cancel an invitation", err)
	}
	return &customerv1.CancelInvitationResponse{}, nil
}

// ChangeRole implements the PeopleService.
func (s *Service) ChangeRole(ctx context.Context, req *customerv1.ChangeRoleRequest) (*customerv1.ChangeRoleResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, errNotThere
	}
	if user == by.UserID {
		return nil, errOwnRole
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), true)
		if err != nil {
			return err
		}
		role := req.GetRole()
		if !slices.ContainsFunc(at.roles(), func(r auth.Role) bool { return r.ID == role }) {
			return errNoRole
		}
		who, err := at.person(ctx, q, user)
		if err != nil || who.role == role {
			return err
		}
		if err := at.keepsOwner(ctx, q, who); err != nil {
			return err
		}
		if at.project != nil {
			_, err = q.UpdateGuestRole(ctx, db.UpdateGuestRoleParams{AccountID: at.project.ID, UserID: user, Role: role})
		} else {
			_, err = q.UpdateMembershipRole(ctx, db.UpdateMembershipRoleParams{OrganizationID: at.org.ID, UserID: user, Role: role})
		}
		if err != nil {
			return err
		}
		kind, id := at.target()
		return s.record(ctx, q, by, audit.ActionPersonRoleChanged, kind, id, map[string]string{
			"name": at.name(), "person": who.email, "user": user.String(), "role": role, "was": who.role,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "change somebody's role", err)
	}
	return &customerv1.ChangeRoleResponse{}, nil
}

// RemovePerson implements the PeopleService.
func (s *Service) RemovePerson(ctx context.Context, req *customerv1.RemovePersonRequest) (*customerv1.RemovePersonResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, errNotThere
	}
	if user == by.UserID {
		return nil, errSelf
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), true)
		if err != nil {
			return err
		}
		// Only keys that this person added, and only to projects of this place.
		added, err := addedKeys(ctx, q, at, []uuid.UUID{user})
		if err != nil {
			return err
		}
		var keys []uuid.UUID
		for _, id := range req.GetSshKeyIds() {
			if !slices.ContainsFunc(added[user], func(k *customerv1.AddedKey) bool { return k.GetId() == id }) {
				return connect.NewError(connect.CodeInvalidArgument, "one of the SSH keys is not there any longer, or not this person's: reload the page")
			}
			keys = append(keys, uuid.MustParse(id))
		}
		if err := s.goes(ctx, q, by, at, user, audit.ActionPersonRemoved, len(keys)); err != nil || len(keys) == 0 {
			return err
		}
		return s.cfg.RemoveKeys(ctx, tx, q, keys, by.UserID, &by.ip)
	})
	if err != nil {
		return nil, s.fail(ctx, "remove somebody", err)
	}
	return &customerv1.RemovePersonResponse{}, nil
}

// SendRecovery implements the PeopleService.
func (s *Service) SendRecovery(ctx context.Context, req *customerv1.SendRecoveryRequest) (*customerv1.SendRecoveryResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	user, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, errNotThere
	}
	if user == by.UserID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "you are signed in yourself: add a passkey under Your account")
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), true)
		if err != nil {
			return err
		}
		who, err := at.person(ctx, q, user)
		if err != nil {
			return err
		}
		if err := mayLetBackIn(ctx, q, by, who); err != nil {
			return err
		}
		return s.cfg.SendBackIn(ctx, tx, q, user, &by.UserID, &by.ip)
	})
	if err != nil {
		return nil, s.fail(ctx, "send a way back in", err)
	}
	return &customerv1.SendRecoveryResponse{}, nil
}

// mayLetBackIn says whether somebody may have a link sent to a person whom they
// manage. The link opens all that the person has, so each customer of theirs
// that turned the way back in by email off has to agree: by an owner of its, or
// for an owner by the staff.
func mayLetBackIn(ctx context.Context, q *db.Queries, by caller, who person) error {
	staff, err := q.IsStaff(ctx, who.id)
	if err != nil {
		return err
	}
	if staff {
		return connect.NewError(connect.CodePermissionDenied, who.name+" works for the host too, and gets back in only with a link from the server")
	}
	if by.Can(auth.PermPeopleManage) {
		return nil
	}
	closed, err := q.CustomersWithoutEmailRecovery(ctx, who.id)
	if err != nil {
		return err
	}
	for _, c := range closed {
		is, err := q.RolesInCustomer(ctx, db.RolesInCustomerParams{CustomerID: c.ID, UserID: by.UserID})
		if err != nil {
			return err
		}
		switch {
		case auth.ResellerCan(is.InReseller, auth.PermPeopleManage):
			// For this customer, they are the host.
		case is.InCustomer != auth.CustomerOwner:
			return connect.NewError(connect.CodePermissionDenied, who.name+" has to do with another customer too, who wants to decide this: ask your host")
		case c.Role == auth.CustomerOwner:
			return connect.NewError(connect.CodePermissionDenied, "only your host can send a link to an owner, as "+c.Name+" has turned the way back in by email off")
		}
	}
	return nil
}

// SetEmailRecovery implements the PeopleService.
func (s *Service) SetEmailRecovery(ctx context.Context, req *customerv1.SetEmailRecoveryRequest) (*customerv1.SetEmailRecoveryResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		org, err := lockCustomer(ctx, q, req.GetCustomerId())
		if err != nil {
			return err
		}
		n, err := q.SetEmailRecovery(ctx, db.SetEmailRecoveryParams{ID: org.ID, Allowed: req.GetOn()})
		if err != nil || n == 0 {
			return err
		}
		return s.record(ctx, q, by, audit.ActionEmailRecoverySet, "customer", org.ID, map[string]string{"name": org.Name, "on": strconv.FormatBool(req.GetOn())})
	})
	if err != nil {
		return nil, s.fail(ctx, "set the way back in by email", err)
	}
	return &customerv1.SetEmailRecoveryResponse{}, nil
}

// Leave implements the PeopleService.
func (s *Service) Leave(ctx context.Context, req *customerv1.LeaveRequest) (*customerv1.LeaveResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		at, err := where(ctx, q, req.GetCustomerId(), req.GetProjectId(), true)
		if err != nil {
			// Nobody hears here whether a customer or a project exists.
			if connect.CodeOf(err) == connect.CodeNotFound {
				return errNotThere
			}
			return err
		}
		return s.goes(ctx, q, by, at, by.UserID, audit.ActionPersonLeft, 0)
	})
	if err != nil {
		return nil, s.fail(ctx, "leave", err)
	}
	return &customerv1.LeaveResponse{}, nil
}

// goes takes somebody's role at a place away. Their next request there is
// refused, and what they have open ends within seconds (auth.Watch).
func (s *Service) goes(ctx context.Context, q *db.Queries, by caller, at place, user uuid.UUID, action string, keys int) error {
	who, err := at.person(ctx, q, user)
	if err != nil {
		return err
	}
	if err := at.keepsOwner(ctx, q, who); err != nil {
		return err
	}
	if err := at.remove(ctx, q, user); err != nil {
		return err
	}
	kind, id := at.target()
	details := map[string]string{"name": at.name(), "person": who.email, "user": user.String(), "role": who.role}
	if keys > 0 {
		details["ssh_keys_removed"] = strconv.Itoa(keys)
	}
	return s.record(ctx, q, by, action, kind, id, details)
}
