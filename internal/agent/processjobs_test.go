// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	jobUnit  = "innkeeper-proc-shop-nightly.service"
	jobTimer = "innkeeper-proc-shop-nightly.timer"
	jobStart = "innkeeper-job@shop-nightly.service"
)

// TestScheduledJobApply: a job is a service that its timer starts; a change
// never ends a run that goes on.
func TestScheduledJobApply(t *testing.T) {
	pt := newProcessTest(t)
	job := processObject("nightly", process.KindScheduled, 0, false, "KEY", "s3cret")
	pt.objects = []*agentv1.DesiredObject{job}
	if r := pt.p.Apply(bg, job); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"daemon-reload", "reset-failed " + jobTimer, "restart " + jobTimer}) {
		t.Errorf("calls %q", calls)
	}

	u := pt.file(t, "etc/systemd/system/"+jobUnit)
	for _, want := range []string{
		"the scheduled job nightly of shop\n", "Type=exec\n", "RuntimeMaxSec=3600\n", "StartLimitIntervalSec=0\n", "KillMode=mixed\n",
		"StandardInput=file:/etc/innkeeper/processes/shop/nightly.json\n", "Slice=user-100000.slice\n", "NoNewPrivileges=yes\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("the service has no %q:\n%s", want, u)
		}
	}
	// Only its timer starts it, and a run that fails is not started again.
	for _, never := range []string{"Restart", "[Install]", "SuccessExitStatus", "s3cret", AppsFirewallUnit} {
		if strings.Contains(u, never) {
			t.Errorf("the service has %q:\n%s", never, u)
		}
	}
	timer := pt.file(t, "etc/systemd/system/"+jobTimer)
	for _, want := range []string{
		"\nOnCalendar=*-*-13 02:30:00 Europe/Paris\nOnCalendar=Fri *-*-* 02:30:00 Europe/Paris\n",
		"Unit=" + jobStart + "\n", "AccuracySec=1s\n", "Persistent=false\n", "WantedBy=timers.target\n",
	} {
		if !strings.Contains(timer, want) {
			t.Errorf("the timer has no %q:\n%s", want, timer)
		}
	}
	// The timer starts the job through a unit that does nothing while it
	// runs, so that a run due meanwhile is skipped, not held.
	if s := pt.file(t, "etc/systemd/system/innkeeper-job@.service"); !strings.Contains(s, "ExecStart=/usr/bin/systemctl start --no-block innkeeper-proc-%i.service\n") {
		t.Errorf("the starter:\n%s", s)
	}
	link := filepath.Join(pt.p.root, timersWantsDir, jobTimer)
	if target, err := os.Readlink(link); err != nil || target != "/etc/systemd/system/"+jobTimer {
		t.Errorf("enabled: %q %v", target, err)
	}
	if _, err := os.Lstat(filepath.Join(pt.p.root, wantsDir, jobUnit)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the service starts at boot: %v", err)
	}

	// Nothing changed: nothing is done.
	pt.p.Apply(bg, job)
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
	// During a run: a new command is for the next, a new limit too.
	pt.units.states[jobUnit] = unitState{Active: "active", Sub: "running"}
	job.GetProcess().Command = "./other.sh"
	pt.p.Apply(bg, job)
	job.GetProcess().TimeLimitSeconds = 60
	pt.p.Apply(bg, job)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"daemon-reload"}) {
		t.Errorf("a change during a run: %q", calls)
	}
	// A new schedule sets the timer again.
	job.GetProcess().Calendar = []string{"*-*-* *:00/5:00 UTC"}
	pt.p.Apply(bg, job)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"daemon-reload", "reset-failed " + jobTimer, "restart " + jobTimer}) {
		t.Errorf("a new schedule: %q", calls)
	}
	pt.units.fail = map[string]error{"restart": errors.New("Unit has a bad unit file setting")}
	pt.units.states[jobTimer] = unitState{Active: "failed"}
	if r := pt.p.Apply(bg, job); r.Reason != "TimerFailed" || !strings.Contains(r.Message, "bad unit file") {
		t.Errorf("a timer that fails: %+v", r)
	}
	pt.units.fail = nil
	pt.p.Apply(bg, job)
	pt.units.take()

	// Stopped: no timer, at the server's start either, and no run.
	job.GetProcess().Stopped = true
	if r := pt.p.Apply(bg, job); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{
		"daemon-reload", "stop " + jobTimer, "reset-failed " + jobTimer, "reset-failed " + jobStart, "stop " + jobUnit, "reset-failed " + jobUnit,
	}) {
		t.Errorf("stopped: %q", calls)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still set at boot: %v", err)
	}
	job.GetProcess().Stopped = false
	pt.p.Apply(bg, job)
	if calls := pt.units.take(); !slices.Contains(calls, "restart "+jobTimer) || slices.Contains(calls, "start "+jobUnit) {
		t.Errorf("started again: %q", calls)
	}

	// Removed: nothing is left.
	pt.units.take()
	job.Deleted = true
	if r := pt.p.Delete(bg, job); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{
		"stop " + jobTimer, "stop " + jobStart, "stop " + jobUnit, "daemon-reload",
		"reset-failed " + jobTimer, "reset-failed " + jobStart, "reset-failed " + jobUnit,
	}) {
		t.Errorf("Delete: %q", calls)
	}
	for _, f := range []string{unitDir + "/" + jobUnit, unitDir + "/" + jobTimer, timersWantsDir + "/" + jobTimer, "etc/innkeeper/processes/shop"} {
		if _, err := os.Lstat(filepath.Join(pt.p.root, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left: %v", f, err)
		}
	}
}

// TestScheduledJobCheck: a job's runs do not have it applied again; a timer
// that went does.
func TestScheduledJobCheck(t *testing.T) {
	pt := newProcessTest(t)
	job := processObject("nightly", process.KindScheduled, 0, false)
	pt.objects = []*agentv1.DesiredObject{job}
	pt.p.Apply(bg, job)
	pt.p.checkAll(bg)
	pt.units.states[jobTimer] = unitState{Active: "active", Sub: "running"}
	pt.units.states[jobUnit] = unitState{Active: "failed", Sub: "failed", Result: "exit-code"}
	pt.p.checkAll(bg)
	if len(pt.asked) != 0 {
		t.Errorf("a run asked for %q", pt.asked)
	}
	pt.units.states[jobTimer] = unitState{Active: "inactive"}
	pt.p.checkAll(bg)
	if !slices.Equal(pt.asked, []string{"process/p-nightly"}) {
		t.Errorf("asked %q", pt.asked)
	}
}

func TestScheduledJobRequests(t *testing.T) {
	pt := newProcessTest(t)
	job := processObject("nightly", process.KindScheduled, 0, false)
	api := processObject("api", process.KindWeb, 21000, false)
	pt.objects = []*agentv1.DesiredObject{job, api}
	pt.p.Apply(bg, job)
	pt.units.take()
	run := func(name string) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := pt.p.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RunProcess{
			RunProcess: &agentv1.RunProcessRequest{Account: "shop", Name: name},
		}})
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}
	var since *timestamppb.Timestamp
	list := func() []*agentv1.ProcessRun {
		t.Helper()
		resp, ok := pt.p.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListProcessRuns{
			ListProcessRuns: &agentv1.ListProcessRunsRequest{Account: "shop", Name: "nightly", Since: since},
		}})
		if !ok || resp.GetError() != nil {
			t.Fatalf("runs: %v", resp)
		}
		return resp.GetListProcessRuns().GetRuns()
	}

	if resp := run("nightly"); resp.GetRunProcess() == nil {
		t.Fatalf("run: %v", resp)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"start " + jobUnit}) {
		t.Errorf("calls %q", calls)
	}
	// One at a time.
	for _, active := range []string{"active", "activating", "deactivating"} {
		pt.units.states[jobUnit] = unitState{Active: active}
		if e := run("nightly").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "running already") {
			t.Errorf("%s: %v", active, e)
		}
	}
	if e := run("api").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a web app: %v", e)
	}
	if e := run("other").GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("no such job: %v", e)
	}
	job.GetProcess().Stopped = true
	if e := run("nightly").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "stopped") {
		t.Errorf("a stopped job: %v", e)
	}
	job.GetProcess().Stopped = false
	// A run that failed does not keep the next from starting.
	pt.units.states[jobUnit] = unitState{Active: "failed"}
	if resp := run("nightly"); resp.GetRunProcess() == nil {
		t.Errorf("after a failure: %v", resp)
	}

	// The runs. The newest goes on while its service does; an older one
	// without an end went down with the server.
	t0 := time.Date(2026, 12, 22, 2, 30, 0, 0, time.UTC)
	open := func(id string, after time.Duration) jobRun {
		return jobRun{id: id, state: agentv1.ProcessRun_STATE_RUNNING, started: t0.Add(after)}
	}
	ended := open("c", 0)
	ended.end(true, "", false)
	ended.ended = t0.Add(time.Second)
	states := func(runs []*agentv1.ProcessRun) string {
		var out []string
		for _, r := range runs {
			out = append(out, r.GetId()+" "+strings.TrimPrefix(r.GetState().String(), "STATE_"))
		}
		return strings.Join(out, ", ")
	}
	pt.units.runs = [][]jobRun{{open("b", time.Hour), open("a", 0), ended}}
	pt.units.states[jobUnit] = unitState{Active: "active"}
	runs := list()
	if got := states(runs); got != "b RUNNING, a STOPPED, c SUCCEEDED" {
		t.Errorf("runs %s", got)
	}
	if runs[0].GetEndedAt() != nil || runs[0].ExitStatus != nil || !runs[2].GetEndedAt().AsTime().Equal(ended.ended) || runs[2].ExitStatus == nil {
		t.Errorf("runs %v", runs)
	}
	// It ended while the runs were read: the journal is read again.
	pt.units.states[jobUnit] = unitState{Active: "inactive"}
	pt.units.runs = [][]jobRun{{open("c", 0)}, {ended}}
	if got := states(list()); got != "c SUCCEEDED" {
		t.Errorf("runs %s", got)
	}
	// Another started meanwhile: that one runs.
	pt.units.runs = [][]jobRun{{open("c", 0)}, {open("d", time.Hour), ended}}
	if got := states(list()); got != "d RUNNING, c SUCCEEDED" {
		t.Errorf("runs %s", got)
	}
	// No end, and nothing runs: it went down with the server.
	pt.units.runs = [][]jobRun{{open("c", 0)}}
	if got := states(list()); got != "c STOPPED" {
		t.Errorf("runs %s", got)
	}

	// Not an earlier job's of the same name.
	pt.units.runs = [][]jobRun{{open("d", time.Hour), ended}}
	since = timestamppb.New(t0.Add(time.Minute))
	if got := states(list()); got != "d STOPPED" {
		t.Errorf("runs since the job was made: %s", got)
	}

	// One run's output.
	id := strings.Repeat("0a", 16)
	pt.units.take()
	resp, _ := pt.p.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadProcessLog{
		ReadProcessLog: &agentv1.ReadProcessLogRequest{Account: "shop", Name: "nightly", Lines: 9, Run: id},
	}})
	if calls := pt.units.take(); resp.GetReadProcessLog() == nil || !slices.Equal(calls, []string{"log " + jobUnit + " 10 " + id}) {
		t.Errorf("a run's output: %v, calls %q", resp, calls)
	}
}

// TestParseRuns reads what systemd 255 wrote about a job's runs.
func TestParseRuns(t *testing.T) {
	var b strings.Builder
	at := int64(1797926400000000)
	line := func(run, msg, rest string) {
		at += 1000000
		fmt.Fprintf(&b, `{"__REALTIME_TIMESTAMP":"%d","_PID":"1","INVOCATION_ID":"%s","MESSAGE_ID":"%s"%s}`+"\n", at, strings.Repeat(run, 32), msg, rest)
	}
	failure := func(run, result string) { line(run, msgFailed, `,"UNIT_RESULT":"`+result+`"`) }
	exited := func(run, code, status string) {
		line(run, msgExited, `,"EXIT_CODE":"`+code+`","EXIT_STATUS":"`+status+`"`)
	}
	// The end of a run whose start is older than what was read.
	exited("0", "exited", "1")
	failure("0", "exit-code")
	line("1", msgStarting, "")
	line("1", msgSucceeded, "")
	line("2", msgStarting, "")
	exited("2", "exited", "7")
	failure("2", "exit-code")
	line("3", msgStarting, "")
	failure("3", "timeout")
	line("4", msgStarting, "")
	exited("4", "exited", "137")
	failure("4", "oom-kill")
	// Stopped, whether its command took the signal well or not.
	line("5", msgStarting, "")
	line("5", msgStopping, "")
	line("5", msgSucceeded, "")
	line("6", msgStarting, "")
	line("6", msgStopping, "")
	exited("6", "exited", "143")
	failure("6", "exit-code")
	// Killed itself: no exit status.
	line("7", msgStarting, "")
	exited("7", "killed", "9")
	failure("7", "signal")
	// A build, stopped: said after its end only.
	line("9", msgStarting, "")
	exited("9", "exited", "143")
	failure("9", "exit-code")
	line("9", msgStopped, "")
	b.WriteString("not JSON\n{\"INVOCATION_ID\":\"../x\",\"MESSAGE_ID\":\"" + msgStarting + "\",\"__REALTIME_TIMESTAMP\":\"1\"}\n")
	line("8", msgStarting, "")

	describe := func(n int) []string {
		runs, err := parseRuns(strings.NewReader(b.String()), n)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range runs {
			s := r.id[:1] + " " + strings.TrimPrefix(r.state.String(), "STATE_")
			if r.exit != nil {
				s += fmt.Sprintf(" %d", *r.exit)
			}
			if !r.ended.IsZero() {
				s += " " + r.ended.Sub(r.started).String()
			}
			out = append(out, s)
		}
		return out
	}
	want := []string{
		"8 RUNNING", "9 STOPPED 2s", "7 FAILED 2s", "6 STOPPED 3s", "5 STOPPED 2s", "4 OUT_OF_MEMORY 2s", "3 TIMED_OUT 1s", "2 FAILED 7 2s", "1 SUCCEEDED 0 1s",
	}
	if got := describe(20); !slices.Equal(got, want) {
		t.Errorf("runs %q, want %q", got, want)
	}
	if got := describe(2); !slices.Equal(got, want[:2]) {
		t.Errorf("the last two %q", got)
	}
}
