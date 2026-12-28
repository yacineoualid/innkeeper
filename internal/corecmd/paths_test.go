// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/gen/openapi"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/rest"
)

type reply struct {
	status int
	header http.Header
	body   string
}

// path calls a path as a program of the hotel's.
func (h *hotel) path(who, verb, path, body string, headers ...string) reply {
	h.t.Helper()
	req, err := http.NewRequestWithContext(h.t.Context(), verb, h.ts.URL+rest.Prefix+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+h.keys[who])
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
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
	if t := res.Header.Get("Content-Type"); t != "application/json" || !json.Valid(b) || res.Header.Get("Cache-Control") != "no-store" {
		h.t.Errorf("%s %s answers %s, %s: %.200s", verb, path, t, res.Header.Get("Cache-Control"), b)
	}
	return reply{res.StatusCode, res.Header, string(b)}
}

// TestPaths goes the way of a program from outside, through the whole control plane.
func TestPaths(t *testing.T) {
	h, annas, berts, _ := newHotel(t)
	h.program("olive", "all", auth.All, nil)
	h.program("olive", "sees", auth.See, nil)
	h.program("anna", "annas", auth.All, map[string]string{"customerId": annas[optionsv1.Names_NAMES_CUSTOMER]})
	project := func(th things) string { return th[optionsv1.Names_NAMES_PROJECT] }
	zone := annas[optionsv1.Names_NAMES_ZONE]

	for name, c := range map[string]struct {
		who, verb, path, body string
		status                int
		says                  string
	}{
		"a list":                          {"annas", "GET", "/projects", "", 200, `"name":"annas"`},
		"what is in a path":               {"annas", "GET", "/projects/" + project(annas) + "/sites", "", 200, `"kind":"SITE_KIND_STATIC"`},
		"what is false, and what is none": {"annas", "GET", "/projects/" + project(annas) + "/sites", "", 200, `"pathRoutes":[]`},
		"a query":                         {"annas", "GET", "/alerts?accountId=" + project(annas), "", 200, `"summary":"It is full."`},
		"a query, as in the contract":     {"annas", "GET", "/alerts?account_id=" + project(annas), "", 200, `"summary":"It is full."`},
		"a query with a number":           {"all", "GET", "/tickets?page=0&mine=true", "", 200, `"tickets":[]`},
		"what happened":                   {"all", "GET", "/events?most=5", "", 200, `{"events":[],"more":false}`},
		"what happened, for a customer":   {"annas", "GET", "/events", "", 403, "only programs of the host"},
		"after what nobody knows":         {"all", "GET", "/events?after=x", "", 404, "you may have missed some"},
		"somebody else's":                 {"annas", "GET", "/projects/" + project(berts) + "/sites", "", 404, notYours},
		"somebody else's, in the query":   {"annas", "GET", "/alerts?accountId=" + project(berts), "", 404, notYours},
		"what is not ticked":              {"sees", "POST", "/projects/" + project(annas) + "/backups", "", 403, notTicked},
		"no key":                          {"", "GET", "/projects", "", 401, "a key is needed"},
		"another key":                     {"nobody", "GET", "/projects", "", 401, "this key is not good"},
		"no such path":                    {"all", "GET", "/project", "", 404, "there is no such path"},
		"no such verb":                    {"all", "POST", "/zones/" + zone, "{}", 405, "this path takes DELETE, GET, HEAD, and not POST"},
		"nothing in the path":             {"all", "GET", "/projects//sites", "", 404, "something is missing in the path"},
		"a path that leads elsewhere":     {"all", "GET", "/projects/../customers", "", 404, "something is missing in the path"},
		"a slash too many":                {"all", "GET", "/projects/", "", 404, "something is missing in the path"},
		"what is not in the query":        {"annas", "GET", "/alerts?account=x", "", 400, `there is no \"account\" in the query`},
		"twice in the query":              {"annas", "GET", "/alerts?accountId=a&accountId=b", "", 400, "more than once"},
		"no number":                       {"all", "GET", "/tickets?page=x", "", 400, "the query does not fit: invalid value for uint32"},
		"a body that does not fit":        {"all", "PATCH", "/customers/" + berts[optionsv1.Names_NAMES_CUSTOMER], `{"nam": "x"}`, 400, `the body does not fit: (line 1:2): unknown field \"nam\"`},
		"no JSON":                         {"all", "PATCH", "/customers/" + berts[optionsv1.Names_NAMES_CUSTOMER], `x`, 400, "the body does not fit"},
		"another ID in the body":          {"all", "PATCH", "/customers/" + berts[optionsv1.Names_NAMES_CUSTOMER], `{"id": "` + annas[optionsv1.Names_NAMES_CUSTOMER] + `", "name": "x"}`, 400, "id is another one in the request than in the path"},
		"a query beside a body":           {"all", "PATCH", "/customers/" + berts[optionsv1.Names_NAMES_CUSTOMER] + "?name=x", `{"name": "y"}`, 400, "nothing in the query"},
		"what is wrong with a record":     {"annas", "POST", "/zones/" + zone + "/records", `{"record": {"name": "a", "type": "A", "data": "x"}}`, 400, `"details":[{"type":"RecordProblems","value":{"problems":[{"message":"it must be an IPv4 address`},
	} {
		if got := h.path(c.who, c.verb, c.path, c.body); got.status != c.status || !strings.Contains(got.body, c.says) {
			t.Errorf("%s: %d %.400s", name, got.status, got.body)
		}
	}
	if got := h.path("", "GET", "/projects", ""); got.header.Get("WWW-Authenticate") == "" {
		t.Error("it does not say how to come in")
	}
	if got := h.path("all", "PATCH", "/customers/"+berts[optionsv1.Names_NAMES_CUSTOMER], `{"name": "x"}`, "Content-Type", "text/plain"); got.status != http.StatusBadRequest || !strings.Contains(got.body, "application/json") {
		t.Errorf("a body of text: %d %s", got.status, got.body)
	}
	// A browser in which somebody is signed in is no program.
	if got := h.path("", "GET", "/projects", "", "Cookie", identity.CookieNameSecure+"="+h.sessions["olive"]); got.status != http.StatusUnauthorized {
		t.Errorf("with a cookie: %d", got.status)
	}
	if got := h.path("annas", "GET", "/projects/"+project(berts)+"/sites", "", "Cookie", identity.CookieNameSecure+"="+h.sessions["olive"]); got.status != http.StatusNotFound {
		t.Errorf("with a key and a cookie: %d", got.status)
	}
	// Anybody can read what there is.
	if got := h.path("", "GET", "/openapi.json", ""); got.status != http.StatusOK || got.body != string(openapi.Document) {
		t.Errorf("the description: %d", got.status)
	}

	// One record, and away with it.
	add := `{"record": {"name": "_acme-challenge", "type": "TXT", "data": "a word", "ttl": 60}}`
	for range 2 {
		if got := h.path("annas", "POST", "/zones/"+zone+"/records", add); got.status != http.StatusOK || !strings.Contains(got.body, `"version":2`) {
			t.Errorf("a record: %d %s", got.status, got.body)
		}
	}
	if got := h.path("annas", "GET", "/zones/"+zone, ""); !strings.Contains(got.body, `{"name":"_acme-challenge","type":"TXT","ttl":60,"data":"a word"}`) {
		t.Errorf("the zone: %s", got.body)
	}
	if got := h.path("annas", "DELETE", "/zones/"+zone+"/records?name=_acme-challenge&type=txt&data=a+word", ""); got.status != http.StatusOK || !strings.Contains(got.body, `"removed":1`) {
		t.Errorf("without it: %d %s", got.status, got.body)
	}
}

// TestOnce has the same call come twice.
func TestOnce(t *testing.T) {
	h, annas, _, _ := newHotel(t)
	h.program("olive", "one", auth.All, nil)
	h.program("olive", "other", auth.All, nil)
	h.program("olive", "sees", auth.See, nil)
	const key = "Idempotency-Key"
	tickets := func() (n int) {
		t.Helper()
		if err := h.st.Pool().QueryRow(t.Context(), "SELECT count(*) FROM tickets").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ask := `{"customerId": "` + annas[optionsv1.Names_NAMES_CUSTOMER] + `", "topic": "TICKET_TOPIC_OTHER", "subject": "Hello", "text": "We move."}`
	first := h.path("one", "POST", "/tickets", ask, key, "a-1")
	if first.status != http.StatusOK || tickets() != 1 || first.header.Get("Idempotency-Replayed") != "" {
		t.Fatalf("the first: %d %s", first.status, first.body)
	}
	// Written another way, it is the same.
	again := h.path("one", "POST", "/tickets", strings.ReplaceAll(ask, ", ", ",\n "), key, "a-1")
	if again.status != http.StatusOK || again.body != first.body || again.header.Get("Idempotency-Replayed") != "true" || tickets() != 1 {
		t.Errorf("the second: %d %s", again.status, again.body)
	}
	if got := h.path("one", "POST", "/tickets", strings.Replace(ask, "Hello", "Bye", 1), key, "a-1"); got.status != http.StatusUnprocessableEntity || tickets() != 1 {
		t.Errorf("the same key for something else: %d %s", got.status, got.body)
	}
	if got := h.path("other", "POST", "/tickets", ask, key, "a-1"); got.status != http.StatusOK || got.body == first.body || tickets() != 2 {
		t.Errorf("another program's: %d %s", got.status, got.body)
	}
	// What was wrong stays wrong, and what was not allowed can be asked for again.
	bad := strings.Replace(ask, "Hello", "", 1)
	for i := range 2 {
		if got := h.path("one", "POST", "/tickets", bad, key, "a-2"); got.status != http.StatusBadRequest || (got.header.Get("Idempotency-Replayed") == "true") != (i == 1) {
			t.Errorf("a wrong one, %d: %d %s", i, got.status, got.body)
		}
		if got := h.path("sees", "POST", "/tickets", ask, key, "a-3"); got.status != http.StatusForbidden || got.header.Get("Idempotency-Replayed") != "" {
			t.Errorf("one that is not ticked, %d: %d %s", i, got.status, got.body)
		}
	}
	for _, k := range []string{"", strings.Repeat("x", 256), "ä"} {
		if got := h.path("one", "POST", "/tickets", ask, key, k); got.status != http.StatusBadRequest || tickets() != 2 {
			t.Errorf("with the key %q: %d %s", k, got.status, got.body)
		}
	}
	const none = "/apps/00000000-0000-4000-8000-000000000000/"
	if got := h.path("one", "POST", none+"start", "", key, "a-4"); got.status != http.StatusNotFound {
		t.Errorf("what is not there: %d %s", got.status, got.body)
	}
	if got := h.path("one", "POST", none+"stop", "", key, "a-4"); got.status != http.StatusUnprocessableEntity {
		t.Errorf("the same key for another path: %d %s", got.status, got.body)
	}
	// One that never came to an end.
	h.one(`UPDATE program_answers SET status = NULL, answer = NULL WHERE key = 'a-1' AND program_id = (SELECT id FROM users WHERE name = 'one') RETURNING program_id`)
	if got := h.path("one", "POST", "/tickets", ask, key, "a-1"); got.status != http.StatusConflict || !strings.Contains(got.body, "still going on") || got.header.Get("Retry-After") == "" {
		t.Errorf("while it goes on: %d %s", got.status, got.body)
	}
	h.one(`UPDATE program_answers SET at = at - interval '6 minutes' WHERE key = 'a-1' AND status IS NULL RETURNING program_id`)
	if got := h.path("one", "POST", "/tickets", ask, key, "a-1"); got.status != http.StatusConflict || !strings.Contains(got.body, "nobody knows") || tickets() != 2 {
		t.Errorf("after a crash: %d %s", got.status, got.body)
	}
	h.one(`UPDATE program_answers SET at = at - interval '1 day' WHERE key = 'a-1' AND status IS NULL RETURNING program_id`)
	if got := h.path("one", "POST", "/tickets", ask, key, "a-1"); got.status != http.StatusOK || tickets() != 3 {
		t.Errorf("a day later: %d %s", got.status, got.body)
	}
	// Nobody reads the answers in the database.
	var plain int
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM program_answers WHERE position('id' in encode(answer, 'escape')) > 0 AND length(answer) < 100`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	var secret struct{ Password string }
	db := h.path("one", "POST", "/projects/"+annas[optionsv1.Names_NAMES_PROJECT]+"/databases", `{"engine": "DATABASE_ENGINE_MARIADB", "name": "annas_new", "userName": "annas_new"}`, key, "db")
	if err := json.Unmarshal([]byte(db.body), &secret); err != nil || secret.Password == "" {
		t.Fatalf("a database: %d %s", db.status, db.body)
	}
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT count(*) FROM program_answers WHERE position($1 in encode(answer, 'escape')) > 0`, secret.Password).Scan(&plain); err != nil || plain != 0 {
		t.Errorf("the password is there to be read, %v", err)
	}
	if got := h.path("one", "POST", "/projects/"+annas[optionsv1.Names_NAMES_PROJECT]+"/databases", `{"engine": "DATABASE_ENGINE_MARIADB", "name": "annas_new", "userName": "annas_new"}`, key, "db"); got.body != db.body {
		t.Errorf("the second time, the password is another one: %s", got.body)
	}
}

// TestEveryPath calls each path, and sees that it is the method that the contract says, and that the
// description says the same.
func TestEveryPath(t *testing.T) {
	h, _, berts, _ := newHotel(t)
	h.program("olive", "nothing", 0, nil)
	h.program("olive", "all", auth.All, nil)
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Needs       struct {
				Area, Level string
				For         []string
			} `json:"x-innkeeper-needs"`
		}
	}
	if err := json.Unmarshal(openapi.Document, &doc); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range contract() {
		how := auth.ProgramOf(m.desc)
		if how == nil {
			continue
		}
		n++
		verb, path := auth.PathOf(how)
		as := path
		fields := m.desc.Input().Fields()
		for i := range fields.Len() {
			f := fields.Get(i)
			id := berts[namesOf(f)]
			if id == "" {
				id = "something"
			}
			as = strings.ReplaceAll(as, "{"+string(f.Name())+"}", id)
			path = strings.ReplaceAll(path, "{"+string(f.Name())+"}", "{"+f.JSONName()+"}")
		}
		area, level, _, _ := auth.Needs(m.desc)
		if got := h.path("nothing", verb, as, ""); got.status != http.StatusForbidden || !strings.Contains(got.body, `it needs \"`+level.String()+`\" for `+area.Name) {
			t.Errorf("%s %s: %d %.200s", verb, as, got.status, got.body)
		}
		op := doc.Paths[path][strings.ToLower(verb)]
		if !strings.EqualFold(op.OperationID, m.name()) || op.Needs.Area != area.ID || op.Needs.Level != level.String() || len(op.Needs.For) == 0 || op.Needs.For[0] != "host" {
			t.Errorf("the description has %+v for %s %s, which is %s", op, verb, path, m.name())
		}
		// What only looks gives the same as the method itself.
		if verb == http.MethodGet && m.about() && len(m.ways(berts)) == 1 {
			asked := h.call("all", m, request(t, m, berts))
			if got := h.path("all", verb, as, ""); (asked.code == "") != (got.status == http.StatusOK) || asked.code != "" && !strings.Contains(got.body, `"code":"`+asked.code+`"`) {
				t.Errorf("%s %s: %d %.200s, and the method %+v", verb, as, got.status, got.body, asked)
			}
		}
	}
	there := 0
	for _, verbs := range doc.Paths {
		there += len(verbs)
	}
	if n != there || n < 140 {
		t.Errorf("%d methods, and %d in the description", n, there)
	}
}

// TestBackupsStay has a program that can do everything remove a project: what brings it back is not
// for programs.
func TestBackupsStay(t *testing.T) {
	h, annas, _, _ := newHotel(t)
	h.program("olive", "all", auth.All, nil)
	project := "/projects/" + annas[optionsv1.Names_NAMES_PROJECT]
	for _, how := range []string{"deleteBackups", "skipLastBackup"} {
		if got := h.path("all", "DELETE", project+"?"+how+"=true", ""); got.status != http.StatusForbidden || !strings.Contains(got.body, "only people do that") {
			t.Errorf("with %s: %d %s", how, got.status, got.body)
		}
	}
	if got := h.path("all", "GET", project+"/sites", ""); got.status != http.StatusOK {
		t.Errorf("it is gone: %d %s", got.status, got.body)
	}
	if got := h.path("all", "DELETE", project, ""); got.status != http.StatusOK {
		t.Errorf("with a last backup: %d %s", got.status, got.body)
	}
}
