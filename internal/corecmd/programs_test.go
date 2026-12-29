// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/identity"
)

const (
	noPrograms = "programs cannot call this"
	hostsOnly  = "only programs of the host can call this"
	oneProject = "this program is for one project, and this is about more than that"
	notTicked  = "this program may not do that"
)

// program has somebody make a program that may do so much in each area, and returns nothing but its name.
func (h *hotel) program(by, name string, level auth.Level, in map[string]string) {
	h.t.Helper()
	req := map[string]any{"name": name, "keyLife": map[string]any{"days": 30}}
	for k, v := range in {
		req[k] = v
	}
	var may []map[string]any
	where := auth.WhereOf(in["customerId"] != "", in["projectId"] != "")
	if in["resellerId"] != "" {
		where = auth.ForReseller
	}
	for _, a := range auth.ProgramAreas(where) {
		if l := min(level, a.Most); l > 0 {
			may = append(may, map[string]any{"area": a.ID, "level": int(l)})
		}
	}
	req["may"] = may
	b, err := json.Marshal(req)
	if err != nil {
		h.t.Fatal(err)
	}
	var out struct{ Key string }
	for _, m := range contract() {
		if m.name() != "CreateProgram" {
			continue
		}
		a := h.call(by, m, b)
		if err := json.Unmarshal([]byte(a.body), &out); err != nil || out.Key == "" {
			h.t.Fatalf("%s makes %s: %+v", by, name, a)
		}
	}
	h.keys[name] = out.Key
}

// TestPrograms calls every method of the contract with keys: a program gets nowhere where the contract
// does not say so, does nothing that was not ticked, and nothing with what is somebody else's (ADR-0057).
func TestPrograms(t *testing.T) {
	h, annas, berts, berts2 := newHotel(t)
	h.program("olive", "host-nothing", 0, nil)
	h.program("olive", "host-sees", auth.See, nil)
	h.program("olive", "host-changes", auth.Change, nil)
	h.program("olive", "host-all", auth.All, nil)
	h.program("anna", "annas", auth.All, map[string]string{"customerId": annas[optionsv1.Names_NAMES_CUSTOMER]})
	h.program("bert", "berts-second", auth.All, map[string]string{"customerId": berts[optionsv1.Names_NAMES_CUSTOMER], "projectId": berts2[optionsv1.Names_NAMES_PROJECT]})
	h.program("olive", "berts-by-olive", auth.All, map[string]string{"customerId": berts[optionsv1.Names_NAMES_CUSTOMER]})

	closed, open := 0, 0
	for _, m := range contract() {
		if m.desc.ParentFile().Package() == "innkeeper.agent.v1" {
			continue // for servers, at a door of their own
		}
		if auth.ProgramOf(m.desc) == nil {
			closed++
			for who := range h.keys {
				if a := h.call(who, m, []byte("{}")); a.code != "permission_denied" || a.message != noPrograms {
					t.Errorf("%s, which is not for programs, as %s = %+v", m.name(), who, a)
				}
			}
			continue
		}
		open++
		reads := m.desc.Options().(*descriptorpb.MethodOptions).GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS || strings.HasSuffix(m.rule.Permission, ".read") //nolint:forcetypeassert // it has options
		body := request(t, m, berts)
		ticked := map[string]bool{"host-nothing": false, "host-sees": reads, "host-changes": !m.rule.StepUp, "host-all": true}
		for who, may := range ticked {
			switch a := h.call(who, m, body); {
			case !may && (a.code != "permission_denied" || !strings.HasPrefix(a.message, notTicked)):
				t.Errorf("%s as %s = %+v", m.name(), who, a)
			case may && (a.refused() || strings.HasPrefix(a.message, notTicked) || a.message == noPrograms || a.code == "unauthenticated"):
				t.Errorf("%s as %s = %+v", m.name(), who, a)
			}
		}
		// What is somebody else's does not exist for a customer's program, and what is for staff is not for it.
		theirs := func(who string, th things, ok bool) {
			t.Helper()
			for _, way := range m.ways(th) {
				a := h.call(who, m, request(t, m, way))
				switch {
				case m.beyondPrograms():
					if a.code != "permission_denied" || a.message != hostsOnly {
						t.Errorf("%s, for staff, as %s = %+v", m.name(), who, a)
					}
				case !m.about():
					// About all that is theirs: TestProgramsList looks at that.
				case who == "berts-second" && !m.inProject():
					if a.code != "permission_denied" || a.message != oneProject {
						t.Errorf("%s, for a customer, as %s = %+v", m.name(), who, a)
					}
				case ok && (a.refused() || strings.HasPrefix(a.message, notTicked)):
					t.Errorf("%s with its own, as %s = %+v", m.name(), who, a)
				case !ok && !a.refused():
					t.Errorf("%s with somebody else's, as %s = %+v", m.name(), who, a)
				case !ok && a.message != notYours:
					t.Errorf("%s with somebody else's, as %s, says that it is there: %+v", m.name(), who, a)
				}
			}
		}
		theirs("annas", berts, false)
		theirs("annas", annas, true)
		theirs("berts-second", berts, false)
		theirs("berts-second", annas, false)
		theirs("berts-by-olive", berts, true)
		theirs("berts-by-olive", annas, false)
	}
	if open < 130 || closed < 380 {
		t.Errorf("%d methods for programs, and %d others", open, closed)
	}
	t.Logf("%d methods are for programs, and %d are not", open, closed)
}

// inProject reports whether a method can be about one project.
func (m method) inProject() bool {
	return m.rule.Own || slices.ContainsFunc(m.names, func(n optionsv1.Names) bool {
		return slices.Contains(scoped, n) && n != optionsv1.Names_NAMES_CUSTOMER && n != optionsv1.Names_NAMES_PROGRAM && n != optionsv1.Names_NAMES_INVITATION
	})
}

// beyondPrograms reports whether no program of a customer's can do it.
func (m method) beyondPrograms() bool {
	p := &auth.Principal{Program: &auth.Program{}}
	return !p.CanThere(m.rule.Permission)
}

// TestProgramsList looks at the lists that name nobody: each program gets its own projects.
func TestProgramsList(t *testing.T) {
	h, annas, berts, berts2 := newHotel(t)
	project := func(th things) string { return th[optionsv1.Names_NAMES_PROJECT] }
	bert := berts[optionsv1.Names_NAMES_CUSTOMER]
	h.program("olive", "host", auth.See, nil)
	h.program("anna", "annas", auth.See, map[string]string{"customerId": annas[optionsv1.Names_NAMES_CUSTOMER]})
	h.program("bert", "berts", auth.See, map[string]string{"customerId": bert})
	h.program("bert", "second", auth.See, map[string]string{"customerId": bert, "projectId": project(berts2)})
	list := func(who string) string {
		t.Helper()
		for _, m := range contract() {
			if m.name() == "ListAccounts" {
				a := h.call(who, m, []byte("{}"))
				var got struct{ Accounts []struct{ ID string } }
				if err := json.Unmarshal([]byte(a.body), &got); err != nil || a.code != "" {
					t.Fatalf("%s: %+v", who, a)
				}
				if who != "host" && strings.Contains(a.body, serverName) {
					t.Errorf("%s reads the server's name", who)
				}
				var ids []string
				for _, x := range got.Accounts {
					ids = append(ids, x.ID)
				}
				return strings.Join(ids, " ")
			}
		}
		return ""
	}
	for who, want := range map[string]string{
		"host": fmt.Sprint(project(annas), " ", project(berts), " ", project(berts2)), "annas": project(annas),
		"berts": fmt.Sprint(project(berts), " ", project(berts2)), "second": project(berts2),
	} {
		if got := list(who); got != want {
			t.Errorf("%s lists %s, want %s", who, got, want)
		}
	}
	// The project goes to somebody else: the key does not go along.
	h.one(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2 RETURNING id`, annas[optionsv1.Names_NAMES_CUSTOMER], project(berts2))
	if got := list("second"); got != "" {
		t.Errorf("a program sees a project that is somebody else's by now: %s", got)
	}
	for _, m := range contract() {
		if m.name() == "ListSites" {
			if a := h.call("second", m, request(t, m, berts2)); a.message != notYours {
				t.Errorf("its sites: %+v", a)
			}
		}
	}
}

// TestKeyAtTheDoor looks at how a key gets in, beside whoever is signed in in the same browser.
func TestKeyAtTheDoor(t *testing.T) {
	h, _, berts, _ := newHotel(t)
	h.program("olive", "nothing", 0, nil)
	h.program("olive", "sees", auth.See, nil)
	key := h.keys["sees"]
	get := func(method string, body string, cookie string, authorization ...string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.ts.URL+core.RPCPrefix+"/innkeeper."+method, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for _, a := range authorization {
			req.Header.Add("Authorization", a)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: identity.CookieNameSecure, Value: h.sessions[cookie]})
		}
		res, err := h.ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	const customers, public, me = "customer.v1.CustomerService/ListCustomers", "shop.v1.ShopService/ReadShopfront", "identity.v1.AuthService/GetCurrentUser"
	for name, c := range map[string]struct {
		method, cookie string
		authorization  []string
		status         int
		says           string
	}{
		"a key":                          {customers, "", []string{"Bearer " + key}, 200, "Berts Bikes"},
		"a key, written another way":     {customers, "", []string{"bearer  " + key}, 200, "Berts Bikes"},
		"somebody signed in":             {customers, "olive", nil, 200, "Berts Bikes"},
		"a poor key beside an owner":     {customers, "olive", []string{"Bearer " + h.keys["nothing"]}, 403, notTicked},
		"no key beside an owner":         {customers, "olive", []string{"Bearer ikp_x"}, 401, "this key is not good"},
		"an empty one beside an owner":   {customers, "olive", []string{"Bearer "}, 401, "this key is not good"},
		"a session as a key":             {customers, "", []string{"Bearer " + h.sessions["olive"]}, 401, "this key is not good"},
		"two keys":                       {customers, "", []string{"Bearer " + key, "Bearer " + key}, 401, "this key is not good"},
		"a proxy's password":             {customers, "olive", []string{"Basic b2xpdmU6eA=="}, 200, "Berts Bikes"},
		"a key as a password":            {customers, "", []string{"Basic " + key}, 401, "sign in"},
		"no key where nobody needs one":  {public, "", []string{"Bearer ikp_x"}, 401, "this key is not good"},
		"a key where nobody needs one":   {public, "", []string{"Bearer " + key}, 403, noPrograms},
		"who a key is, beside who looks": {me, "olive", []string{"Bearer " + key}, 403, noPrograms},
	} {
		if status, body := get(c.method, "{}", c.cookie, c.authorization...); status != c.status || !strings.Contains(body, c.says) {
			t.Errorf("%s: %d %.200s", name, status, body)
		}
	}
	// Beside the API there is nothing for it, but what anybody can read.
	for route := range h.routes {
		_, path, _ := strings.Cut(route, " ")
		for _, a := range []string{"Bearer " + key, "Bearer ikp_x"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.ts.URL+strings.NewReplacer("{ticket}", "x", "{id}", "x").Replace(path), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", a)
			res, err := h.ts.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode >= 500 || res.StatusCode == http.StatusOK && !strings.HasPrefix(path, "/store/") && !strings.HasPrefix(path, "/brand/") {
				t.Errorf("%s with a key: %d", path, res.StatusCode)
			}
		}
	}

	// From where, and when.
	var from string
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT host(k.used_from) FROM program_keys k JOIN users u ON u.id = k.program_id WHERE u.name = 'sees' AND k.used_at IS NOT NULL").Scan(&from); err != nil || from != "127.0.0.1" {
		t.Errorf("it was used from %q, %v", from, err)
	}
	for only, status := range map[string]int{"{192.0.2.0/24}": 403, "{192.0.2.0/24,127.0.0.0/8}": 200} {
		h.one(`UPDATE programs SET only_from = $1::text[] WHERE id = (SELECT id FROM users WHERE name = 'sees') RETURNING id`, only)
		if got, body := get(customers, "{}", "olive", "Bearer "+key); got != status || status == 403 && !strings.Contains(body, "from your address") {
			t.Errorf("only from %s: %d %s", only, got, body)
		}
	}

	// What it does has its name in the log.
	h.program("olive", "Deployer", auth.All, nil)
	if status, body := get("customer.v1.CustomerService/RenameCustomer", `{"id": "`+berts[optionsv1.Names_NAMES_CUSTOMER]+`", "name": "Berts Better Bikes"}`, "", "Bearer "+h.keys["Deployer"]); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if _, body := get("audit.v1.AuditService/ListEvents", "{}", "olive"); !strings.Contains(body, `"actorName":"Deployer"`) || !strings.Contains(body, `"actorIsProgram":true`) || strings.Contains(body, "program.invalid") {
		t.Errorf("the log: %.600s", body)
	}
	// Nobody writes to it, and it is among no people.
	if _, body := get("team.v1.TeamService/ListMembers", "{}", "olive"); strings.Contains(body, "Deployer") || !strings.Contains(body, "olive") {
		t.Errorf("the staff: %.600s", body)
	}
}
