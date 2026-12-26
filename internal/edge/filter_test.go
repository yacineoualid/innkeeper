// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
)

// TestFilter: the filter sees each request for a program, and says who gets in.
func TestFilter(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan attackfilter.Question, 20)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				for r := bufio.NewReader(c); ; {
					line, err := attackfilter.ReadLine(r, 1<<20)
					if err != nil {
						return
					}
					var q attackfilter.Question
					_ = json.Unmarshal(line, &q)
					asked <- q
					b, _ := json.Marshal(attackfilter.Answer{Attack: strings.Contains(q.URI+string(q.Body), "evil"), Busy: strings.Contains(q.URI, "busy")})
					_, _ = c.Write(append(b, '\n'))
				}
			}()
		}
	}()
	table := NewTable()
	rules := func(m siterules.Mode) *edgeapi.Rules {
		return &edgeapi.Rules{Rules: siterules.Rules{Filter: siterules.Filter{Mode: m, Exceptions: []siterules.Exception{{Rule: 942100, Path: "/a"}}}}, Site: "s1", Project: "alice", WordPress: true}
	}
	routes := []Route{
		{Host: "no.test", Backend: "127.0.0.1:1", Rules: rules(siterules.Refuse)}, {Host: "tell.test", Backend: "127.0.0.1:1", Rules: rules(siterules.Tell)}, {Host: "off.test", Backend: "127.0.0.1:1"},
	}
	if err := CheckRoutes(routes); err != nil {
		t.Fatal(err)
	}
	table.Replace(routes)
	h := &Handler{MaxHold: caddy.Duration(1e9), app: &App{sh: &shared{table: table, filter: attackfilter.NewClient(socket)}}}
	site := caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, "site "+string(b[:min(len(b), 5)])+" "+string(b[max(0, len(b)-5):]))
		return err
	})
	ask := func(method, url, body string, head ...string) (int, string) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, "https://"+url, strings.NewReader(body))
		r.RemoteAddr = "[2001:db8::7]:4711"
		r.Header.Set("Cookie", keyCookie+"=x; a=b")
		for i := 0; i < len(head); i += 2 {
			r.Header.Add(head[i], head[i+1])
		}
		r = r.WithContext(context.WithValue(r.Context(), caddyhttp.VarsCtxKey, map[string]any{}))
		w := httptest.NewRecorder()
		if err := h.ServeHTTP(recorder{w}, r, site); err != nil {
			var he caddyhttp.HandlerError // of which Caddy makes the answer
			if !errors.As(err, &he) {
				t.Errorf("%s %s: %v", method, url, err)
			}
			return he.StatusCode, ""
		}
		return w.Code, w.Body.String()
	}
	long := "start" + strings.Repeat("x", attackfilter.MaxBody) + "evil end"
	for _, tc := range []struct {
		method, url, body string
		head              []string
		status            int
		says              string
		looked            bool
	}{
		{"GET", "no.test/", "", nil, 200, "site", true},
		{"GET", "no.test/?q=evil", "", nil, 403, "", true},
		{"POST", "no.test/", "is evil", nil, 403, "", true},
		{"POST", "no.test/busy", "", nil, 503, "", true},
		// What comes after the beginning is not looked at, and the site gets all of it.
		{"POST", "no.test/", long, nil, 200, "site start l end", true},
		{"GET", "no.test/", "", []string{"X-A", strings.Repeat("x", maxHead)}, 431, "", false},
		{"GET", "tell.test/?q=evil", "", nil, 200, "site", true},
		{"GET", "tell.test/", "", []string{"X-A", strings.Repeat("x", maxHead)}, 200, "site", false},
		{"GET", "off.test/?q=evil", "", nil, 200, "site", false},
	} {
		status, says := ask(tc.method, tc.url, tc.body, tc.head...)
		if status != tc.status || !strings.HasPrefix(says, tc.says) || (len(asked) > 0) != tc.looked {
			t.Errorf("%s %s: %d %q, looked at %t", tc.method, tc.url, status, says, len(asked) > 0)
		}
		for len(asked) > 0 {
			q := <-asked
			if q.Site != "s1" || q.Project != "alice" || !q.WordPress || q.From != "2001:db8::7" || len(q.Exceptions) != 1 || q.Refuse != strings.HasPrefix(tc.url, "no.") || len(q.Body) != min(len(tc.body), attackfilter.MaxBody) {
				t.Errorf("asked %.300v", q)
			}
			for _, l := range q.Head {
				if strings.Contains(l.Value, keyCookie) {
					t.Errorf("the filter sees the key of a closed site: %+v", l)
				}
			}
		}
	}
	// Without the filter, the site goes on.
	_ = l.Close()
	h.app.sh.filter = attackfilter.NewClient(socket)
	if status, says := ask("POST", "no.test/?q=evil", "body!"); status != 200 || says != "site body! body!" {
		t.Errorf("without a filter: %d %q", status, says)
	}
}
