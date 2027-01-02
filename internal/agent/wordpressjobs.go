// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/pagelook"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Changes to a site's WordPress (ADR-0027, decision 8): updates, a move to
// another address, and putting back the copy that both make first. Each runs
// as a service of the account's, so it outlives a restart of the agent. The
// agent keeps on disk how far it is, asks the site for its home page before
// and after, and puts the copy back when that page works no longer.

const (
	// wordPressUnitPrefix starts the names of the units that do it:
	// innkeeper-wordpress-<account>-<site>.service.
	wordPressUnitPrefix = "innkeeper-wordpress-"
	// wordPressDir holds, by "<account>-<site>", what each service gets and
	// how far its job is.
	wordPressDir = "/etc/innkeeper/wordpress"
	// wordPressLimit is how long a change may take.
	wordPressLimit = time.Hour
	// copyLifetime is how long a copy is kept.
	copyLifetime = 7 * 24 * time.Hour
	// jobLines is how much of a job's output is shown.
	jobLines = 200
	// maxJobState is more than what is kept of a job: the text of some pages is in it while updates are tried.
	maxJobState = 4 << 20
)

// The kinds of job, as wordpress-change.sh knows them.
const (
	jobUpdate = "update"
	jobUndo   = "undo"
	jobMove   = "move"
	jobBring  = "bring" // from a copy (ADR-0087)
	jobOff    = "off"   // turns plugins off (ADR-0089)
	jobWhole  = "whole" // only asks: see reopen
)

// Where a job is.
const (
	phaseBefore = "before" // the site is about to be asked for its page
	phaseChange = "change" // the service changes it
	phaseAfter  = "after"  // the site is asked again
	phaseBack   = "back"   // the service puts the copy back
	phaseEnded  = "ended"
)

// wordPressState is a site's last job, as it is kept on disk.
type wordPressState struct {
	Account string `json:"account"`
	Site    string `json:"site"`
	Kind    string `json:"kind"`
	// Env is what the script gets besides.
	Env   map[string]string `json:"env,omitempty"`
	Phase string            `json:"phase"`
	// Asked is when the phase's service was started; zero if it was not.
	Asked time.Time `json:"asked,omitzero"`
	// Tries counts how often a service was started for the phase.
	Tries   int       `json:"tries,omitempty"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitzero"`
	// Before is what the site answered before the change.
	Before homePage `json:"before,omitzero"`
	// Problem is why the change failed, and Broken what was wrong with the
	// site afterwards.
	Problem string `json:"problem,omitempty"`
	Broken  string `json:"broken,omitempty"`
	// Runs are the invocations of the service, for its output.
	Runs  []string `json:"runs,omitempty"`
	State string   `json:"state,omitempty"`
	// Message is what a job that ended says, or one that tries updates as it goes on.
	Message string `json:"message,omitempty"`
	// Pages are looked at besides the home page, and Seen is how they were before the change (ADR-0088).
	Pages []pagelook.Page `json:"pages,omitempty"`
	Seen  []pagelook.Seen `json:"seen,omitempty"`
	Try   *tryState       `json:"try,omitempty"`

	driven bool // a goroutine goes on with it
}

func (s *wordPressState) running() bool { return s != nil && s.Phase != phaseEnded }

var jobStates = map[string]agentv1.WordPressJob_State{
	"succeeded": agentv1.WordPressJob_STATE_SUCCEEDED,
	"failed":    agentv1.WordPressJob_STATE_FAILED,
	"put back":  agentv1.WordPressJob_STATE_PUT_BACK,
}

// homePage is what a site answers for /.
type homePage struct {
	// Code is the status; 0 if there was no answer, with why in Problem.
	Code    int    `json:"code,omitempty"`
	Empty   bool   `json:"empty,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// broke says what is wrong with the page now, given how it was before, or
// "". A site that asks for a password, say, answers 401 all along; that is
// no fault of a change, and says nothing about it either.
func (h homePage) broke(before homePage) string {
	switch {
	case h.Code == 0:
		return cmp.Or(h.Problem, "the site did not answer")
	case h.Code >= http.StatusInternalServerError, h.Code >= http.StatusBadRequest && before.Code < http.StatusBadRequest:
		return fmt.Sprintf("the site answered %d %s", h.Code, http.StatusText(h.Code))
	case h.Empty && !before.Empty:
		return "the site answered with an empty page"
	}
	return ""
}

// probeWordPress asks a site for its home page as the edge would: Apache
// takes root's connections.
func probeWordPress(ctx context.Context, host string) homePage {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+webstack.ApacheAddr+"/", nil)
	if err != nil {
		return homePage{Problem: err.Error()}
	}
	req.Host = host
	req.Header.Set("User-Agent", "innkeeper-agent WordPress check")
	resp, err := healthClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return homePage{Problem: "the site did not answer within 30 seconds"}
		}
		return homePage{Problem: "the site did not answer: " + errors.Unwrap(err).Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return homePage{Code: resp.StatusCode, Empty: n == 0 && resp.StatusCode == http.StatusOK}
}

// look asks a site for its page, and again if it does not work: one slow
// answer must not undo an update.
func (w *wordPress) look(ctx context.Context, spec *agentv1.SiteSpec, before homePage) homePage {
	hosts := servingHosts(spec)
	if len(hosts) == 0 {
		return homePage{Problem: "the site has no address"}
	}
	var page homePage
	for range 3 {
		if page = w.probe(ctx, hosts[0]); page.broke(before) == "" || ctx.Err() != nil {
			break
		}
		pause(ctx, w.poll)
	}
	return page
}

// lookAtMore looks at the pages of a live site that an update should not break.
func (w *wordPress) lookAtMore(ctx context.Context, spec *agentv1.SiteSpec, pages []pagelook.Page, after bool) []pagelook.Seen {
	hosts := servingHosts(spec)
	if len(pages) == 0 || len(hosts) == 0 {
		return nil
	}
	seen := w.lookAt(ctx, hosts[0], pagelook.Pages{Pages: pages}, after)
	for i := range seen {
		seen[i] = seen[i].Brief()
	}
	return seen
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// job returns a site's last job, from disk the first time; nil if it had
// none. The caller holds mu.
func (w *wordPress) job(key string) *wordPressState {
	if st, ok := w.jobs[key]; ok {
		return st
	}
	if w.jobs == nil {
		w.jobs = map[string]*wordPressState{}
	}
	var st *wordPressState
	if b, err := readTo(w.stateFile(key), maxJobState); err == nil {
		st = &wordPressState{}
		if err := json.Unmarshal(b, st); err != nil || st.Account+"-"+st.Site != key {
			w.log.Warn("a WordPress job's state cannot be read", "site", key, "error", err)
			st = nil
		}
	}
	w.jobs[key] = st
	return st
}

// save writes a job's state. The caller holds mu.
func (w *wordPress) save(st *wordPressState) error {
	name := w.stateFile(st.Account + "-" + st.Site)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(name, b)
}

// errForgotten ends what still goes on for a site that was removed.
var errForgotten = errors.New("the site was removed")

// update changes a job's state, in memory and on disk.
func (w *wordPress) update(st *wordPressState, change func()) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.updateLocked(st, change)
}

func (w *wordPress) updateLocked(st *wordPressState, change func()) error {
	if w.jobs[st.Account+"-"+st.Site] != st {
		return errForgotten
	}
	change()
	return w.save(st)
}

// busy reports whether a job of the site goes on.
func (w *wordPress) busy(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.job(key).running()
}

// startJob begins a job; it goes on in the background.
func (w *wordPress) startJob(ctx context.Context, spec *agentv1.SiteSpec, r *agentv1.StartWordPressJobRequest) *agentv1.AgentResponse {
	st := &wordPressState{Account: spec.GetAccount(), Site: spec.GetName(), Phase: phaseBefore, Started: w.now()}
	bad := ""
	switch j := r.GetJob().(type) {
	case *agentv1.StartWordPressJobRequest_Update:
		u := j.Update
		tried, pages, why := checkCareful(u)
		bad = cmp.Or(checkUpdate(u), why)
		st.Kind, st.Pages = jobUpdate, pages
		st.Env = map[string]string{
			"WP_TRIED": tried,
			"WP_CORE":  yes(u.GetCore()), "WP_TRANSLATIONS": yes(u.GetTranslations()),
			"WP_PLUGINS": strings.Join(u.GetPlugins(), " "), "WP_THEMES": strings.Join(u.GetThemes(), " "),
		}
	case *agentv1.StartWordPressJobRequest_Move:
		bad = checkMove(spec, j.Move.GetUrl())
		st.Kind, st.Env = jobMove, map[string]string{"WP_URL": j.Move.GetUrl()}
	case *agentv1.StartWordPressJobRequest_TurnOff:
		names := j.TurnOff.GetPlugins()
		if bad = checkUpdate(&agentv1.WordPressUpdate{Plugins: names}); len(names) == 0 {
			bad = "nothing is to be turned off"
		}
		st.Kind, st.Env = jobOff, map[string]string{"WP_PLUGINS": strings.Join(names, " ")}
	case *agentv1.StartWordPressJobRequest_Bring:
		env, why := w.checkBring(spec, j.Bring)
		bad, st.Kind, st.Env = why, jobBring, env
	case *agentv1.StartWordPressJobRequest_Try:
		st.Kind = jobTry
		st.Try, bad = w.checkTry(spec, j.Try)
	case *agentv1.StartWordPressJobRequest_Undo:
		if made, err := w.copyMade(st.Account, st.Site); err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
		} else if made.IsZero() {
			return refusal(agentv1.AgentError_CODE_NOT_FOUND, "there is no copy to put back")
		}
		st.Kind, st.Phase = jobUndo, phaseBack
	default:
		bad = "this agent does not know the job; update it"
	}
	if bad != "" {
		return refusal(agentv1.AgentError_CODE_INVALID, bad)
	}
	if w.copying != nil && w.copying(ctx, st.Account, st.Site) {
		return refusal(agentv1.AgentError_CODE_INVALID, "a copy of the site is being made: change it when that is done")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	key := siteKey(spec)
	if w.job(key).running() {
		return refusal(agentv1.AgentError_CODE_INVALID, "the site's WordPress is being changed already")
	}
	if err := w.save(st); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	w.jobs[key] = st
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobResponse{}}}
}

// background goes on with the jobs, those from before a restart of the agent
// too, and removes copies that are too old.
func (w *wordPress) background(ctx context.Context) {
	if !w.procs.isRoot() || !w.procs.units.Running() {
		return
	}
	w.mu.Lock()
	files, _ := filepath.Glob(w.stateFile("*"))
	for _, f := range files {
		w.job(strings.TrimSuffix(filepath.Base(f), ".state"))
	}
	w.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	sweep := time.NewTicker(time.Hour)
	defer sweep.Stop()
	for {
		w.mu.Lock()
		for _, st := range w.jobs {
			if st.running() && !st.driven {
				st.driven = true
				wg.Go(func() { w.drive(ctx, st) })
			}
		}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-sweep.C:
			w.sweep()
		}
	}
}

// drive takes a job to its end, or as far as the agent lives.
func (w *wordPress) drive(ctx context.Context, st *wordPressState) {
	defer func() {
		w.mu.Lock()
		st.driven = false
		w.mu.Unlock()
	}()
	for st.running() && ctx.Err() == nil {
		spec := w.find(st.Account, st.Site)
		if spec == nil { // not known yet, or no longer a PHP site
			if w.forgotten(st) {
				return
			}
			pause(ctx, w.poll)
			continue
		}
		err := w.step(ctx, spec, st)
		if errors.Is(err, errForgotten) {
			return
		}
		if err != nil && ctx.Err() == nil {
			w.log.Error("a WordPress job", "site", siteKey(spec), "phase", st.Phase, "error", err)
			w.end(st, "failed", "The server could not go on: "+oneLine(err))
		}
	}
	if !st.running() {
		w.procs.emptyPages(ctx, st.Account)
	}
}

// forgotten reports whether a job is no longer its site's, as when the site
// was removed.
func (w *wordPress) forgotten(st *wordPressState) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.jobs[st.Account+"-"+st.Site] != st
}

func (w *wordPress) end(st *wordPressState, state, message string) {
	err := w.update(st, func() { st.Phase, st.State, st.Message, st.Ended = phaseEnded, state, message, w.now() })
	if errors.Is(err, errForgotten) {
		return
	}
	if err != nil {
		w.log.Error("cannot keep a WordPress job's end", "site", st.Account+"-"+st.Site, "error", err)
	}
	w.log.Info("a WordPress job ended", "site", st.Account+"-"+st.Site, "job", st.Kind, "state", state, "message", message)
}

// step does a job's phase, and sets the next. When the agent stops, it
// returns the context's error, and the phase goes on after the next start.
func (w *wordPress) step(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	if st.Kind == jobTry {
		return w.stepTry(ctx, spec, st)
	}
	switch st.Phase {
	case phaseBefore:
		page := w.look(ctx, spec, homePage{Code: http.StatusOK})
		seen := w.lookAtMore(ctx, spec, st.Pages, false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return w.update(st, func() { st.Before, st.Seen, st.Phase = page, seen, phaseChange })
	case phaseChange:
		problem, err := w.runJob(ctx, spec, st, st.Kind)
		if err != nil {
			return err
		}
		return w.update(st, func() { st.Problem, st.Phase, st.Asked, st.Tries = problem, phaseAfter, time.Time{}, 0 })
	case phaseAfter:
		return w.checkAfter(ctx, spec, st)
	case phaseBack:
		return w.putBack(ctx, spec, st)
	}
	return fmt.Errorf("unknown phase %q", st.Phase)
}

// checkAfter ends a job if the site works, or did not work before either.
func (w *wordPress) checkAfter(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	pause(ctx, w.settle)
	broken := w.look(ctx, spec, st.Before).broke(st.Before)
	if broken == "" && len(st.Pages) > 0 && len(st.Seen) == len(st.Pages) {
		broken = brokenPages(st.Pages, st.Seen, w.lookAtMore(ctx, spec, st.Pages, true))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Half of what was to come from a copy is worse than nothing of it.
	half := st.Kind == jobBring && st.Problem != ""
	if half || broken != "" && st.Before.broke(homePage{Code: http.StatusOK}) == "" {
		// Only this job's own copy: an older one has less than the site had.
		made, err := w.copyMade(st.Account, st.Site)
		if err != nil {
			return err
		}
		if !made.IsZero() && !made.Before(st.Started.Truncate(time.Second)) {
			w.log.Warn("a site no longer works after a change to its WordPress, or that failed: putting the copy back", "site", siteKey(spec), "problem", broken)
			return w.update(st, func() { st.Broken, st.Phase = broken, phaseBack })
		}
	}
	state, message := "succeeded", ""
	if st.Problem != "" {
		state, message = "failed", st.Problem
	}
	if broken != "" {
		message = strings.TrimSpace(message + " Asked for its home page, " + broken + ".")
	}
	w.end(st, state, message)
	return nil
}

// putBack puts the copy back, with the site closed at the web server: while
// its database is empty, WordPress would offer its installer to anyone.
func (w *wordPress) putBack(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState) error {
	closed := w.procs.path(webstack.ClosedFile(st.Account, st.Site))
	if err := os.MkdirAll(filepath.Dir(closed), 0o755); err != nil { //nolint:gosec // Apache looks in it
		return err
	}
	if err := writeFileMode(closed, nil, 0o644); err != nil {
		return err
	}
	problem, err := w.runJob(ctx, spec, st, jobUndo)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errForgotten) {
		_ = os.Remove(closed) // it may be there again
		return err
	}
	if err != nil {
		problem = oneLine(err)
	}
	if problem == "" {
		if err := os.Remove(closed); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		w.reopen(ctx, spec)
	}
	_, still := os.Lstat(closed)
	switch {
	case problem != "" && still == nil:
		w.end(st, "failed", strings.TrimSpace(sentence(st.Broken)+" The copy could not be put back: "+problem+" Visitors cannot see the site until it can: undo again."))
	case problem != "":
		w.end(st, "failed", strings.TrimSpace(sentence(st.Broken)+" The copy could not be put back: "+problem))
	case st.Kind == jobUndo:
		pause(ctx, w.settle)
		message := ""
		if broken := w.look(ctx, spec, homePage{Code: http.StatusOK}).broke(homePage{Code: http.StatusOK}); broken != "" {
			message = "The copy is back. Asked for its home page, " + broken + "."
		}
		w.end(st, "succeeded", message)
	default:
		w.end(st, "put back", strings.TrimSpace(sentence(st.Broken)+" "+st.Problem))
	}
	return nil
}

// ended puts a full stop after what has none.
func ended(s string) string {
	if s == "" || strings.ContainsAny(s[len(s)-1:], ".!?…") {
		return s
	}
	return s + "."
}

// sentence starts with a capital letter and ends with a full stop.
func sentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// reopen lets visitors in to a site again that was closed for putting a copy
// back, if it is no danger to it: it has a whole WordPress, or none.
func (w *wordPress) reopen(ctx context.Context, spec *agentv1.SiteSpec) {
	closed := w.procs.path(webstack.ClosedFile(spec.GetAccount(), spec.GetName()))
	if _, err := os.Lstat(closed); err != nil {
		return
	}
	if present, err := w.present(spec); err != nil {
		return
	} else if present {
		if _, err := w.run(ctx, spec.GetUid(), w.service(spec, wordPressChanger, map[string]string{"WP_JOB": jobWhole})); err != nil {
			return
		}
	}
	_ = os.Remove(closed)
}

// runJob has the site's service run a job and waits for its end. It returns
// why the job failed, "" if it did not. A job that the agent asked for before
// a restart is not run again, unless it is an undo, which can be.
func (w *wordPress) runJob(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState, job string) (string, error) {
	p := w.procs
	unit := wordPressUnitPrefix + siteKey(spec) + ".service"
	if st.Asked.IsZero() {
		if err := w.startService(ctx, spec, st, unit, job); err != nil {
			return "", err
		}
	}
	missing := 0
	for {
		runs, err := p.jobRuns(ctx, unit, 1)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", err
		}
		if len(runs) == 0 || runs[0].started.Before(st.Asked) {
			// The journal is a moment late; or the server restarted, and
			// kept none.
			if missing++; missing > 10 {
				return w.cutShort(ctx, spec, st, unit, job)
			}
			pause(ctx, w.poll)
			continue
		}
		run := runs[0]
		if !slices.Contains(st.Runs, run.id) {
			if err := w.update(st, func() { st.Runs = append(st.Runs, run.id) }); err != nil {
				return "", err
			}
		}
		switch run.state {
		case agentv1.ProcessRun_STATE_RUNNING:
			pause(ctx, w.poll)
		case agentv1.ProcessRun_STATE_SUCCEEDED:
			return "", nil
		case agentv1.ProcessRun_STATE_STOPPED:
			return w.cutShort(ctx, spec, st, unit, job)
		case agentv1.ProcessRun_STATE_TIMED_OUT:
			return fmt.Sprintf("It took longer than %d minutes.", int(wordPressLimit.Minutes())), nil
		case agentv1.ProcessRun_STATE_OUT_OF_MEMORY:
			return "It reached the project's memory limit.", nil
		default:
			if run.exit == nil {
				return w.cutShort(ctx, spec, st, unit, job) // killed
			}
			lines := p.units.Journal(ctx, unit, run.id, 1)
			if len(lines) == 0 {
				return "It failed, and does not say why.", nil
			}
			return ended(clean(lines[0], 500)), nil
		}
	}
}

// cutShort is for a job that ended before it was done, as when the server
// restarts: an undo starts again, up to three times in all.
func (w *wordPress) cutShort(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState, unit, job string) (string, error) {
	if job != jobUndo || st.Tries >= 3 {
		return "It was cut short, as by a restart of the server.", nil
	}
	if err := w.startService(ctx, spec, st, unit, job); err != nil {
		return "", err
	}
	return w.runJob(ctx, spec, st, job)
}

// startService writes and starts the service that does a job. It holds mu, so
// that nothing starts for a site that is being removed (forget).
func (w *wordPress) startService(ctx context.Context, spec *agentv1.SiteSpec, st *wordPressState, unit, job string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Kept first: an agent that restarts now must not do it twice. The
	// journal's times have microseconds.
	if err := w.updateLocked(st, func() { st.Asked, st.Tries = w.now().Truncate(time.Microsecond), st.Tries+1 }); err != nil {
		return err
	}
	p := w.procs
	env := map[string]string{"WP_JOB": job}
	if job != jobUndo {
		for k, v := range st.Env {
			env[k] = v
		}
	}
	file := path.Join(wordPressDir, siteKey(spec)+".json")
	if _, err := p.writeServiceFile(file, w.service(spec, wordPressChanger, env)); err != nil {
		return err
	}
	changed, err := writeIfChanged(p.path(filepath.Join(unitDir, unit)), []byte(wordPressUnitFile(spec, file, p.selinux())))
	if err != nil {
		return err
	}
	if changed {
		if err := p.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	_ = p.units.Systemctl(ctx, "reset-failed", unit) // one that failed may start again
	return p.units.Systemctl(ctx, "start", "--no-block", unit)
}

// wordPressUnitFile is the service that changes a site's WordPress. Like a
// process's, it holds no text that people wrote.
func wordPressUnitFile(spec *agentv1.SiteSpec, file string, selinux bool) string {
	as := &agentv1.ProcessSpec{Account: spec.GetAccount(), Uid: spec.GetUid(), Name: "wordpress-" + spec.GetName()}
	var b strings.Builder
	b.WriteString("# Written by innkeeper-agent (ADR-0027). Changes here are overwritten.\n[Unit]\n")
	fmt.Fprintf(&b, "Description=Innkeeper: changing WordPress in the site %s of %s\n", spec.GetName(), spec.GetAccount())
	b.WriteString("After=network.target\nStartLimitIntervalSec=0\n\n[Service]\nType=oneshot\n")
	b.WriteString(serviceOptions(as, file))
	fmt.Fprintf(&b, "TimeoutStartSec=%d\n", int(wordPressLimit.Seconds()))
	b.WriteString(sandboxOptions(as, selinux))
	return b.String()
}

// readJob answers with a site's last job and when its copy was made.
func (w *wordPress) readJob(ctx context.Context, spec *agentv1.SiteSpec) *agentv1.AgentResponse {
	out := &agentv1.ReadWordPressJobResponse{}
	made, err := w.copyMade(spec.GetAccount(), spec.GetName())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	if !made.IsZero() {
		out.CopyMadeAt = timestamppb.New(made)
	}
	w.mu.Lock()
	var runs []string
	if st := w.job(siteKey(spec)); st != nil {
		out.Job = &agentv1.WordPressJob{Kind: st.Kind, State: agentv1.WordPressJob_STATE_RUNNING, StartedAt: timestamppb.New(st.Started), Message: st.Message, Tried: st.Try.message()}
		if !st.running() {
			out.Job.State, out.Job.EndedAt = jobStates[st.State], timestamppb.New(st.Ended)
		}
		runs = slices.Clone(st.Runs)
	}
	w.mu.Unlock()
	for _, id := range runs {
		// The script's own lines, without systemd's.
		for _, text := range w.procs.units.Journal(ctx, wordPressUnitPrefix+siteKey(spec)+".service", id, jobLines) {
			if line := clean(text, 500); line != "" {
				out.Job.Lines = append(out.Job.Lines, line)
			}
		}
	}
	if j := out.GetJob(); j != nil && len(j.GetLines()) > jobLines {
		j.Lines = j.GetLines()[len(j.GetLines())-jobLines:]
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadWordpressJob{ReadWordpressJob: out}}
}

// copiesFolder is where an account's copies are, from its home, by site. The
// account may change what is there: it is the account's own.
const copiesFolder = ".innkeeper/wordpress"

// copyMade is when a site's copy was made; zero if there is none.
func (w *wordPress) copyMade(acct, name string) (time.Time, error) {
	home, err := os.OpenRoot(w.procs.path(account.Home(acct)))
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = home.Close() }()
	return madeAt(home, path.Join(copiesFolder, name, "copy")), nil
}

func madeAt(home *os.Root, name string) time.Time {
	if fi, err := home.Lstat(name); err == nil && fi.IsDir() {
		return fi.ModTime()
	}
	return time.Time{}
}

// sweep removes the copies that are too old, of sites that were removed too.
func (w *wordPress) sweep() {
	if w.objects == nil {
		return
	}
	for _, o := range w.objects(account.Kind) {
		if name := o.GetAccount().GetName(); !o.GetDeleted() && account.CheckName(name) == nil {
			if err := w.sweepAccount(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				w.log.Warn("cannot remove old copies of WordPress", "account", name, "error", err)
			}
		}
	}
}

func (w *wordPress) sweepAccount(name string) error {
	home, err := os.OpenRoot(w.procs.path(account.Home(name)))
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	// The account may put anything in its home, such as a FIFO.
	dir, err := home.OpenFile(copiesFolder, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(1000)
	_ = dir.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	old := w.now().Add(-copyLifetime)
	for _, e := range entries {
		if site.CheckName(e.Name()) != nil || w.busy(name+"-"+e.Name()) {
			continue
		}
		folder := path.Join(copiesFolder, e.Name())
		made := madeAt(home, path.Join(folder, "copy"))
		if made.IsZero() { // one that was never whole
			made = madeAt(home, folder)
		}
		if made.Before(old) {
			if err := home.RemoveAll(folder); err != nil {
				return err
			}
		}
	}
	return nil
}

// dropUndo removes what undo would put back in a site.
func (w *wordPress) dropUndo(spec *agentv1.SiteSpec) {
	home, err := os.OpenRoot(w.procs.path(account.Home(spec.GetAccount())))
	if err != nil {
		return // it is gone as well
	}
	defer func() { _ = home.Close() }()
	if err := home.RemoveAll(path.Join(copiesFolder, spec.GetName())); err != nil {
		w.log.Warn("cannot remove what was kept of a copy's WordPress", "site", siteKey(spec), "error", err)
	}
}

// forget ends a removed site's job and removes what the agent keeps of it.
// What undo puts back stays in the account's home until it is too old, as the
// site's files do. A copy of another site leaves nothing behind (ADR-0087).
func (w *wordPress) forget(ctx context.Context, spec *agentv1.SiteSpec) error {
	key, p := siteKey(spec), w.procs
	w.mu.Lock()
	st := w.job(key)
	delete(w.jobs, key)
	w.mu.Unlock()
	if spec.GetCopy() != nil {
		defer w.dropUndo(spec)
	}
	if st == nil {
		return nil
	}
	unit := wordPressUnitPrefix + key + ".service"
	if p.units.Running() {
		if err := p.stopUnit(ctx, unit); err != nil {
			return err
		}
		_ = p.units.Systemctl(ctx, "reset-failed", unit) // a failed unit stays listed until then
	}
	for _, f := range []string{
		filepath.Join(unitDir, unit), filepath.Join(wordPressDir, key+".json"),
		webstack.ClosedFile(spec.GetAccount(), spec.GetName()), filepath.Join(wordPressDir, key+".state"),
	} {
		if _, err := removeDropIn(p.path(f)); err != nil {
			return err
		}
	}
	if p.units.Running() {
		return p.units.Systemctl(ctx, "daemon-reload")
	}
	return nil
}
