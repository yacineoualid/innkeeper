// SPDX-License-Identifier: AGPL-3.0-only

package openprovider_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

var began = time.Date(2027, 1, 10, 23, 30, 0, 0, time.UTC)

func begin(t *testing.T) (*openprovider.Client, *openprovidertest.Server) {
	s := openprovidertest.New(registrartest.New(began))
	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	return &openprovider.Client{
		Username: openprovidertest.Username, Password: openprovidertest.Password, URL: web.URL, Now: s.World.Now,
		Pause: func(context.Context, time.Duration) error { return nil },
	}, s
}

func TestScenarios(t *testing.T) {
	registrartest.Scenarios(t, registrartest.Traits{
		Currency: "EUR", Offset: openprovidertest.Offset, SeesEnded: true, Restores: true, PerPage: 500,
		Register: "POST /v1/domains", Renew: "POST /v1/domains/{id}/renew", SetNameServers: "PUT /v1/domains/{id}", LookUp: "GET /v1/domains",
	}, func(t *testing.T) (registrar.Registrar, *registrartest.World) {
		c, s := begin(t)
		return c, s.World
	})
}

func order(name string) registrar.Order {
	return registrar.Order{Name: name, Holder: registrartest.Ada, NameServers: registrartest.Servers}
}

// One token does for two days, and a new one is there when it is needed.
func TestToken(t *testing.T) {
	c, s := begin(t)
	for range 5 {
		if _, err := c.Account(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if s.SignIns() != 1 {
		t.Errorf("it signed in %d times", s.SignIns())
	}
	s.World.Pass(47 * time.Hour)
	if _, err := c.Account(t.Context()); err != nil || s.SignIns() != 2 {
		t.Errorf("after two days: %v, %d", err, s.SignIns())
	}
	// Somebody ends all sessions there. What changes something is done once all the same.
	s.Forget()
	if _, err := c.Register(t.Context(), order("example.com")); err != nil || s.SignIns() != 3 {
		t.Errorf("after the token ended: %v, %d", err, s.SignIns())
	}
	c.Password = "another"
	s.Forget()
	_, err := c.Account(t.Context())
	if !errors.Is(err, registrar.ErrKey) || strings.Contains(err.Error(), "another") || s.SignIns() != 3 {
		t.Errorf("with a wrong password: %v", err)
	}
}

// A holder who is there already is not made again, also if the answer was lost.
func TestHolders(t *testing.T) {
	c, s := begin(t)
	s.World.Set(func(w *registrartest.World) { w.Lose(1) })
	if _, err := c.Register(t.Context(), order("one.com")); !errors.Is(err, registrar.ErrLater) {
		t.Fatal(err)
	}
	for _, name := range []string{"one.com", "two.com"} {
		if _, err := c.Register(t.Context(), order(name)); err != nil {
			t.Fatal(err)
		}
	}
	if s.Handles() != 1 {
		t.Errorf("there are %d holders", s.Handles())
	}
	o := order("three.com")
	o.Holder.City = "Potsdam"
	if _, err := c.Register(t.Context(), o); err != nil || s.Handles() != 2 {
		t.Errorf("%v, %d holders", err, s.Handles())
	}
	o.Holder.Street = "Rose Cottage"
	if err := c.Fits(o.Holder, "com"); !errors.Is(err, registrar.ErrRefused) {
		t.Errorf("an address without a number: %v", err)
	}
	// In the EU's registry, another holder is an order of its own.
	if _, err := c.Register(t.Context(), order("one.eu")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetHolder(t.Context(), "one.eu", registrartest.Ada); !errors.Is(err, registrar.ErrCannot) {
		t.Errorf("another holder of .eu: %v", err)
	}
}

// Some domains can only be renewed in the last weeks, and some codes are only made anew.
func TestGermany(t *testing.T) {
	c, s := begin(t)
	if _, err := c.Register(t.Context(), order("example.de")); err != nil {
		t.Fatal(err)
	}
	d, err := c.Look(t.Context(), "example.de")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Renew(t.Context(), "example.de", d.Ends); !errors.Is(err, registrar.ErrEarly) {
		t.Errorf("a year ahead: %v", err)
	}
	s.World.Pass(345 * 24 * time.Hour)
	if err := c.Renew(t.Context(), "example.de", d.Ends); err != nil {
		t.Errorf("three weeks ahead: %v", err)
	}
	if code, err := c.Code(t.Context(), "example.de"); err != nil || !strings.HasSuffix(code, "-new") {
		t.Errorf("the code is %q, %v", code, err)
	}
}

func TestCitizens(t *testing.T) {
	c, s := begin(t)
	o := order("example.eu")
	o.Holder.Country = "US"
	if _, err := c.Register(t.Context(), o); !errors.Is(err, registrar.ErrRefused) {
		t.Fatal(err)
	}
	o.Holder.Answers = map[registrar.Question]string{registrar.AsksEUCitizenship: "FR"}
	if _, err := c.Register(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.World.Copy("example.eu"); d.Holder.Answers[registrar.AsksEUCitizenship] != "FR" {
		t.Errorf("%+v", d.Holder)
	}
}

// Whatever comes back that is no answer of theirs, nobody knows what happened.
func TestNoAnswer(t *testing.T) {
	for name, body := range map[string]string{
		"nothing": "", "a page": "<html>502 Bad Gateway</html>", "no code": `{"message": "hello"}`, "another kind": `{"code": 0, "data": "text", "desc": ""}`, "cut off": `{"code": 0, "data": {"tok`,
		"maintenance": `{"code": 4005, "desc": "API disabled for maintenance", "maintenance": true}`, "too often": `{"code": 50, "desc": "Calls limit has been reached"}`,
	} {
		asked := 0
		web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; _, _ = w.Write([]byte(body)) }))
		c := &openprovider.Client{URL: web.URL, Pause: func(context.Context, time.Duration) error { return nil }}
		if _, err := c.Account(t.Context()); !errors.Is(err, registrar.ErrLater) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "too often" && asked != 1 {
			t.Errorf("it was asked %d times after it said that this is too often", asked)
		}
		web.Close()
	}
}

// If somebody had a domain here before, there are some of the same name.
func TestSomeOfOneName(t *testing.T) {
	record := func(id, name, status, renewal string) string {
		return `{"id": ` + id + `, "domain": {"name": "` + name + `", "extension": "com"}, "status": "` + status + `", "renewal_date": "` + renewal + `"}`
	}
	for name, c := range map[string]struct {
		live, gone string
		state      registrar.State
		year       int
	}{
		"one lives":             {record("7", "example", "ACT", "2028-01-01 00:00:00"), record("9", "example", "DEL", "2025-01-01 00:00:00"), registrar.StateActive, 2027},
		"one failed after that": {record("5", "example", "ACT", "2028-01-01 00:00:00") + "," + record("8", "example", "FAI", "0000-00-00 00:00:00"), "", registrar.StateActive, 2027},
		"the last that ended":   {record("6", "examples", "ACT", "2029-01-01 00:00:00"), record("3", "example", "DEL", "2024-01-01 00:00:00") + "," + record("4", "example", "DEL", "2026-01-01 00:00:00"), registrar.StateEnded, 2025},
	} {
		web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			results := ""
			switch {
			case r.URL.Path == "/v1/auth/login":
				_, _ = w.Write([]byte(`{"code": 0, "data": {"token": "x"}}`))
				return
			case r.URL.Path == "/v1/domains" && r.FormValue("is_deleted") == "true":
				results = c.gone
			case r.URL.Path == "/v1/domains":
				results = c.live
			}
			_, _ = w.Write([]byte(`{"code": 0, "data": {"results": [` + results + `], "total": 1}}`)) //nolint:gosec // JSON of this test
		}))
		d, err := (&openprovider.Client{URL: web.URL}).Look(t.Context(), "example.com")
		// The first hour of a year in Amsterdam is in the year before.
		if err != nil || d.State != c.state || d.Ends.Year() != c.year {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
		web.Close()
	}
}
