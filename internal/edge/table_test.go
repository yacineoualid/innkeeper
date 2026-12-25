// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTable(t *testing.T) {
	tb := NewTable()
	tb.Replace([]Route{{Host: "A.test", Backend: "a:1"}, {Host: "b.test", Backend: "b:1"}})
	if s := entry(tb, "a.test:443"); s == nil || s.backend != "a:1" {
		t.Fatalf("lookup(a.test:443) = %+v", s)
	}
	if tb.Has("c.test") || !tb.Has("B.TEST.") {
		t.Fatal("Has is wrong")
	}
	if err := tb.Hold("c.test"); err == nil {
		t.Fatal("Hold of an unknown host succeeded")
	}

	if err := tb.Hold("a.test"); err != nil {
		t.Fatal(err)
	}
	if err := tb.Hold("a.test"); err == nil {
		t.Fatal("a second Hold succeeded")
	}
	held := entry(tb, "a.test")
	if held.hold == nil {
		t.Fatal("not held")
	}
	// Replacing the table keeps the hold.
	tb.Replace([]Route{{Host: "a.test", Backend: "a:2"}, {Host: "b.test", Backend: "b:1"}})
	if s := entry(tb, "a.test"); s.hold != held.hold || s.backend != "a:2" {
		t.Fatalf("after Replace: %+v", s)
	}

	if err := tb.Release("a.test", "a:3"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held.hold:
	default:
		t.Fatal("Release did not end the hold")
	}
	if s := entry(tb, "a.test"); s.hold != nil || s.backend != "a:3" {
		t.Fatalf("after Release: %+v", s)
	}
}

func TestCheckRoutes(t *testing.T) {
	uid := uint32(100000)
	for _, c := range []struct {
		name   string
		routes []Route
		ok     bool
	}{
		{"empty table", nil, true},
		{"good", []Route{{Host: "a.test", Backend: "127.0.0.1:8080"}, {Host: "B.test.", Backend: "[::1]:80"}}, true},
		{"empty host", []Route{{Host: "", Backend: "127.0.0.1:80"}}, false},
		{"path in host", []Route{{Host: "a.test/x", Backend: "127.0.0.1:80"}}, false},
		{"same host twice", []Route{{Host: "a.test", Backend: "127.0.0.1:80"}, {Host: "A.TEST", Backend: "127.0.0.1:81"}}, false},
		{"backend without port", []Route{{Host: "a.test", Backend: "127.0.0.1"}}, false},
		{"paths", []Route{{Host: "a.test", Home: "/home/a", Root: "sites/a/public", Paths: []PathRoute{
			{Prefix: "/api", Backend: "127.0.0.1:21000", Owner: &uid}, {Prefix: "/api/v2", Backend: "127.0.0.1:21001"},
		}}}, true},
		{"an owner", []Route{{Host: "a.test", Backend: "127.0.0.1:21000", Owner: &uid}}, true},
		{"an owner without a backend", []Route{{Host: "a.test", Home: "/home/a", Root: "x", Owner: &uid}}, false},
		{"paths on a redirect", []Route{{Host: "a.test", Redirect: "b.test", Paths: []PathRoute{{Prefix: "/api", Backend: "127.0.0.1:1"}}}}, false},
		{"a prefix twice", []Route{{Host: "a.test", Backend: "127.0.0.1:1", Paths: []PathRoute{{Prefix: "/api", Backend: "127.0.0.1:2"}, {Prefix: "/api", Backend: "127.0.0.1:3"}}}}, false},
		{"a lock", []Route{{Host: "a.test", Backend: "127.0.0.1:1", Lock: strings.Repeat("0a", 32)}}, true},
		{"a lock that is not a hash", []Route{{Host: "a.test", Backend: "127.0.0.1:1", Lock: "secret"}}, false},
		{"a lock on a redirect", []Route{{Host: "a.test", Redirect: "b.test", Lock: strings.Repeat("0a", 32)}}, false},
		{"a path backend without port", []Route{{Host: "a.test", Backend: "127.0.0.1:1", Paths: []PathRoute{{Prefix: "/api", Backend: "127.0.0.1"}}}}, false},
	} {
		if err := CheckRoutes(c.routes); (err == nil) != c.ok {
			t.Errorf("%s: CheckRoutes = %v", c.name, err)
		}
	}
}

func TestRoutes(t *testing.T) {
	tb := NewTable()
	tb.Replace([]Route{{Host: "B.test", Backend: "b:1"}, {Host: "a.test.", Backend: "a:1"}})
	got := tb.Routes()
	want := []Route{{Host: "a.test", Backend: "a:1"}, {Host: "b.test", Backend: "b:1"}}
	if len(got) != 2 || !got[0].Equal(want[0]) || !got[1].Equal(want[1]) {
		t.Errorf("Routes = %v, want %v", got, want)
	}
}

func TestReplaceEndsHoldsOfRemovedHosts(t *testing.T) {
	tb := NewTable()
	tb.Replace([]Route{{Host: "a.test", Backend: "a:1"}})
	if err := tb.Hold("a.test"); err != nil {
		t.Fatal(err)
	}
	ch := entry(tb, "a.test").hold
	tb.Replace(nil)
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("the hold of a removed host did not end")
	}
}

// TestConcurrent runs readers against writers; run it with -race.
func TestConcurrent(t *testing.T) {
	tb := NewTable()
	tb.Replace([]Route{{Host: "a.test", Backend: "a:1"}})
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if s := entry(tb, "a.test"); s == nil {
						t.Error("host vanished")
						return
					}
				}
			}
		}()
	}
	for i := range 1000 {
		if i%2 == 0 {
			_ = tb.Hold("a.test")
		} else {
			_ = tb.Release("a.test", "a:2")
		}
		tb.Replace([]Route{{Host: "a.test", Backend: "a:1"}})
	}
	close(stop)
	wg.Wait()
}

// BenchmarkReplace measures a full replacement of the routing table while
// lookups run on other goroutines.
func BenchmarkReplace(b *testing.B) {
	for _, n := range []int{1_000, 10_000, 100_000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			routes := make([]Route, n)
			for i := range routes {
				routes[i] = Route{Host: fmt.Sprintf("site-%06d.test", i), Backend: "10.0.0.1:443"}
			}
			tb := NewTable()
			tb.Replace(routes)
			stop := make(chan struct{})
			var wg sync.WaitGroup
			for range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; ; i++ {
						select {
						case <-stop:
							return
						default:
						}
						tb.lookup(routes[i%n].Host)
					}
				}()
			}
			b.ResetTimer()
			for b.Loop() {
				tb.Replace(routes)
			}
			b.StopTimer()
			close(stop)
			wg.Wait()
		})
	}
}

func TestCheckPrefix(t *testing.T) {
	for _, ok := range []string{"/api", "/api/v1", "/.well-known/x", "/a-b_c~d.e", "/@user"} {
		if err := checkPrefix(ok); err != nil {
			t.Errorf("checkPrefix(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/", "api", "/api/", "/api//v1", "/api/../x", "/./api", "/a b", "/a?b", "/a#b", "/a%2f", "/a\\b", "/caf\u00e9", "/" + strings.Repeat("a", 256)} {
		if err := checkPrefix(bad); err == nil {
			t.Errorf("checkPrefix(%q) passed", bad)
		}
	}
}

// TestPathRoutes checks the longest prefix first, on whole segments, on
// the cleaned path, and the routes as the control API gives them back.
func TestPathRoutes(t *testing.T) {
	uid := uint32(100000)
	tb := NewTable()
	routes := []Route{{Host: "a.test", Home: "/home/a", Root: "sites/a/public", Paths: []PathRoute{
		{Prefix: "/api", Backend: "127.0.0.1:21000", Owner: &uid},
		{Prefix: "/api/admin", Backend: "127.0.0.1:21001"},
		{Prefix: "/ws", Backend: "127.0.0.1:21002"},
	}}}
	tb.Replace(routes)
	s := entry(tb, "a.test")
	for p, want := range map[string]string{
		"/api": "127.0.0.1:21000", "/api/": "127.0.0.1:21000", "/api/users": "127.0.0.1:21000",
		"/api/admin": "127.0.0.1:21001", "/api/admin/x": "127.0.0.1:21001", "/api/adminx": "127.0.0.1:21000",
		"/apix": "", "/": "", "": "", "/static/../api/x": "127.0.0.1:21000", "//api": "127.0.0.1:21000",
		"/api/../admin": "", "/ws/socket": "127.0.0.1:21002", "/API": "",
	} {
		got := ""
		if r := s.pathRoute(p); r != nil {
			got = r.Backend
		}
		if got != want {
			t.Errorf("path %q: backend %q, want %q", p, got, want)
		}
	}
	if r := s.pathRoute("/api/x"); r.Owner == nil || *r.Owner != uid {
		t.Errorf("owner %v", r.Owner)
	}
	got := tb.Routes()
	if len(got) != 1 || len(got[0].Paths) != 3 || got[0].Paths[0].Prefix != "/api/admin" {
		t.Errorf("Routes = %+v", got)
	}
	if !got[0].Equal(Route{Host: "a.test", Home: "/home/a", Root: "sites/a/public", Paths: got[0].Paths}) {
		t.Error("Equal")
	}
	other := uint32(100001)
	changed := got[0]
	changed.Paths = slices.Clone(got[0].Paths)
	changed.Paths[1].Owner = &other
	if got[0].Equal(changed) {
		t.Error("routes with other owners are equal")
	}
}

// entry is a host's entry in a table.
func entry(t *Table, host string) *site {
	_, s := t.lookup(host)
	return s
}
