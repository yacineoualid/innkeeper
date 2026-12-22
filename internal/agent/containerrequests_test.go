// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
)

// servicesOf writes how a result says that the services do.
func servicesOf(r Result) string {
	var out []string
	for _, s := range r.Containers.GetServices() {
		text := s.GetName() + " " + strings.TrimPrefix(s.GetState().String(), "STATE_")
		if s.GetMessage() != "" {
			text += " (" + s.GetMessage() + ")"
		}
		out = append(out, text)
	}
	return strings.Join(out, ", ")
}

func TestContainerServiceStates(t *testing.T) {
	h := newContainerHarness(t)
	// Nothing runs while an image is missing.
	h.podman.images = map[string]bool{"docker.io/library/postgres:16": true}
	h.podman.pulled = func(context.Context, string) error { return errors.New("unauthorized") }
	if r := h.apply(shopApp(1)); r.Reason != "Downloading" || servicesOf(r) != "db STOPPED, web STOPPED" {
		t.Errorf("at first: %+v, %s", r, servicesOf(r))
	}
	if r := h.news(); r.Reason != "ImageNotDownloaded" || servicesOf(r) != "db STOPPED, web STOPPED" {
		t.Errorf("refused: %+v, %s", r, servicesOf(r))
	}
	// What ran before goes on.
	running := unitState{Active: "active", Run: "1"}
	h.set("db", running)
	h.set("web", unitState{Active: "activating", Sub: "start-pre"})
	if r := h.apply(shopApp(1)); r.Reason != "ImageNotDownloaded" || servicesOf(r) != "db RUNNING, web WAITING (it waits for db to be healthy)" {
		t.Errorf("while a change waits: %+v, %s", r, servicesOf(r))
	}
	h.podman.images["docker.io/library/nginx:1"] = true
	h.units.states = map[string]unitState{}
	h.apply(shopApp(2))
	h.checks = nil
	h.units.states[holderUnit] = running

	finished := unitState{Active: "inactive", Ended: true, Result: "success"}
	for name, tc := range map[string]struct {
		db, web unitState
		want    string
	}{
		"running":    {running, running, "db RUNNING, web RUNNING"},
		"finished":   {running, finished, "db RUNNING, web FINISHED"},
		"starting":   {unitState{Active: "activating", Sub: "start"}, unitState{Active: "activating", Sub: "start-pre"}, "db STARTING (it is starting), web WAITING (it waits for db to be healthy)"},
		"restarting": {running, unitState{Active: "activating", Sub: "auto-restart", Result: "exit-code"}, "db RUNNING, web RESTARTING (it stopped (exit-code) and starts again in 5 seconds; systemd has started it again 0 times)"},
		"failed":     {running, unitState{Active: "failed", Result: "oom-kill"}, "db RUNNING, web FAILED (it stopped (oom-kill))"},
	} {
		h.set("db", tc.db)
		h.set("web", tc.web)
		if r := h.apply(shopApp(2)); servicesOf(r) != tc.want {
			t.Errorf("%s: %s", name, servicesOf(r))
		}
	}
}

// TestContainerNetworkFailure: the status has what Podman said, not where to
// look for it.
func TestContainerNetworkFailure(t *testing.T) {
	h := newContainerHarness(t)
	h.units.fail = map[string]error{"restart": errors.New("systemctl: see journalctl -xeu")}
	h.units.states[holderUnit] = unitState{Active: "failed", Run: "last"}
	h.units.journal = []string{"Error: /dev/net/tun: Permission denied"}
	r := h.apply(shopApp(1))
	if r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "NetworkFailed" || strings.Contains(r.Message, "journalctl") ||
		!strings.HasSuffix(r.Message, "tries again in a minute\nError: /dev/net/tun: Permission denied") || servicesOf(r) != "db STOPPED, web STOPPED" {
		t.Errorf("%+v, %s", r, servicesOf(r))
	}
}

// TestContainerAppStopped: a stopped app stays stopped, over a restart of
// the server too, and keeps its files for when it starts again.
func TestContainerAppStopped(t *testing.T) {
	h := newContainerHarness(t)
	h.apply(shopApp(1))
	running := unitState{Active: "active", Run: "1"}
	h.set("db", running)
	h.set("web", unitState{Active: "failed", Result: "exit-code"})
	h.units.states[holderUnit] = running
	h.units.take()

	o := shopApp(2)
	o.GetContainerApp().Stopped = true
	// Without a service that was in the file: it stops too.
	o.GetContainerApp().Services = o.GetContainerApp().GetServices()[:1]
	r := h.apply(o)
	if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Stopping" || servicesOf(r) != "db RUNNING (it is stopping)" {
		t.Errorf("at first: %+v, %s", r, servicesOf(r))
	}
	if got := h.units.take(); !slices.Equal(got, []string{"daemon-reload", "reset-failed " + webUnit, "stop --no-block " + dbUnit}) {
		t.Errorf("systemctl %q", got)
	}
	for _, u := range []string{dbUnit, webUnit} {
		if h.exists("etc/systemd/system/multi-user.target.wants/"+u) || !h.exists("etc/systemd/system/"+u) {
			t.Errorf("%s starts with the server, or is gone", u)
		}
	}
	// It is not asked twice, nor checked for its health, and the background
	// sees when it has stopped.
	h.set("db", unitState{Active: "deactivating"})
	h.set("web", unitState{Active: "inactive"})
	if r := h.apply(o); r.Reason != "Stopping" || len(h.units.take()) != 0 {
		t.Errorf("while it stops: %+v", r)
	}
	slots := make(chan struct{}, checksAtOnce)
	h.set("db", unitState{Active: "failed", Result: "exit-code"}) // it did not mind the signal
	h.look(context.Background(), slots)
	if r := h.news(); r.State != agentv1.ObjectState_OBJECT_STATE_READY || servicesOf(r) != "db STOPPED" {
		t.Errorf("stopped: %+v, %s", r, servicesOf(r))
	}
	if got := h.units.take(); !slices.Equal(got, []string{"reset-failed " + dbUnit}) {
		t.Errorf("systemctl %q", got)
	}
	// Time alone does not start it.
	h.set("db", unitState{Active: "inactive"})
	h.clock = h.clock.Add(time.Hour)
	if r := h.apply(o); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 {
		t.Errorf("later: %+v", r)
	}

	// Started again, with what changed meanwhile.
	o = proto.CloneOf(o)
	o.Generation, o.GetContainerApp().Stopped = 3, false
	h.apply(o)
	if got := h.units.take(); !slices.Contains(got, "restart --no-block "+dbUnit) || !h.exists("etc/systemd/system/multi-user.target.wants/"+dbUnit) || h.exists("etc/systemd/system/"+webUnit) {
		t.Errorf("started again: %q", got)
	}

	// One that is stopped before it ever ran.
	other := shopApp(1)
	other.Id, other.GetContainerApp().Name, other.GetContainerApp().Stopped = "other", "other", true
	if r := h.apply(other); r.State != agentv1.ObjectState_OBJECT_STATE_READY || servicesOf(r) != "db STOPPED, web STOPPED" {
		t.Errorf("one that never ran: %+v, %s", r, servicesOf(r))
	}
}

func TestContainerRequests(t *testing.T) {
	h := newContainerHarness(t)
	ask := func(body any) *agentv1.AgentResponse {
		t.Helper()
		req := &agentv1.AgentRequest{}
		switch b := body.(type) {
		case *agentv1.ReadContainerLogRequest:
			req.Body = &agentv1.AgentRequest_ReadContainerLog{ReadContainerLog: b}
		case *agentv1.RestartContainerAppRequest:
			req.Body = &agentv1.AgentRequest_RestartContainerApp{RestartContainerApp: b}
		case *agentv1.ReadVolumeSizesRequest:
			req.Body = &agentv1.AgentRequest_ReadVolumeSizes{ReadVolumeSizes: b}
		}
		resp, ok := h.answer(context.Background(), req)
		if !ok {
			t.Fatalf("%T is not answered", body)
		}
		return resp
	}
	if _, ok := h.answer(context.Background(), &agentv1.AgentRequest{}); ok {
		t.Error("answered an unknown request")
	}
	restart := func(service string) *agentv1.RestartContainerAppRequest {
		return &agentv1.RestartContainerAppRequest{Account: "alpha", App: "shop", Service: service}
	}
	o := shopApp(1)
	o.GetContainerApp().Volumes = []string{"data", "later"}
	h.apps["shop"] = o
	if e := ask(restart("")).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "still putting shop in place") {
		t.Errorf("before it is there: %v", e)
	}
	h.apply(o)
	h.units.take()

	// Restarts: one service, or all, without waiting for them.
	for service, units := range map[string]string{"web": webUnit, "": dbUnit + " " + webUnit} {
		if resp := ask(restart(service)); resp.GetRestartContainerApp() == nil {
			t.Errorf("restart %q: %v", service, resp)
		}
		if got := h.units.take(); !slices.Equal(got, []string{"reset-failed " + units, "restart --no-block " + units}) {
			t.Errorf("restart %q: %q", service, got)
		}
		if id := <-h.again; id != "shop" {
			t.Errorf("asked for %s again", id)
		}
	}
	h.units.fail = map[string]error{"restart": errors.New("no\nway")}
	if e := ask(restart("web")).GetError(); e.GetCode() != agentv1.AgentError_CODE_FAILED || !strings.Contains(e.GetMessage(), "no way") {
		t.Errorf("a restart that fails: %v", e)
	}
	h.units.fail = nil

	// Output: one more line than asked for tells that there are more.
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	h.units.log = []logEntry{{at, "old"}, {at.Add(time.Minute), "one"}, {at.Add(2 * time.Minute), "two"}}
	h.units.take()
	log := func(lines uint32, since time.Time) (string, bool) {
		r := ask(&agentv1.ReadContainerLogRequest{Account: "alpha", App: "shop", Service: "web", Lines: lines, Since: timestamppb.New(since)}).GetReadContainerLog()
		var out []string
		for _, l := range r.GetLines() {
			out = append(out, l.GetText())
		}
		return strings.Join(out, " "), r.GetTruncated()
	}
	if got, more := log(2, at.Add(-time.Hour)); got != "one two" || !more {
		t.Errorf("two lines: %q, %v", got, more)
	}
	if got := h.units.take(); !slices.Equal(got, []string{"log " + webUnit + " 3"}) {
		t.Errorf("journal %q", got)
	}
	// An earlier app's of the same name are left out.
	if got, more := log(5, at.Add(time.Second)); got != "one two" || more {
		t.Errorf("since: %q, %v", got, more)
	}

	// Sizes: of the volumes that are there.
	data := filepath.Join(h.root, podman.StoreDir, "alpha/.local/share/containers/storage/volumes/shop_data/_data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "x"), make([]byte, 100_000), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := ask(&agentv1.ReadVolumeSizesRequest{Account: "alpha", App: "shop"}).GetReadVolumeSizes().GetVolumes(); len(v) != 1 || v[0].GetName() != "data" || v[0].GetSizeBytes() < 100_000 {
		t.Errorf("volumes %v", v)
	}

	const invalid, missing = agentv1.AgentError_CODE_INVALID, agentv1.AgentError_CODE_NOT_FOUND
	for name, tc := range map[string]struct {
		body any
		code agentv1.AgentError_Code
	}{
		"another account's":    {&agentv1.ReadContainerLogRequest{Account: "beta", App: "shop", Service: "web", Lines: 1}, missing},
		"no such service":      {&agentv1.ReadContainerLogRequest{Account: "alpha", App: "shop", Service: "../web", Lines: 1}, missing},
		"no service":           {&agentv1.ReadContainerLogRequest{Account: "alpha", App: "shop", Lines: 1}, invalid},
		"no lines":             {&agentv1.ReadContainerLogRequest{Account: "alpha", App: "shop", Service: "web"}, invalid},
		"too many lines":       {&agentv1.ReadContainerLogRequest{Account: "alpha", App: "shop", Service: "web", Lines: 1001}, invalid},
		"a bad name":           {&agentv1.RestartContainerAppRequest{Account: "alpha", App: "shop.service evil"}, invalid},
		"restart no service":   {restart("mail"), missing},
		"sizes of no such app": {&agentv1.ReadVolumeSizesRequest{Account: "alpha", App: "blog"}, missing},
	} {
		if e := ask(tc.body).GetError(); e.GetCode() != tc.code {
			t.Errorf("%s: %v", name, e)
		}
	}
	stopped := proto.CloneOf(o)
	stopped.GetContainerApp().Stopped = true
	h.apps["shop"] = stopped
	if e := ask(restart("")).GetError(); e.GetCode() != invalid || e.GetMessage() != "shop is stopped: start it instead" {
		t.Errorf("a stopped app: %v", e)
	}
	stopped.Deleted = true
	if e := ask(restart("")).GetError(); e.GetCode() != missing {
		t.Errorf("a removed app: %v", e)
	}
}

// TestContainerPorts: a service gets its port back from another account's
// process, as a web app does.
func TestContainerPorts(t *testing.T) {
	const own, other, port = 100000, 100001, 20001
	setup := func(t *testing.T, web unitState) *containerHarness {
		t.Helper()
		h := newContainerHarness(t)
		h.apply(shopApp(1))
		h.checks = nil
		h.units.states[holderUnit] = unitState{Active: "active"}
		h.set("db", unitState{Active: "active", Run: "1"})
		h.set("web", web)
		h.apply(shopApp(1))
		h.units.take()
		h.units.started = func(unit string) {
			if unit == webUnit && len(h.listens[port]) == 0 {
				h.listens[port] = []uint32{own}
			}
		}
		return h
	}
	for name, st := range map[string]unitState{
		"it starts again":        {Active: "activating", Sub: "auto-restart", Result: "exit-code"},
		"systemd stopped trying": {Active: "failed", Result: "exit-code"},
	} {
		t.Run(name, func(t *testing.T) {
			h := setup(t, st)
			h.listens[port] = []uint32{other}
			h.checkPorts(bg)
			if got := h.table.take(); !slices.Equal(got, []string{"pause 100001", "end 100001 100001", "resume 100001"}) {
				t.Errorf("ports: %q", got)
			}
			if got := h.units.take(); !slices.Equal(got, []string{"reset-failed " + webUnit, "restart --no-block " + webUnit}) {
				t.Errorf("systemctl: %q", got)
			}
			r := h.news()
			if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "PortTaken" || !strings.Contains(r.Message, "the service web lost its port: the account with UID 100001 held this app's port 20001") ||
				!strings.Contains(servicesOf(r), "web UNHEALTHY (it lost its port") {
				t.Errorf("status: %+v, %s", r, servicesOf(r))
			}
			// All is well at the next look.
			h.checkPorts(bg)
			if r := h.news(); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
				t.Errorf("later: %+v", r)
			}
		})
	}
	for name, st := range map[string]unitState{
		"one that waits":     {Active: "activating", Sub: "start-pre"},
		"one that ended":     {Active: "inactive", Ended: true, Result: "success"},
		"one with its port":  {Active: "active", Run: "1"},
		"one that crashes":   {Active: "activating", Sub: "auto-restart"},
		"one for the server": {Active: "active", Run: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			h := setup(t, st)
			want := 0
			switch name {
			case "one with its port":
				h.listens[port] = []uint32{own}
			case "one for the server":
				h.listens[port] = []uint32{33}
				want = 1
			}
			h.checkPorts(bg)
			if got := append(h.table.take(), h.units.take()...); len(got) != 0 {
				t.Errorf("calls %q", got)
			}
			if len(h.portNotes) != want {
				t.Errorf("notes %v", h.portNotes)
			}
		})
	}
	t.Run("a stopped app", func(t *testing.T) {
		h := setup(t, unitState{Active: "active", Run: "1"})
		o := shopApp(2)
		o.GetContainerApp().Stopped = true
		h.apps["shop"] = o
		h.listens[port] = []uint32{other}
		h.checkPorts(bg)
		if got := append(h.table.take(), h.units.take()...); len(got) != 0 {
			t.Errorf("calls %q", got)
		}
	})
}
