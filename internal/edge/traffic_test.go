// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// recorder is httptest's, which takes an early answer for the last one.
type recorder struct{ *httptest.ResponseRecorder }

func (r recorder) WriteHeader(status int) {
	if status >= 200 {
		r.ResponseRecorder.WriteHeader(status)
	}
}

func TestTraffic(t *testing.T) {
	table := NewTable()
	routes := []Route{
		{Host: "app.test", Backend: "127.0.0.1:1"},
		{Host: "www.app.test", Redirect: "app.test"},
		{Host: "closed.test", Backend: "127.0.0.1:1", Lock: strings.Repeat("ab", 32)},
		{Host: "quiet.test", Backend: "127.0.0.1:1"},
	}
	table.Replace(routes)
	h := &Handler{MaxHold: caddy.Duration(10 * time.Millisecond), app: &App{sh: &shared{table: table}}}
	var next caddyhttp.HandlerFunc
	ask := func(host, from string) error {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host+"/some/page?q=secret", nil)
		r.RemoteAddr = from
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		return h.ServeHTTP(recorder{httptest.NewRecorder()}, r, next)
	}
	const visitor = "198.51.100.7:4711"

	next = func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusEarlyHints)
		_, err := io.WriteString(w, "12345")
		return err
	}
	for range 2 {
		if err := ask("App.test", visitor); err != nil {
			t.Fatal(err)
		}
	}
	// Innkeeper's own check of the site.
	for _, from := range []string{"127.0.0.1:1", "[::1]:1", "[::ffff:127.0.0.1]:1"} {
		_ = ask("app.test", from)
	}
	next = func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusNotFound)
		_, err := io.Copy(w, struct{ io.Reader }{strings.NewReader("no")})
		return err
	}
	_ = ask("app.test", visitor)
	next = func(w http.ResponseWriter, _ *http.Request) error {
		time.Sleep(60 * time.Millisecond)
		w.WriteHeader(http.StatusSwitchingProtocols)
		return nil
	}
	_ = ask("app.test", visitor)
	// The backend does not answer: the edge does. Of what it knows nothing about, Caddy
	// makes the answer.
	next = func(http.ResponseWriter, *http.Request) error {
		return caddyhttp.Error(http.StatusBadGateway, errors.New("refused"))
	}
	if err := ask("app.test", visitor); err != nil {
		t.Error(err)
	}
	next = func(http.ResponseWriter, *http.Request) error { return errors.New("other") }
	if ask("app.test", visitor) == nil {
		t.Error("the error got lost")
	}
	// It broke off in the middle of an answer that had begun well.
	next = func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusOK)
		return errors.New("broken pipe")
	}
	_ = ask("app.test", visitor)
	_ = ask("www.app.test", visitor)
	_ = ask("closed.test", visitor)
	if ask("unknown.test", visitor) == nil {
		t.Error("an unknown host was served")
	}
	// Held for too long.
	if err := table.Hold("app.test"); err != nil {
		t.Fatal(err)
	}
	if ask("app.test", visitor) == nil {
		t.Error("a held site answered")
	}

	r := table.traffic.report()
	app := r.Hosts["app.test"]
	if want := [edgeapi.AnswerKinds]uint64{4, 0, 1, 3}; app.Answers != want || app.Bytes != 12 || app.Requests() != 8 {
		t.Errorf("app.test: %+v, want answers %v", app, want)
	}
	if app.Times[1] != 1 || app.Times[0] != 7 {
		t.Errorf("times %v", app.Times)
	}
	if www := r.Hosts["www.app.test"]; www.Answers != [edgeapi.AnswerKinds]uint64{0, 1, 0, 0} {
		t.Errorf("www.app.test: %+v", www)
	}
	if len(r.Hosts) != 2 || r.Started == 0 {
		t.Errorf("report %+v", r)
	}
	// Nothing about visitors is in it.
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "198.51") || strings.Contains(string(b), "secret") || strings.Contains(string(b), "page") {
		t.Errorf("report %s, %v", b, err)
	}

	// A host that leaves the table takes its counts with it.
	table.Replace(routes[1:])
	if _, ok := table.traffic.report().Hosts["app.test"]; ok {
		t.Error("a host that is gone still counts")
	}
}

func TestTrafficSince(t *testing.T) {
	now := edgeapi.Traffic{Answers: [4]uint64{10, 2, 0, 1}, Times: [8]uint64{12, 0, 1}, Bytes: 100}
	before := edgeapi.Traffic{Answers: [4]uint64{7, 2, 0, 0}, Times: [8]uint64{9}, Bytes: 30}
	if d := now.Since(before); d.Answers != [4]uint64{3, 0, 0, 1} || d.Times != [8]uint64{3, 0, 1} || d.Bytes != 70 {
		t.Errorf("since %+v", d)
	}
	if d := before.Since(now); d != before {
		t.Errorf("after it began again: %+v", d)
	}
	if s := now.Add(before); s.Requests() != 22 || s.Bytes != 130 || s.Times[0] != 21 {
		t.Errorf("sum %+v", s)
	}
	for d, want := range map[time.Duration]int{0: 0, 50 * time.Millisecond: 0, 51 * time.Millisecond: 1, 5 * time.Second: 6, time.Minute: 7} {
		if got := edgeapi.TimeKind(d); got != want {
			t.Errorf("%v is in step %d, want %d", d, got, want)
		}
	}
}
