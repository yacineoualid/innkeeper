// SPDX-License-Identifier: AGPL-3.0-only

package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	updatev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1/updatev1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// fleet is some servers with agents, as far as updates go.
type fleet struct {
	*harness
	ids     map[string]uuid.UUID
	agents  map[uuid.UUID]*fakeAgent
	started []string

	place         bool
	backupEnded   bool
	backupProblem string
	backup        *uuid.UUID
}

type fakeAgent struct {
	name    string
	offline bool
	refuses *agentv1.AgentError
	update  *agentv1.Update
}

// newFleet has a main server and two others, all in 0.2.0, and a newer release.
func newFleet(t *testing.T) *fleet {
	t.Helper()
	f := &fleet{harness: newHarness(t, "0.2.0"), ids: map[string]uuid.UUID{}, agents: map[uuid.UUID]*fakeAgent{}}
	for i, name := range []string{"web2", "main", "web1"} {
		roles := "{web}"
		if name == "main" {
			roles = "{control,web}"
		}
		var id uuid.UUID
		if err := f.st.Pool().QueryRow(bg, `INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, agent_version, facts)
			VALUES (gen_random_uuid(), $1, $2, $3, $1, now(), '0.2.0', '{}') RETURNING id`, name, roles, f.now.Add(time.Duration(i)*time.Hour)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f.ids[name], f.agents[id] = id, &fakeAgent{name: name}
	}
	f.svc.cfg.Ask = f.ask
	f.svc.cfg.BackedUp = func(context.Context, *db.Queries) (bool, error) { return f.place, nil }
	f.svc.cfg.BackUp = func(context.Context, *db.Queries, uuid.UUID) (*uuid.UUID, error) { return f.backup, nil }
	f.svc.cfg.BackupEnded = func(context.Context, uuid.UUID) (bool, string, error) { return f.backupEnded, f.backupProblem, nil }
	f.releases("v0.3.0")
	f.describe("0.3.0", "0.2.0")
	f.turn()
	return f
}

func (f *fleet) ask(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
	a := f.agents[node]
	if a.offline {
		return nil, nodes.ErrOffline
	}
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_StartUpdate:
		if a.refuses != nil {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: a.refuses}}, nil
		}
		f.started = append(f.started, a.name)
		a.update = &agentv1.Update{Version: b.StartUpdate.GetVersion(), Step: agentv1.UpdateStep_UPDATE_STEP_LOOK}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartUpdate{StartUpdate: &agentv1.StartUpdateResponse{}}}, nil
	case *agentv1.AgentRequest_ReadUpdate:
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadUpdate{ReadUpdate: &agentv1.ReadUpdateResponse{Update: a.update}}}, nil
	}
	f.Fatalf("asked for %v", req)
	return nil, nil
}

func (f *fleet) ctx() context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: f.user, Name: "Ada"})
}

func (f *fleet) install(version string, withoutBackup bool) error {
	_, err := f.svc.InstallUpdate(f.ctx(), &updatev1.InstallUpdateRequest{Version: version, WithoutBackup: withoutBackup})
	return err
}

// step goes on, some times, and says whether there is more.
func (f *fleet) step(n int) (more bool) {
	f.Helper()
	for range n {
		var err error
		if more, err = f.svc.Step(bg); err != nil {
			f.Fatal(err)
		}
	}
	return more
}

// says has a server's ik-update say how far it is.
func (f *fleet) says(name string, step agentv1.UpdateStep, result agentv1.UpdateResult, problem string) {
	f.Helper()
	a := f.agents[f.ids[name]]
	if a.update == nil {
		f.Fatalf("%s was not told to update", name)
	}
	a.update.Step, a.update.Result, a.update.Problem = step, result, problem
	if result == agentv1.UpdateResult_UPDATE_RESULT_INSTALLED {
		if _, err := f.st.Pool().Exec(bg, "UPDATE nodes SET agent_version = $2 WHERE id = $1", f.ids[name], a.update.Version); err != nil {
			f.Fatal(err)
		}
	}
}

func (f *fleet) run() *updatev1.UpdateRun {
	f.Helper()
	return f.get().GetRun()
}

const (
	check  = agentv1.UpdateStep_UPDATE_STEP_CHECK
	noStep = agentv1.UpdateResult_UPDATE_RESULT_UNSPECIFIED
	good   = agentv1.UpdateResult_UPDATE_RESULT_INSTALLED
)

func TestInstallOnAll(t *testing.T) {
	f := newFleet(t)
	f.place = true
	id := uuid.New()
	if err := f.st.Pool().QueryRow(bg, "INSERT INTO backups (kind, state, created_at) VALUES ('manual', 'waiting', now()) RETURNING id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.backup = &id
	u := f.get()
	if u.GetRun() != nil || u.GetImpossible() != "" || !u.GetBacksUp() || len(u.GetServers()) != 3 || u.GetServers()[0].GetName() != "main" || !u.GetServers()[0].GetMain() ||
		u.GetServers()[1].GetName() != "web1" || u.GetServers()[1].GetMain() || u.GetServers()[1].GetBehind() {
		t.Errorf("before: %v", u)
	}
	if err := f.install("0.3.0", false); err != nil {
		t.Fatal(err)
	}
	if err := f.install("0.3.0", false); err == nil || !strings.Contains(err.Error(), "goes on already") {
		t.Errorf("a second one: %v", err)
	}
	if more := f.step(2); !more || len(f.started) != 0 {
		t.Errorf("before the backup is over: %v, %q", more, f.started)
	}
	if r := f.run(); !r.GetBackingUp() || r.GetStartedBy() != "Ada" || r.GetVersion() != "0.3.0" || r.GetEndedAt() != nil {
		t.Errorf("while it is backed up: %v", r)
	}
	f.backupEnded = true
	f.step(3)
	if !slices.Equal(f.started, []string{"main"}) {
		t.Fatalf("started %q", f.started)
	}
	f.says("main", agentv1.UpdateStep_UPDATE_STEP_INSTALL, noStep, "")
	f.step(1)
	if r := f.run(); r.GetBackingUp() || r.GetServers()[0].GetStep() != updatev1.UpdateStep_UPDATE_STEP_INSTALL || r.GetServers()[0].GetResult() != updatev1.UpdateResult_UPDATE_RESULT_UNSPECIFIED {
		t.Errorf("while it is installed: %v", r)
	}
	// The control plane is replaced, and the agent comes back a little later.
	f.svc = New(f.st, f.svc.cfg, f.svc.log)
	f.svc.cfg.Version = "0.3.0"
	f.agents[f.ids["main"]].offline = true
	if more := f.step(2); !more {
		t.Error("it did not wait")
	}
	f.agents[f.ids["main"]].offline = false
	f.says("main", check, good, "")
	f.step(2)
	if !slices.Equal(f.started, []string{"main", "web1"}) {
		t.Fatalf("started %q", f.started)
	}
	if u := f.get(); !u.GetServers()[2].GetBehind() || u.GetServers()[0].GetBehind() {
		t.Errorf("who is behind: %v", u.GetServers())
	}
	f.says("web1", check, good, "")
	f.step(1)
	f.says("web2", check, good, "")
	if more := f.step(1); more || !slices.Equal(f.started, []string{"main", "web1", "web2"}) {
		t.Errorf("at the end: %v, %q", more, f.started)
	}
	r := f.run()
	if r.GetResult() != updatev1.UpdateResult_UPDATE_RESULT_INSTALLED || r.GetEndedAt() == nil || r.GetProblem() != "" || len(r.GetServers()) != 3 {
		t.Errorf("it ended as %v", r)
	}
	var events string
	if err := f.st.Pool().QueryRow(bg, "SELECT string_agg(action || ' ' || (details->>'version') || coalesce(' ' || (details->>'result'), ''), ', ' ORDER BY id) FROM audit_events").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if want := audit.ActionUpdateStarted + " 0.3.0, " + audit.ActionUpdateEnded + " 0.3.0 installed"; events != want {
		t.Errorf("the audit log has %q, want %q", events, want)
	}
	if len(f.mails) != 0 {
		t.Errorf("it wrote %q", f.mails)
	}
	if err := f.install("0.3.0", false); err == nil || !strings.Contains(err.Error(), "run 0.3.0 already") {
		t.Errorf("once more: %v", err)
	}
}

func TestInstallRefuses(t *testing.T) {
	f := newFleet(t)
	for v, want := range map[string]string{
		"0.2.0": "all servers run 0.2.0 already", "0.4.0": "not the newest", "0.1.0": "not the newest", "": "not the newest", "v0.3.0": "not the newest", "latest": "not the newest",
	} {
		if err := f.install(v, true); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", v, err)
		}
	}
	if _, err := f.svc.InstallUpdate(bg, &updatev1.InstallUpdateRequest{Version: "0.3.0"}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a stranger: %v", err)
	}
	f.svc.cfg.Version = "0.0.0-dev"
	if u := f.get(); u.GetImpossible() != "" {
		t.Errorf("0.0.0-dev counts as a version, and ik-update says no: %q", u.GetImpossible())
	}
	f.svc.cfg.Version = "dev"
	if u := f.get(); !strings.HasPrefix(u.GetImpossible(), "This Innkeeper was built from its source") {
		t.Errorf("no release: %q", u.GetImpossible())
	}
	if err := f.install("0.3.0", true); err == nil || !strings.Contains(err.Error(), "built from its source") {
		t.Errorf("no release: %v", err)
	}
	f.svc.cfg.Version = "0.2.0"
	if _, err := f.st.Pool().Exec(bg, "UPDATE nodes SET roles = '{web}'"); err != nil {
		t.Fatal(err)
	}
	if err := f.install("0.3.0", true); err == nil || !strings.Contains(err.Error(), "no server has the control plane's role") {
		t.Errorf("no main server: %v", err)
	}
	if more := f.step(1); more {
		t.Error("something goes on")
	}
}

// A version that is too far away is reached over the one before.
func TestInstallTooFar(t *testing.T) {
	f := newFleet(t)
	f.describe("0.5.0", "0.4.0")
	f.releases("v0.5.0", "v0.4.0")
	f.now = f.now.Add(48 * time.Hour)
	f.turn()
	if err := f.install("0.5.0", true); err == nil || !strings.Contains(err.Error(), "install 0.4.0 first") {
		t.Errorf("the newest: %v", err)
	}
	if err := f.install("0.4.0", true); err != nil {
		t.Errorf("the one before: %v", err)
	}
}

func TestBackupFails(t *testing.T) {
	f := newFleet(t)
	id := uuid.New()
	if err := f.st.Pool().QueryRow(bg, "INSERT INTO backups (kind, state, created_at) VALUES ('manual', 'waiting', now()) RETURNING id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.backup, f.backupEnded, f.backupProblem = &id, true, "the bucket is gone"
	if err := f.install("0.3.0", false); err != nil {
		t.Fatal(err)
	}
	f.step(1)
	if r := f.run(); r.GetResult() != updatev1.UpdateResult_UPDATE_RESULT_REFUSED || r.GetProblem() != "Innkeeper could not be backed up first: the bucket is gone." || len(f.started) != 0 {
		t.Errorf("it ended as %v, and started %q", r, f.started)
	}
	if err := f.install("0.3.0", true); err != nil {
		t.Fatal(err)
	}
	f.step(2)
	if !slices.Equal(f.started, []string{"main"}) {
		t.Errorf("without a backup it started %q", f.started)
	}
}

func TestInstallFails(t *testing.T) {
	back, bad, no := agentv1.UpdateResult_UPDATE_RESULT_WENT_BACK, agentv1.UpdateResult_UPDATE_RESULT_BROKEN, agentv1.UpdateResult_UPDATE_RESULT_REFUSED
	for name, tt := range map[string]struct {
		do      func(f *fleet)
		result  updatev1.UpdateResult
		problem string
		started []string
		mail    string
	}{
		"the main server goes back": {
			func(f *fleet) {
				f.step(2)
				f.says("main", agentv1.UpdateStep_UPDATE_STEP_BACK, back, "innkeeper-core did not start")
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_WENT_BACK, "innkeeper-core did not start.",
			[]string{"main"},
			"The update to Innkeeper 0.3.0 failed: the version before runs again",
		},
		"it is broken": {
			func(f *fleet) {
				f.step(2)
				f.says("main", agentv1.UpdateStep_UPDATE_STEP_BACK, bad, "neither runs")
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_BROKEN, "Neither runs.",
			[]string{"main"},
			"The update to Innkeeper 0.3.0 failed, and somebody has to look",
		},
		"it refuses": {
			func(f *fleet) {
				f.step(2)
				f.says("main", agentv1.UpdateStep_UPDATE_STEP_LOAD, no, "the signature is not")
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_REFUSED, "The signature is not.",
			[]string{"main"},
			"",
		},
		"it does not begin": {
			func(f *fleet) {
				f.agents[f.ids["main"]].refuses = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "a backup is being made: try again once it has ended"}
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_REFUSED, "A backup is being made: try again once it has ended.", nil, "",
		},
		"it is not connected": {
			func(f *fleet) {
				f.agents[f.ids["main"]].offline = true
				if !f.step(3) {
					f.Error("it did not wait")
				}
				f.now = f.now.Add(3 * time.Minute)
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_REFUSED, "The server is not connected.", nil, "",
		},
		"it never comes back": {
			func(f *fleet) {
				f.step(2)
				f.agents[f.ids["main"]].offline = true
				f.now = f.now.Add(50 * time.Minute)
				if !f.step(1) {
					f.Error("it did not wait")
				}
				f.now = f.now.Add(20 * time.Minute)
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_BROKEN, "The server has not connected since.",
			[]string{"main"},
			"somebody has to look",
		},
		"another server goes back, and the rest wait": {
			func(f *fleet) {
				f.step(2)
				f.says("main", check, good, "")
				f.step(1)
				f.says("web1", agentv1.UpdateStep_UPDATE_STEP_BACK, back, "shop.test does not answer")
				f.step(1)
			},
			updatev1.UpdateResult_UPDATE_RESULT_WENT_BACK, "shop.test does not answer.",
			[]string{"main", "web1"},
			"the version before runs again",
		},
		"others refuse, are gone, or are too old": {
			func(f *fleet) {
				f.agents[f.ids["web1"]].refuses = &agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}
				f.step(2)
				if _, err := f.st.Pool().Exec(bg, "UPDATE nodes SET removed_at = now() WHERE name = 'web2'"); err != nil {
					f.Fatal(err)
				}
				f.says("main", check, good, "")
				f.step(1)
				if got := f.run().GetServers(); !strings.Contains(got[1].GetProblem(), "too old") || got[2].GetProblem() != "The server was removed." {
					f.Errorf("the others: %v", got)
				}
			},
			updatev1.UpdateResult_UPDATE_RESULT_INSTALLED, "Not on web1, web2: see below.",
			[]string{"main"},
			"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFleet(t)
			if err := f.install("0.3.0", true); err != nil {
				t.Fatal(err)
			}
			f.harness.T = t
			tt.do(f)
			r := f.run()
			if r.GetResult() != tt.result || r.GetProblem() != tt.problem || r.GetEndedAt() == nil {
				t.Errorf("it ended as %v", r)
			}
			if !slices.Equal(f.started, tt.started) {
				t.Errorf("started %q, want %q", f.started, tt.started)
			}
			if tt.mail == "" != (len(f.mails) == 0) || tt.mail != "" && !strings.Contains(f.mails[0], tt.mail) {
				t.Errorf("it wrote %q", f.mails)
			}
			if more := f.step(1); more {
				t.Error("it goes on")
			}
			if err := f.install("0.3.0", true); err != nil && tt.result != updatev1.UpdateResult_UPDATE_RESULT_INSTALLED && len(tt.started) < 2 {
				t.Errorf("once more: %v", err)
			}
		})
	}
}

// The control plane ends between having the server begin and noting so.
func TestInstallGoesOn(t *testing.T) {
	f := newFleet(t)
	if err := f.install("0.3.0", true); err != nil {
		t.Fatal(err)
	}
	a := f.agents[f.ids["main"]]
	a.update = &agentv1.Update{Version: "0.3.0", Step: agentv1.UpdateStep_UPDATE_STEP_LOAD}
	a.refuses = &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "an update goes on already"}
	f.step(2)
	if r := f.run(); r.GetEndedAt() != nil || r.GetServers()[0].GetStep() != updatev1.UpdateStep_UPDATE_STEP_LOAD {
		t.Errorf("%v", r)
	}
	// An agent that cannot say it now is asked again.
	a.offline = true
	if !f.step(1) {
		t.Error("it did not wait")
	}
}

// Servers that are behind get the version that runs, without a backup.
func TestInstallOnOthers(t *testing.T) {
	f := newFleet(t)
	if _, err := f.st.Pool().Exec(bg, "UPDATE nodes SET agent_version = '0.1.0' WHERE name <> 'main'"); err != nil {
		t.Fatal(err)
	}
	f.svc.cfg.BackUp = func(context.Context, *db.Queries, uuid.UUID) (*uuid.UUID, error) { return nil, errors.New("no need") }
	f.agents[f.ids["web1"]].refuses = &agentv1.AgentError{Message: "no room"}
	if err := f.install("0.2.0", false); err != nil {
		t.Fatal(err)
	}
	f.step(2)
	if !slices.Equal(f.started, []string{"web2"}) {
		t.Errorf("one that refuses does not hold up the next: %q", f.started)
	}
	f.says("web2", check, good, "")
	f.step(1)
	if r := f.run(); r.GetResult() != updatev1.UpdateResult_UPDATE_RESULT_INSTALLED || r.GetProblem() != "Not on web1: see below." {
		t.Errorf("%v", r)
	}
}

func TestNoChangesMeanwhile(t *testing.T) {
	f := newFleet(t)
	f.svc.cfg.Changing = filepath.Join(t.TempDir(), "changing")
	signedIn := func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return next(auth.WithPrincipal(ctx, &auth.Principal{UserID: f.user}), spec, stream)
		}
	}
	server := connect.NewServer(signedIn, f.svc.Interceptor())
	f.svc.Register(server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := updatev1connect.NewUpdateServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
	call := func() (read, write error) {
		_, read = client.GetUpdates(bg, &updatev1.GetUpdatesRequest{})
		_, write = client.SetDailyLook(bg, &updatev1.SetDailyLookRequest{Daily: true})
		return read, write
	}
	if read, write := call(); read != nil || write != nil {
		t.Errorf("without an update: %v, %v", read, write)
	}
	if err := os.WriteFile(f.svc.cfg.Changing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if read, write := call(); read != nil || connect.CodeOf(write) != connect.CodeFailedPrecondition || !strings.Contains(write.Error(), "is being updated") {
		t.Errorf("with one: %v, %v", read, write)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+updatev1connect.UpdateServiceGetUpdatesProcedure, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := resp.Header.Get(VersionHeader); got != "0.2.0" {
		t.Errorf("the version in the answer is %q", got)
	}
}
