// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

func TestPlaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, two := newPlaces(), &edgeapi.Places{Project: "alice", Most: 2}
		take := func(want *edgeapi.Places) *place { return p.take(t.Context(), want, 10*time.Second) }
		first, second := take(two), take(two)
		if first == nil || second == nil {
			t.Fatal("two places were not free")
		}
		// Another project's places are its own.
		if take(&edgeapi.Places{Project: "bob", Most: 1}) == nil {
			t.Error("one project's requests took another's place")
		}

		// The next two wait, and get places in their order.
		got := make(chan string, 2)
		var third, fourth *place
		go func() { third = take(two); got <- "third" }()
		synctest.Wait()
		go func() { fourth = take(two); got <- "fourth" }()
		synctest.Wait()
		time.Sleep(3 * time.Second)
		first.free()
		first.free() // only once
		if who := <-got; who != "third" || third == nil {
			t.Fatalf("%s came first, with %v", who, third)
		}
		synctest.Wait()
		if len(got) != 0 {
			t.Fatal("a place was given twice")
		}
		// An answer that has begun leaves the place to the next one.
		second.answering()
		if <-got; fourth == nil {
			t.Fatal("no place, although an answer had begun")
		}
		second.free()

		// Whoever waits too long, or leaves, takes no place with them.
		began := time.Now()
		if take(two) != nil || time.Since(began) != 10*time.Second || p.refused.Load() != 1 {
			t.Errorf("without a place: after %s, %d refused", time.Since(began), p.refused.Load())
		}
		ctx, leave := context.WithCancel(t.Context())
		gone := make(chan *place, 1)
		go func() { gone <- p.take(ctx, two, 10*time.Second) }()
		synctest.Wait()
		leave()
		if <-gone != nil || p.refused.Load() != 1 {
			t.Error("a visitor who left got a place, or counts as refused")
		}
		third.free()
		fourth.free()

		// A new number holds at once, for those who wait too.
		one := &edgeapi.Places{Project: "alice", Most: 1}
		first = take(one)
		go func() { take(one); got <- "waited" }()
		synctest.Wait()
		if take(&edgeapi.Places{Project: "alice", Most: 3}) == nil {
			t.Error("no place, though there is one more than those who had come before")
		}
		<-got

		// Projects that are gone are forgotten once nothing of them is left.
		p.keep(map[string]bool{})
		if len(p.projects) != 2 {
			t.Errorf("%d projects are known, want the two with places in use", len(p.projects))
		}
		_ = first
	})
}

func TestPlacesOfLongAnswers(t *testing.T) {
	p := newPlaces()
	want := &edgeapi.Places{Project: "alice", Most: 1}
	long := make([]*place, 0, maxSending+1)
	for range maxSending {
		one := p.take(t.Context(), want, time.Second)
		if one == nil {
			t.Fatal("a long answer kept the place")
		}
		one.answering()
		long = append(long, one)
	}
	// Besides these, one keeps its place until its answer is over.
	last := p.take(t.Context(), want, time.Second)
	last.answering()
	if p.take(t.Context(), want, 10*time.Millisecond) != nil {
		t.Errorf("more than %d long answers", maxSending+1)
	}
	last.free()
	for _, one := range long {
		one.free()
	}
	if pp := p.of("alice"); pp.asking != 0 || pp.sending != 0 {
		t.Errorf("left over: %d asking, %d sending", pp.asking, pp.sending)
	}
}

// TestEdgePlaces runs the edge before a server that all projects share, as
// Apache is, with visitors on a page that takes its time.
func TestEdgePlaces(t *testing.T) {
	if testing.Short() {
		t.Skip("runs Caddy")
	}
	var now, most atomic.Int64
	answers := make(chan struct{})
	shared := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			n := now.Add(1)
			defer now.Add(-1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			// As Apache with PHP: it does not notice that nobody waits any more.
			<-answers
		}
		_, _ = io.WriteString(w, "served "+r.Host)
	}))
	defer shared.Close()
	backend := strings.TrimPrefix(shared.URL, "http://")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, done := startEdgeWith(ctx, t, t.TempDir(), func(c *Config) { c.MaxWait = 300 * time.Millisecond })
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	alice, bob := &edgeapi.Places{Project: "alice", Most: 3}, &edgeapi.Places{Project: "bob", Most: 3}
	client := edgeapi.NewClient(c.Control)
	if err := client.PutRoutes(t.Context(), []Route{
		{Host: "shop.test", Backend: backend, Places: alice},
		{Host: "blog.test", Backend: backend, Places: alice},
		{Host: "other.test", Backend: backend, Places: bob},
	}); err != nil {
		t.Fatal(err)
	}
	// The certificates first, which take a moment.
	for _, host := range []string{"shop.test", "blog.test", "other.test"} {
		if code, body, _, err := fetch(t, c, host); code != http.StatusOK || body != "served "+host {
			t.Fatalf("%s: %d %q, %v", host, code, body, err)
		}
	}

	// Many ask for the slow page of two sites of a project, and hang up.
	for i := range 12 {
		host := []string{"shop.test", "blog.test"}[i%2]
		conn, err := tls.Dial("tcp", net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort)), &tls.Config{
			ServerName: host, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}, //nolint:gosec // the test CA
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET /slow HTTP/1.1\r\nHost: "+host+"\r\n\r\n")
		if i < 3 {
			waitUntil(t, "a slow page is asked for", func() bool { return now.Load() == int64(i+1) })
		}
		_ = conn.Close()
	}
	if code, body, _, err := fetch(t, c, "other.test"); code != http.StatusOK {
		t.Errorf("another project's site: %d %q, %v", code, body, err)
	}
	// They have gone, but the server still works for them.
	code, body, _, err := fetch(t, c, "blog.test")
	if err != nil || code != http.StatusServiceUnavailable || !strings.Contains(body, "This site is busy") {
		t.Errorf("without a free place: %d %q, %v", code, body, err)
	}
	if st, err := client.Status(t.Context()); err != nil || st.Refused != 1 {
		t.Errorf("status %+v, %v; want one refused", st, err)
	}
	close(answers)
	waitUntil(t, "the places are free again", func() bool {
		code, _, _, _ := fetch(t, c, "shop.test")
		return code == http.StatusOK
	})
	if most.Load() != 3 {
		t.Errorf("%d requests of the project at once, want 3", most.Load())
	}
}

func TestCheckPlaces(t *testing.T) {
	for _, r := range []Route{
		{Host: "a.test", Home: "/home/a", Root: "public", Places: &edgeapi.Places{Project: "a", Most: 1}},
		{Host: "a.test", Backend: "127.0.0.1:1", Places: &edgeapi.Places{Most: 1}},
		{Host: "a.test", Backend: "127.0.0.1:1", Places: &edgeapi.Places{Project: "a"}},
	} {
		if err := CheckRoutes([]Route{r}); err == nil {
			t.Errorf("%+v with places %+v was taken", r, r.Places)
		}
	}
}
