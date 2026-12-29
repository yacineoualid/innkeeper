// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/rest"
)

// The door for programs that sell what runs here (ADR-0065), over the paths that a module calls.

type service struct {
	Number, ClientNumber, ProjectID, ProjectName, Plan, Domain, Email, SuspendedWhy, URL string
	Suspended, Leaves                                                                    bool
}

func (s *service) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	text := func(k string) string { v, _ := m[k].(string); return v }
	*s = service{
		Number: text("number"), ClientNumber: text("clientNumber"), ProjectID: text("projectId"), ProjectName: text("projectName"), Plan: text("plan"),
		Domain: text("domain"), Email: text("email"), SuspendedWhy: text("suspendedWhy"), URL: text("url"),
	}
	s.Suspended, _ = m["suspended"].(bool)
	s.Leaves, _ = m["leaves"].(bool)
	return nil
}

// told is what the door answers.
type told struct {
	status         int
	Message        string
	Service        service
	Services       []service
	Made, Waits    bool
	DomainProblem  string
	StillSuspended string
	URL            string `json:"url"`
}

// ask calls a path with a program's key.
func (h *hotel) ask(program, verb, path, body string) told {
	h.t.Helper()
	req, err := http.NewRequestWithContext(h.t.Context(), verb, h.ts.URL+rest.Prefix+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+h.keys[program])
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := h.ts.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	out := told{status: res.StatusCode}
	if err := json.Unmarshal(b, &out); err != nil {
		h.t.Fatalf("%s %s: %d %s", verb, path, res.StatusCode, b)
	}
	return out
}

func order(plan, domain, client, name, email string) string {
	b, _ := json.Marshal(map[string]any{"plan": plan, "domain": domain, "client": map[string]string{"number": client, "name": name, "email": email}})
	return string(b)
}

// enter uses a link as the page does, and returns the session's token.
func (h *hotel) enter(url string) (session, project string, status int) {
	h.t.Helper()
	session, project, _, status = h.enterAs("", url, false)
	return session, project, status
}

// enterAs does so in a browser in which somebody is signed in.
func (h *hotel) enterAs(who, url string, instead bool) (session, project, signedInAs string, status int) {
	h.t.Helper()
	_, token, _ := strings.Cut(url, "#token=")
	req, err := http.NewRequestWithContext(h.t.Context(), http.MethodPost, h.ts.URL+core.RPCPrefix+"/innkeeper.identity.v1.AuthService/EnterByLink", strings.NewReader(fmt.Sprintf(`{"token":%q,"instead":%t}`, token, instead)))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if who != "" {
		req.AddCookie(&http.Cookie{Name: identity.CookieNameSecure, Value: h.sessions[who]})
	}
	res, err := h.ts.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct{ ProjectID, SignedInAs string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	for _, c := range res.Cookies() {
		if c.Name == identity.CookieNameSecure {
			session = c.Value
		}
	}
	return session, out.ProjectID, out.SignedInAs, res.StatusCode
}

// rpc calls a method as somebody who is signed in.
func (h *hotel) rpc(who, name, body string) answer {
	h.t.Helper()
	for _, m := range contract() {
		if m.name() == name {
			return h.call(who, m, []byte(body))
		}
	}
	h.t.Fatalf("there is no %s", name)
	return answer{}
}

func (h *hotel) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

func (h *hotel) text(sql string, args ...any) string {
	h.t.Helper()
	var s string
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&s); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// newShopfloor is a hotel whose plans are there, and with a program called WHMCS that may do all
// that such a program needs, and nothing else.
func newShopfloor(t *testing.T) (h *hotel, annas, berts, berts2 things) {
	t.Helper()
	h, annas, berts, berts2 = newHotel(t)
	h.exec(`UPDATE installation SET profile = 'commercial_shared'`)
	for name, sites := range map[string]int{"Small": 1, "Large": 50} {
		a := h.rpc("olive", "CreatePlan", fmt.Sprintf(`{"name":%q,"limits":[{"kind":"LIMIT_KIND_CPU","most":"100"},{"kind":"LIMIT_KIND_MEMORY","most":"1073741824"},{"kind":"LIMIT_KIND_PROCESSES","most":"100"},{"kind":"LIMIT_KIND_SITES","most":"%d"}]}`, name, sites))
		if a.code != "" {
			t.Fatalf("a plan: %+v", a)
		}
	}
	h.seller("WHMCS")
	return h, annas, berts, berts2
}

func (h *hotel) seller(name string) {
	h.t.Helper()
	a := h.rpc("olive", "CreateProgram", fmt.Sprintf(`{"name":%q,"keyLife":{"days":30},"may":[{"area":"elsewhere","level":3},{"area":"letting_in","level":2}]}`, name))
	var out struct{ Key string }
	if err := json.Unmarshal([]byte(a.body), &out); err != nil || out.Key == "" {
		h.t.Fatalf("a program: %+v", a)
	}
	h.keys[name] = out.Key
}

const at4711 = "/elsewhere/services/4711"

func TestSoldElsewhere(t *testing.T) {
	h, _, _, _ := newShopfloor(t)
	john := order("small", "Johns-Shoes.example", "12", "John Smith", "john@shoes.example")

	// What cannot be, says why.
	for body, says := range map[string]string{
		order("Medium", "a.example", "12", "John", "john@shoes.example"): `there is no plan "Medium". These are the plans: Large, Small`,
		order("Small", "a.example", "12", "John", "john"):                "the client's email address is not one",
		order("Small", "a.example", "", "John", "john@shoes.example"):    "say who bought it",
	} {
		if a := h.ask("WHMCS", "PUT", at4711, body); a.status != 400 || !strings.Contains(a.Message, says) {
			t.Errorf("%s: %+v", body, a)
		}
	}
	for _, verb := range []string{"GET " + at4711, "POST " + at4711 + "/suspend", "POST " + at4711 + "/resume", "POST " + at4711 + "/end"} {
		verb, path, _ := strings.Cut(verb, " ")
		if a := h.ask("WHMCS", verb, path, ""); a.status != 404 || !strings.Contains(a.Message, "no project for this service") {
			t.Errorf("%s %s of nothing: %+v", verb, path, a)
		}
	}

	// Asked ten times at once, it is made once.
	var wg sync.WaitGroup
	answers := make([]told, 10)
	for i := range answers {
		wg.Go(func() { answers[i] = h.ask("WHMCS", "PUT", at4711, john) })
	}
	wg.Wait()
	made := 0
	for _, a := range answers {
		if a.status != 200 || a.Service.ProjectID != answers[0].Service.ProjectID {
			t.Fatalf("made: %+v", a)
		}
		if a.Made {
			made++
		}
	}
	s := answers[0].Service
	if made != 1 || s.Number != "4711" || s.ClientNumber != "12" || s.ProjectName != "johnsshoes" || s.Plan != "Small" || s.Domain != "johns-shoes.example" ||
		s.Email != "john@shoes.example" || s.URL != "https://panel.example.com/panel/projects/"+s.ProjectID {
		t.Fatalf("made %d times: %+v", made, s)
	}
	if got := h.text(`SELECT string_agg(o.name || ' ' || u.email || ' ' || (u.email_confirmed_at IS NULL) || ' ' || m.role, ', ') FROM hosting_accounts a JOIN organizations o ON o.id = a.customer_id
		JOIN memberships m ON m.organization_id = o.id JOIN users u ON u.id = m.user_id WHERE a.id = $1`, s.ProjectID); got != "John Smith john@shoes.example true owner" {
		t.Errorf("whose it is: %s", got)
	}

	// The same client buys more; another one of the same name is somebody else.
	if a := h.ask("WHMCS", "PUT", "/elsewhere/services/4712", order("Large", "", "12", "John Smith", "john@shoes.example")); a.status != 200 || !a.Made {
		t.Errorf("the second: %+v", a)
	}
	if a := h.ask("WHMCS", "GET", "/elsewhere/services/4712", ""); a.DomainProblem != "Its site has no domain yet." {
		t.Errorf("without a domain: %+v", a)
	}
	h.exec(`UPDATE domain_claims SET state = 'waits' WHERE name = 'johns-shoes.example'`)
	if a := h.ask("WHMCS", "GET", at4711, ""); !strings.HasPrefix(a.DomainProblem, "johns-shoes.example led here before") || !strings.HasSuffix(a.DomainProblem, "served then.") {
		t.Errorf("with one that waits: %+v", a)
	}
	if a := h.ask("WHMCS", "PUT", "/elsewhere/services/4713", order("Large", "other.example", "13", "John Smith", "smith@other.example")); a.status != 200 {
		t.Errorf("the namesake: %+v", a)
	}
	if got := h.text(`SELECT string_agg(o.name || ': ' || (SELECT count(*) FROM hosting_accounts a WHERE a.customer_id = o.id), ', ' ORDER BY o.name COLLATE "C") FROM organizations o WHERE o.name LIKE 'John%'`); got != "John Smith: 2, John Smith (13): 1" {
		t.Errorf("customers: %s", got)
	}

	// Another plan, and one that is too small.
	if a := h.ask("WHMCS", "PUT", at4711, strings.Replace(john, "small", "Large", 1)); a.status != 200 || a.Made || a.Service.Plan != "Large" {
		t.Errorf("another plan: %+v", a)
	}
	h.exec(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'blog', 'static', now(), now())`, s.ProjectID)
	if a := h.ask("WHMCS", "PUT", at4711, john); a.status != 409 && a.status != 400 || !strings.Contains(a.Message, "johnsshoes has more than the plan Small allows: 2 sites, and the plan has 1") {
		t.Errorf("too small a plan: %+v", a)
	}

	// Reasons beside each other.
	if a := h.ask("WHMCS", "POST", at4711+"/suspend", `{"reason":"Overdue\non  payment"}`); a.status != 200 {
		t.Errorf("suspended: %+v", a)
	}
	if a := h.rpc("olive", "ResumeAccount", `{"id":"`+s.ProjectID+`"}`); !strings.Contains(a.message, "let it go on there") {
		t.Errorf("the staff let it go on: %+v", a)
	}
	if a := h.rpc("olive", "SuspendAccount", `{"id":"`+s.ProjectID+`","reason":"It sends spam."}`); a.code != "" {
		t.Errorf("suspended by the staff: %+v", a)
	}
	if a := h.ask("WHMCS", "GET", at4711, ""); !a.Service.Suspended || a.Service.SuspendedWhy != "Overdue on payment It sends spam." {
		t.Errorf("why: %+v", a)
	}
	if a := h.ask("WHMCS", "POST", at4711+"/resume", ""); a.status != 200 || a.StillSuspended != "It sends spam." {
		t.Errorf("goes on: %+v", a)
	}
	if a := h.rpc("olive", "ResumeAccount", `{"id":"`+s.ProjectID+`"}`); a.code != "" {
		t.Errorf("the staff let it go on: %+v", a)
	}
	if a := h.ask("WHMCS", "GET", at4711, ""); a.Service.Suspended {
		t.Errorf("it is still suspended: %+v", a)
	}

	// It sees what is its own, and nobody else sees that.
	h.seller("Blesta")
	if a := h.ask("Blesta", "GET", "/elsewhere/services", ""); a.status != 200 || len(a.Services) != 0 {
		t.Errorf("another program sees %+v", a)
	}
	for _, path := range []string{"/suspend", "/resume", "/end"} {
		if a := h.ask("Blesta", "POST", at4711+path, `{"known":{"userName":"johnsshoes","domain":"johns-shoes.example"}}`); a.status != 404 {
			t.Errorf("another program's %s: %+v", path, a)
		}
	}
	if a := h.ask("Blesta", "PUT", at4711, john); a.status != 200 || !a.Made || a.Service.ProjectID == s.ProjectID || !strings.Contains(a.DomainProblem, "johns-shoes.example") {
		t.Errorf("another program's 4711: %+v", a)
	}
	a := h.ask("WHMCS", "GET", "/elsewhere/services", "")
	var numbers []string
	for _, s := range a.Services {
		numbers = append(numbers, s.Number)
	}
	if slices.Sort(numbers); !slices.Equal(numbers, []string{"4711", "4712", "4713"}) {
		t.Errorf("it has %v", numbers)
	}
	for _, path := range []string{"/customers", "/projects"} {
		if a := h.ask("WHMCS", "GET", path, ""); a.status != 403 {
			t.Errorf("%s: %+v", path, a)
		}
	}
	// Nor do people come this way, whoever they are.
	if a := h.rpc("olive", "EndService", `{"number":"4711"}`); !strings.Contains(a.message, "only a program of the host") {
		t.Errorf("an owner: %+v", a)
	}

	// The end. Without a place for backups it is gone at once, and otherwise after the last one.
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/4713/end", ""); a.status != 200 || a.Waits {
		t.Errorf("the end without backups: %+v", a)
	}
	h.exec(`UPDATE installation SET answers = answers || '{"backups":{"target":"BACKUP_TARGET_LOCAL","localPath":"/srv/backups"}}'`)
	if a := h.ask("WHMCS", "POST", at4711+"/end", ""); a.status != 200 || !a.Waits {
		t.Errorf("the end: %+v", a)
	}
	if a := h.ask("WHMCS", "PUT", at4711, john); !strings.Contains(a.Message, "about to be removed") {
		t.Errorf("again while it leaves: %+v", a)
	}
	h.exec(`UPDATE hosting_accounts SET removed_at = now(), leaving_since = NULL, leaving_by = NULL WHERE id = $1`, s.ProjectID)
	if a := h.ask("WHMCS", "POST", at4711+"/end", ""); a.status != 200 || a.Waits {
		t.Errorf("the end, once it is gone: %+v", a)
	}
	if a := h.ask("WHMCS", "PUT", at4711, order("Small", "", "12", "John Smith", "john@shoes.example")); a.status != 200 || !a.Made || a.Service.ProjectID == s.ProjectID {
		t.Errorf("a new one with its number: %+v", a)
	}
	if got := h.text(`SELECT count(*)::text FROM audit_events e JOIN users u ON u.id = e.actor_user_id WHERE u.name = 'WHMCS'`); got == "0" {
		t.Error("nothing of it is in the log")
	}
}

func TestGivenToAProgram(t *testing.T) {
	h, annas, berts, _ := newShopfloor(t)
	project := annas[optionsv1.Names_NAMES_PROJECT]
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('annas.example', $1, true, now())`, annas[optionsv1.Names_NAMES_SITE])
	program := h.text(`SELECT id::text FROM users WHERE name = 'WHMCS'`)
	theirs := `{"userName":"annas","domain":"www.annas.example"}`

	// Whoever guesses a name and a domain gets nothing.
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/end", `{"known":`+theirs+`}`); a.status != 404 {
		t.Fatalf("a guess: %+v", a)
	}
	give := func(who, program string, projects ...string) answer {
		b, _ := json.Marshal(map[string]any{"programId": program, "projectIds": projects})
		return h.rpc(who, "GiveProjects", string(b))
	}
	if a := give("sue", program, project); !a.refused() {
		t.Errorf("the support gives projects: %+v", a)
	}
	h.program("olive", "sees", auth.See, nil)
	if a := give("olive", h.text(`SELECT id::text FROM users WHERE name = 'sees'`), project); !strings.Contains(a.message, "may not look after projects") {
		t.Errorf("a program that only sees: %+v", a)
	}
	if a := give("olive", program, project, uuid.NewString()); a.code != "" || !strings.Contains(a.body, `"given":1`) {
		t.Fatalf("given: %+v", a)
	}
	h.seller("Blesta")
	if a := give("olive", h.text(`SELECT id::text FROM users WHERE name = 'Blesta'`), project); a.code != "" || strings.Contains(a.body, `"given":1`) {
		t.Errorf("given to two: %+v", a)
	}
	if a := h.rpc("olive", "ListSold", `{"programId":"`+program+`"}`); !strings.Contains(a.body, `"projectName":"annas"`) || strings.Contains(a.body, `"id":"`+project) || !strings.Contains(a.body, berts[optionsv1.Names_NAMES_PROJECT]) {
		t.Errorf("sold and free: %s", a.body)
	}

	// It needs both, and has a number from then on.
	for _, k := range []string{`{}`, `{"userName":"annas"}`, `{"domain":"annas.example"}`, `{"userName":"annas","domain":"other.example"}`, `{"userName":"berts","domain":"annas.example"}`} {
		if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/suspend", `{"known":`+k+`}`); a.status != 404 {
			t.Errorf("found with %s: %+v", k, a)
		}
	}
	if a := h.ask("WHMCS", "GET", "/elsewhere/services/9?user_name=annas&domain=annas.example", ""); a.status != 200 || a.Service.Number != "9" || a.Service.ProjectID != project {
		t.Errorf("looked at: %+v", a)
	}
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/suspend", `{"known":`+theirs+`,"reason":"Not paid."}`); a.status != 200 {
		t.Fatalf("suspended: %+v", a)
	}
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/resume", ""); a.status != 200 {
		t.Errorf("by its number alone: %+v", a)
	}
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/10/resume", `{"known":`+theirs+`}`); a.status != 404 {
		t.Errorf("by another number: %+v", a)
	}

	// One whose name was taken here is found by the name that it had there.
	h.exec(`INSERT INTO moves (node_id, arrival, state, account_name, account_id, created_at, started_at) SELECT node_id, 'x', 'live', 'berts2', id, now(), now() FROM hosting_accounts WHERE id = $1`, berts[optionsv1.Names_NAMES_PROJECT])
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('berts.example', $1, true, now())`, berts[optionsv1.Names_NAMES_SITE])
	if a := give("olive", program, berts[optionsv1.Names_NAMES_PROJECT]); a.code != "" {
		t.Fatal(a)
	}
	if a := h.ask("WHMCS", "GET", "/elsewhere/services/11?user_name=Berts2&domain=berts.example", ""); a.status != 200 || a.Service.ProjectName != "berts" {
		t.Errorf("by the old name: %+v", a)
	}

	// Its customer stays, and is the client from now on.
	a := h.ask("WHMCS", "PUT", "/elsewhere/services/9", order("Large", "annas.example", "77", "Anna B.", "anna@example.com"))
	if a.status != 200 || a.Made || a.Service.ProjectID != project || a.DomainProblem != "" {
		t.Errorf("provided again: %+v", a)
	}
	if got := h.text(`SELECT o.name || ' ' || u.name FROM elsewhere_clients c JOIN organizations o ON o.id = c.customer_id JOIN users u ON u.id = c.user_id WHERE c.number = '77'`); got != "Annas Bakery anna" {
		t.Errorf("the client is %s", got)
	}

	// When it is taken away, it stays as it is.
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/suspend", `{"reason":"Not paid."}`); a.status != 200 {
		t.Fatalf("suspended: %+v", a)
	}
	if a := h.rpc("olive", "TakeProject", `{"programId":"`+program+`","projectId":"`+project+`"}`); a.code != "" {
		t.Fatalf("taken: %+v", a)
	}
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/9/resume", `{"known":`+theirs+`}`); a.status != 404 {
		t.Errorf("after it was taken: %+v", a)
	}
	if got := h.text(`SELECT kind || ' ' || reason FROM suspensions WHERE account_id = $1`, project); got != "staff Not paid." {
		t.Errorf("suspended by %s", got)
	}
	// So it is when the program goes.
	if a := give("olive", program, project); a.code != "" {
		t.Fatal(a)
	}
	h.exec(`UPDATE suspensions SET kind = 'elsewhere' WHERE account_id = $1`, project)
	if a := h.rpc("olive", "RemoveProgram", `{"id":"`+program+`"}`); a.code != "" {
		t.Fatalf("removed: %+v", a)
	}
	if got := h.text(`SELECT kind || ' ' || (SELECT count(*) FROM elsewhere_services WHERE program_id = $2) FROM suspensions WHERE account_id = $1`, project, program); got != "staff 0" {
		t.Errorf("after the program: %s", got)
	}
}

func TestLetInFromElsewhere(t *testing.T) {
	h, annas, berts, _ := newShopfloor(t)
	h.exec(`UPDATE users SET email_confirmed_at = now() WHERE NOT program`)
	john := order("Small", "shoes.example", "12", "John Smith", "john@shoes.example")
	if a := h.ask("WHMCS", "PUT", at4711, john); a.status != 200 {
		t.Fatalf("made: %+v", a)
	}
	project := h.text(`SELECT project_id::text FROM elsewhere_services WHERE number = '4711'`)
	client := func(number, email string) string {
		return `{"client":{"number":"` + number + `","name":"John Smith","email":"` + email + `"}}`
	}
	let := func(number, email string) told {
		return h.ask("WHMCS", "POST", at4711+"/let-in", client(number, email))
	}

	a := let("12", "john@shoes.example")
	if a.status != 200 || !strings.HasPrefix(a.URL, "https://panel.example.com/enter#token=") {
		t.Fatalf("a link: %+v", a)
	}
	session, at, status := h.enter(a.URL)
	if status != 200 || session == "" || at != project {
		t.Fatalf("entered: %d %q %q", status, session, at)
	}
	if _, _, status := h.enter(a.URL); status == 200 {
		t.Error("the link worked twice")
	}
	h.sessions["john"] = session
	if a := h.rpc("john", "GetCurrentUser", `{}`); !strings.Contains(a.body, `"cameFrom":"WHMCS"`) || strings.Contains(a.body, "hasPasskey") || !strings.Contains(a.body, `"name":"John Smith"`) {
		t.Errorf("who came: %s", a.body)
	}
	if a := h.rpc("john", "ListAccounts", `{}`); !strings.Contains(a.body, project) || strings.Contains(a.body, annas[optionsv1.Names_NAMES_PROJECT]) || strings.Contains(a.body, "soldIn") {
		t.Errorf("what they see: %s", a.body)
	}
	// What is sensitive needs a passkey, and they can make their first one.
	if a := h.rpc("john", "BeginAddPasskey", `{}`); !strings.Contains(a.message, "passkey") || a.code != "failed_precondition" && a.code != "permission_denied" {
		t.Errorf("another passkey: %+v", a)
	}
	if a := h.rpc("john", "BeginFirstPasskey", `{}`); a.code != "" {
		t.Errorf("the first passkey: %+v", a)
	}
	if a := h.rpc("olive", "BeginFirstPasskey", `{}`); a.code != "failed_precondition" {
		t.Errorf("a first passkey for somebody who did not come so: %+v", a)
	}

	// Somebody who is signed in already stays so, and nobody else is signed out unasked.
	again := let("12", "john@shoes.example")
	if session, at, as, status := h.enterAs("anna", again.URL, false); status != 200 || session != "" || at != "" || as != "anna" {
		t.Errorf("beside Anna: %d %q %q %q", status, session, at, as)
	}
	if session, at, _, status := h.enterAs("john", again.URL, false); status != 200 || session != "" || at != project {
		t.Errorf("as before: %d %q %q", status, session, at)
	}
	again = let("12", "john@shoes.example")
	if session, _, _, status := h.enterAs("anna", again.URL, true); status != 200 || session == "" {
		t.Errorf("instead of Anna: %d %q", status, session)
	}
	if a := h.rpc("anna", "ListAccounts", `{}`); a.code != "unauthenticated" {
		t.Errorf("Anna after that: %+v", a)
	}

	// Late.
	late := let("12", "john@shoes.example")
	h.exec(`UPDATE sign_in_links SET expires_at = now() - interval '1 second' WHERE used_at IS NULL`)
	if _, _, status := h.enter(late.URL); status == 200 {
		t.Error("a link worked too late")
	}

	// A new address there comes here, as long as they have no passkey of their own.
	if a := let("12", "john@new.example"); a.status != 200 {
		t.Errorf("a new address: %+v", a)
	}
	if got := h.text(`SELECT u.email FROM elsewhere_clients c JOIN users u ON u.id = c.user_id WHERE c.number = '12'`); got != "john@new.example" {
		t.Errorf("the address is %s", got)
	}
	h.exec(`INSERT INTO passkeys (id, user_id, name, credential, created_at) SELECT 'k', c.user_id, 'phone', '{}', now() FROM elsewhere_clients c WHERE c.number = '12'`)
	if a := let("12", "thief@evil.example"); a.status != 200 {
		t.Errorf("another address: %+v", a)
	}
	if got := h.text(`SELECT u.email FROM elsewhere_clients c JOIN users u ON u.id = c.user_id WHERE c.number = '12'`); got != "john@new.example" {
		t.Errorf("a program changed the address of somebody with a passkey to %s", got)
	}

	// Nobody becomes somebody who has more here: not of the staff, nor of another customer.
	for i, email := range []string{"olive@example.com", "SUE@example.com", "anna@example.com", "gus@example.com"} {
		path := fmt.Sprintf("/elsewhere/services/%d", 100+i)
		number := fmt.Sprint(200 + i)
		if a := h.ask("WHMCS", "PUT", path, order("Small", "", number, "Some Body", email)); a.status != 200 {
			t.Fatalf("%s buys: %+v", email, a)
		}
		if a := h.ask("WHMCS", "POST", path+"/let-in", client(number, email)); a.status != 403 || a.URL != "" || !strings.Contains(a.Message, "sign in here with their passkey") {
			t.Errorf("%s: %+v", email, a)
		}
	}
	// Whoever gets a role elsewhere meanwhile does not come in any more.
	link := let("12", "john@new.example")
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) SELECT c.user_id, o.id, 'support' FROM elsewhere_clients c, organizations o WHERE c.number = '12' AND o.kind = 'host'`)
	if _, _, status := h.enter(link.URL); status == 200 {
		t.Error("a link let somebody in who is on the staff by now")
	}
	if a := let("12", "john@new.example"); a.status != 403 {
		t.Errorf("a link for somebody on the staff: %+v", a)
	}
	h.exec(`DELETE FROM memberships m USING organizations o WHERE o.id = m.organization_id AND o.kind = 'host' AND m.role = 'support' AND m.user_id = (SELECT user_id FROM elsewhere_clients WHERE number = '12')`)

	// A customer who has something that was not given to the program is not for it to open.
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('berts.example', $1, true, now())`, berts[optionsv1.Names_NAMES_SITE])
	program := h.text(`SELECT id::text FROM users WHERE name = 'WHMCS'`)
	if a := h.rpc("olive", "GiveProjects", `{"programId":"`+program+`","projectIds":["`+berts[optionsv1.Names_NAMES_PROJECT]+`"]}`); a.code != "" {
		t.Fatal(a)
	}
	bert := `{"known":{"userName":"berts","domain":"berts.example"},"client":{"number":"300","name":"Bert","email":"bert@example.com"}}`
	if a := h.ask("WHMCS", "POST", "/elsewhere/services/300/let-in", bert); a.status != 403 || !strings.Contains(a.Message, "more here than what is sold in the program") {
		t.Errorf("one of two projects: %+v", a)
	}
	if got := h.text(`SELECT count(*)::text FROM memberships m JOIN organizations o ON o.id = m.organization_id WHERE o.name = 'Berts Bikes'`); got != "3" {
		t.Errorf("Berts Bikes has %s people", got)
	}

	// Without the area, and when the program stops: those whom it let in go out.
	if a := h.rpc("john", "ListAccounts", `{}`); a.code != "" {
		t.Errorf("before it stops: %+v", a)
	}
	open := let("12", "john@new.example")
	if a := h.rpc("olive", "StopProgram", `{"id":"`+program+`"}`); a.code != "" {
		t.Fatal(a)
	}
	if a := h.rpc("john", "ListAccounts", `{}`); a.code != "unauthenticated" {
		t.Errorf("after it stopped: %+v", a)
	}
	if _, _, status := h.enter(open.URL); status == 200 {
		t.Error("a link of a stopped program worked")
	}
	a2 := h.rpc("olive", "CreateProgram", `{"name":"No doors","keyLife":{"days":30},"may":[{"area":"elsewhere","level":3}]}`)
	var out struct{ Key string }
	if err := json.Unmarshal([]byte(a2.body), &out); err != nil {
		t.Fatal(err)
	}
	h.keys["No doors"] = out.Key
	if a := h.ask("No doors", "POST", at4711+"/let-in", client("12", "john@new.example")); a.status != 403 {
		t.Errorf("without the area: %+v", a)
	}
}
