// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/updater/state"
)

// machine is a server that is not there. What runs on it is a version.
type machine struct {
	u *Updater

	mu       sync.Mutex
	did      []string
	versions map[string]string // of the packages
	runs     string            // the version that runs, if it does
	started  time.Time
	main     bool
	busy     string
	free     uint64
	copies   []string
	hosts    map[string]string // to what is wrong with them

	ready        error
	install, put func() error // what else happens
}

func (m *machine) note(what string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.did = append(m.did, what)
}

func (m *machine) Packages(context.Context) (map[string]string, bool, error) {
	return maps.Clone(m.versions), m.main, nil
}
func (m *machine) Busy() (string, error)     { return m.busy, nil }
func (m *machine) Free() (uint64, error)     { return m.free, nil }
func (m *machine) Copies() ([]string, error) { return slices.Clone(m.copies), nil }

func (m *machine) Ready(_ context.Context, dir string) error {
	m.note("ready " + filepath.Base(dir))
	return m.ready
}

func (m *machine) Hosts(context.Context) ([]string, error) {
	return slices.Sorted(maps.Keys(m.hosts)), nil
}

func (m *machine) Ask(_ context.Context, host string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[host]
}

func (m *machine) Runs(_ context.Context, v string, _ bool) (time.Time, error) {
	if m.runs != v {
		return time.Time{}, errors.New("innkeeper-core.service does not run")
	}
	return m.started, nil
}

func (m *machine) to(v string) {
	for name := range m.versions {
		m.versions[name] = v
	}
	m.runs, m.started = v, m.u.now()
}

func (m *machine) Install(_ context.Context, dir string) error {
	if _, err := os.Stat(m.u.Changing); err != nil {
		m.note("nobody knows that it changes")
	}
	m.note("install " + filepath.Base(dir))
	m.to(filepath.Base(dir))
	if m.install != nil {
		return m.install()
	}
	return nil
}

func (m *machine) PutBack(_ context.Context, packages []string, main bool, dbCopy string) error {
	var names []string
	for _, p := range packages {
		names = append(names, filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p))
	}
	m.note(strings.TrimSpace("back " + strings.Join(names, " ") + " " + dbCopy))
	m.to("0.2.0")
	if m.put != nil {
		return m.put()
	}
	return nil
}

// shop has releases.
type shop struct {
	from string
	errs map[string]error
	ask  []string
}

func (s *shop) Fetch(_ context.Context, v, dir string, packages []string) ([]string, error) {
	s.ask = append(s.ask, v)
	if err := s.errs[v]; err != nil {
		return nil, err
	}
	var files []string
	for _, p := range packages {
		files = append(files, p+".deb")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return files, os.WriteFile(filepath.Join(dir, "release.json"), []byte(`{"version":"`+v+`","date":"2026-12-25","from":"`+s.from+`"}`), 0o600)
}

func setUp(t *testing.T) (*Updater, *machine, *shop) {
	t.Helper()
	dir := t.TempDir()
	m := &machine{
		main: true, free: 5 << 30, runs: "0.2.0", copies: []string{"before-update-20261201T000000-v38.dump"},
		versions: map[string]string{agentPackage: "0.2.0", edgePackage: "0.2.0", corePackage: "0.2.0"},
		hosts:    map[string]string{"panel.test": "", "shop.test": "", "sick.test": "it answered 500"},
	}
	s := &shop{from: "0.1.0", errs: map[string]error{}}
	u := &Updater{
		Dir: filepath.Join(dir, "update"), Changing: filepath.Join(dir, "run/changing"), Running: "0.2.0",
		Source: func() (fetcher, error) { return s, nil }, Server: m, Log: slog.New(slog.DiscardHandler),
		now: time.Now, limit: 300 * time.Millisecond, settle: 20 * time.Millisecond, poll: 5 * time.Millisecond,
	}
	m.u = u
	return u, m, s
}

// do updates, and returns how that ended.
func do(t *testing.T, u *Updater, v string) state.State {
	t.Helper()
	if err := Begin(u.Dir, v, u.Running); err != nil {
		t.Fatal(err)
	}
	if err := u.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	return ended(t, u)
}

func ended(t *testing.T, u *Updater) state.State {
	t.Helper()
	st, ok, err := state.Read(u.Dir)
	if err != nil || !ok || st.EndedAt == nil || st.StartedAt.IsZero() {
		t.Fatalf("the state is %+v, %v, %v", st, ok, err)
	}
	if _, err := os.Stat(u.Changing); err == nil {
		t.Error("nobody may change anything any more")
	}
	return st
}

func TestUpdate(t *testing.T) {
	u, m, s := setUp(t)
	left := filepath.Join(u.Dir, "releases/0.1.0/x")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	st := do(t, u, "0.3.0")
	if st.Result != state.Installed || st.Problem != "" || st.Version != "0.3.0" || st.Before != "0.2.0" {
		t.Errorf("it ended as %+v", st)
	}
	if want := []string{"ready 0.3.0", "install 0.3.0"}; !slices.Equal(m.did, want) {
		t.Errorf("did %q, want %q", m.did, want)
	}
	if want := []string{"0.3.0", "0.2.0"}; !slices.Equal(s.ask, want) {
		t.Errorf("loaded %q, want %q", s.ask, want)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("the release of an earlier update is still there")
	}
	if err := u.Run(t.Context()); err == nil {
		t.Error("it updated once more")
	}
}

func TestBegin(t *testing.T) {
	u, _, _ := setUp(t)
	for v, want := range map[string]string{
		"0.2.0": "not newer", "0.1.9": "not newer", "0.2.0-rc.9": "not newer", "latest": "not a version", "v0.3.0": "not a version",
		"../0.3.0": "not a version", "--help": "not a version", "": "not a version",
	} {
		if err := Begin(u.Dir, v, u.Running); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", v, err)
		}
	}
	if _, ok, _ := state.Read(u.Dir); ok {
		t.Error("it began")
	}
	u.Running = "dev"
	if err := Begin(u.Dir, "0.3.0", u.Running); err == nil || !strings.Contains(err.Error(), "not a release") {
		t.Errorf("over what is not a release: %v", err)
	}
}

// Until the installer runs, whatever is wrong ends the update, and nothing is
// changed.
func TestRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(u *Updater, m *machine, s *shop)
		want   string
	}{
		"no room":              {func(_ *Updater, m *machine, _ *shop) { m.free = 300 << 20 }, "the disk has 300 MB free"},
		"packages at work":     {func(_ *Updater, m *machine, _ *shop) { m.busy = "apt" }, "apt is at work"},
		"another version":      {func(_ *Updater, m *machine, _ *shop) { m.versions[edgePackage] = "0.1.0" }, "innkeeper-edge is of version 0.1.0"},
		"a forged signature":   {func(_ *Updater, _ *machine, s *shop) { s.errs["0.3.0"] = errors.New("the signature is not") }, "the signature is not"},
		"no way back":          {func(_ *Updater, _ *machine, s *shop) { s.errs["0.2.0"] = errors.New("not found") }, "no way back: not found"},
		"too old":              {func(_ *Updater, _ *machine, s *shop) { s.from = "0.2.1" }, "over 0.2.1 or later"},
		"the installer's word": {func(_ *Updater, m *machine, _ *shop) { m.ready = errors.New("the clock is wrong") }, "the clock is wrong"},
		"its settings": {func(u *Updater, _ *machine, _ *shop) {
			u.Source = func() (fetcher, error) { return nil, errors.New("must be a file") }
		}, "must be a file"},
	} {
		t.Run(name, func(t *testing.T) {
			u, m, s := setUp(t)
			tt.change(u, m, s)
			st := do(t, u, "0.3.0")
			if st.Result != state.Refused || !strings.Contains(st.Problem, tt.want) {
				t.Errorf("it ended as %+v", st)
			}
			if slices.ContainsFunc(m.did, func(d string) bool { return !strings.HasPrefix(d, "ready") }) || m.runs != "0.2.0" {
				t.Errorf("did %q", m.did)
			}
		})
	}
}

func TestBack(t *testing.T) {
	const old = "back 0.2.0/innkeeper.deb 0.2.0/innkeeper-agent.deb 0.2.0/innkeeper-edge.deb"
	for name, tt := range map[string]struct {
		change func(m *machine)
		did    string // the way back
		result state.Result
		want   []string // in the problem
	}{
		"the installer fails": {
			func(m *machine) { m.install = func() error { return errors.New("bash failed") } },
			old, state.WentBack,
			[]string{"bash failed"},
		},
		"it does not start, and has changed the database": {
			func(m *machine) {
				m.install = func() error {
					m.runs = ""
					m.copies = append(m.copies, "before-update-20261225T100000-v39.dump", "before-update-20261225T100005-v40.dump", "before-update-20261225T100010-v40.dump")
					return nil
				}
			},
			old + " before-update-20261225T100000-v39.dump", state.WentBack,
			[]string{"innkeeper-core.service does not run"},
		},
		"a site is gone": {
			func(m *machine) {
				m.install = func() error { m.hosts["shop.test"] = "it answered 502"; return nil }
				m.put = func() error { m.hosts["shop.test"] = ""; return nil }
			},
			old, state.WentBack,
			[]string{"shop.test answered before the update, and does not now: it answered 502"},
		},
		"there is no way back either": {
			func(m *machine) {
				m.install = func() error { m.runs = ""; return nil }
				m.put = func() error { return errors.New("apt-get failed") }
			},
			old, state.Broken,
			[]string{"innkeeper-core.service does not run", "Going back to 0.2.0 did not go well either: apt-get failed"},
		},
		"the version before does not run any more": {
			func(m *machine) {
				m.install = func() error { m.runs = ""; return nil }
				m.put = func() error { m.runs = ""; return nil }
			},
			old, state.Broken,
			[]string{"did not go well either: innkeeper-core.service does not run"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			u, m, _ := setUp(t)
			tt.change(m)
			st := do(t, u, "0.3.0")
			if st.Result != tt.result {
				t.Errorf("it ended as %+v", st)
			}
			for _, w := range tt.want {
				if !strings.Contains(st.Problem, w) {
					t.Errorf("the problem is %q, without %q", st.Problem, w)
				}
			}
			if len(m.did) != 3 || m.did[2] != tt.did {
				t.Errorf("did %q, want %q", m.did, tt.did)
			}
		})
	}
}

// A site that answers a little later is fine, and one that did not answer
// before does not count.
func TestSlowSite(t *testing.T) {
	u, m, _ := setUp(t)
	m.install = func() error {
		m.hosts["shop.test"] = "it answered 502"
		time.AfterFunc(100*time.Millisecond, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.hosts["shop.test"] = ""
		})
		return nil
	}
	if st := do(t, u, "0.3.0"); st.Result != state.Installed {
		t.Errorf("it ended as %+v", st)
	}
}

// The control plane or the agent starts again and again: each time for less
// than it has to run.
func TestRestartsAgainAndAgain(t *testing.T) {
	u, m, _ := setUp(t)
	u.settle = 50 * time.Millisecond
	u.Server = &restless{machine: m}
	if st := do(t, u, "0.3.0"); st.Result != state.WentBack || !strings.Contains(st.Problem, "only just now") {
		t.Errorf("it ended as %+v", st)
	}
}

type restless struct{ *machine }

func (r *restless) Runs(ctx context.Context, v string, main bool) (time.Time, error) {
	at, err := r.machine.Runs(ctx, v, main)
	if v == "0.3.0" && err == nil {
		at = r.u.now() // it connected only now
	}
	return at, err
}

// The server is turned off during an update.
func TestGoesOn(t *testing.T) {
	stop := func(t *testing.T, u *Updater, m *machine, at func(cancel func())) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		at(cancel)
		if err := Begin(u.Dir, "0.3.0", u.Running); err != nil {
			t.Fatal(err)
		}
		if err := u.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("it ended with %v", err)
		}
		m.did = nil
		if err := os.RemoveAll(filepath.Dir(u.Changing)); err != nil { // as it is in /run
			t.Fatal(err)
		}
	}
	t.Run("before it changed anything", func(t *testing.T) {
		u, m, s := setUp(t)
		stop(t, u, m, func(cancel func()) {
			u.Source = func() (fetcher, error) { cancel(); return nil, context.Canceled }
		})
		u.Source = func() (fetcher, error) { return s, nil }
		if err := u.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := ended(t, u); st.Result != state.Installed {
			t.Errorf("it ended as %+v", st)
		}
	})
	t.Run("while it was installed", func(t *testing.T) {
		u, m, _ := setUp(t)
		stop(t, u, m, func(cancel func()) { m.install = func() error { cancel(); return errors.New("killed") } })
		if err := u.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := ended(t, u); st.Result != state.WentBack || !strings.Contains(st.Problem, "turned off") || len(m.did) != 1 || m.runs != "0.2.0" {
			t.Errorf("it ended as %+v, and did %q", st, m.did)
		}
	})
	t.Run("while it was looked at", func(t *testing.T) {
		u, m, _ := setUp(t)
		stop(t, u, m, func(cancel func()) {
			m.install = func() error { time.AfterFunc(10*time.Millisecond, cancel); return nil }
		})
		if err := u.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := ended(t, u); st.Result != state.Installed || len(m.did) != 0 {
			t.Errorf("it ended as %+v, and did %q", st, m.did)
		}
	})
	t.Run("and what was before is not known", func(t *testing.T) {
		u, m, _ := setUp(t)
		stop(t, u, m, func(cancel func()) { m.install = func() error { cancel(); return errors.New("killed") } })
		if err := os.Remove(filepath.Join(u.Dir, beforeFile)); err != nil {
			t.Fatal(err)
		}
		if err := u.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := ended(t, u); st.Result != state.Broken {
			t.Errorf("it ended as %+v", st)
		}
	})
}

func TestFirstCopy(t *testing.T) {
	earlier := []string{"before-update-20261201T000000-v30.dump"}
	for want, now := range map[string][]string{
		"": append([]string{"before-restore-20261225T000000-v20.dump", "x", "before-update-20261225T000000-v1.dump; reboot"}, earlier...),
		"before-update-20261225T000001-v39.dump": append([]string{
			"before-update-20261225T000000-v39.dump", "before-update-20261225T000001-v39.dump", "before-update-20261225T000002-v41.dump",
		}, earlier...),
	} {
		if got := firstCopy(now, earlier); got != want {
			t.Errorf("of %q it is %q, want %q", now, got, want)
		}
	}
}
