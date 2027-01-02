// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/pagelook"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

// Updates that are tried in a copy of a site (ADR-0088). The job goes in rounds: some of the updates are made, and the pages that matter
// are looked at. If nothing is worse, they stay, and the next ones come on top. If something is, the copy goes back, and each half of them
// is tried, until it is one alone. All of it is kept on disk, and goes on after a restart of the agent.

const (
	jobTry = "try"
	// maxPaths is how many pages somebody can name.
	maxPaths = 10
)

// What became of an update that was tried.
const (
	triedWaiting = "waiting"
	triedGood    = "good"
	triedWorse   = "worse"
	triedFailed  = "failed"
)

// Kinds of what can be updated.
const (
	kindCore   = "core"
	kindPlugin = "plugin"
	kindTheme  = "theme"
)

// wordPressPages asks a WordPress which of its pages matter, as the reader asks what it is.
const wordPressPages = `set -uo pipefail
exec 3>&1 1>/dev/null
echo "$WP_MARK" >&3
cd -- "$WP_ROOT" || exit
export WP_CLI_CACHE_DIR=/tmp/wp-cli WP_CLI_PACKAGES_DIR=/tmp/wp-cli-packages WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1
timeout --kill-after=1 30 php -d memory_limit=512M -d display_errors=0 "$WP_CLI" --path="$PWD" --no-color eval-file "${WP_SHARE:-/usr/share/innkeeper/wordpress}/pages.php" >&3
`

// tryState is how far the trying is.
type tryState struct {
	Paths   []string    `json:"paths,omitempty"`
	Updates []triedItem `json:"updates"`
	// Todo are the groups that are left, by their places in Updates. The first one is being tried.
	Todo   [][]int         `json:"todo,omitempty"`
	Pages  pagelook.Pages  `json:"pages,omitzero"`
	Before []pagelook.Seen `json:"before,omitempty"`
	// After is how long each page took with what is good so far.
	After []int64 `json:"after,omitempty"`
}

type triedItem struct {
	Kind    string      `json:"kind"`
	Name    string      `json:"name,omitempty"`
	Title   string      `json:"title,omitempty"`
	From    string      `json:"from,omitempty"`
	To      string      `json:"to,omitempty"`
	State   string      `json:"state"`
	Problem string      `json:"problem,omitempty"`
	Worse   []worsePage `json:"worse,omitempty"`
}

type worsePage struct {
	Path   string           `json:"path"`
	Title  string           `json:"title"`
	Faults []pagelook.Fault `json:"faults"`
}

// sitePath is a page that somebody has named: a path of the site, with a query at most.
var sitePath = regexp.MustCompile(`^/[^\x00-\x20"'<>\\#\x7f]{0,300}$`)

// checkTry says what the trying begins with, or why it cannot.
func (w *wordPress) checkTry(spec *agentv1.SiteSpec, r *agentv1.WordPressTry) (*tryState, string) {
	if spec.GetCopy() == nil || spec.GetCopy().GetMadeAt() == nil {
		return nil, "updates are tried in a copy only, once that is there"
	}
	if r.GetUpdate().GetTranslations() && !r.GetUpdate().GetCore() && len(r.GetUpdate().GetPlugins())+len(r.GetUpdate().GetThemes()) == 0 {
		return nil, "translations are not tried"
	}
	if bad := checkUpdate(r.GetUpdate()); bad != "" {
		return nil, bad
	}
	if len(r.GetPaths()) > maxPaths {
		return nil, "too many pages were named"
	}
	for _, p := range r.GetPaths() {
		if !sitePath.MatchString(p) {
			return nil, "a page was named that cannot be one"
		}
	}
	out := &tryState{Paths: r.GetPaths()}
	if r.GetUpdate().GetCore() {
		out.Updates = append(out.Updates, triedItem{Kind: kindCore, Title: "WordPress", State: triedWaiting})
	}
	for _, n := range r.GetUpdate().GetPlugins() {
		out.Updates = append(out.Updates, triedItem{Kind: kindPlugin, Name: n, Title: n, State: triedWaiting})
	}
	for _, n := range r.GetUpdate().GetThemes() {
		out.Updates = append(out.Updates, triedItem{Kind: kindTheme, Name: n, Title: n, State: triedWaiting})
	}
	return out, ""
}

// lookAtPages looks at a site's pages as the edge would.
func lookAtPages(ctx context.Context, host string, p pagelook.Pages, after bool) []pagelook.Seen {
	return pagelook.Looker{Addr: webstack.ApacheAddr, Host: host, Agent: "innkeeper-agent WordPress check"}.Look(ctx, p, after)
}

// versions are those of all that a WordPress has, by kind and name, and its titles.
func (w *wordPress) versions(ctx context.Context, spec *agentv1.SiteSpec) (map[string]*agentv1.WordPressExtension, error) {
	ctx, cancel := context.WithTimeout(ctx, wordPressReadTime)
	defer cancel()
	out, err := w.ask(ctx, spec, wordPressReader, nil)
	if err != nil {
		return nil, err
	}
	var says wordPressSays
	if err := json.Unmarshal(out, &says); err != nil {
		return nil, errors.New("its own code changes what it says")
	}
	m := says.message()
	all := map[string]*agentv1.WordPressExtension{kindCore + " ": {Title: "WordPress", Version: m.GetVersion(), NewVersion: m.GetNewVersion()}}
	for _, p := range m.GetPlugins() {
		all[kindPlugin+" "+p.GetName()] = p
	}
	for _, t := range m.GetThemes() {
		all[kindTheme+" "+t.GetName()] = t
	}
	return all, nil
}

// pagesOf asks a copy which of its pages matter. One that does not say has its home page.
func (w *wordPress) pagesOf(ctx context.Context, spec *agentv1.SiteSpec, paths []string) pagelook.Pages {
	ctx, cancel := context.WithTimeout(ctx, wordPressReadTime)
	defer cancel()
	out, err := w.ask(ctx, spec, wordPressPages, map[string]string{"IK_PATHS": strings.Join(paths, "\n"), "IK_INSIDE": "yes"})
	var p pagelook.Pages
	if err == nil {
		err = json.Unmarshal(out, &p)
	}
	if err != nil {
		w.log.Info("a WordPress does not say which of its pages matter", "site", siteKey(spec), "error", err)
		p = pagelook.Pages{}
	}
	// Its own code may have said anything.
	p.Pages = slices.DeleteFunc(p.Pages, func(pg pagelook.Page) bool { return !sitePath.MatchString(pg.Path) })
	for i := range p.Pages {
		p.Pages[i].Title = cmp.Or(clean(p.Pages[i].Title, 100), p.Pages[i].Path)
	}
	if p.Add != "" && !sitePath.MatchString(p.Add) {
		p.Add = ""
	}
	if len(p.Inside) > 10 {
		p.Inside = nil
	}
	p.Pages = p.Pages[:min(len(p.Pages), pagelook.MaxPages)]
	if len(p.Pages) == 0 {
		p.Pages = []pagelook.Page{{Path: "/", Title: "Home"}}
	}
	return p
}

// stepTry does a phase of the trying, and sets the next.
func (w *wordPress) stepTry(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	switch st.Phase {
	case phaseBefore:
		return w.tryBefore(ctx, spec, st)
	case phaseChange:
		t := st.Try
		if len(t.Todo) == 0 {
			w.end(st, "succeeded", "")
			return nil
		}
		if err := w.update(st, func() { st.Env, st.Message = t.env(t.Todo[0]), t.saying(t.Todo[0]) }); err != nil {
			return err
		}
		problem, err := w.runJob(ctx, spec, st, jobUpdate)
		if err != nil {
			return err
		}
		return w.update(st, func() {
			st.Problem, st.Phase, st.Asked, st.Tries, st.Message = problem, phaseAfter, time.Time{}, 0, "Looking at the pages again."
		})
	case phaseAfter:
		return w.tryAfter(ctx, spec, st)
	case phaseBack:
		return w.tryBack(ctx, spec, st)
	}
	return fmt.Errorf("unknown phase %q", st.Phase)
}

// tryBefore sees what there is, and how the pages are.
func (w *wordPress) tryBefore(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	if err := w.update(st, func() { st.Message = "Looking at the pages that matter." }); err != nil {
		return err
	}
	there, err := w.versions(ctx, spec)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		w.end(st, "failed", "The copy did not say what it runs: "+ended(clean(oneLine(err), 300)))
		return nil
	}
	items := slices.Clone(st.Try.Updates)
	var todo []int
	for i := range items {
		x := there[items[i].Kind+" "+items[i].Name]
		if x == nil || x.GetNewVersion() == "" {
			items[i].State, items[i].Problem = triedFailed, "There is no update for it any more."
			continue
		}
		items[i].Title, items[i].From, items[i].To = cmp.Or(x.GetTitle(), items[i].Title), x.GetVersion(), x.GetNewVersion()
		todo = append(todo, i)
	}
	pages := w.pagesOf(ctx, spec, st.Try.Paths)
	hosts := servingHosts(spec)
	if len(hosts) == 0 {
		w.end(st, "failed", "The copy has no address.")
		return nil
	}
	before := w.lookAt(ctx, hosts[0], pages, false)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !slices.ContainsFunc(before, func(s pagelook.Seen) bool { return s.Status >= 200 && s.Status < 400 }) {
		w.end(st, "failed", "None of the site's pages works, so nobody can say whether an update makes it worse.")
		return nil
	}
	return w.update(st, func() {
		st.Try.Updates, st.Try.Pages, st.Try.Before, st.Phase = items, pages, before, phaseChange
		if len(todo) > 0 {
			st.Try.Todo = [][]int{todo}
		}
	})
}

// env is what the script gets to make some of the updates.
func (t *tryState) env(group []int) map[string]string {
	env := map[string]string{"WP_CORE": yes(false), "WP_TRANSLATIONS": yes(false)}
	var plugins, themes []string
	for _, i := range group {
		switch u := t.Updates[i]; u.Kind {
		case kindCore:
			env["WP_CORE"] = yes(true)
		case kindPlugin:
			plugins = append(plugins, u.Name)
		case kindTheme:
			themes = append(themes, u.Name)
		}
	}
	env["WP_PLUGINS"], env["WP_THEMES"] = strings.Join(plugins, " "), strings.Join(themes, " ")
	return env
}

// saying is what the panel shows while a group is tried.
func (t *tryState) saying(group []int) string {
	if len(group) == len(t.Updates) && len(group) > 1 {
		return "Trying all of the updates together."
	}
	if len(group) == 1 {
		u := t.Updates[group[0]]
		return "Trying " + u.Title + " " + u.To + "."
	}
	return fmt.Sprintf("Trying %d of the updates.", len(group))
}

// tryAfter says what came of a group, and what is next.
func (w *wordPress) tryAfter(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	pause(ctx, w.settle)
	t := st.Try
	hosts := servingHosts(spec)
	if len(hosts) == 0 {
		w.end(st, "failed", "The copy has no address.")
		return nil
	}
	seen := w.lookAt(ctx, hosts[0], t.Pages, true)
	there, readErr := w.versions(ctx, spec) // a site that is broken may not say it
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var worse []worsePage
	for i, p := range t.Pages.Pages {
		if f := pagelook.Worse(p.Kind, t.Before[i], seen[i]); len(f) > 0 {
			worse = append(worse, worsePage{Path: p.Path, Title: p.Title, Faults: f})
		}
	}
	group, rest := t.Todo[0], t.Todo[1:]
	items := slices.Clone(t.Updates)
	if len(worse) == 0 {
		for _, i := range group {
			now := there[items[i].Kind+" "+items[i].Name].GetVersion()
			switch {
			case readErr != nil || now == items[i].From:
				items[i].State, items[i].Problem = triedFailed, cmp.Or(st.Problem, "It could not be updated.")
			default:
				items[i].State, items[i].To = triedGood, now
			}
		}
		after := make([]int64, len(seen))
		for i := range seen {
			after[i] = seen[i].Ms
		}
		return w.update(st, func() { t.Updates, t.Todo, t.After, st.Problem, st.Phase = items, rest, after, "", phaseChange })
	}
	if len(group) > 1 {
		half := (len(group) + 1) / 2
		next := append([][]int{group[:half], group[half:]}, rest...)
		return w.update(st, func() {
			t.Todo, st.Problem, st.Phase, st.Message = next, "", phaseBack, "Something is worse. Going back, to find out which update it is."
		})
	}
	items[group[0]].State, items[group[0]].Worse = triedWorse, worse
	return w.update(st, func() {
		t.Updates, t.Todo, st.Problem = items, rest, ""
		// Nobody needs the copy any more once there is nothing left to try.
		st.Phase, st.Message = phaseChange, ""
		if len(rest) > 0 {
			st.Phase, st.Message = phaseBack, "Going back, to try the others."
		}
	})
}

// tryBack has the copy be as before the last group. Its web server is closed meanwhile, as for any undo.
func (w *wordPress) tryBack(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	closed := w.procs.path(webstack.ClosedFile(st.Account, st.Site))
	if err := os.MkdirAll(filepath.Dir(closed), 0o755); err != nil { //nolint:gosec // Apache looks in it
		return err
	}
	if err := writeFileMode(closed, nil, 0o644); err != nil {
		return err
	}
	problem, err := w.runJob(ctx, spec, st, jobUndo)
	if err != nil {
		if errors.Is(err, errForgotten) {
			_ = os.Remove(closed)
		}
		return err
	}
	if problem != "" {
		w.end(st, "failed", "The copy could not go back: "+problem)
		return nil // it stays closed: it has no database
	}
	if err := os.Remove(closed); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return w.update(st, func() { st.Phase, st.Asked, st.Tries = phaseChange, time.Time{}, 0 })
}

// message is what came of the trying so far.
func (t *tryState) message() *agentv1.WordPressTried {
	if t == nil {
		return nil
	}
	out := &agentv1.WordPressTried{}
	for _, u := range t.Updates {
		m := &agentv1.WordPressTriedUpdate{Kind: u.Kind, Name: u.Name, Title: u.Title, From: u.From, To: u.To, State: u.State, Problem: u.Problem}
		for _, p := range u.Worse {
			m.Worse = append(m.Worse, p.message())
		}
		out.Updates = append(out.Updates, m)
	}
	for i, p := range t.Pages.Pages {
		m := &agentv1.WordPressTriedPage{Path: p.Path, Title: p.Title, Kind: clean(p.Kind, 10)}
		if i < len(t.Before) {
			m.MsBefore, m.FailedBefore = count(t.Before[i].Ms), t.Before[i].Status < 200 || t.Before[i].Status >= 400
		}
		if i < len(t.After) {
			m.MsAfter = count(t.After[i])
		}
		out.Pages = append(out.Pages, m)
	}
	return out
}

func (p worsePage) message() *agentv1.WordPressWorsePage {
	out := &agentv1.WordPressWorsePage{Path: p.Path, Title: p.Title}
	for _, f := range p.Faults {
		m := &agentv1.WordPressFault{What: f.What, Was: count(int64(f.Was)), Is: count(int64(f.Is))}
		for _, n := range f.Names {
			m.Names = append(m.Names, clean(n, 200))
		}
		out.Faults = append(out.Faults, m)
	}
	return out
}

func count(n int64) uint32 { return uint32(min(max(n, 0), 1<<31)) } //nolint:gosec // it fits

// An update of the live site can look at more than its home page, and take only what was tried.

// triedVersion is what versions look like.
var triedVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_~-]{0,39}$`)

// checkCareful says what an update of a live site gets for what was tried before, or why it cannot be.
func checkCareful(u *agentv1.WordPressUpdate) (tried string, pages []pagelook.Page, bad string) {
	var lines []string
	if len(u.GetTried()) > maxExtensions || len(u.GetPages()) > pagelook.MaxPages {
		return "", nil, "too much to look after was named"
	}
	for _, v := range u.GetTried() {
		switch {
		case !triedVersion.MatchString(v.GetVersion()):
			return "", nil, "a version was named that cannot be one"
		case v.GetKind() == kindCore && v.GetName() == "":
			lines = append(lines, kindCore+" "+v.GetVersion())
		case (v.GetKind() == kindPlugin || v.GetKind() == kindTheme) && extensionName.MatchString(v.GetName()):
			lines = append(lines, v.GetKind()+" "+v.GetName()+" "+v.GetVersion())
		default:
			return "", nil, "a plugin or theme has a name that cannot be used"
		}
	}
	for _, p := range u.GetPages() {
		if !sitePath.MatchString(p) {
			return "", nil, "a page was named that cannot be one"
		}
		pages = append(pages, pagelook.Page{Path: p, Title: p})
	}
	return strings.Join(lines, "\n"), pages, ""
}

// brokenPages says which of a live site's pages works no longer, in words, or "".
func brokenPages(pages []pagelook.Page, was, is []pagelook.Seen) string {
	var out []string
	for i := range pages {
		for _, f := range pagelook.Broke(was[i], is[i]) {
			switch {
			case f.What == pagelook.Fails && f.Is > 0:
				out = append(out, fmt.Sprintf("the page %s answered %d %s", pages[i].Path, f.Is, http.StatusText(f.Is)))
			case f.What == pagelook.Fails && len(f.Names) > 0:
				out = append(out, "the page "+pages[i].Path+": "+f.Names[0])
			default:
				out = append(out, "the page "+pages[i].Path+" says "+strings.Join(f.Names, ", "))
			}
		}
	}
	if len(out) > 3 {
		out = append(out[:3], fmt.Sprintf("and so for %d more", len(out)-3))
	}
	return strings.Join(out, "; ")
}
