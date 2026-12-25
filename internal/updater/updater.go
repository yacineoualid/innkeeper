// SPDX-License-Identifier: AGPL-3.0-only

// Package updater installs a newer version of Innkeeper on a server, looks
// whether all is well, and goes back if not (ADR-0033). It is ik-update, a
// program of its own: an update replaces the agent and the control plane, so
// neither can carry it out.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/updater/state"
	"github.com/yacineoualid/innkeeper/internal/updates/release"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// minFree is how much room an update needs.
const minFree = 1 << 30

// server is what an update does on a server; *Host does it.
type server interface {
	// Packages returns Innkeeper's packages that are to be replaced, with
	// their versions, and whether the control plane is among them.
	Packages(ctx context.Context) (versions map[string]string, main bool, err error)
	// Busy says which other program holds up the installation, or nothing.
	Busy() (string, error)
	// Free is how much room there is where there is the least.
	Free() (uint64, error)
	// Ready has a release's own installer look whether it can be installed.
	Ready(ctx context.Context, dir, v string) error
	// Copies are the names of the copies of the database.
	Copies() ([]string, error)
	// Hosts are the names under which this server serves something.
	Hosts(ctx context.Context) ([]string, error)
	// Ask returns what is wrong with the first page of a host, or nothing.
	Ask(ctx context.Context, host string) string
	// Runs returns since when Innkeeper runs in a version, or what does not.
	Runs(ctx context.Context, v string, main bool) (time.Time, error)
	// Install runs the installer of the release in a folder.
	Install(ctx context.Context, dir, v string) error
	// PutBack installs the packages of before, and loads a copy of the
	// database, if there is one to load.
	PutBack(ctx context.Context, packages []string, main bool, dbCopy string) error
}

// fetcher loads what an update needs of a release into a folder; *Source does.
type fetcher interface {
	Fetch(ctx context.Context, v, dir string, packages []string) (files []string, err error)
}

// Updater carries out an update.
type Updater struct {
	// Dir is state.Dir, and Changing is state.Changing.
	Dir, Changing string
	// Running is the version that this program is of, and with it the server.
	Running string
	// Source is where releases come from.
	Source func() (fetcher, error)
	Server server
	Log    *slog.Logger

	now func() time.Time
	// limit is how long the new version may take until all is well, settle how
	// long it has to run before that is looked at, and poll how often.
	limit, settle, poll time.Duration
}

// New returns what updates a host.
func New(host *Host, log *slog.Logger) *Updater {
	return &Updater{
		Dir: state.Dir, Changing: state.Changing, Running: version.Version, Server: host, Log: log,
		Source: func() (fetcher, error) {
			c, err := ReadConfig(ConfigFile, 0)
			if err != nil {
				return nil, err
			}
			return NewSource(c, KeysCache, host.PackageFile), nil
		},
		now: time.Now, limit: 2 * time.Minute, settle: 10 * time.Second, poll: time.Second,
	}
}

// Begin notes that a version is to be installed, for Run to do it. Only a
// newer version than what runs will do.
func (u *Updater) Begin(v string) error {
	if err := u.newer(v); err != nil {
		return err
	}
	if err := os.MkdirAll(u.Dir, 0o700); err != nil {
		return err
	}
	return state.Write(u.Dir, state.State{Version: v, Before: u.Running, Step: state.Look, StartedAt: u.now()})
}

func (u *Updater) newer(v string) error {
	if !version.Valid(v) {
		return fmt.Errorf("%q is not a version", v)
	}
	n, err := version.Compare(v, u.Running)
	if err != nil {
		return fmt.Errorf("this server runs %s, which is not a release: there would be no way back", u.Running)
	}
	if n <= 0 {
		return fmt.Errorf("%s is not newer than %s, which runs", v, u.Running)
	}
	return nil
}

// before is what is remembered of the server from before it was changed.
type before struct {
	Main bool `json:"main"`
	// Packages are the files with which one goes back.
	Packages []string `json:"packages"`
	Copies   []string `json:"copies"`
	// Hosts are those that answered.
	Hosts []string `json:"hosts"`
	// Since is when the change began.
	Since time.Time `json:"since"`
}

const beforeFile = "before.json"

// Run carries out what Begin noted. If the server was turned off meanwhile, it
// goes on from there. It returns an error only if there is nothing to do, or if
// it is to stop: how an update ended is in its state.
func (u *Updater) Run(ctx context.Context) error {
	st, ok, err := state.Read(u.Dir)
	if err != nil {
		return err
	}
	if !ok || st.Result != "" {
		return errors.New("there is no update to carry out")
	}
	if !st.Changed() {
		return u.install(ctx, &st)
	}
	u.Log.Info("the update was cut off, and goes on", "version", st.Version, "step", st.Step)
	var was before
	b, err := os.ReadFile(filepath.Join(u.Dir, beforeFile))
	if err == nil {
		err = json.Unmarshal(b, &was)
	}
	if err != nil {
		return u.end(&st, state.Broken, fmt.Errorf("the update was cut off, and what the server was before is not known: %w", err))
	}
	if err := u.mark(); err != nil {
		return err
	}
	if st.Step == state.Check {
		return u.check(ctx, &st, was)
	}
	return u.back(ctx, &st, was, errors.New("the server was turned off during the update"))
}

func (u *Updater) step(st *state.State, s state.Step) error {
	u.Log.Info("update", "version", st.Version, "step", s)
	st.Step = s
	return state.Write(u.Dir, *st)
}

func (u *Updater) end(st *state.State, r state.Result, why error) error {
	now := u.now()
	st.Result, st.EndedAt = r, &now
	if why != nil {
		st.Problem = why.Error()
	}
	u.Log.Info("the update ended", "version", st.Version, "result", r, "problem", st.Problem)
	return errors.Join(state.Write(u.Dir, *st), u.unmark())
}

// mark says that nothing is to be changed in Innkeeper from now on: it would
// be lost on the way back.
func (u *Updater) mark() error {
	if err := os.MkdirAll(filepath.Dir(u.Changing), 0o755); err != nil { //nolint:gosec // the control plane looks at it
		return err
	}
	return os.WriteFile(u.Changing, nil, 0o644) //nolint:gosec // the control plane looks at it
}

func (u *Updater) unmark() error {
	if err := os.Remove(u.Changing); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// install does all that changes nothing yet, and then installs the version.
func (u *Updater) install(ctx context.Context, st *state.State) error {
	was, dir, err := u.prepare(ctx, st)
	if ctx.Err() != nil {
		return ctx.Err() // it begins anew once the server is back
	}
	if err != nil {
		return u.end(st, state.Refused, err)
	}
	if err := u.mark(); err != nil {
		return u.end(st, state.Refused, err)
	}
	if err := u.step(st, state.Install); err != nil {
		return u.end(st, state.Refused, err)
	}
	if err := u.Server.Install(ctx, dir, st.Version); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return u.back(ctx, st, was, err)
	}
	return u.check(ctx, st, was)
}

func (u *Updater) prepare(ctx context.Context, st *state.State) (was before, dir string, err error) {
	if err := u.step(st, state.Look); err != nil {
		return was, "", err
	}
	if err := u.newer(st.Version); err != nil {
		return was, "", err
	}
	packages, main, err := u.Server.Packages(ctx)
	if err != nil {
		return was, "", err
	}
	names := slices.Sorted(maps.Keys(packages))
	for _, name := range names {
		if packages[name] != u.Running {
			return was, "", fmt.Errorf("the package %s is of version %s, and not of %s as this program: run the installer once by command line", name, packages[name], u.Running)
		}
	}
	free, err := u.Server.Free()
	if err != nil {
		return was, "", err
	}
	if free < minFree {
		return was, "", fmt.Errorf("the disk has %d MB free, and an update needs 1 GB", free>>20)
	}
	if who, err := u.Server.Busy(); err != nil {
		return was, "", err
	} else if who != "" {
		return was, "", fmt.Errorf("%s is at work on this server: try again in some minutes", who)
	}

	if err := u.step(st, state.Load); err != nil {
		return was, "", err
	}
	source, err := u.Source()
	if err != nil {
		return was, "", err
	}
	releases := filepath.Join(u.Dir, "releases")
	if err := onlyThese(releases, u.Running, st.Version); err != nil {
		return was, "", err
	}
	dir, old := filepath.Join(releases, st.Version), filepath.Join(releases, u.Running)
	if _, err := source.Fetch(ctx, st.Version, dir, names); err != nil {
		return was, "", err
	}
	b, err := os.ReadFile(filepath.Join(dir, release.File)) //nolint:gosec // in our own folder
	if err != nil {
		return was, "", err
	}
	r, err := release.Parse(b, st.Version)
	if err != nil {
		return was, "", err
	}
	if n, err := version.Compare(u.Running, r.From); err != nil {
		return was, "", err
	} else if n < 0 {
		return was, "", fmt.Errorf("%s can be installed over %s or later: install that first", st.Version, r.From)
	}
	files, err := source.Fetch(ctx, u.Running, old, names)
	if err != nil {
		return was, "", fmt.Errorf("without the version that runs now there is no way back: %w", err)
	}
	if err := u.Server.Ready(ctx, dir, st.Version); err != nil {
		return was, "", err
	}

	was = before{Main: main, Since: u.now()}
	for _, f := range files {
		was.Packages = append(was.Packages, filepath.Join(old, f))
	}
	if was.Copies, err = u.Server.Copies(); err != nil {
		return was, "", err
	}
	hosts, err := u.Server.Hosts(ctx)
	if err != nil {
		return was, "", err
	}
	asking, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for host, problem := range u.ask(asking, hosts) {
		if problem == "" {
			was.Hosts = append(was.Hosts, host)
		}
	}
	slices.Sort(was.Hosts)
	if b, err = json.MarshalIndent(was, "", "  "); err != nil {
		return was, "", err
	}
	return was, dir, os.WriteFile(filepath.Join(u.Dir, beforeFile), append(b, '\n'), 0o600)
}

// onlyThese removes the releases of earlier updates.
func onlyThese(releases string, keep ...string) error {
	entries, err := os.ReadDir(releases)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if !slices.Contains(keep, e.Name()) {
			if err := os.RemoveAll(filepath.Join(releases, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// ask asks hosts for their first pages, eight at once.
func (u *Updater) ask(ctx context.Context, hosts []string) map[string]string {
	type answer struct{ host, problem string }
	todo, answers := make(chan string), make(chan answer)
	for range 8 {
		go func() {
			for h := range todo {
				problem := "it was not asked"
				if ctx.Err() == nil {
					problem = u.Server.Ask(ctx, h)
				}
				answers <- answer{h, problem}
			}
		}()
	}
	go func() {
		for _, h := range hosts {
			todo <- h
		}
		close(todo)
	}()
	out := map[string]string{}
	for range hosts {
		a := <-answers
		out[a.host] = a.problem
	}
	return out
}

// check looks whether all is well in the new version, and goes back if not.
func (u *Updater) check(ctx context.Context, st *state.State, was before) error {
	if err := u.step(st, state.Check); err != nil {
		return err
	}
	err := u.well(ctx, st.Version, was)
	switch {
	case ctx.Err() != nil:
		return ctx.Err() // it is looked at again once the server is back
	case err != nil:
		return u.back(ctx, st, was, err)
	}
	return u.end(st, state.Installed, nil)
}

// back goes to the version of before.
func (u *Updater) back(ctx context.Context, st *state.State, was before, why error) error {
	st.Problem = why.Error()
	if err := u.step(st, state.Back); err != nil {
		u.Log.Error("cannot note how far the update is", "error", err) // the way back matters more
	}
	dbCopy := ""
	copies, err := u.Server.Copies()
	if err == nil {
		dbCopy = firstCopy(copies, was.Copies)
		began := u.now()
		if err = u.Server.PutBack(ctx, was.Packages, was.Main, dbCopy); err == nil {
			was.Since = began
			err = u.well(ctx, st.Before, was)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return u.end(st, state.Broken, fmt.Errorf("%w. Going back to %s did not go well either: %w", why, st.Before, err))
	}
	return u.end(st, state.WentBack, why)
}

var copyName = regexp.MustCompile(`^before-update-[0-9]{8}T[0-9]{6}-v([0-9]+)\.dump$`)

// firstCopy is the copy of the database as it was before an update: of those
// made since, the one with the oldest version. A new version that fails half-way
// through changing the database starts again, and copies what it left.
func firstCopy(now, earlier []string) string {
	best, lowest := "", 0
	for _, name := range slices.Sorted(slices.Values(now)) {
		m := copyName.FindStringSubmatch(name)
		if m == nil || slices.Contains(earlier, name) {
			continue
		}
		if v, err := strconv.Atoi(m[1]); err == nil && (best == "" || v <= lowest) {
			best, lowest = name, v
		}
	}
	return best
}

// well returns nil once all of Innkeeper runs in a version, and every site that
// answered before does so again; or after a while, what is wrong.
func (u *Updater) well(ctx context.Context, v string, was before) error {
	end := u.now().Add(u.limit)
	var since, seen time.Time // since when all runs, and which start that was
	left := was.Hosts
	for {
		started, err := u.Server.Runs(ctx, v, was.Main)
		if err == nil && started.Before(was.Since) {
			err = errors.New("the agent has not connected to the control plane yet")
		}
		switch {
		case err != nil:
			since = time.Time{}
		case since.IsZero() || !started.Equal(seen):
			since, seen = u.now(), started
			err = errors.New("it started only just now")
		case u.now().Sub(since) < u.settle:
			err = errors.New("it started only just now")
		default:
			// The agent has had time to apply what the new version does in
			// another way.
			var wrong []string
			answers := u.ask(ctx, left)
			for _, h := range left {
				if answers[h] != "" {
					wrong = append(wrong, h)
				}
			}
			if left = wrong; len(left) == 0 {
				return nil
			}
			err = fmt.Errorf("%s answered before the update, and does not now: %s", list(left), answers[left[0]])
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if u.now().After(end) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(u.poll):
		}
	}
}

// list names some hosts for people.
func list(hosts []string) string {
	if len(hosts) > 3 {
		return fmt.Sprintf("%s and %d other sites", strings.Join(hosts[:3], ", "), len(hosts)-3)
	}
	return strings.Join(hosts, ", ")
}
