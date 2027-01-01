// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t      *testing.T
	st     *store.Store
	s      *Service
	now    time.Time
	relay  bool
	events []jobs.Event
	// sent are the emails, as "to|subject|text"; fail is what comes of them.
	sent []string
	fail error
	// removed are the keys that went, and changed the projects whose servers were told.
	removed []uuid.UUID
	changed []uuid.UUID
	host    uuid.UUID
	node    uuid.UUID
	staff   context.Context
	people  map[string]*auth.Principal
}

func (h *harness) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	h.events = append(h.events, e)
	return nil
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Now().UTC().Truncate(time.Microsecond), people: map[string]*auth.Principal{}}
	h.s = New(h.st, Config{
		Now: func() time.Time { return h.now }, Events: h, Access: access.New(h.st, nil),
		InvitationURL: identity.InvitationURL(brands.NewBook(h.st, "https://panel.example.com/", slog.New(slog.DiscardHandler))),
		Emails:        func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		Send: func(_ context.Context, _ uuid.UUID, m mailer.Email) error {
			h.sent = append(h.sent, m.To+"|"+m.Subject+"|"+m.Text)
			return h.fail
		},
		SendBackIn: func(_ context.Context, _ pgx.Tx, _ *db.Queries, user uuid.UUID, by *uuid.UUID, _ *netip.Addr) error {
			h.sent = append(h.sent, user.String()+" from "+by.String())
			return h.fail
		},
		RemoveKeys: func(ctx context.Context, _ pgx.Tx, q *db.Queries, keys []uuid.UUID, _ uuid.UUID, _ *netip.Addr) error {
			h.removed = append(h.removed, keys...)
			for _, k := range keys {
				if _, err := q.DeleteSshKey(ctx, k); err != nil {
					return err
				}
			}
			return nil
		},
		ProjectChanged: func(_ context.Context, _ pgx.Tx, project uuid.UUID) error {
			h.changed = append(h.changed, project)
			return nil
		},
	}, slog.New(slog.DiscardHandler))
	h.host = h.one(`INSERT INTO organizations (name, kind) VALUES ('Host', 'host') RETURNING id`)
	h.node = h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	h.staff = h.as("Olive")
	h.people["Olive"].Role = auth.RoleOwner
	h.member(h.host, "Olive", auth.RoleOwner)
	return h
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// as returns a context of somebody, who is added if they are new.
func (h *harness) as(name string) context.Context {
	h.t.Helper()
	p, ok := h.people[name]
	if !ok {
		id := h.one(`INSERT INTO users (email, email_confirmed_at, name, webauthn_handle) VALUES ($1, now(), $2, $3) RETURNING id`, strings.ToLower(name)+"@example.com", name, []byte(name))
		p = &auth.Principal{UserID: id, SessionID: uuid.New(), Name: name, Email: strings.ToLower(name) + "@example.com"}
		h.people[name] = p
	}
	return auth.WithPrincipal(h.t.Context(), p)
}

func (h *harness) id(name string) uuid.UUID { h.as(name); return h.people[name].UserID }

func (h *harness) member(org uuid.UUID, name, role string) {
	h.t.Helper()
	h.one(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, $3) RETURNING user_id`, org, h.id(name), role)
}

func (h *harness) customer(name string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
}

func (h *harness) project(name string, customer *uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id)
		VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, h.node, customer)
}

func (h *harness) key(project uuid.UUID, by, name string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO ssh_keys (account_id, name, type, public_key, fingerprint, created_by, created_at) VALUES ($1, $2, 'ssh-ed25519', 'A', $2, $3, now()) RETURNING id`, project, name, h.id(by))
}

func (h *harness) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != want || err == nil || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, want, words)
	}
}

func (h *harness) ok(what string, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("%s: %v", what, err)
	}
}

// audited returns the actions in the audit log that begin with a word.
func (h *harness) audited(prefix string) []string {
	h.t.Helper()
	rows, err := h.st.Pool().Query(h.t.Context(), `SELECT action FROM audit_events WHERE action LIKE $1 ORDER BY id`, prefix+"%")
	h.ok("read the audit log", err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	h.ok("read the audit log", err)
	return out
}

func (h *harness) list(ctx context.Context, customer, project string) *customerv1.ListPeopleResponse {
	h.t.Helper()
	res, err := h.s.ListPeople(ctx, &customerv1.ListPeopleRequest{CustomerId: customer, ProjectId: project})
	h.ok("list people", err)
	return res
}

func names(res *customerv1.ListPeopleResponse) string {
	var out []string
	for _, p := range res.GetPeople() {
		out = append(out, p.GetUser().GetName()+":"+p.GetRole())
	}
	return strings.Join(out, " ")
}

func TestCustomers(t *testing.T) {
	h := newHarness(t)
	made, err := h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: " Annas Bakery ", OwnerEmail: "anna@example.com"})
	h.ok("create", err)
	id := made.GetCustomer().GetId()
	if made.GetCustomer().GetName() != "Annas Bakery" || made.GetInvitation().GetRole() != "owner" ||
		!strings.HasPrefix(made.GetUrl(), "https://panel.example.com/invite#token=") || len(h.events) != 0 {
		t.Errorf("made %v, events %v", made, h.events)
	}
	for name, email := range map[string]string{"ANNAS bakery": "x@example.com", "": "x@example.com", "Other": "nobody"} {
		if _, err := h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: name, OwnerEmail: email}); err == nil {
			t.Errorf("a customer %q of %q was made", name, email)
		}
	}
	other := h.customer("Berts Bikes")
	h.member(other, "Bert", auth.CustomerOwner)
	h.project("bikes", &other)
	res, err := h.s.ListCustomers(h.staff, &customerv1.ListCustomersRequest{})
	h.ok("list", err)
	if len(res.GetCustomers()) != 2 || res.GetCustomers()[0].GetId() != id || len(res.GetCustomers()[0].GetOwners()) != 0 {
		t.Fatalf("customers %v", res)
	}
	if c := res.GetCustomers()[1]; c.GetProjects() != 1 || c.GetPeople() != 1 || !slices.Equal(c.GetOwners(), []string{"Bert"}) {
		t.Errorf("Bert's %v", c)
	}

	_, err = h.s.RenameCustomer(h.staff, &customerv1.RenameCustomerRequest{Id: id, Name: "Berts bikes"})
	h.code("a name that is taken", err, connect.CodeAlreadyExists, "another customer")
	_, err = h.s.RenameCustomer(h.staff, &customerv1.RenameCustomerRequest{Id: id, Name: "Annas Café"})
	h.ok("rename", err)
	h.one(`UPDATE installation SET profile = 'personal_server' RETURNING (SELECT id FROM users LIMIT 1)`)
	_, err = h.s.CreateCustomer(h.staff, &customerv1.CreateCustomerRequest{Name: "Mias Cakes", OwnerEmail: "mia@example.com"})
	h.code("a customer on a personal server", err, connect.CodeFailedPrecondition, "let customers in first")
	h.one(`UPDATE installation SET profile = 'personal_shared' RETURNING (SELECT id FROM users LIMIT 1)`)
	_, err = h.s.RenameCustomer(h.staff, &customerv1.RenameCustomerRequest{Id: h.host.String(), Name: "Mine"})
	h.code("rename the host", err, connect.CodeNotFound, "no customer")

	// One with projects stays; what is left of a removed project is the host's.
	_, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: other.String()})
	h.code("remove one with projects", err, connect.CodeFailedPrecondition, "still has projects")
	h.one(`UPDATE hosting_accounts SET removed_at = now(), kept_until = now() + interval '30 days' WHERE customer_id = $1 RETURNING id`, other)
	for _, c := range []string{other.String(), id} {
		_, err = h.s.RemoveCustomer(h.staff, &customerv1.RemoveCustomerRequest{Id: c})
		h.ok("remove", err)
	}
	var left, members int
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT (SELECT count(*) FROM organizations), (SELECT count(*) FROM memberships)`).Scan(&left, &members); err != nil || left != 1 || members != 1 {
		t.Errorf("%d organisations and %d roles are left: %v", left, members, err)
	}
	if got := h.audited("customers."); !slices.Equal(got, []string{"customers.created", "customers.renamed", "customers.removed", "customers.removed"}) {
		t.Errorf("audited %q", got)
	}
	storetest.Happened(t, h.st, "customer.created customer.created project.created customer.changed project.removed customer.removed customer.removed")
}

func TestMoveProject(t *testing.T) {
	h := newHarness(t)
	anna, bert := h.customer("Anna"), h.customer("Bert")
	h.member(anna, "Anna", auth.CustomerOwner)
	h.member(bert, "Bert", auth.CustomerOwner)
	p := h.project("shop", nil)
	h.one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now()) RETURNING user_id`, p, h.id("Gus"))
	_, err := h.s.InvitePerson(h.staff, &customerv1.InvitePersonRequest{ProjectId: p.String(), Email: "later@example.com", Role: "member"})
	h.ok("invite", err)
	may := func(who string) bool {
		h.as(who)
		ok, err := h.s.cfg.Access.May(t.Context(), h.people[who], auth.InProject(p), auth.PermHostingManage)
		h.ok("may", err)
		return ok
	}
	if !may("Gus") || may("Anna") {
		t.Fatal("before the move")
	}
	move := func(to string) error {
		_, err := h.s.MoveProject(h.staff, &customerv1.MoveProjectRequest{ProjectId: p.String(), CustomerId: to})
		return err
	}
	h.one(`WITH s AS (INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id)
		INSERT INTO site_domains (name, site_id, is_primary, created_at) SELECT v.name, s.id, v.first, now() FROM s, (VALUES ('example.com', true), ('www.example.com', false)) v (name, first) RETURNING site_id`, p)
	h.ok("to Anna", move(anna.String()))
	// She need not show that its domains are hers: the staff gave them to her.
	if n := h.one(`SELECT customer_id FROM domain_claims WHERE name = 'example.com' AND state = 'proven' AND proof = 'staff'`); n != anna {
		t.Errorf("its domain is %v's", n)
	}
	if may("Gus") || !may("Anna") || len(h.list(h.staff, "", p.String()).GetInvitations()) != 0 {
		t.Error("after the move, the guest is still in, the owner is not, or an invitation is open")
	}
	h.ok("again", move(anna.String()))
	h.ok("to Bert", move(bert.String()))
	if may("Anna") || !may("Bert") {
		t.Error("Anna may still, or Bert may not")
	}
	h.ok("back to the host", move(""))
	if may("Bert") {
		t.Error("Bert may still")
	}
	h.code("to nobody", move(uuid.NewString()), connect.CodeNotFound, "no customer")
	h.code("to the host's organisation", move(h.host.String()), connect.CodeNotFound, "no customer")
	if got := h.audited("customers.project"); len(got) != 3 {
		t.Errorf("audited %q", got)
	}
}

func TestPeople(t *testing.T) {
	h := newHarness(t)
	org := h.customer("Anna")
	h.member(org, "Anna", auth.CustomerOwner)
	h.member(org, "Mia", auth.CustomerMember)
	h.member(org, "Rita", auth.CustomerReadOnly)
	shop, blog, foreign := h.project("shop", &org), h.project("blog", &org), h.project("foreign", nil)
	mine, theirs := h.key(shop, "Mia", "laptop"), h.key(blog, "Rita", "tablet")
	elsewhere := h.key(foreign, "Mia", "elsewhere")
	anna, mia, c := h.as("Anna"), h.as("Mia"), org.String()

	// Members see who is there; invitations and keys are for owners.
	_, err := h.s.InvitePerson(anna, &customerv1.InvitePersonRequest{CustomerId: c, Email: "new@example.com", Role: "member"})
	h.ok("invite", err)
	all := h.list(anna, c, "")
	if names(all) != "Anna:owner Mia:member Rita:read_only" || len(all.GetInvitations()) != 1 || all.GetCustomerName() != "Anna" || len(all.GetRoles()) != 3 {
		t.Errorf("as the owner: %v", all)
	}
	if k := all.GetPeople()[1].GetSshKeys(); len(k) != 1 || k[0].GetId() != mine.String() || k[0].GetProject() != "shop" {
		t.Errorf("Mia's keys: %v", k)
	}
	if few := h.list(mia, c, ""); names(few) != names(all) || len(few.GetInvitations()) != 0 || len(few.GetPeople()[1].GetSshKeys()) != 0 {
		t.Errorf("as a member: %v", few)
	}

	role := func(ctx context.Context, who, role string) error {
		_, err := h.s.ChangeRole(ctx, &customerv1.ChangeRoleRequest{CustomerId: c, UserId: h.id(who).String(), Role: role})
		return err
	}
	h.code("one's own role", role(anna, "Anna", "member"), connect.CodeFailedPrecondition, "your own role")
	h.code("the last owner's, by the staff", role(h.staff, "Anna", "member"), connect.CodeFailedPrecondition, "has to be the owner")
	h.code("a staff role", role(anna, "Mia", "sysadmin"), connect.CodeInvalidArgument, "listed roles")
	h.code("somebody else", role(anna, "Olive", "member"), connect.CodeNotFound, "not here")
	h.ok("Mia as owner", role(anna, "Mia", "owner"))
	h.ok("Anna as member", role(mia, "Anna", "member"))

	remove := func(ctx context.Context, who string, keys ...uuid.UUID) error {
		req := &customerv1.RemovePersonRequest{CustomerId: c, UserId: h.id(who).String()}
		for _, k := range keys {
			req.SshKeyIds = append(req.SshKeyIds, k.String())
		}
		_, err := h.s.RemovePerson(ctx, req)
		return err
	}
	h.code("oneself", remove(mia, "Mia"), connect.CodeFailedPrecondition, "leave instead")
	h.code("the last owner", remove(h.staff, "Mia"), connect.CodeFailedPrecondition, "has to be the owner")
	h.code("somebody else's key", remove(mia, "Rita", mine), connect.CodeInvalidArgument, "SSH keys")
	h.code("a key that is none", remove(mia, "Rita", uuid.Nil), connect.CodeInvalidArgument, "SSH keys")
	h.ok("Rita with her key", remove(mia, "Rita", theirs))
	h.code("Rita again", remove(mia, "Rita"), connect.CodeNotFound, "not here")
	if !slices.Equal(h.removed, []uuid.UUID{theirs}) {
		t.Errorf("removed %v", h.removed)
	}

	leave := func(who string) error {
		_, err := h.s.Leave(h.as(who), &customerv1.LeaveRequest{CustomerId: c})
		return err
	}
	h.code("the last owner leaves", leave("Mia"), connect.CodeFailedPrecondition, "has to be the owner")
	h.ok("Anna leaves", leave("Anna"))
	h.code("Anna, again", leave("Anna"), connect.CodeNotFound, "not here")
	h.code("a stranger", leave("Olive"), connect.CodeNotFound, "not here")
	if names(h.list(mia, c, "")) != "Mia:owner" {
		t.Error("somebody is left")
	}
	// Nothing that she did elsewhere can be taken from here.
	h.member(org, "Anna", auth.CustomerOwner)
	h.code("a key in another project", remove(h.staff, "Mia", elsewhere), connect.CodeInvalidArgument, "SSH keys")
	if got := strings.Join(h.audited("people."), " "); got != "people.invited people.role_changed people.role_changed people.removed people.left" {
		t.Errorf("audited %s", got)
	}
}

func TestGuests(t *testing.T) {
	h := newHarness(t)
	org := h.customer("Anna")
	h.member(org, "Anna", auth.CustomerOwner)
	shop, own := h.project("shop", &org), h.project("mine", nil)
	invite := func(ctx context.Context, project uuid.UUID, email, role string) (*customerv1.InvitePersonResponse, error) {
		return h.s.InvitePerson(ctx, &customerv1.InvitePersonRequest{ProjectId: project.String(), Email: email, Role: role})
	}
	_, err := invite(h.as("Anna"), shop, "gus@example.com", "owner")
	h.code("a guest as owner", err, connect.CodeInvalidArgument, "listed roles")
	_, err = invite(h.staff, shop, "ANNA@example.com", "member")
	h.code("who may touch it already", err, connect.CodeAlreadyExists, "here already")
	res, err := invite(h.as("Anna"), shop, "gus@example.com", "member")
	h.ok("invite", err)
	if res.GetUrl() == "" || len(h.list(h.as("Anna"), "", shop.String()).GetInvitations()) != 1 || len(h.list(h.as("Anna"), org.String(), "").GetInvitations()) != 0 {
		t.Error("the invitation is not where it belongs")
	}
	// The same address again: the newer one counts.
	_, err = invite(h.as("Anna"), shop, "Gus@example.com", "read_only")
	h.ok("again", err)
	open := h.list(h.as("Anna"), "", shop.String()).GetInvitations()
	if len(open) != 1 || open[0].GetRole() != "read_only" {
		t.Errorf("open: %v", open)
	}
	_, err = h.s.CancelInvitation(h.as("Anna"), &customerv1.CancelInvitationRequest{Id: open[0].GetId()})
	h.ok("cancel", err)
	_, err = h.s.CancelInvitation(h.as("Anna"), &customerv1.CancelInvitationRequest{Id: open[0].GetId()})
	h.code("cancel again", err, connect.CodeNotFound, "not open any longer")

	// The host's own projects have guests too, and are not listed as a
	// customer's.
	_, err = invite(h.staff, own, "gus@example.com", "member")
	h.ok("to the host's own", err)
	h.one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now()) RETURNING user_id`, own, h.id("Gus"))
	if l := h.list(h.staff, "", own.String()); names(l) != "Gus:member" || l.GetCustomerName() != "" || len(l.GetRoles()) != 2 {
		t.Errorf("guests of the host's: %v", l)
	}
	_, err = h.s.ChangeRole(h.staff, &customerv1.ChangeRoleRequest{ProjectId: own.String(), UserId: h.id("Gus").String(), Role: "read_only"})
	h.ok("change", err)
	_, err = h.s.Leave(h.as("Gus"), &customerv1.LeaveRequest{ProjectId: own.String()})
	h.ok("leave", err)

	// The staff's own invitations are not for this service.
	staffs := h.one(`INSERT INTO invitations (organization_id, email, role, token_hash, created_at, expires_at) VALUES ($1, 'x@example.com', 'support', 'x', now(), now() + interval '1 day') RETURNING id`, h.host)
	_, err = h.s.CancelInvitation(h.staff, &customerv1.CancelInvitationRequest{Id: staffs.String()})
	h.code("a staff invitation", err, connect.CodeNotFound, "no such invitation")
	for name, req := range map[string]*customerv1.ListPeopleRequest{
		"neither": {}, "both": {CustomerId: org.String(), ProjectId: shop.String()},
	} {
		_, err := h.s.ListPeople(h.staff, req)
		h.code(name, err, connect.CodeInvalidArgument, "one of the two")
	}
	h.one(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1 RETURNING id`, shop)
	_, err = invite(h.staff, shop, "late@example.com", "member")
	h.code("a removed project", err, connect.CodeNotFound, "being removed")
}

// TestAllWhoGetIn: the list of a customer's people has the guests in its projects, each with what they
// added there, and who is invited; and nothing of others.
func TestAllWhoGetIn(t *testing.T) {
	h := newHarness(t)
	org, other := h.customer("Anna"), h.customer("Bert")
	h.member(org, "Anna", auth.CustomerOwner)
	h.member(org, "Mia", auth.CustomerMember)
	shop, blog, quiet, gone, bens := h.project("shop", &org), h.project("blog", &org), h.project("quiet", &org), h.project("gone", &org), h.project("bens", &other)
	in := func(project uuid.UUID, who, role string) {
		h.one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, $3, now()) RETURNING user_id`, project, h.id(who), role)
	}
	in(shop, "Gus", "member")
	in(blog, "Gus", "read_only")
	in(shop, "Rita", "read_only")
	in(gone, "Rita", "member")
	in(bens, "Rita", "member")
	h.one(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1 RETURNING id`, gone)
	h.key(shop, "Gus", "laptop")
	h.key(blog, "Gus", "desk")
	h.key(bens, "Rita", "hers")
	for _, p := range []uuid.UUID{blog, quiet, bens} {
		_, err := h.s.InvitePerson(h.staff, &customerv1.InvitePersonRequest{ProjectId: p.String(), Email: "new@example.com", Role: "member"})
		h.ok("invite", err)
	}

	say := func(l *customerv1.ListPeopleResponse) string {
		var out []string
		for _, g := range l.GetGuests() {
			one := g.GetProject() + "["
			for _, p := range g.GetPeople() {
				one += p.GetUser().GetName() + ":" + p.GetRole()
				for _, k := range p.GetSshKeys() {
					one += "+" + k.GetName()
				}
				one += " "
			}
			for _, i := range g.GetInvitations() {
				one += i.GetEmail()
			}
			out = append(out, strings.TrimSpace(one)+"]")
		}
		return strings.Join(out, " ")
	}
	const all = "blog[Gus:read_only+desk new@example.com] quiet[new@example.com] shop[Gus:member+laptop Rita:read_only]"
	l := h.list(h.as("Anna"), org.String(), "")
	if got := say(l); got != all {
		t.Errorf("the owner sees %s, not %s", got, all)
	}
	if len(l.GetGuestRoles()) != 2 || len(l.GetRoles()) != 3 || names(l) != "Anna:owner Mia:member" {
		t.Errorf("besides: %v", l)
	}
	// Whoever does not say who gets in sees neither keys nor invitations.
	if got, want := say(h.list(h.as("Mia"), org.String(), "")), "blog[Gus:read_only] shop[Gus:member Rita:read_only]"; got != want {
		t.Errorf("a member sees %s, not %s", got, want)
	}
	if l := h.list(h.as("Anna"), "", shop.String()); len(l.GetGuests()) != 0 || len(l.GetGuestRoles()) != 0 || len(l.GetPeople()) != 2 {
		t.Errorf("of one project: %v", l)
	}
}

// TestInvitationLimits: a customer cannot have the host's relay write to
// everybody.
// TestSendRecovery: who may have a way back in sent to whom (ADR-0034,
// decision 16).
func TestSendRecovery(t *testing.T) {
	h := newHarness(t)
	annas, berts := h.customer("Annas Bakery"), h.customer("Berts Bikes")
	shop := h.project("shop", &annas)
	h.member(annas, "Anna", auth.CustomerOwner)
	h.member(annas, "Olga", auth.CustomerOwner)
	h.member(annas, "Mia", auth.CustomerMember)
	h.member(annas, "Sue", auth.CustomerMember)
	h.member(h.host, "Sue", auth.RoleSupport)
	h.member(berts, "Bert", auth.CustomerOwner)
	h.member(berts, "Mia", auth.CustomerMember)
	h.one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now()) RETURNING user_id`, shop, h.id("Gus"))
	send := func(ctx context.Context, customer, project uuid.UUID, name string) error {
		h.sent = nil
		req := &customerv1.SendRecoveryRequest{UserId: h.id(name).String()}
		if project != uuid.Nil {
			req.ProjectId = project.String()
		} else {
			req.CustomerId = customer.String()
		}
		_, err := h.s.SendRecovery(ctx, req)
		if err == nil && (len(h.sent) != 1 || !strings.HasPrefix(h.sent[0], h.id(name).String()+" from ")) {
			t.Errorf("%s: sent %v", name, h.sent)
		}
		if err != nil && len(h.sent) != 0 {
			t.Errorf("%s: sent %v although %v", name, h.sent, err)
		}
		return err
	}
	turn := func(ctx context.Context, customer uuid.UUID, on bool) {
		t.Helper()
		_, err := h.s.SetEmailRecovery(ctx, &customerv1.SetEmailRecoveryRequest{CustomerId: customer.String(), On: on})
		h.ok("turn it on or off", err)
	}

	if !h.list(h.as("Anna"), annas.String(), "").GetEmailRecovery() {
		t.Error("it is off from the start")
	}
	h.ok("a member", send(h.as("Anna"), annas, uuid.Nil, "Mia"))
	h.ok("another owner", send(h.as("Anna"), annas, uuid.Nil, "Olga"))
	h.ok("a guest", send(h.as("Anna"), uuid.Nil, shop, "Gus"))
	h.code("oneself", send(h.as("Anna"), annas, uuid.Nil, "Anna"), connect.CodeFailedPrecondition, "signed in yourself")
	h.code("somebody elsewhere", send(h.as("Anna"), annas, uuid.Nil, "Bert"), connect.CodeNotFound, "not here")
	h.code("somebody on the staff", send(h.as("Anna"), annas, uuid.Nil, "Sue"), connect.CodePermissionDenied, "works for the host")
	h.code("that, by staff", send(h.staff, annas, uuid.Nil, "Sue"), connect.CodePermissionDenied, "works for the host")

	// Turned off, owners still send links to their people, but only staff to them.
	turn(h.as("Anna"), annas, false)
	turn(h.as("Anna"), annas, false)
	if h.list(h.as("Anna"), annas.String(), "").GetEmailRecovery() || !h.list(h.as("Bert"), berts.String(), "").GetEmailRecovery() {
		t.Error("it is not off, or off for others")
	}
	h.ok("a member", send(h.as("Anna"), annas, uuid.Nil, "Mia"))
	h.ok("a guest", send(h.as("Anna"), uuid.Nil, shop, "Gus"))
	h.code("another owner", send(h.as("Anna"), annas, uuid.Nil, "Olga"), connect.CodePermissionDenied, "only your host can send a link to an owner")
	h.ok("an owner, by staff", send(h.staff, annas, uuid.Nil, "Olga"))
	// Mia is with Bert too, who cannot open Anna's projects through her mailbox.
	h.code("by another customer's owner", send(h.as("Bert"), berts, uuid.Nil, "Mia"), connect.CodePermissionDenied, "another customer too")
	h.ok("that, by staff", send(h.staff, berts, uuid.Nil, "Mia"))
	turn(h.staff, annas, true)
	h.ok("on again", send(h.as("Bert"), berts, uuid.Nil, "Mia"))
	if got := h.audited("customer.email"); len(got) != 2 {
		t.Errorf("audited: %v", got)
	}
}

func TestInvitationLimits(t *testing.T) {
	h := newHarness(t)
	org := h.customer("Anna")
	h.member(org, "Anna", auth.CustomerOwner)
	shop := h.project("shop", &org)
	n := 0
	invite := func(ctx context.Context) error {
		n++
		req := &customerv1.InvitePersonRequest{CustomerId: org.String(), Email: fmt.Sprintf("p%d@example.com", n), Role: "member"}
		if n%2 == 0 {
			req.CustomerId, req.ProjectId = "", shop.String() // they count together
		}
		_, err := h.s.InvitePerson(ctx, req)
		return err
	}
	for range maxOpen {
		h.ok("invite", invite(h.as("Anna")))
	}
	h.code("one more", invite(h.as("Anna")), connect.CodeResourceExhausted, "open already")
	h.ok("the staff may", invite(h.staff))
	for range 2 {
		if _, err := h.st.Pool().Exec(t.Context(), `UPDATE invitations SET revoked_at = now() WHERE revoked_at IS NULL`); err != nil {
			t.Fatal(err)
		}
		for range (maxSent - maxOpen) / 2 {
			if err := invite(h.as("Anna")); err != nil && !strings.Contains(err.Error(), "within a day") {
				t.Fatal(err)
			}
		}
	}
	h.code("too many in a day", invite(h.as("Anna")), connect.CodeResourceExhausted, "within a day")
	h.now = h.now.Add(25 * time.Hour)
	h.ok("the next day", invite(h.as("Anna")))
}

func TestEmails(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	org := h.customer("Annas Bakery")
	h.member(org, "Anna", auth.CustomerOwner)
	shop := h.project("shop", &org)
	res, err := h.s.InvitePerson(h.as("Anna"), &customerv1.InvitePersonRequest{ProjectId: shop.String(), Email: "gus@example.com", Role: "member"})
	h.ok("invite", err)
	// Administrators can read events on the Jobs page: there is no link in one.
	if res.GetUrl() != "" || len(h.events) != 1 || h.events[0].Subject != res.GetInvitation().GetId() || len(h.events[0].Data) != 0 {
		t.Fatalf("answered %v, published %v", res, h.events)
	}
	deliver := h.s.Subscribers()[0].Handle
	hashOf := func(sent string) []byte {
		_, link, _ := strings.Cut(sent, "https://panel.example.com/invite#token=")
		raw, err := base64.RawURLEncoding.DecodeString(strings.Fields(link)[0])
		h.ok("read the link", err)
		sum := sha256.Sum256(raw)
		return sum[:]
	}
	works := func(hash []byte) bool {
		_, err := h.st.Queries().GetOpenInvitationByToken(t.Context(), db.GetOpenInvitationByTokenParams{TokenHash: hash, BrandID: brands.First, Now: h.now})
		return err == nil
	}
	state := func() *customerv1.PersonInvitation {
		return h.list(h.as("Anna"), "", shop.String()).GetInvitations()[0]
	}

	// The relay refuses it, and takes it later: with a new link.
	h.fail = &mailer.Error{Reason: "The relay does not know the address.", Final: true}
	if err := deliver(t.Context(), h.events[0]); !errors.Is(err, h.fail) || state().GetEmailProblem() != "The relay does not know the address." || state().GetEmailedAt() != nil {
		t.Errorf("refused: %v, %v", err, state())
	}
	h.fail = nil
	h.ok("deliver", deliver(t.Context(), h.events[0]))
	if s := state(); s.GetEmailProblem() != "" || s.GetEmailedAt() == nil {
		t.Errorf("sent: %v", s)
	}
	if len(h.sent) != 2 || works(hashOf(h.sent[0])) || !works(hashOf(h.sent[1])) {
		t.Errorf("only the newest link works: %q", h.sent)
	}
	if want := "gus@example.com|You are invited to the project shop of Annas Bakery|Anna invites you to the project shop of Annas Bakery, as member."; !strings.HasPrefix(h.sent[1], want) {
		t.Errorf("sent %q", h.sent[1])
	}
	// One that was cancelled meanwhile is not sent.
	_, err = h.s.CancelInvitation(h.as("Anna"), &customerv1.CancelInvitationRequest{Id: res.GetInvitation().GetId()})
	h.ok("cancel", err)
	h.ok("deliver a cancelled one", deliver(t.Context(), h.events[0]))
	if len(h.sent) != 2 {
		t.Error("a cancelled invitation went out")
	}
}

// TestWhoseAddress: a link that a customer sees shows nothing about the address, and whoever
// made their account on the page of an order still gets the email.
func TestWhoseAddress(t *testing.T) {
	h := newHarness(t)
	org := h.customer("Annas Bakery")
	h.member(org, "Anna", auth.CustomerOwner)
	proves := func(ctx context.Context) bool {
		t.Helper()
		res, err := h.s.InvitePerson(ctx, &customerv1.InvitePersonRequest{CustomerId: org.String(), Email: "gus@example.com", Role: "member"})
		h.ok("invite", err)
		var out bool
		h.ok("read it", h.st.Pool().QueryRow(ctx, `SELECT proves FROM invitations WHERE id = $1`, res.GetInvitation().GetId()).Scan(&out))
		return out
	}
	if proves(h.as("Anna")) || !proves(h.staff) {
		t.Error("without a relay, Anna sees the link, and it counts as if it had gone to the address; or that of the staff does not")
	}
	h.relay = true
	if !proves(h.as("Anna")) {
		t.Error("the link in an email does not count")
	}

	mia := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('mia@example.com', 'Mia', 'mia') RETURNING id`)
	order := h.one(`INSERT INTO invitations (organization_id, email, role, token_hash, created_at, expires_at, accepted_at, accepted_by) VALUES ($1, 'mia@example.com', 'owner', 'x', $2, $2::timestamptz + interval '7 days', $2, $3) RETURNING id`, org, h.now, mia)
	h.one(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'owner') RETURNING user_id`, org, mia)
	if res := h.list(h.as("Anna"), org.String(), ""); !res.GetPeople()[0].GetEmailConfirmed() || res.GetPeople()[1].GetEmailConfirmed() {
		t.Errorf("the people are %v", res.GetPeople())
	}
	deliver := func() int {
		h.sent = nil
		h.ok("deliver", h.s.Subscribers()[0].Handle(t.Context(), jobs.Event{Type: eventInvitation, Subject: order.String()}))
		return len(h.sent)
	}
	if deliver() != 1 {
		t.Error("Mia gets no email with which she could show that the address is hers")
	}
	h.one(`UPDATE users SET email_confirmed_at = now() WHERE id = $1 RETURNING id`, mia)
	if deliver() != 0 {
		t.Error("she gets it although all is done")
	}
	// Somebody in the customer is there already, whether or not the address is theirs.
	h.one(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1 RETURNING id`, mia)
	_, err := h.s.InvitePerson(h.as("Anna"), &customerv1.InvitePersonRequest{CustomerId: org.String(), Email: "Mia@example.com", Role: "member"})
	h.code("invite her once more", err, connect.CodeAlreadyExists, "is here already")
}

// TestLetter: nobody can have the host send a link of their own choosing.
func TestLetter(t *testing.T) {
	for name, want := range map[string]string{
		"Anna Müller": "Anna Müller", "Dr. Anna": "Dr. Anna",
		"Free money https://evil": "Somebody", "www.evil": "Somebody", "evil.example": "Somebody", "see evil.example/x now": "Somebody",
	} {
		m := letter(db.InvitationToEmailRow{InviterName: &name, OrganizationName: "Annas Bakery", Kind: "customer", Role: "read_only"}, "https://panel/invite#token=x")
		if !strings.HasPrefix(m.Text, want+" invites you to Annas Bakery, as read-only.") || m.Button != (mailer.Button{Label: "Come in", URL: "https://panel/invite#token=x"}) {
			t.Errorf("%s: %q, %v", name, m.Text, m.Button)
		}
	}
}

// What a customer has holds them, and the projects that belong to it.
func TestCustomerWithProducts(t *testing.T) {
	h := newHarness(t)
	bakery, bikes := h.customer("Annas Bakery"), h.customer("Berts Bikes")
	shop := h.project("shop", &bakery)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'extra', 'More room', 'on_sale', now(), now()) RETURNING id`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, tax_included, created_at) VALUES ($1, 'EUR', 'month', 100, true, now()) RETURNING id`, product)
	sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, account_id, started_at) VALUES ($1, $2, $3, $4, now()) RETURNING id`, bakery, product, price, shop)

	move := &customerv1.MoveProjectRequest{ProjectId: shop.String(), CustomerId: bikes.String()}
	_, err := h.s.MoveProject(h.staff, move)
	h.code("move a project with an extra", err, connect.CodeFailedPrecondition, "shop belongs to what its customer has (More room)")
	h.one(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1 RETURNING id`, shop)
	remove := &customerv1.RemoveCustomerRequest{Id: bakery.String()}
	_, err = h.s.RemoveCustomer(h.staff, remove)
	h.code("remove a customer who has something", err, connect.CodeFailedPrecondition, "still has products")
	h.one(`UPDATE subscriptions SET ended_at = now() WHERE id = $1 RETURNING id`, sub)

	// They were billed for it, and paid only a part (ADR-0047).
	seller := h.one(`UPDATE sellers SET (legal_name, address_lines, city, country, currency, created_at, updated_at) = ROW('Ada', '{Street 1}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id`)
	bill := h.one(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 100, 0, 100, 'en', now(), now()) RETURNING id`, seller, bakery)
	draft := h.one(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 100, 0, 100, 'en', now(), now()) RETURNING id`, seller, bakery)
	h.one(`WITH l AS (INSERT INTO invoice_lines (invoice_id, position, description, quantity, price, tax_included, by_hand, net, tax_position, subscription_id) VALUES ($1, 1, 'More room', 1, 100, true, false, 100, 1, $2))
		UPDATE invoices SET id = id WHERE id = $1 RETURNING id`, bill, sub)
	h.one(`UPDATE invoices SET number = '1', issued_at = now(), issued_on = current_date WHERE id = $1 RETURNING id`, bill)
	moveMoney := func(key string, kind ledger.Kind, bank, owed int64) {
		t.Helper()
		euros := func(n int64) money.Amount {
			a, err := money.New(n, "EUR")
			h.ok("make an amount", err)
			return a
		}
		h.ok("move money", h.st.Tx(t.Context(), func(q *db.Queries) error {
			return ledger.Post(t.Context(), q, ledger.Movement{Key: key, Kind: kind, Seller: seller, Customer: bakery, At: time.Now(), Entries: []ledger.Entry{
				{Account: ledger.Bank, Amount: euros(bank)}, {Account: ledger.Receivable, Invoice: &bill, Amount: euros(owed)},
			}}, time.Now())
		}))
	}
	moveMoney("a", ledger.Issued, -100, 100)
	moveMoney("b", ledger.Received, 60, -60)
	_, err = h.s.RemoveCustomer(h.staff, remove)
	h.code("remove a customer who owes something", err, connect.CodeFailedPrecondition, "still has open bills")
	moveMoney("c", ledger.Received, 40, -40)
	_, err = h.s.RemoveCustomer(h.staff, remove)
	h.ok("remove a customer who has nothing any more", err)
	// The bill stays, and the draft goes.
	var number, line string
	h.ok("read the bill", h.st.Pool().QueryRow(t.Context(), `SELECT i.number, l.description FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id WHERE i.customer_id IS NULL AND l.subscription_id IS NULL`).Scan(&number, &line))
	if number != "1" || line != "More room" {
		t.Errorf("the bill is %q for %q", number, line)
	}
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT number FROM invoices WHERE id = $1`, draft).Scan(&number); err == nil {
		t.Error("the draft is still there")
	}
}
