// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestProcessServiceRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_processes_proto.Services().ByName("ProcessService").Methods()
	tests := map[string]auth.Rule{
		"ListProcesses":             {Permission: auth.PermHostingRead},
		"PreviewSchedule":           {Permission: auth.PermHostingRead, Own: true},
		"CreateProcess":             {Permission: auth.PermHostingManage},
		"UpdateProcess":             {Permission: auth.PermHostingManage},
		"RemoveProcess":             {Permission: auth.PermHostingManage},
		"SetEnvironmentVariable":    {Permission: auth.PermHostingManage},
		"RemoveEnvironmentVariable": {Permission: auth.PermHostingManage},
		"StartProcess":              {Permission: auth.PermHostingManage},
		"StopProcess":               {Permission: auth.PermHostingManage},
		"RestartProcess":            {Permission: auth.PermHostingManage},
		"BuildProcess":              {Permission: auth.PermHostingManage},
		"StopProcessBuild":          {Permission: auth.PermHostingManage},
		"ReadProcessBuild":          {Permission: auth.PermHostingRead},
		"ReadProcessLog":            {Permission: auth.PermHostingRead},
		"RunProcess":                {Permission: auth.PermHostingManage},
		"ListProcessRuns":           {Permission: auth.PermHostingRead},
	}
	if methods.Len() != len(tests) {
		t.Errorf("ProcessService has %d methods, the test knows %d", methods.Len(), len(tests))
	}
	for name, want := range tests {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func node22() *hostingv1.Runtime {
	return &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_NODE, Version: "22"}
}

// processObject returns the process's object in its server's desired state.
func (h *harness) processObject(node uuid.UUID, id string) (db.NodeObject, *agentv1.ProcessSpec) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: process.Kind, ObjectID: uuid.MustParse(id)})
	if err != nil {
		h.t.Fatalf("the process's object: %v", err)
	}
	spec := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(o.Spec, spec); err != nil {
		h.t.Fatal(err)
	}
	return o, spec.GetProcess()
}

func TestProcesses(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bob", "")
	h.sync()
	create := func(project, name string, kind hostingv1.ProcessKind, st *hostingv1.ProcessSettings) (*hostingv1.Process, error) {
		res, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{ProjectId: project, Name: name, Kind: kind, Settings: st})
		return res.GetProcess(), err
	}

	// A web app gets the server's first free port; another project's next
	// web app the next one.
	api, err := create(alice.GetId(), "api", hostingv1.ProcessKind_PROCESS_KIND_WEB, &hostingv1.ProcessSettings{
		Command: "node server.js", Folder: "apps/api/", Runtime: node22(), HealthPath: "/healthz",
	})
	if err != nil {
		t.Fatal(err)
	}
	if api.GetPort() != process.FirstPort || api.GetSettings().GetFolder() != "apps/api" ||
		api.GetState() != hostingv1.ProcessState_PROCESS_STATE_WAITING {
		t.Errorf("api %v", api)
	}
	web2, err := create(bob.GetId(), "site", hostingv1.ProcessKind_PROCESS_KIND_WEB, &hostingv1.ProcessSettings{
		Command: "python3 app.py",
		Runtime: &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_PYTHON, Version: "3.12"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if web2.GetPort() != process.FirstPort+1 {
		t.Errorf("second port %d", web2.GetPort())
	}
	worker, err := create(alice.GetId(), "queue", hostingv1.ProcessKind_PROCESS_KIND_WORKER, &hostingv1.ProcessSettings{
		Command: "php artisan queue:work", Runtime: &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_PHP, Version: "8.4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if worker.GetPort() != 0 {
		t.Errorf("a worker got port %d", worker.GetPort())
	}
	job, err := create(alice.GetId(), "scheduler", hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED, &hostingv1.ProcessSettings{
		Command: "php artisan schedule:run", Schedule: "* * * * *", TimeZone: "Europe/Paris",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(job.GetNextRuns()) != 5 || job.GetSettings().GetTimeLimitSeconds() != process.DefaultTimeLimit ||
		job.GetSettings().GetRuntime().GetKind() != hostingv1.RuntimeKind_RUNTIME_KIND_NONE {
		t.Errorf("job %v", job)
	}
	if d := h.auditDetails(audit.ActionProcessCreated, "process"); d["project"] != "alice" || d["name"] != "scheduler" || d["schedule"] != "* * * * *" {
		t.Errorf("audit %v", d)
	}

	// Refusals.
	good := func() *hostingv1.ProcessSettings {
		return &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()}
	}
	with := func(f func(*hostingv1.ProcessSettings)) *hostingv1.ProcessSettings { s := good(); f(s); return s }
	web := hostingv1.ProcessKind_PROCESS_KIND_WEB
	for name, tc := range map[string]struct {
		name string
		kind hostingv1.ProcessKind
		st   *hostingv1.ProcessSettings
		code connect.Code
	}{
		"a bad name":         {"Api", web, good(), connect.CodeInvalidArgument},
		"no kind":            {"x1", hostingv1.ProcessKind_PROCESS_KIND_UNSPECIFIED, good(), connect.CodeInvalidArgument},
		"no command":         {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.Command = " " }), connect.CodeInvalidArgument},
		"two lines":          {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.Command = "a\nb" }), connect.CodeInvalidArgument},
		"a folder out":       {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.Folder = "../bob" }), connect.CodeInvalidArgument},
		"an old Node.js":     {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.Runtime.Version = "18" }), connect.CodeInvalidArgument},
		"too little memory":  {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.MemoryMaxBytes = 1 << 20 }), connect.CodeInvalidArgument},
		"too much memory":    {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.MemoryMaxBytes = 1 << 40 }), connect.CodeInvalidArgument},
		"a schedule on web":  {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.Schedule = "* * * * *" }), connect.CodeInvalidArgument},
		"a bad health path":  {"x1", web, with(func(s *hostingv1.ProcessSettings) { s.HealthPath = "healthz" }), connect.CodeInvalidArgument},
		"a worker's health":  {"x1", hostingv1.ProcessKind_PROCESS_KIND_WORKER, with(func(s *hostingv1.ProcessSettings) { s.HealthPath = "/h" }), connect.CodeInvalidArgument},
		"no schedule":        {"x1", hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED, good(), connect.CodeInvalidArgument},
		"a bad schedule":     {"x1", hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED, with(func(s *hostingv1.ProcessSettings) { s.Schedule = "61 * * * *" }), connect.CodeInvalidArgument},
		"a short time limit": {"x1", hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED, with(func(s *hostingv1.ProcessSettings) { s.Schedule = "@daily"; s.TimeLimitSeconds = 5 }), connect.CodeInvalidArgument},
		"a name taken":       {"api", web, good(), connect.CodeAlreadyExists},
	} {
		if _, err := create(alice.GetId(), tc.name, tc.kind, tc.st); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := create(uuid.NewString(), "x1", web, good()); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no such project: %v", err)
	}

	// The list: by name, with the runtimes offered.
	list, err := procs.ListProcesses(h.owner, &hostingv1.ListProcessesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range list.GetProcesses() {
		names = append(names, p.GetName())
	}
	if !slices.Equal(names, []string{"api", "queue", "scheduler"}) || len(list.GetRuntimes()) < 5 {
		t.Errorf("list %v, runtimes %v", names, list.GetRuntimes())
	}

	// Its desired state: the spec as the agent needs it.
	h.sync()
	o, spec := h.processObject(node, api.GetId())
	if spec.GetAccount() != "alice" || spec.GetUid() != alice.GetUid() || spec.GetKind() != "web" || spec.GetPort() != process.FirstPort ||
		spec.GetFolder() != "/home/alice/apps/api" || spec.GetRuntime() != "node-22" || spec.GetHealthPath() != "/healthz" {
		t.Errorf("spec %v", spec)
	}
	_, jobSpec := h.processObject(node, job.GetId())
	if !slices.Equal(jobSpec.GetCalendar(), []string{"*-*-* *:*:00 Europe/Paris"}) || jobSpec.GetTimeLimitSeconds() != 3600 {
		t.Errorf("job spec %v", jobSpec)
	}

	// A change raises the generation; the kind and name stay.
	changed, err := procs.UpdateProcess(h.owner, &hostingv1.UpdateProcessRequest{Id: api.GetId(), Settings: &hostingv1.ProcessSettings{
		Command: "node dist/server.js", Runtime: &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_NODE, Version: "24"},
		BuildCommand: "npm ci && npm run build", MemoryMaxBytes: 256 << 20,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if changed.GetProcess().GetPort() != api.GetPort() || changed.GetProcess().GetSettings().GetBuildCommand() != "npm ci && npm run build" {
		t.Errorf("changed %v", changed)
	}
	h.sync()
	if o2, spec := h.processObject(node, api.GetId()); o2.Generation != o.Generation+1 || spec.GetRuntime() != "node-24" || spec.GetMemoryMaxBytes() != 256<<20 {
		t.Errorf("after the change: generation %d, %v", o2.Generation, spec)
	}
	if _, err := procs.UpdateProcess(h.owner, &hostingv1.UpdateProcessRequest{Id: worker.GetId(), Settings: &hostingv1.ProcessSettings{
		Command: "x", Schedule: "@daily",
	}}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a worker given a schedule: %v", err)
	}

	// Removed: a tombstone, and its port stays taken until the server
	// confirms.
	if _, err := procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: api.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if o, _ := h.processObject(node, api.GetId()); !o.Deleted {
		t.Error("no tombstone")
	}
	again, err := create(alice.GetId(), "api2", web, good())
	if err != nil || again.GetPort() != process.FirstPort+2 {
		t.Errorf("a port while the old one is being removed: %v, %v", again, err)
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		return h.svc.processDeleted(bg, q, uuid.MustParse(api.GetId()), h.now)
	}); err != nil {
		t.Fatal(err)
	}
	third, err := create(alice.GetId(), "api3", web, good())
	if err != nil || third.GetPort() != process.FirstPort {
		t.Errorf("the freed port: %v, %v", third, err)
	}

	// A project may have 20.
	for i := len(list.GetProcesses()) + 1; i < process.MaxPerProject; i++ {
		if _, err := create(alice.GetId(), "w"+strings.Repeat("x", i), hostingv1.ProcessKind_PROCESS_KIND_WORKER, good()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := create(alice.GetId(), "one-more", hostingv1.ProcessKind_PROCESS_KIND_WORKER, good()); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a 21st: %v", err)
	}

	// The project's removal takes its processes.
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: bob.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if o, _ := h.processObject(node, web2.GetId()); !o.Deleted {
		t.Error("the removed project's process has no tombstone")
	}
}

func TestEnvironment(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bob", "")
	h.sync()
	api, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "api",
		Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB, Settings: &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	before, _ := h.processObject(node, api.GetProcess().GetId())
	set := func(process, name, value string, secret bool) error {
		_, err := procs.SetEnvironmentVariable(h.owner, &hostingv1.SetEnvironmentVariableRequest{
			ProjectId: alice.GetId(), ProcessId: process, Name: name, Value: value, Secret: secret,
		})
		return err
	}
	id := api.GetProcess().GetId()
	for _, v := range []struct {
		process, name, value string
		secret               bool
	}{
		{"", "NODE_ENV", "production", false},
		{"", "DATABASE_URL", "postgres://u:hunter2@localhost/db", true},
		{id, "NODE_ENV", "staging", false},
		{id, "API_KEY", "k-123", true},
	} {
		if err := set(v.process, v.name, v.value, v.secret); err != nil {
			t.Fatalf("%s: %v", v.name, err)
		}
	}

	// Secrets are never shown again.
	list, err := procs.ListProcesses(h.owner, &hostingv1.ListProcessesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range append(list.GetEnvironment(), list.GetProcesses()[0].GetEnvironment()...) {
		if v.GetSecret() != (v.GetName() == "DATABASE_URL" || v.GetName() == "API_KEY") || (v.GetSecret() && v.GetValue() != "") {
			t.Errorf("variable %v", v)
		}
	}
	if len(list.GetEnvironment()) != 2 || len(list.GetProcesses()[0].GetEnvironment()) != 2 {
		t.Errorf("environment %v / %v", list.GetEnvironment(), list.GetProcesses()[0].GetEnvironment())
	}

	// In the store and the desired state, sealed; bound to their place.
	h.sync()
	o, spec := h.processObject(node, id)
	if o.Generation <= before.Generation {
		t.Error("an environment change raised no generation")
	}
	for _, raw := range [][]byte{o.Spec} {
		if bytes.Contains(raw, []byte("hunter2")) || bytes.Contains(raw, []byte("k-123")) {
			t.Error("a secret in the clear in the desired state")
		}
	}
	var names []string
	for _, e := range spec.GetEnvironment() {
		names = append(names, e.GetName())
	}
	// The project's first, then the process's own: its NODE_ENV wins.
	if !slices.Equal(names, []string{"DATABASE_URL", "NODE_ENV", "API_KEY", "NODE_ENV"}) || spec.GetEnvironment()[3].GetValue().GetValue() != "staging" {
		t.Errorf("environment %v", spec.GetEnvironment())
	}
	secret := spec.GetEnvironment()[0].GetValue()
	plain, err := h.keyring.Open(secret.GetSealed(), secret.GetAad())
	if err != nil || string(plain) != "postgres://u:hunter2@localhost/db" {
		t.Errorf("the sealed secret: %q, %v", plain, err)
	}
	if _, err := h.keyring.Open(secret.GetSealed(), spec.GetEnvironment()[2].GetValue().GetAad()); err == nil {
		t.Error("a secret opened under another variable's binding")
	}
	// The audit names the variable, never its value.
	if d := h.auditDetails(audit.ActionEnvironmentSet, "hosting_account"); d["name"] != "API_KEY" || d["process"] != "api" || d["secret"] != "true" {
		t.Errorf("audit %v", d)
	}
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if bytes.Contains(r.Details, []byte("hunter2")) || bytes.Contains(r.Details, []byte("k-123")) {
			t.Errorf("a secret in the audit log: %s", r.Details)
		}
	}

	// Refusals.
	for name, err := range map[string]error{
		"a bad name":        set("", "1X", "v", false),
		"a reserved name":   set("", "PORT", "8080", false),
		"an Innkeeper name": set("", "INNKEEPER_X", "v", false),
		"a NUL":             set("", "X", "a\x00b", false),
		"another's process": func() error {
			_, err := procs.SetEnvironmentVariable(h.owner, &hostingv1.SetEnvironmentVariableRequest{ProjectId: bob.GetId(), ProcessId: id, Name: "X", Value: "v"})
			return err
		}(),
		"a process ID": set("not-an-id", "X", "v", false),
		"a missing removal": func() error {
			_, err := procs.RemoveEnvironmentVariable(h.owner, &hostingv1.RemoveEnvironmentVariableRequest{ProjectId: alice.GetId(), Name: "NOPE"})
			return err
		}(),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// Removed: it goes from the desired state.
	if _, err := procs.RemoveEnvironmentVariable(h.owner, &hostingv1.RemoveEnvironmentVariableRequest{ProjectId: alice.GetId(), ProcessId: id, Name: "API_KEY"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.processObject(node, id); len(spec.GetEnvironment()) != 3 {
		t.Errorf("after the removal: %v", spec.GetEnvironment())
	}

	// At most 100 per environment; replacing one is still fine.
	for i := 2; i < process.MaxVariables; i++ { // two are there already
		if err := set("", "V"+strings.Repeat("A", i), "v", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := set("", "ONE_MORE", "v", false); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a 101st: %v", err)
	}
	if err := set("", "NODE_ENV", "test", false); err != nil {
		t.Errorf("replacing at the limit: %v", err)
	}
}

func TestPreviewSchedule(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	res, err := procs.PreviewSchedule(h.owner, &hostingv1.PreviewScheduleRequest{Schedule: "0 0 13 * 5"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.GetNextRuns()) != 5 || len(res.GetTimerLines()) != 2 {
		t.Errorf("preview %v", res)
	}
	if _, err := procs.PreviewSchedule(h.owner, &hostingv1.PreviewScheduleRequest{Schedule: "@reboot"}); codeOf(err) != connect.CodeInvalidArgument ||
		!strings.Contains(err.Error(), "worker") {
		t.Errorf("@reboot: %v", err)
	}
}

// TestProcessControls: a stop is part of the desired state and shows once
// the server applied it; restarts and log reads go to the server.
func TestProcessControls(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB,
		Settings: &hostingv1.ProcessSettings{Command: "node server.js", Runtime: node22()},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := res.GetProcess()
	h.sync()
	report := func(generation int64) {
		t.Helper()
		if _, err := q.SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: generation, State: "ready", Now: h.now, NodeID: node, Kind: process.Kind, ObjectID: uuid.MustParse(api.GetId()),
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(1)

	stopped, err := procs.StopProcess(h.owner, &hostingv1.StopProcessRequest{Id: api.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if st := stopped.GetProcess().GetState(); st != hostingv1.ProcessState_PROCESS_STATE_APPLYING {
		t.Errorf("before the server applies it: %v", st)
	}
	h.sync()
	row, spec := h.processObject(node, api.GetId())
	if !spec.GetStopped() || row.Generation != 2 {
		t.Errorf("spec %v, generation %d", spec, row.Generation)
	}
	report(2)
	list, err := procs.ListProcesses(h.owner, &hostingv1.ListProcessesRequest{ProjectId: alice.GetId()})
	if err != nil || list.GetProcesses()[0].GetState() != hostingv1.ProcessState_PROCESS_STATE_STOPPED || !list.GetProcesses()[0].GetStopped() {
		t.Errorf("after the server applied it: %v, %v", list.GetProcesses(), err)
	}
	if d := h.auditDetails(audit.ActionProcessStopped, "process"); d["name"] != "api" || d["project"] != "alice" {
		t.Errorf("audit %v", d)
	}
	// Asking again changes nothing.
	if _, err := procs.StopProcess(h.owner, &hostingv1.StopProcessRequest{Id: api.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, _ := h.processObject(node, api.GetId()); row.Generation != 2 {
		t.Errorf("a second stop made generation %d", row.Generation)
	}
	// Stopped, it cannot be restarted: it is started.
	if _, err := procs.RestartProcess(h.owner, &hostingv1.RestartProcessRequest{Id: api.GetId()}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("restarting a stopped process: %v", err)
	}
	started, err := procs.StartProcess(h.owner, &hostingv1.StartProcessRequest{Id: api.GetId()})
	if err != nil || started.GetProcess().GetState() == hostingv1.ProcessState_PROCESS_STATE_STOPPED {
		t.Fatalf("start: %v, %v", started, err)
	}
	h.sync()
	if _, spec := h.processObject(node, api.GetId()); spec.GetStopped() {
		t.Error("still stopped in the desired state")
	}
	if d := h.auditDetails(audit.ActionProcessStarted, "process"); d["name"] != "api" {
		t.Errorf("audit %v", d)
	}

	// What is asked of the server directly does not overtake a change: it would build, run or restart
	// what was there before.
	pr, err := procs.liveProcess(h.owner, api.GetId())
	if err != nil {
		t.Fatal(err)
	}
	seen := func(generation int64) {
		if _, err := h.st.Pool().Exec(bg, `UPDATE node_objects SET observed_generation = $2 WHERE object_id = $1`, pr.ID, generation); err != nil {
			t.Error(err)
		}
	}
	seen(pr.Generation - 1)
	if err := procs.awaitGeneration(h.owner, pr, 300*time.Millisecond); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "still taking over the last change") {
		t.Errorf("a change that has not arrived: %v", err)
	}
	begun := time.Now()
	time.AfterFunc(300*time.Millisecond, func() { seen(pr.Generation) })
	if err := procs.awaitGeneration(h.owner, pr, 10*time.Second); err != nil || time.Since(begun) < 300*time.Millisecond {
		t.Errorf("a change that arrives: %v after %v", err, time.Since(begun))
	}

	// Requests to the server: checked first; the test's server has no stream.
	for name, tc := range map[string]struct {
		call func() error
		code connect.Code
	}{
		"restart, offline": {func() error {
			_, err := procs.RestartProcess(h.owner, &hostingv1.RestartProcessRequest{Id: api.GetId()})
			return err
		}, connect.CodeFailedPrecondition},
		"log, offline": {func() error {
			_, err := procs.ReadProcessLog(h.owner, &hostingv1.ReadProcessLogRequest{Id: api.GetId()})
			return err
		}, connect.CodeFailedPrecondition},
		"log, too many lines": {func() error {
			_, err := procs.ReadProcessLog(h.owner, &hostingv1.ReadProcessLogRequest{Id: api.GetId(), Lines: 1001})
			return err
		}, connect.CodeInvalidArgument},
		"log, no such process": {func() error {
			_, err := procs.ReadProcessLog(h.owner, &hostingv1.ReadProcessLogRequest{Id: uuid.NewString()})
			return err
		}, connect.CodeNotFound},
		"log of a run, a bad ID": {func() error {
			_, err := procs.ReadProcessLog(h.owner, &hostingv1.ReadProcessLogRequest{Id: api.GetId(), RunId: "../x"})
			return err
		}, connect.CodeInvalidArgument},
		"build, no command": {func() error {
			_, err := procs.BuildProcess(h.owner, &hostingv1.BuildProcessRequest{Id: api.GetId()})
			return err
		}, connect.CodeFailedPrecondition},
		"build, no such process": {func() error {
			_, err := procs.BuildProcess(h.owner, &hostingv1.BuildProcessRequest{Id: uuid.NewString()})
			return err
		}, connect.CodeNotFound},
		"last build, offline": {func() error {
			_, err := procs.ReadProcessBuild(h.owner, &hostingv1.ReadProcessBuildRequest{Id: api.GetId()})
			return err
		}, connect.CodeFailedPrecondition},
		"last build, too many lines": {func() error {
			_, err := procs.ReadProcessBuild(h.owner, &hostingv1.ReadProcessBuildRequest{Id: api.GetId(), Lines: 1001})
			return err
		}, connect.CodeInvalidArgument},
		"stop a build, offline": {func() error {
			_, err := procs.StopProcessBuild(h.owner, &hostingv1.StopProcessBuildRequest{Id: api.GetId()})
			return err
		}, connect.CodeFailedPrecondition},
		"stop a build, a bad ID": {func() error {
			_, err := procs.StopProcessBuild(h.owner, &hostingv1.StopProcessBuildRequest{Id: "api"})
			return err
		}, connect.CodeInvalidArgument},
		"runs of a web app": {func() error {
			_, err := procs.ListProcessRuns(h.owner, &hostingv1.ListProcessRunsRequest{Id: api.GetId()})
			return err
		}, connect.CodeInvalidArgument},
		"run a web app": {func() error {
			_, err := procs.RunProcess(h.owner, &hostingv1.RunProcessRequest{Id: api.GetId()})
			return err
		}, connect.CodeInvalidArgument},
		"restart, a bad ID": {func() error {
			_, err := procs.RestartProcess(h.owner, &hostingv1.RestartProcessRequest{Id: "api"})
			return err
		}, connect.CodeInvalidArgument},
		"stop, no such process": {func() error {
			_, err := procs.StopProcess(h.owner, &hostingv1.StopProcessRequest{Id: uuid.NewString()})
			return err
		}, connect.CodeNotFound},
	} {
		if err := tc.call(); code(err) != tc.code {
			t.Errorf("%s: %v, want %v", name, err, tc.code)
		}
	}
}

// TestScheduledJobRuns: a job's runs, and a run by hand, go to its server;
// the test's has no stream.
func TestScheduledJobRuns(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "nightly", Kind: hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED,
		Settings: &hostingv1.ProcessSettings{Command: "./nightly.sh", Schedule: "30 2 13 * 5", TimeZone: "Europe/Paris"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetProcess().GetId()
	h.sync()
	// Its server gets the timer's lines and the default time limit.
	if _, spec := h.processObject(node, id); len(spec.GetCalendar()) != 2 || spec.GetTimeLimitSeconds() != process.DefaultTimeLimit {
		t.Errorf("spec %v", spec)
	}
	if _, err := procs.RunProcess(h.owner, &hostingv1.RunProcessRequest{Id: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("run, offline: %v", err)
	}
	if _, err := procs.ListProcessRuns(h.owner, &hostingv1.ListProcessRunsRequest{Id: id}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("runs, offline: %v", err)
	}
	if _, err := procs.StopProcess(h.owner, &hostingv1.StopProcessRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := procs.RunProcess(h.owner, &hostingv1.RunProcessRequest{Id: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "start it first") {
		t.Errorf("run, stopped: %v", err)
	}
}

func TestProcessRuns(t *testing.T) {
	// Output older than the process is an earlier one's, but for a server's
	// clock that is a little behind.
	made := time.Date(2026, 12, 22, 8, 0, 10, 0, time.UTC)
	if got := outputSince(db.GetProcessRow{CreatedAt: made}).AsTime(); !got.Equal(made.Add(-10 * time.Second)) {
		t.Errorf("output since %v", got)
	}
	// Each of the agent's states has one of the API's.
	for n := range agentv1.ProcessRun_State_name {
		if got := runStates[agentv1.ProcessRun_State(n)]; int32(got) != n {
			t.Errorf("state %d is %v", n, got)
		}
	}
	seven := int32(7)
	start := timestamppb.New(time.Unix(1, 0))
	got := processRuns([]*agentv1.ProcessRun{
		{Id: "a", State: agentv1.ProcessRun_STATE_RUNNING, StartedAt: start},
		{Id: "b", State: agentv1.ProcessRun_STATE_FAILED, StartedAt: start, EndedAt: timestamppb.New(time.Unix(2, 0)), ExitStatus: &seven},
	})
	if len(got) != 2 || got[0].GetEndedAt() != nil || got[0].ExitStatus != nil || got[1].GetId() != "b" || got[1].GetExitStatus() != 7 ||
		got[1].GetEndedAt().GetSeconds() != 2 || got[1].GetState() != hostingv1.ProcessRunState_PROCESS_RUN_STATE_FAILED {
		t.Errorf("runs %v", got)
	}
}

// TestProcessBuilds: a build command reaches the server, and a build goes to
// it, stopped or not; the test's has no stream.
func TestProcessBuilds(t *testing.T) {
	h := newHarness(t)
	procs := processHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB,
		Settings: &hostingv1.ProcessSettings{Command: "node server.js", Runtime: node22(), BuildCommand: "npm ci && npm run build"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetProcess().GetId()
	h.sync()
	if _, spec := h.processObject(node, id); spec.GetBuildCommand() != "npm ci && npm run build" {
		t.Errorf("spec %v", spec)
	}
	for _, stop := range []bool{false, true} {
		if stop {
			if _, err := procs.StopProcess(h.owner, &hostingv1.StopProcessRequest{Id: id}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := procs.BuildProcess(h.owner, &hostingv1.BuildProcessRequest{Id: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not connected") {
			t.Errorf("build, stopped %v, offline: %v", stop, err)
		}
	}

	at := timestamppb.New(time.Unix(9, 0))
	start := timestamppb.New(time.Unix(1, 0))
	four := int32(4)
	got := processBuild(&agentv1.ReadProcessBuildResponse{
		Build: &agentv1.ProcessRun{Id: "b", State: agentv1.ProcessRun_STATE_FAILED, StartedAt: start, ExitStatus: &four},
		Lines: []*agentv1.ProcessLogLine{{Time: start, Text: "oops"}}, Truncated: true,
	}, at)
	if b := got.GetBuild(); b.GetState() != hostingv1.ProcessRunState_PROCESS_RUN_STATE_FAILED || b.GetExitStatus() != 4 ||
		len(got.GetLines()) != 1 || got.GetLines()[0].GetText() != "oops" || !got.GetTruncated() || got.GetReadAt() != at {
		t.Errorf("build %v", got)
	}
	if none := processBuild(&agentv1.ReadProcessBuildResponse{}, at); none.GetBuild() != nil {
		t.Errorf("no build: %v", none)
	}
}
