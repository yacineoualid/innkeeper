// SPDX-License-Identifier: AGPL-3.0-only

package keeper

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type place struct {
	t       *testing.T
	list    []byte
	status  int
	asked   []string
	headers http.Header
}

func (p *place) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.asked, p.headers = append(p.asked, strings.TrimPrefix(r.URL.Path, "/lists/")), r.Header
	etag := `"` + string(rune('a'+len(p.list)%26)) + `"`
	switch {
	case p.status != 0:
		w.WriteHeader(p.status)
	case r.URL.Path == "/lists/"+holes.File && r.Header.Get("If-None-Match") == etag:
		w.WriteHeader(http.StatusNotModified)
	case r.URL.Path == "/lists/"+holes.File:
		w.Header().Set("ETag", etag)
		_, _ = w.Write(p.list)
	case r.URL.Path == "/lists/"+holes.Signature:
		_, _ = w.Write([]byte("signed"))
	default:
		http.NotFound(w, r)
	}
}

func (p *place) make(at time.Time, plugin string) {
	p.t.Helper()
	l := &holes.List{Format: holes.Format, Made: at, Core: holes.Core{Safe: []string{"7.2"}}, Plugins: map[string]holes.Entry{plugin: {Holes: []holes.Hole{{CVE: "2026-1", In: []holes.Range{{Fixed: "2"}}}}}}}
	b, err := l.Pack()
	if err != nil {
		p.t.Fatal(err)
	}
	p.list = b
}

func TestKeeper(t *testing.T) {
	ctx := t.Context()
	st := storetest.New(t)
	now := time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC)
	p := &place{t: t}
	srv := httptest.NewServer(p)
	defer srv.Close()
	dir, forged, changed := t.TempDir(), false, 0
	cfg := Config{
		Address: srv.URL + "/lists/", Dir: dir, Client: srv.Client(), Now: func() time.Time { return now }, Changed: func() { changed++ },
		Check: func(_ context.Context, at string) error {
			a, err := os.ReadFile(filepath.Join(at, holes.File))
			b, err2 := os.ReadFile(filepath.Join(at, holes.Signature))
			if err != nil || err2 != nil || string(a) != string(p.list) || string(b) != "signed" {
				t.Errorf("not the files that were loaded: %v, %v", err, err2)
			}
			if forged {
				return errors.New("not signed")
			}
			return nil
		},
	}
	k := New(st, cfg, slog.New(slog.DiscardHandler))
	turn := func(want string) {
		t.Helper()
		p.asked = nil
		if err := k.Turn(ctx); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(p.asked, " "); got != want {
			t.Errorf("asked for %q, want %q", got, want)
		}
	}
	is := func(plugin, problem string, old bool) {
		t.Helper()
		l, err := k.List(ctx)
		if err != nil || (l == nil) != (plugin == "") || l != nil && len(l.Plugins[plugin].Holes) == 0 {
			t.Errorf("the list: %v, %+v", err, l)
		}
		s, err := k.State(ctx)
		if err != nil || !strings.Contains(s.Problem, problem) || (s.Problem == "") != (problem == "") || s.Old != old {
			t.Errorf("state %+v, %v; want %q, old %v", s, err, problem, old)
		}
	}
	const both = holes.File + " " + holes.Signature

	// Before the workflow has ever run.
	is("", "", false)
	p.status = http.StatusNotFound
	turn(holes.File)
	is("", "no list of known holes yet", false)
	turn("") // not so soon again
	now, p.status = now.Add(31*time.Minute), 0
	p.make(now.Add(-time.Hour), "tulip")
	turn(both)
	is("tulip", "", false)
	if p.headers.Get("User-Agent") != "Innkeeper" || p.headers.Get("Cookie")+p.headers.Get("Authorization")+p.headers.Get("Referer") != "" {
		t.Errorf("the question says %v", p.headers)
	}
	if left, err := os.ReadDir(filepath.Join(dir, "holes")); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}

	// It has not changed.
	turn("")
	now = now.Add(3 * time.Hour)
	turn(holes.File)
	is("tulip", "", false)

	// One that nobody signed, one that is older, and one from tomorrow's tomorrow: the one that is there stays.
	now, forged = now.Add(3*time.Hour), true
	p.make(now.Add(-time.Hour), "forged-one")
	turn(both)
	is("tulip", "no signature", false)
	now, forged = now.Add(time.Hour), false
	p.make(now.Add(-48*time.Hour), "an-older-one")
	turn(both)
	is("tulip", "older than the one", false)
	now = now.Add(time.Hour)
	p.make(now.Add(48*time.Hour), "future")
	turn(both)
	is("tulip", "clock", false)
	now, p.list = now.Add(time.Hour), []byte("no list")
	turn(both)
	is("tulip", "cannot be read", false)
	now, p.status = now.Add(time.Hour), http.StatusTooManyRequests
	turn(holes.File)
	is("tulip", "takes no more questions", false)

	// A newer one.
	now, p.status = now.Add(time.Hour), 0
	p.make(now, "rose-shop")
	turn(both)
	is("rose-shop", "", false)
	if changed != 2 {
		t.Errorf("said %d times that there is another list", changed)
	}
	// After a restart it is there at once.
	k = New(st, cfg, slog.New(slog.DiscardHandler))
	is("rose-shop", "", false)

	// Nobody is asked any more, and the list gets old.
	if _, err := st.Queries().SetUpdatesDaily(ctx, false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * 24 * time.Hour)
	turn("")
	is("rose-shop", "", true)

	srv.Close()
	if err := k.Look(ctx); err != nil {
		t.Fatal(err)
	}
	is("rose-shop", "could not be reached", true)
}

// TestSigned has no program that could check: nothing is taken without it.
func TestSigned(t *testing.T) {
	if _, err := os.Stat(Checker); err == nil {
		t.Skip("ik-update is installed here")
	}
	if err := Signed(t.Context(), t.TempDir()); err == nil {
		t.Error("a list is signed though nobody can check it")
	}
}
