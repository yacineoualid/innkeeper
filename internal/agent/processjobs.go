// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// Scheduled jobs (ADR-0025, decision 8): a job is a process's service that
// a timer of the same name starts, through jobStarter, so that a run due
// while the last one still runs is skipped. Runs missed while the server
// was off are not made up. The runs' history is what systemd wrote about
// them in the journal.

const (
	timersWantsDir = unitDir + "/timers.target.wants"
	// jobStarter is the template of the units that the timers start; its
	// instance is <account>-<name>.
	jobStarter = "innkeeper-job@.service"
	// maxRuns is how many of a job's last runs the panel shows.
	maxRuns = 20
	// runMessages is the most lines of runMessageIDs that systemd writes
	// about one run: it starts, is being stopped, exits, ended, and was
	// stopped.
	runMessages = 5
)

// What systemd says of a run, as the IDs of its messages, which stay the
// same across its versions and languages (systemd's sd-messages.h).
const (
	msgStarting  = "7d4958e842da4a758f6c1cdc7b36dcc5"
	msgStopping  = "de5b426a63be47a7b6ac3eaac82e2f6f"
	msgStopped   = "9d1aaa27d60140bd96365438aad20286"
	msgExited    = "98e322203f7a4ed290d09fe03c09fe15"
	msgSucceeded = "7ad2d189f7e94e70a38c781354912448"
	msgFailed    = "d9b373ed55a64feb8242e02dbe79a49c"
)

var runMessageIDs = []string{msgStarting, msgStopping, msgStopped, msgExited, msgSucceeded, msgFailed}

var (
	// calendarLine is what the control plane's timer lines are made of:
	// dates, times and a time zone. No % either, which systemd expands.
	calendarLine = regexp.MustCompile(`^[A-Za-z0-9 ,.*:/_+-]{1,1000}$`)
	// invocationID is systemd's ID of a run of a unit.
	invocationID = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// checkJob says what is wrong with a scheduled job's schedule or time
// limit, or returns "".
func checkJob(spec *agentv1.ProcessSpec) string {
	lines := spec.GetCalendar()
	if len(lines) == 0 || len(lines) > 4 || slices.ContainsFunc(lines, func(l string) bool { return !calendarLine.MatchString(l) }) {
		return "the scheduled job has no valid schedule"
	}
	if l := spec.GetTimeLimitSeconds(); l < process.MinTimeLimit || l > process.MaxTimeLimit {
		return fmt.Sprintf("a time limit of %d seconds is outside 1 minute to a day", l)
	}
	return ""
}

// processTimer is the name of a scheduled job's timer.
func processTimer(spec *agentv1.ProcessSpec) string {
	return strings.TrimSuffix(processUnit(spec), ".service") + ".timer"
}

// jobStarterFile starts a job's service, which does nothing if it runs
// already. A timer that started the service itself would hold a run that is
// due meanwhile and start it as soon as the last one ends, so that a job
// slower than its schedule would never pause; DeferReactivation=, which
// changes that, came with systemd 257, after Ubuntu 24.04's and AlmaLinux
// 9's. It writes only problems to the journal, not a few lines each minute.
const jobStarterFile = `# Written by innkeeper-agent (ADR-0025). Changes here are overwritten.
[Unit]
Description=Innkeeper: start the scheduled job %i

[Service]
Type=oneshot
LogLevelMax=notice
ExecStart=/usr/bin/systemctl start --no-block ` + procUnitPrefix + `%i.service
`

// jobStarterUnit is the unit that a job's timer starts.
func jobStarterUnit(spec *agentv1.ProcessSpec) string {
	return strings.Replace(jobStarter, "@", "@"+spec.GetAccount()+"-"+spec.GetName(), 1)
}

// jobUnits are a scheduled job's units in the order to stop them: the timer
// first, so that nothing starts a new run, then a run that goes on.
func jobUnits(spec *agentv1.ProcessSpec) []string {
	return []string{processTimer(spec), jobStarterUnit(spec), processUnit(spec)}
}

// processTimerFile is a scheduled job's timer. The lines are the control
// plane's, checked by checkJob.
func processTimerFile(spec *agentv1.ProcessSpec) string {
	var b strings.Builder
	b.WriteString("# Written by innkeeper-agent (ADR-0025). Changes here are overwritten.\n[Unit]\n")
	fmt.Fprintf(&b, "Description=Innkeeper: the schedule of %s of %s\n\n[Timer]\n", spec.GetName(), spec.GetAccount())
	for _, l := range spec.GetCalendar() {
		fmt.Fprintf(&b, "OnCalendar=%s\n", l)
	}
	fmt.Fprintf(&b, "Unit=%s\nAccuracySec=1s\nPersistent=false\n\n[Install]\nWantedBy=timers.target\n", jobStarterUnit(spec))
	return b.String()
}

// applyJob sets a scheduled job's timer, once its service is written. A
// change to the service is for the next run: one that runs goes on.
func (p *processes) applyJob(ctx context.Context, spec *agentv1.ProcessSpec) Result {
	timer := processTimer(spec)
	todo, restart := p.todo(), "restart-"+timer
	if _, err := todo.Change(p.path(filepath.Join(unitDir, jobStarter)), []byte(jobStarterFile), 0o644, reloadProcesses); err != nil {
		return failed("SystemError", err.Error())
	}
	if _, err := todo.Change(p.path(filepath.Join(unitDir, timer)), []byte(processTimerFile(spec)), 0o644, restart, reloadProcesses); err != nil {
		return failed("SystemError", err.Error())
	}
	var (
		linkChanged bool
		err         error
	)
	if spec.GetStopped() {
		linkChanged, err = removeDropIn(p.path(filepath.Join(timersWantsDir, timer)))
	} else {
		linkChanged, err = p.link(timersWantsDir, timer)
	}
	if err == nil && linkChanged {
		err = todo.Add(reloadProcesses)
	}
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if err := p.reloadUnits(ctx); err != nil {
		return failed("SystemdReload", err.Error())
	}
	if spec.GetStopped() {
		for _, u := range jobUnits(spec) {
			st, err := p.units.State(ctx, u)
			if err != nil {
				return failed("SystemError", err.Error())
			}
			if st.Active != "inactive" {
				if err := p.units.Systemctl(ctx, "stop", u); err != nil {
					return failed("SystemdStop", err.Error())
				}
			}
			_ = p.units.Systemctl(ctx, "reset-failed", u) // a run that failed no longer counts
		}
		if err := todo.Done(restart); err != nil {
			return failed("SystemError", err.Error())
		}
		return ready()
	}
	st, err := p.units.State(ctx, timer)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if todo.Has(restart) || st.Active != "active" {
		_ = p.units.Systemctl(ctx, "reset-failed", timer)
		if err := p.units.Systemctl(ctx, "restart", timer); err != nil {
			return failed("TimerFailed", "its schedule could not be set: "+strings.ReplaceAll(err.Error(), "\n", " "))
		}
		if err := todo.Done(restart); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	return ready()
}

// findJob returns a scheduled job of the node's desired state, or a refusal.
func (p *processes) findJob(acct, name string) (*agentv1.ProcessSpec, *agentv1.AgentResponse) {
	spec, _, bad := p.findManaged(acct, name)
	if bad == nil && spec.GetKind() != process.KindScheduled {
		return nil, refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is not a scheduled job")
	}
	return spec, bad
}

// runJob starts a run of a scheduled job at once.
func (p *processes) runJob(ctx context.Context, r *agentv1.RunProcessRequest) *agentv1.AgentResponse {
	spec, bad := p.findJob(r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	if spec.GetStopped() {
		return refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is stopped: start it first")
	}
	unit := processUnit(spec)
	st, err := p.units.State(ctx, unit)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the job's state: "+err.Error())
	}
	if goesOn(st) {
		return refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is running already")
	}
	if err := p.units.Systemctl(ctx, "start", unit); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the run did not start: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_RunProcess{RunProcess: &agentv1.RunProcessResponse{}}}
}

// goesOn reports whether a job's service is in a run.
func goesOn(st unitState) bool { return st.Active != "inactive" && st.Active != "failed" }

// listRuns answers with a scheduled job's last runs, newest first.
func (p *processes) listRuns(ctx context.Context, r *agentv1.ListProcessRunsRequest) *agentv1.AgentResponse {
	spec, bad := p.findJob(r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	runs, err := p.jobRuns(ctx, processUnit(spec), maxRuns)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the job's runs: "+err.Error())
	}
	out := &agentv1.ListProcessRunsResponse{}
	for _, run := range runs {
		if r.GetSince() != nil && run.started.Before(r.GetSince().AsTime()) {
			continue
		}
		out.Runs = append(out.Runs, run.message())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListProcessRuns{ListProcessRuns: out}}
}

// jobRuns reads the last n runs of a job, or of a build, and settles those
// with no end in the journal: the newest one goes on if its service does,
// and any other went down with the server.
func (p *processes) jobRuns(ctx context.Context, unit string, n int) ([]jobRun, error) {
	runs, err := p.units.Runs(ctx, unit, n)
	if err != nil {
		return nil, err
	}
	over := "" // a run that does not go on, whatever the journal says
	if len(runs) > 0 && runs[0].state == agentv1.ProcessRun_STATE_RUNNING {
		st, err := p.units.State(ctx, unit)
		if err != nil {
			return nil, err
		}
		if !goesOn(st) {
			// It may have ended since the journal was read: the journal has
			// its end now, unless the server went down with it.
			over = runs[0].id
			if runs, err = p.units.Runs(ctx, unit, n); err != nil {
				return nil, err
			}
		}
	}
	for i := range runs {
		if r := &runs[i]; r.state == agentv1.ProcessRun_STATE_RUNNING && (i > 0 || r.id == over) {
			r.state = agentv1.ProcessRun_STATE_STOPPED
		}
	}
	return runs, nil
}

// jobRun is a run of a scheduled job, or a build, from the journal.
type jobRun struct {
	id             string
	state          agentv1.ProcessRun_State
	started, ended time.Time
	exit           *int32
}

func (r jobRun) message() *agentv1.ProcessRun {
	m := &agentv1.ProcessRun{Id: r.id, State: r.state, StartedAt: timestamppb.New(r.started), ExitStatus: r.exit}
	if !r.ended.IsZero() {
		m.EndedAt = timestamppb.New(r.ended)
	}
	return m
}

// Runs reads a job's last n runs from systemd's own messages about its
// service: _PID=1 is a field the journal sets, so nothing that a job writes
// can pass for one.
func (systemctlUnits) Runs(ctx context.Context, unit string, n int) ([]jobRun, error) {
	// One run more than asked: its first line, the oldest of these, may be
	// cut off.
	args := []string{
		"--lines=" + strconv.Itoa((n+1)*runMessages), "--output=json",
		"--output-fields=MESSAGE_ID,INVOCATION_ID,UNIT_RESULT,EXIT_CODE,EXIT_STATUS", "--no-pager", "--quiet",
		"_PID=1", "UNIT=" + unit,
	}
	for _, id := range runMessageIDs {
		args = append(args, "MESSAGE_ID="+id)
	}
	var runs []jobRun
	err := readJournal(ctx, args, func(r io.Reader) error {
		var err error
		runs, err = parseRuns(r, n)
		return err
	})
	return runs, err
}

// parseRuns reads systemd's messages about a service's runs, oldest first,
// and returns the last n runs, newest first. A run without an end is
// running, as far as the journal says.
func parseRuns(r io.Reader, n int) ([]jobRun, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var order []string
	byID := map[string]*jobRun{}
	stopping := map[string]bool{}
	for sc.Scan() {
		var rec struct {
			Message  string `json:"MESSAGE_ID"`
			ID       string `json:"INVOCATION_ID"`
			Result   string `json:"UNIT_RESULT"`
			Code     string `json:"EXIT_CODE"`
			Status   string `json:"EXIT_STATUS"`
			Realtime string `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil || !invocationID.MatchString(rec.ID) {
			continue
		}
		us, err := strconv.ParseInt(rec.Realtime, 10, 64)
		if err != nil {
			continue
		}
		at := time.UnixMicro(us).UTC()
		run := byID[rec.ID]
		if run == nil {
			if rec.Message != msgStarting {
				continue // its start is older than what was read
			}
			byID[rec.ID] = &jobRun{id: rec.ID, state: agentv1.ProcessRun_STATE_RUNNING, started: at}
			order = append(order, rec.ID)
			continue
		}
		switch rec.Message {
		case msgStopping:
			stopping[rec.ID] = true
		case msgExited:
			if status, err := strconv.ParseInt(rec.Status, 10, 32); err == nil && rec.Code == "exited" {
				s := int32(status)
				run.exit = &s
			}
		case msgSucceeded, msgFailed:
			run.ended = at
			run.end(rec.Message == msgSucceeded, rec.Result, stopping[rec.ID])
		case msgStopped:
			// A build is a oneshot, which systemd counts as starting until
			// its end: it says that one was stopped only once it has.
			run.end(false, "", true)
		}
	}
	slices.Reverse(order)
	var out []jobRun
	for _, id := range order[:min(n, len(order))] {
		out = append(out, *byID[id])
	}
	return out, sc.Err()
}

// end sets how a run ended: whether systemd found it a success, its result
// otherwise, and whether it was being stopped. The exit status is kept only
// where the command ended by itself.
func (r *jobRun) end(ok bool, result string, stopping bool) {
	switch {
	case stopping:
		r.state, r.exit = agentv1.ProcessRun_STATE_STOPPED, nil
	case ok:
		zero := int32(0)
		r.state, r.exit = agentv1.ProcessRun_STATE_SUCCEEDED, &zero
	case result == "timeout":
		r.state, r.exit = agentv1.ProcessRun_STATE_TIMED_OUT, nil
	case result == "oom-kill":
		r.state, r.exit = agentv1.ProcessRun_STATE_OUT_OF_MEMORY, nil
	default:
		r.state = agentv1.ProcessRun_STATE_FAILED
	}
}
