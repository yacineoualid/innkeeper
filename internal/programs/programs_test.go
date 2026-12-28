// SPDX-License-Identifier: AGPL-3.0-only

package programs

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	// The contracts that say what there is for programs.
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
)

func TestKeys(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		key, hash := newKey()
		got, ok := hashOf(key)
		if len(key) != 53 || !strings.HasPrefix(key, "ikp_") || seen[key] || !ok || string(got) != string(hash) || strings.ContainsFunc(key[4:], func(r rune) bool { return !strings.ContainsRune(digits, r) }) {
			t.Fatalf("a key: %q", key)
		}
		seen[key] = true
		other := "A"
		if key[20] == 'A' {
			other = "B"
		}
		for _, bad := range []string{key[:20] + other + key[21:], key[:52], key + "0", "ikq_" + key[4:], strings.ToLower(key), ""} {
			if _, ok := hashOf(bad); ok && bad != key {
				t.Errorf("%q is taken for a key", bad)
			}
		}
	}
	// The sum is one that others can reckon: the CRC-32 of all before it, in base 62.
	if got := sumOf("ikp_0000000000000000000000000000000000000000000"); got != "2pMnVH" {
		t.Errorf("the check sum: %s", got)
	}
}

type harness struct {
	*testing.T
	st   *store.Store
	svc  *Service
	now  time.Time
	told []string

	olive, sam, anna, bert uuid.UUID
	bakery, bikes          uuid.UUID
	shop, blog, own        uuid.UUID
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(&id); err != nil {
		h.Fatalf("%s: %v", sql, err)
	}
	return id
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
	h.svc = New(h.st, Config{
		Now: func() time.Time { return h.now }, PublicURL: "https://panel.example.com",
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
			who := "host"
			if customer != nil {
				who = map[uuid.UUID]string{h.bakery: "bakery", h.bikes: "bikes"}[*customer]
			}
			h.told = append(h.told, who+"|"+subject+"|"+text)
			return true, nil
		},
	}, slog.New(slog.DiscardHandler))
	person := func(name string, of uuid.UUID, role string) uuid.UUID {
		id := h.one("INSERT INTO users (email, name, webauthn_handle) VALUES ($1, $2, $3) RETURNING id", name+"@example.com", name, []byte(name))
		h.one("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3) RETURNING user_id", id, of, role)
		return id
	}
	host := h.one("INSERT INTO organizations (name, kind) VALUES ('Host', 'host') RETURNING id")
	h.bakery = h.one("INSERT INTO organizations (name, kind) VALUES ('Bakery', 'customer') RETURNING id")
	h.bikes = h.one("INSERT INTO organizations (name, kind) VALUES ('Bikes', 'customer') RETURNING id")
	h.olive, h.sam = person("Olive", host, auth.RoleOwner), person("Sam", host, auth.RoleSysadmin)
	h.anna, h.bert = person("Anna", h.bakery, auth.CustomerOwner), person("Bert", h.bikes, auth.CustomerOwner)
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'web1', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := func(name string, customer *uuid.UUID) uuid.UUID {
		return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ($1, $2, 100, 1073741824, 100, now(), now(), $3) RETURNING id`, name, node, customer)
	}
	h.shop, h.blog, h.own = project("shop", &h.bakery), project("blog", &h.bikes), project("own", nil)
	return h
}

// as is somebody of the staff, or with no role somebody of a customer, whom the interceptor let through.
func (h *harness) as(user uuid.UUID, role string) context.Context {
	return auth.WithPrincipal(h.Context(), &auth.Principal{UserID: user, Name: "Somebody", Role: role})
}

func (h *harness) make(ctx context.Context, req *programv1.CreateProgramRequest) (*programv1.ProgramOfOthers, string) {
	h.Helper()
	if req.KeyLife == nil {
		req.KeyLife = &programv1.KeyLife{Days: 365}
	}
	out, err := h.svc.CreateProgram(ctx, req)
	if err != nil {
		h.Fatal(err)
	}
	return out.GetProgram(), out.GetKey()
}

// who is the program that a key is of, or nil if it is not good.
func (h *harness) who(key string) *auth.Principal {
	h.Helper()
	var header connect.Header
	header.Set("Authorization", "Bearer "+key)
	p, err := h.svc.Beside(nobody{}).Authenticate(h.Context(), &header)
	if err != nil && !errors.Is(err, auth.ErrBadKey) || (err == nil) != (p != nil) {
		h.Fatalf("%v, %v", p, err)
	}
	return p
}

type nobody struct{}

func (nobody) Authenticate(context.Context, *connect.Header) (*auth.Principal, error) {
	return nil, nil
}

func isCode(err error, code connect.Code) bool {
	var ce *connect.Error
	return errors.As(err, &ce) && ce.Code() == code
}

func may(area string, l programv1.Level) *programv1.May { return &programv1.May{Area: area, Level: l} }

const (
	see    = programv1.Level_LEVEL_SEE
	change = programv1.Level_LEVEL_CHANGE
	all    = programv1.Level_LEVEL_ALL
)

func TestCreate(t *testing.T) {
	h := newHarness(t)
	olive := h.as(h.olive, auth.RoleOwner)
	p, key := h.make(olive, &programv1.CreateProgramRequest{Name: "  The   books ", May: []*programv1.May{may("bills", see), may("customers", all)}, OnlyFrom: []string{"203.0.113.7", "2001:db8:1::7/48"}})
	if p.GetName() != "The books" || len(p.GetMay()) != 2 || !slices.Equal(p.GetOnlyFrom(), []string{"203.0.113.7", "2001:db8:1::/48"}) || len(p.GetKeys()) != 1 || !strings.HasSuffix(key, p.GetKeys()[0].GetEnding()) || p.GetMadeBy() != "Olive" || p.GetMakerLeft() {
		t.Errorf("the program: %v", p)
	}
	if ends := p.GetKeys()[0].GetEndsAt().AsTime(); !ends.Equal(h.now.AddDate(1, 0, 0)) {
		t.Errorf("the key ends at %s", ends)
	}
	who := h.who(key)
	if who == nil || who.Name != "The books" || who.Role != auth.RoleProgram || who.Program.May["customers"] != auth.All || who.Program.May["bills"] != auth.See || len(who.Program.From) != 2 || who.RecentlyVerified || who.SessionID != uuid.Nil {
		t.Errorf("who has the key: %+v", who)
	}
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], "host|A key for the program “The books”|Somebody has made a key") || !strings.Contains(h.told[0], "- Bills and payments: see\n") || !strings.Contains(h.told[0], "Only from 203.0.113.7, ") || !strings.Contains(h.told[0], "https://panel.example.com/console/programs") || strings.Contains(h.told[0], key) {
		t.Errorf("the owners hear %q", h.told)
	}
	// The key is nowhere.
	var kept int
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT (SELECT count(*) FROM audit_events WHERE details::text LIKE $1) + (SELECT count(*) FROM program_keys WHERE program_keys::text LIKE $1)", "%"+key[4:40]+"%").Scan(&kept); err != nil || kept != 0 {
		t.Errorf("the key is kept in %d places, %v", kept, err)
	}

	// A customer's program, and one for a single project.
	anna := h.as(h.anna, "")
	p, key = h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Deploy", ProjectId: h.shop.String(), May: []*programv1.May{may("apps", change)}})
	if who := h.who(key); who == nil || who.Role != "" || who.Program.Customer != h.bakery || who.Program.Project != h.shop || p.GetProjectName() != "shop" {
		t.Errorf("a customer's: %+v, %v", who, p)
	}
	if last := h.told[len(h.told)-1]; !strings.HasPrefix(last, "bakery|") || !strings.Contains(last, "Only in the project shop.") || !strings.Contains(last, "/panel/programs") {
		t.Errorf("its owners hear %q", last)
	}
	// Of the host's own, for one project: it is no staff.
	if _, key = h.make(olive, &programv1.CreateProgramRequest{Name: "Deploy", ProjectId: h.own.String(), May: []*programv1.May{may("apps", change)}}); h.who(key) == nil || h.who(key).Role != "" || h.who(key).Program.OfHost() {
		t.Errorf("one for a project of the host's own: %+v", h.who(key))
	}

	life := &programv1.KeyLife{Days: 30}
	for name, c := range map[string]struct {
		ctx  context.Context
		req  *programv1.CreateProgramRequest
		code connect.Code
	}{
		"without a name":             {olive, &programv1.CreateProgramRequest{Name: " ", KeyLife: life}, connect.CodeInvalidArgument},
		"with a line in its name":    {olive, &programv1.CreateProgramRequest{Name: "a\u202eb", KeyLife: life}, connect.CodeInvalidArgument},
		"with a name that is taken":  {olive, &programv1.CreateProgramRequest{Name: "the BOOKS", KeyLife: life}, connect.CodeAlreadyExists},
		"without an end":             {olive, &programv1.CreateProgramRequest{Name: "x"}, connect.CodeInvalidArgument},
		"with an end and none":       {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: &programv1.KeyLife{Days: 1, NoEnd: true}}, connect.CodeInvalidArgument},
		"for ever and a day":         {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: &programv1.KeyLife{Days: 3651}}, connect.CodeInvalidArgument},
		"for an area that is none":   {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, May: []*programv1.May{may("staff", see)}}, connect.CodeInvalidArgument},
		"for more than there is":     {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, May: []*programv1.May{may("backups", all)}}, connect.CodeInvalidArgument},
		"for one area twice":         {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, May: []*programv1.May{may("dns", see), may("dns", all)}}, connect.CodeInvalidArgument},
		"for nothing in an area":     {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, May: []*programv1.May{may("dns", 0)}}, connect.CodeInvalidArgument},
		"from nowhere":               {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, OnlyFrom: []string{"example.com"}}, connect.CodeInvalidArgument},
		"of the host's, by Sam":      {h.as(h.sam, auth.RoleSysadmin), &programv1.CreateProgramRequest{Name: "x", KeyLife: life}, connect.CodePermissionDenied},
		"of nobody's":                {olive, &programv1.CreateProgramRequest{CustomerId: uuid.NewString(), Name: "x", KeyLife: life}, connect.CodeNotFound},
		"for customers, by hers":     {anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "x", KeyLife: life, May: []*programv1.May{may("customers", see)}}, connect.CodeInvalidArgument},
		"for somebody's project":     {anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "x", KeyLife: life, ProjectId: h.blog.String()}, connect.CodeInvalidArgument},
		"for the host's project":     {anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "x", KeyLife: life, ProjectId: h.own.String()}, connect.CodeInvalidArgument},
		"for a project, of the host": {olive, &programv1.CreateProgramRequest{Name: "x", KeyLife: life, ProjectId: h.own.String(), May: []*programv1.May{may("customers", see)}}, connect.CodeInvalidArgument},
		"for one project, and bills": {anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "x", KeyLife: life, ProjectId: h.shop.String(), May: []*programv1.May{may("bills", see)}}, connect.CodeInvalidArgument},
	} {
		if _, err := h.svc.CreateProgram(c.ctx, c.req); !isCode(err, c.code) {
			t.Errorf("one %s: %v", name, err)
		}
	}
	// Whoever looks after customers can make one for them.
	h.make(h.as(h.sam, auth.RoleSysadmin), &programv1.CreateProgramRequest{CustomerId: h.bikes.String(), Name: "From Sam"})
	for i := range mostOfCustomer - 1 {
		h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "P" + string(rune('a'+i))})
	}
	if _, err := h.svc.CreateProgram(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "One too many", KeyLife: life}); !isCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("one too many: %v", err)
	}
}

func TestList(t *testing.T) {
	h := newHarness(t)
	olive, anna := h.as(h.olive, auth.RoleOwner), h.as(h.anna, "")
	h.make(olive, &programv1.CreateProgramRequest{Name: "Books"})
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Deploy", ProjectId: h.shop.String()})
	ls := func(ctx context.Context, customer string) (out []string, l *programv1.ListProgramsResponse) {
		t.Helper()
		l, err := h.svc.ListPrograms(ctx, &programv1.ListProgramsRequest{CustomerId: customer})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range l.GetPrograms() {
			out = append(out, p.GetName())
		}
		return out, l
	}
	names, l := ls(olive, "")
	if !slices.Equal(names, []string{"Books"}) || len(l.GetAreas()) != 14 || l.GetMost() != mostOfHost || l.GetUrl() != "https://panel.example.com/api/v1" || len(l.GetProjects()) != 1 || l.GetProjects()[0].GetName() != "own" {
		t.Errorf("the host's: %v, %v", names, l)
	}
	names, l = ls(anna, h.bakery.String())
	var areas []string
	for _, a := range l.GetAreas() {
		areas = append(areas, a.GetId())
		if a.GetMostInProject() == 0 != slices.Contains([]string{"products", "bills", "domains"}, a.GetId()) || a.GetMostInProject() > a.GetMost() {
			t.Errorf("%s has %v in a project", a.GetId(), a.GetMostInProject())
		}
		if (a.GetMost() == all) != (a.GetAll() != "") {
			t.Errorf("%s has %v, and all is %q", a.GetId(), a.GetMost(), a.GetAll())
		}
	}
	if want := []string{"projects", "sites", "dns", "mail", "apps", "databases", "backups", "products", "bills", "domains", "alerts"}; !slices.Equal(areas, want) || !slices.Equal(names, []string{"Deploy"}) || !l.GetCustomersCan() {
		t.Errorf("the bakery's: %v, %v", names, areas)
	}
	if _, err := h.svc.ListPrograms(h.as(h.sam, auth.RoleSysadmin), &programv1.ListProgramsRequest{}); !isCode(err, connect.CodePermissionDenied) {
		t.Errorf("Sam lists the host's: %v", err)
	}
	// The project goes to somebody else, and Anna away.
	h.one("UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2 RETURNING id", h.bikes, h.shop)
	h.one("DELETE FROM memberships WHERE user_id = $1 RETURNING user_id", h.anna)
	if _, l = ls(olive, h.bakery.String()); !l.GetPrograms()[0].GetProjectGone() || !l.GetPrograms()[0].GetMakerLeft() {
		t.Errorf("after both are gone: %v", l.GetPrograms())
	}
}

func TestKeysOfOne(t *testing.T) {
	h := newHarness(t)
	anna, sam := h.as(h.anna, ""), h.as(h.sam, auth.RoleSysadmin)
	p, first := h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Deploy", KeyLife: &programv1.KeyLife{Days: 10}})
	id := p.GetId()
	added, err := h.svc.AddKey(anna, &programv1.AddKeyRequest{Id: id, KeyLife: &programv1.KeyLife{NoEnd: true}})
	second := added.GetKey()
	if err != nil || h.who(first) == nil || h.who(second) == nil || h.who(first).UserID != h.who(second).UserID || len(added.GetProgram().GetKeys()) != 2 {
		t.Fatalf("a second key: %v, %v", added, err)
	}
	if _, err := h.svc.AddKey(anna, &programv1.AddKeyRequest{Id: id, KeyLife: &programv1.KeyLife{Days: 10}}); !isCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("a third: %v", err)
	}
	h.now = h.now.AddDate(0, 0, 10)
	if h.who(first) != nil || h.who(second) == nil {
		t.Error("the first goes on after its end, or the second does not")
	}
	// Once one has ended by itself, there is room.
	third, err := h.svc.AddKey(anna, &programv1.AddKeyRequest{Id: id, KeyLife: &programv1.KeyLife{Days: 10}})
	if err != nil || h.who(third.GetKey()) == nil {
		t.Fatalf("the next: %v", err)
	}
	other, _ := h.make(h.as(h.bert, ""), &programv1.CreateProgramRequest{CustomerId: h.bikes.String(), Name: "Deploy"})
	if _, err := h.svc.EndKey(anna, &programv1.EndKeyRequest{Id: id, KeyId: other.GetKeys()[0].GetId()}); !isCode(err, connect.CodeNotFound) {
		t.Errorf("a key of somebody else's: %v", err)
	}
	i := slices.IndexFunc(added.GetProgram().GetKeys(), func(k *programv1.ProgramKey) bool { return strings.HasSuffix(second, k.GetEnding()) })
	if _, err := h.svc.EndKey(anna, &programv1.EndKeyRequest{Id: id, KeyId: added.GetProgram().GetKeys()[i].GetId()}); err != nil || h.who(second) != nil || h.who(third.GetKey()) == nil {
		t.Errorf("the second ends: %v", err)
	}

	// Stopped by its owner, who lets it go on; and by the host, where they cannot.
	key := third.GetKey()
	stop := func(ctx context.Context) error {
		_, err := h.svc.StopProgram(ctx, &programv1.StopProgramRequest{Id: id})
		return err
	}
	goOn := func(ctx context.Context) error {
		_, err := h.svc.LetProgramGoOn(ctx, &programv1.LetProgramGoOnRequest{Id: id})
		return err
	}
	if err := stop(anna); err != nil || h.who(key) != nil {
		t.Errorf("stopped: %v", err)
	}
	if err := goOn(anna); err != nil || h.who(key) == nil {
		t.Errorf("goes on: %v", err)
	}
	if err := errors.Join(stop(anna), stop(sam)); err != nil {
		t.Error(err)
	}
	if err := goOn(anna); !isCode(err, connect.CodePermissionDenied) || h.who(key) != nil {
		t.Errorf("goes on although the host stopped it: %v", err)
	}
	if err := errors.Join(goOn(sam), stop(sam), stop(anna)); err != nil {
		t.Error(err)
	}
	if err := goOn(anna); !isCode(err, connect.CodePermissionDenied) {
		t.Errorf("stopping it once more made it theirs: %v", err)
	}
	if err := goOn(sam); err != nil || h.who(key) == nil {
		t.Errorf("the host lets it go on: %v", err)
	}

	// The host has none for customers.
	off := func(can bool) {
		t.Helper()
		if _, err := h.svc.SetCustomersPrograms(sam, &programv1.SetCustomersProgramsRequest{Can: can}); err != nil {
			t.Fatal(err)
		}
	}
	_, hosts := h.make(h.as(h.olive, auth.RoleOwner), &programv1.CreateProgramRequest{Name: "Books"})
	off(false)
	if _, err := h.svc.CreateProgram(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "y", KeyLife: &programv1.KeyLife{Days: 1}}); !isCode(err, connect.CodeFailedPrecondition) || h.who(key) != nil || h.who(hosts) == nil {
		t.Errorf("customers have programs all the same: %v", err)
	}
	off(true)
	if h.who(key) == nil {
		t.Error("it does not go on")
	}

	if _, err := h.svc.ChangeProgram(anna, &programv1.ChangeProgramRequest{Id: id, Name: "Deployer", May: []*programv1.May{may("dns", all)}, OnlyFrom: []string{"192.0.2.0/24"}}); err != nil || h.who(key).Name != "Deployer" || h.who(key).Program.May["dns"] != auth.All {
		t.Errorf("changed: %v", err)
	}
	if _, err := h.svc.ChangeProgram(sam, &programv1.ChangeProgramRequest{Id: h.who(hosts).UserID.String(), Name: "Mine"}); !isCode(err, connect.CodePermissionDenied) {
		t.Errorf("Sam changes the host's: %v", err)
	}
	if _, err := h.svc.RemoveProgram(anna, &programv1.RemoveProgramRequest{Id: id}); err != nil || h.who(key) != nil {
		t.Errorf("removed: %v", err)
	}
	if _, err := h.svc.AddKey(anna, &programv1.AddKeyRequest{Id: id, KeyLife: &programv1.KeyLife{Days: 1}}); !isCode(err, connect.CodeNotFound) {
		t.Errorf("a key for one that is gone: %v", err)
	}
	// Its name is free again, and the log still has it.
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Deployer"})
	var name string
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT u.name FROM audit_events e JOIN users u ON u.id::text = e.target_id WHERE e.action = 'programs.removed'").Scan(&name); err != nil || name != "Deployer" {
		t.Errorf("the log says %q, %v", name, err)
	}
}

func TestToldOfEnds(t *testing.T) {
	h := newHarness(t)
	anna := h.as(h.anna, "")
	begun := h.now
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Long", KeyLife: &programv1.KeyLife{Days: 30}})
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Short", KeyLife: &programv1.KeyLife{Days: 10}})
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Days", KeyLife: &programv1.KeyLife{Days: 2}})
	h.make(anna, &programv1.CreateProgramRequest{CustomerId: h.bakery.String(), Name: "Never", KeyLife: &programv1.KeyLife{NoEnd: true}})
	got := map[int][]string{}
	for day := range 32 {
		h.now, h.told = begun.AddDate(0, 0, day).Add(time.Hour), nil
		for range 2 {
			if err := h.svc.tellOfEnds(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		for _, x := range h.told {
			got[day] = append(got[day], strings.Split(x, "|")[1])
			if !strings.HasPrefix(x, "bakery|") || !strings.Contains(x, "two keys at a time") {
				t.Errorf("they read %q", x)
			}
		}
	}
	long, short := "A key of the program “Long” ends soon", "A key of the program “Short” ends soon"
	if len(got) != 3 || !slices.Equal(got[7], []string{short}) || !slices.Equal(got[16], []string{long}) || !slices.Equal(got[27], []string{long}) {
		t.Errorf("told by day: %v", got)
	}
}
