// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	apiUnit      = "innkeeper-proc-shop-api.service"
	apiBuild     = "innkeeper-build-shop-api.service"
	apiBuildFile = "etc/innkeeper/processes/shop/api.build.json"
)

func buildObject() *agentv1.DesiredObject {
	o := processObject("api", process.KindWeb, 21000, false, "KEY", "s3cret")
	o.GetProcess().BuildCommand = "npm ci && npm run build"
	return o
}

// TestBuildApply: a build is a service apart, which restarts its process
// only when it succeeds, and a change to it leaves the process alone.
func TestBuildApply(t *testing.T) {
	pt := newProcessTest(t)
	api := buildObject()
	pt.objects = []*agentv1.DesiredObject{api}
	if r := pt.p.Apply(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if calls := pt.units.take(); slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, apiBuild) }) {
		t.Errorf("applying a process built it: %q", calls)
	}
	restart := "ExecStartPost=-+/usr/bin/systemctl reset-failed " + apiUnit + "\nExecStartPost=+/usr/bin/systemctl restart --no-block " + apiUnit + "\n"
	u := pt.file(t, "etc/systemd/system/"+apiBuild)
	for _, want := range []string{
		"the build of api of shop\n", "Type=oneshot\n", "TimeoutStartSec=1800\n", "User=shop\n", "Slice=user-100000.slice\n",
		"StandardInput=file:/" + apiBuildFile + "\n", "ExecStart=/usr/libexec/innkeeper/ik-cage -service\n" + "KillMode=mixed\n",
		"NoNewPrivileges=yes\n", "ProtectHome=tmpfs\n", restart,
	} {
		if !strings.Contains(u, want) {
			t.Errorf("the build has no %q:\n%s", want, u)
		}
	}
	for _, never := range []string{"npm", "s3cret", "[Install]", "Restart=", "MemoryMax"} {
		if strings.Contains(u, never) {
			t.Errorf("the build has %q:\n%s", never, u)
		}
	}
	fi, err := os.Stat(filepath.Join(pt.p.root, apiBuildFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the build's file: %v %v", fi, err)
	}
	s, err := cage.ReadService(strings.NewReader(pt.file(t, apiBuildFile)))
	if err != nil || s.Command != "npm ci && npm run build" || s.Folder != api.GetProcess().GetFolder() || s.Env["KEY"] != "s3cret" {
		t.Errorf("the build runs %+v, %v", s, err)
	}
	// The app has the port.
	if _, ok := s.Env["PORT"]; ok {
		t.Errorf("the build has the app's port: %v", s.Env)
	}

	// Another build command is no reason to restart the app.
	api.GetProcess().BuildCommand = "make"
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("a new build command: %q", calls)
	}
	if s := pt.file(t, apiBuildFile); !strings.Contains(s, `"make"`) {
		t.Errorf("the build's file: %s", s)
	}
	// Stopped, even during a build: the build does not start it.
	api.GetProcess().Stopped = true
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); !slices.Contains(calls, "daemon-reload") {
		t.Errorf("stopped: %q", calls)
	}
	if u := pt.file(t, "etc/systemd/system/"+apiBuild); strings.Contains(u, "ExecStartPost") {
		t.Errorf("the build of a stopped process:\n%s", u)
	}
	api.GetProcess().Stopped = false
	pt.p.Apply(bg, api)
	if u := pt.file(t, "etc/systemd/system/"+apiBuild); !strings.Contains(u, restart) {
		t.Errorf("the build of a process started again:\n%s", u)
	}

	// No build command: no build, and none that goes on.
	pt.units.take()
	api.GetProcess().BuildCommand = ""
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); !slices.Equal(calls, []string{"stop " + apiBuild, "reset-failed " + apiBuild, "daemon-reload"}) {
		t.Errorf("no build command: %q", calls)
	}
	for _, f := range []string{unitDir + "/" + apiBuild, apiBuildFile} {
		if _, err := os.Lstat(filepath.Join(pt.p.root, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left: %v", f, err)
		}
	}
	pt.p.Apply(bg, api)
	if calls := pt.units.take(); len(calls) != 0 {
		t.Errorf("nothing changed: %q", calls)
	}
	api.GetProcess().BuildCommand = "two\nlines"
	if r := pt.p.Apply(bg, api); r.Reason != "BadSpec" {
		t.Errorf("two lines: %+v", r)
	}

	// A scheduled job's next run uses the build.
	job := processObject("nightly", process.KindScheduled, 0, false)
	job.GetProcess().BuildCommand = "make"
	pt.objects = append(pt.objects, job)
	if r := pt.p.Apply(bg, job); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if u := pt.file(t, "etc/systemd/system/innkeeper-build-shop-nightly.service"); strings.Contains(u, "ExecStartPost") {
		t.Errorf("a job's build:\n%s", u)
	}
}

// TestBuildDelete: the build ends first, as its success would restart the
// process, and nothing is left, whatever the spec says by then.
func TestBuildDelete(t *testing.T) {
	pt := newProcessTest(t)
	api := buildObject()
	pt.objects = []*agentv1.DesiredObject{api}
	pt.p.Apply(bg, api)
	pt.units.take()
	api.Deleted, api.GetProcess().BuildCommand = true, ""
	if r := pt.p.Delete(bg, api); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	if calls := pt.units.take(); len(calls) < 5 || !slices.Equal(calls[:5], []string{
		"stop " + apiBuild, "stop " + apiUnit, "daemon-reload", "reset-failed " + apiBuild, "reset-failed " + apiUnit,
	}) {
		t.Errorf("Delete: %q", calls)
	}
	for _, f := range []string{unitDir + "/" + apiBuild, unitDir + "/" + apiUnit, "etc/innkeeper/processes/shop"} {
		if _, err := os.Lstat(filepath.Join(pt.p.root, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left: %v", f, err)
		}
	}
}

func TestBuildRequests(t *testing.T) {
	pt := newProcessTest(t)
	api := buildObject()
	plain := processObject("plain", process.KindWorker, 0, false)
	pt.objects = []*agentv1.DesiredObject{api, plain}
	pt.p.Apply(bg, api)
	pt.units.take()
	ask := func(r *agentv1.AgentRequest) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := pt.p.answer(bg, r)
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}
	build := func(name string) *agentv1.AgentResponse {
		t.Helper()
		return ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_BuildProcess{BuildProcess: &agentv1.BuildProcessRequest{Account: "shop", Name: name}}})
	}
	stop := func(name string) *agentv1.AgentResponse {
		t.Helper()
		return ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StopProcessBuild{StopProcessBuild: &agentv1.StopProcessBuildRequest{Account: "shop", Name: name}}})
	}
	var since *timestamppb.Timestamp
	read := func(lines uint32) *agentv1.AgentResponse {
		t.Helper()
		return ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadProcessBuild{
			ReadProcessBuild: &agentv1.ReadProcessBuildRequest{Account: "shop", Name: "api", Lines: lines, Since: since},
		}})
	}
	refused := func(what string, r *agentv1.AgentResponse, code agentv1.AgentError_Code, msg string) {
		t.Helper()
		if e := r.GetError(); e.GetCode() != code || !strings.Contains(e.GetMessage(), msg) {
			t.Errorf("%s: %v", what, r)
		}
	}
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	first := jobRun{id: "a", state: agentv1.ProcessRun_STATE_RUNNING, started: t0}
	first.end(false, "exit-code", false)
	first.ended = t0.Add(time.Minute)
	second := jobRun{id: "b", state: agentv1.ProcessRun_STATE_RUNNING, started: t0.Add(time.Hour)}

	// Never built.
	if b := read(9).GetReadProcessBuild(); b == nil || b.GetBuild() != nil || len(b.GetLines()) != 0 {
		t.Errorf("never built: %v", b)
	}
	refused("no build to stop", stop("api"), agentv1.AgentError_CODE_INVALID, "not being built")
	refused("no build command", build("plain"), agentv1.AgentError_CODE_INVALID, "no build command")
	refused("no such process", build("other"), agentv1.AgentError_CODE_NOT_FOUND, "")
	refused("too many lines", read(1001), agentv1.AgentError_CODE_INVALID, "1000")

	// The answer waits until the journal shows this build, not the last.
	pt.units.take()
	pt.units.runs = [][]jobRun{{first}, {first}, {second}}
	if r := build("api"); r.GetBuildProcess() == nil {
		t.Fatalf("build: %v", r)
	}
	look := "runs " + apiBuild + " 1"
	if calls := pt.units.take(); !slices.Equal(calls, []string{look, "start --no-block " + apiBuild, look, look}) {
		t.Errorf("build: %q", calls)
	}
	refused("built already", build("api"), agentv1.AgentError_CODE_INVALID, "being built already")

	pt.units.log = []logEntry{{t0, "one"}, {t0, "two"}, {t0, "three"}}
	pt.units.take()
	b := read(2).GetReadProcessBuild()
	if b.GetBuild().GetId() != "b" || b.GetBuild().GetState() != agentv1.ProcessRun_STATE_RUNNING || b.GetBuild().GetEndedAt() != nil {
		t.Errorf("the build that goes on: %v", b)
	}
	if len(b.GetLines()) != 2 || b.GetLines()[1].GetText() != "three" || !b.GetTruncated() {
		t.Errorf("its output: %v", b)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{look, "log " + apiBuild + " 3 b"}) {
		t.Errorf("read: %q", calls)
	}
	if r := stop("api"); r.GetStopProcessBuild() == nil {
		t.Errorf("stop: %v", r)
	}
	if calls := pt.units.take(); !slices.Equal(calls, []string{"stop --no-block " + apiBuild}) {
		t.Errorf("stop: %q", calls)
	}

	// A command changed a moment ago is written before the build.
	api.GetProcess().BuildCommand = "make"
	pt.units.runs = [][]jobRun{{second}, {{id: "c", state: agentv1.ProcessRun_STATE_RUNNING, started: t0}}}
	if r := build("api"); r.GetBuildProcess() == nil || !strings.Contains(pt.file(t, apiBuildFile), `"make"`) {
		t.Errorf("a new command: %v", r)
	}
	pt.units.states[apiBuild] = unitState{Active: "failed"}
	pt.units.fail = map[string]error{"start": errors.New("Unit has a bad unit file setting")}
	refused("a build that cannot start", build("api"), agentv1.AgentError_CODE_FAILED, "bad unit file")
	pt.units.fail = nil

	// A process that a build brought back shows it at once.
	done := second
	done.end(true, "", false)
	done.ended = t0.Add(2 * time.Hour)
	pt.units.runs = [][]jobRun{{done}}
	pt.units.states[apiUnit] = unitState{Active: "failed", Sub: "failed"}
	pt.p.checkAll(bg)
	pt.asked = nil
	if b := read(9).GetReadProcessBuild().GetBuild(); b.GetState() != agentv1.ProcessRun_STATE_SUCCEEDED || b.ExitStatus == nil {
		t.Errorf("the build that ended: %v", b)
	}
	if len(pt.asked) != 0 {
		t.Errorf("not back yet: asked %q", pt.asked)
	}
	pt.units.states[apiUnit] = unitState{Active: "active", Sub: "running"}
	read(9)
	read(9)
	if !slices.Equal(pt.asked, []string{"process/p-api"}) {
		t.Errorf("asked %q", pt.asked)
	}

	// Not an earlier process's of the same name.
	since = timestamppb.New(t0.Add(90 * time.Minute))
	if b := read(9).GetReadProcessBuild(); b == nil || b.GetBuild() != nil || len(b.GetLines()) != 0 {
		t.Errorf("an earlier process's: %v", b)
	}
	pt.units.running = false
	refused("no systemd", build("api"), agentv1.AgentError_CODE_FAILED, "systemd")
}
