// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/corazawaf/coraza/v3"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
	"github.com/yacineoualid/innkeeper/internal/filterlist"
)

const siteOne = "3c20756f-fe5e-465e-83f7-e7a49e061303"

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestServer(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	start := func() (*Server, func()) {
		var c net.ListenConfig
		l, err := c.Listen(t.Context(), "unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		s, done := NewServer(dir, quiet()), make(chan error)
		go func() { done <- s.Serve(ctx, l) }()
		return s, func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	client := attackfilter.NewClient(socket)
	attack := request("GET /?id=1%27%20UNION%20SELECT%20user_pass%20FROM%20wp_users--", "")
	attack.Site, attack.Refuse = siteOne, true
	if _, err := client.Ask(t.Context(), attack); !errors.Is(err, attackfilter.ErrNotThere) {
		t.Errorf("without a filter: %v", err)
	}
	_, stop := start()
	for q, want := range map[*attackfilter.Question]attackfilter.Answer{request("GET /", ""): {}, attack: {Attack: true}} {
		for range 2 {
			if got, err := client.Ask(t.Context(), q); err != nil || got != want {
				t.Errorf("%s: %+v, %v", q.URI, got, err)
			}
		}
	}
	stop()
	list, err := filterlist.Read(dir, siteOne, time.Now())
	if err != nil || len(list) != 1 || list[0].Times != 2 || !list[0].Refused || list[0].Path != "/" || list[0].From != "198.51.100.7" || list[0].Found[0].Where != "field id" {
		t.Fatalf("the list %+v, %v", list, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, siteOne+".json")); strings.Contains(string(b), "UNION") {
		t.Errorf("what was sent is kept: %s", b)
	}
	// It starts again, and the connections that were kept are of no use.
	s, stop := start()
	defer stop()
	if got, err := client.Ask(t.Context(), attack); err != nil || !got.Attack {
		t.Errorf("after a start: %+v, %v", got, err)
	}
	_ = s.Lists.Flush()
	if list, err = filterlist.Read(dir, siteOne, time.Now()); err != nil || list[0].Times != 3 {
		t.Errorf("the list goes on: %+v, %v", list, err)
	}
}

// TestPlaces: a project's requests wait for each other, and nobody else's do.
func TestPlaces(t *testing.T) {
	s := NewServer(t.TempDir(), quiet())
	s.work, s.wait = make(chan struct{}, 3), 20*time.Millisecond
	var leave []func()
	for range perProject {
		l, err := s.enter(t.Context(), "one")
		if err != nil {
			t.Fatal(err)
		}
		leave = append(leave, l)
	}
	if a := s.answer(t.Context(), &attackfilter.Question{Project: "one"}); !a.Busy {
		t.Error("one more has a place")
	}
	other, err := s.enter(t.Context(), "two")
	if err != nil {
		t.Fatalf("another project waits: %v", err)
	}
	if _, err := s.enter(t.Context(), "three"); err == nil {
		t.Error("there are more than processors")
	}
	leave = append(leave, other)
	for _, l := range leave {
		l()
	}
	if len(s.places) != 0 || len(s.work) != 0 {
		t.Errorf("left are %v", s.places)
	}
}

// TestFaults: a fault in the rules lets requests in, and does not end the program.
func TestFaults(t *testing.T) {
	s := NewServer(t.TempDir(), quiet())
	q := request("GET /?id=1%27%20UNION%20SELECT%201--", "")
	s.Judge.build = func(bool) (coraza.WAF, error) { return nil, errors.New("no rules") }
	if a := s.answer(t.Context(), q); a != (attackfilter.Answer{}) {
		t.Errorf("without rules: %+v", a)
	}
	s.Judge.build = func(bool) (coraza.WAF, error) { panic("a fault") }
	s.Judge.rules = map[bool]coraza.WAF{}
	func() {
		defer func() { _ = recover() }()
		if a := s.answer(t.Context(), q); a != (attackfilter.Answer{}) {
			t.Errorf("a fault: %+v", a)
		}
	}()
}

func TestLists(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	l := &Lists{Dir: t.TempDir(), Now: func() time.Time { return now }}
	q := func(uri string) *attackfilter.Question {
		return &attackfilter.Question{Site: siteOne, From: "2001:db8::1", Method: "GET", URI: uri}
	}
	found := []Finding{{Rule: 942100, Where: "field q", score: 5}}
	l.Add(q("/old"), found)
	now = now.Add(8 * 24 * time.Hour)
	for i := range filterlist.MaxEntries + 5 {
		l.Add(q("/"+strings.Repeat("x", i)), found)
	}
	l.Add(q("/"), found)
	l.Add(&attackfilter.Question{Site: "../../etc/x", From: "x"}, found)
	l.Add(q("/a\xff%00b?secret=1"), make([]Finding, 9))
	if err := l.Flush(); err != nil {
		t.Fatal(err)
	}
	got, err := filterlist.Read(l.Dir, siteOne, now)
	if err != nil || len(got) != filterlist.MaxEntries || got[0].Path != "/a?\x00b" || len(got[0].Found) != filterlist.MaxFindings || got[1].Path != "/" {
		t.Errorf("%d entries, the first %+v, %v", len(got), got[:2], err)
	}
	for range 14 {
		if err := l.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if len(l.sites) != 0 {
		t.Error("a list that nobody adds to stays in memory")
	}
	now = now.Add(time.Minute)
	l.Add(q("/"), found)
	_ = l.Flush()
	if got, err := filterlist.Read(l.Dir, siteOne, now); err != nil || len(got) != filterlist.MaxEntries {
		t.Errorf("after that, %d entries, %v", len(got), err)
	}
}
