// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// Builds (ADR-0025, decision 9): a process's build command is a service of
// its own, started by hand, as the account in its cage. systemd, not the
// agent, restarts the process when the build succeeds, so that an agent that
// restarts meanwhile changes nothing. Its state and output are read from the
// journal, as a scheduled job's runs are.

const (
	// buildUnitPrefix starts the names of the builds' units:
	// innkeeper-build-<account>-<name>.service.
	buildUnitPrefix = "innkeeper-build-"
	// buildLimit is how long a build may take.
	buildLimit = 30 * time.Minute
	// buildSeen is how long the agent waits for the journal to show a build
	// that it started, and buildLook how often it looks.
	buildSeen = 5 * time.Second
	buildLook = 100 * time.Millisecond
)

// buildUnit is the name of a process's build service.
func buildUnit(spec *agentv1.ProcessSpec) string {
	return buildUnitPrefix + spec.GetAccount() + "-" + spec.GetName() + ".service"
}

// buildFile is where the Service of a process's build is kept. A process's
// name has no dot, so it is no other process's serviceFile.
func buildFile(spec *agentv1.ProcessSpec) string {
	return strings.TrimSuffix(serviceFile(spec), ".json") + ".build.json"
}

// applyBuild writes a process's build service, or removes it, ending a build
// that goes on, when the process has no build command. It reports whether
// systemd must reload, and never touches the process.
func (p *processes) applyBuild(ctx context.Context, spec *agentv1.ProcessSpec) (bool, error) {
	if spec.GetBuildCommand() != "" {
		p.buildMu.Lock()
		defer p.buildMu.Unlock()
		return p.writeBuild(spec)
	}
	units, files := p.buildLeft(spec)
	for _, u := range units {
		if err := p.stopUnit(ctx, u); err != nil {
			return false, err
		}
		_ = p.units.Systemctl(ctx, "reset-failed", u) // a failed unit stays listed until then
	}
	for _, f := range files {
		if _, err := removeDropIn(p.path(f)); err != nil {
			return false, err
		}
	}
	return len(files) > 0, nil
}

// writeBuild writes a build's service, with buildMu held.
func (p *processes) writeBuild(spec *agentv1.ProcessSpec) (bool, error) {
	// The app may still run on its port: the build does not get it.
	s := cage.Service{Command: spec.GetBuildCommand(), Folder: spec.GetFolder(), Env: serviceEnv(spec)}
	if _, err := p.writeServiceFile(buildFile(spec), s); err != nil {
		return false, err
	}
	return writeIfChanged(p.path(filepath.Join(unitDir, buildUnit(spec))), []byte(buildUnitFile(spec, p.selinux())))
}

// buildLeft returns a process's build unit and files, to stop and remove
// when the process or its build command is: none if it has none. A build
// asked for before the desired state changed has started by then.
func (p *processes) buildLeft(spec *agentv1.ProcessSpec) (units, files []string) {
	p.buildMu.Lock()
	defer p.buildMu.Unlock()
	files = slices.DeleteFunc([]string{filepath.Join(unitDir, buildUnit(spec)), buildFile(spec)}, func(f string) bool {
		_, err := os.Lstat(p.path(f))
		return errors.Is(err, fs.ErrNotExist)
	})
	if len(files) > 0 {
		units = []string{buildUnit(spec)}
	}
	return units, files
}

// stopUnit stops a unit that systemd may not know.
func (p *processes) stopUnit(ctx context.Context, unit string) error {
	if err := p.units.Systemctl(ctx, "stop", unit); err != nil && !strings.Contains(err.Error(), "not loaded") {
		return err
	}
	return nil
}

// buildUnitFile is a process's build service. Like the process's own, it
// holds no text that people wrote.
//
// ExecStartPost= runs only once the command ended with exit status 0, as
// Type=oneshot has it, and as root ("+"), outside the build's sandbox. A
// process that systemd stopped trying to start is started too. For a stopped
// process, or a scheduled job, there is nothing to restart: when a process
// is stopped during its build, systemd reads the unit again and does not
// restart it.
func buildUnitFile(spec *agentv1.ProcessSpec, selinux bool) string {
	var b strings.Builder
	b.WriteString("# Written by innkeeper-agent (ADR-0025). Changes here are overwritten.\n[Unit]\n")
	fmt.Fprintf(&b, "Description=Innkeeper: the build of %s of %s\n", spec.GetName(), spec.GetAccount())
	b.WriteString("After=network.target\nStartLimitIntervalSec=0\n\n[Service]\nType=oneshot\n")
	b.WriteString(serviceOptions(spec, buildFile(spec)))
	if !spec.GetStopped() && spec.GetKind() != process.KindScheduled {
		fmt.Fprintf(&b, "ExecStartPost=-+/usr/bin/systemctl reset-failed %[1]s\nExecStartPost=+/usr/bin/systemctl restart --no-block %[1]s\n", processUnit(spec))
	}
	fmt.Fprintf(&b, "TimeoutStartSec=%d\n", int(buildLimit.Seconds()))
	b.WriteString(sandboxOptions(spec, selinux))
	return b.String()
}

// build starts a process's build and waits until the journal shows it, so
// that who reads the build next finds this one, not the last.
func (p *processes) build(ctx context.Context, r *agentv1.BuildProcessRequest) *agentv1.AgentResponse {
	unit, last, bad := p.startBuild(ctx, r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	wait, cancel := context.WithTimeout(ctx, buildSeen)
	defer cancel()
	for {
		if runs, err := p.units.Runs(wait, unit, 1); err == nil && len(runs) > 0 && runs[0].id != last {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_BuildProcess{BuildProcess: &agentv1.BuildProcessResponse{}}}
		}
		select {
		case <-wait.Done():
			return refusal(agentv1.AgentError_CODE_FAILED, "the build was started, but the server's journal does not show it")
		case <-time.After(buildLook):
		}
	}
}

// startBuild starts a process's build and returns its unit and the ID of
// the build before it, "" if there is none; or a refusal.
func (p *processes) startBuild(ctx context.Context, acct, name string) (unit, last string, bad *agentv1.AgentResponse) {
	p.buildMu.Lock()
	defer p.buildMu.Unlock()
	spec, _, bad := p.findManaged(acct, name)
	if bad != nil {
		return "", "", bad
	}
	failed := func(what string, err error) (string, string, *agentv1.AgentResponse) {
		return "", "", refusal(agentv1.AgentError_CODE_FAILED, what+": "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
	unit = buildUnit(spec)
	st, err := p.units.State(ctx, unit)
	switch {
	case err != nil:
		return failed("cannot read the build's state", err)
	case spec.GetBuildCommand() == "":
		return "", "", refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" has no build command")
	case goesOn(st):
		return "", "", refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is being built already")
	}
	// A command changed a moment ago may not be applied yet.
	changed, err := p.writeBuild(spec)
	if err == nil && changed {
		err = p.units.Systemctl(ctx, "daemon-reload")
	}
	if err != nil {
		return failed("cannot set up the build", err)
	}
	runs, err := p.units.Runs(ctx, unit, 1)
	if err != nil {
		return failed("cannot read the last build", err)
	}
	if len(runs) > 0 {
		last = runs[0].id
	}
	// Without --no-block, systemctl waits for the build's end.
	if err := p.units.Systemctl(ctx, "start", "--no-block", unit); err != nil {
		return failed("the build did not start", err)
	}
	return unit, last, nil
}

// readBuild answers with a process's last build and the end of its output.
func (p *processes) readBuild(ctx context.Context, r *agentv1.ReadProcessBuildRequest) *agentv1.AgentResponse {
	n := int(r.GetLines())
	if n < 1 || n > maxLogLines {
		return refusal(agentv1.AgentError_CODE_INVALID, "ask for 1 to 1000 lines")
	}
	spec, id, bad := p.findManaged(r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	unit := buildUnit(spec)
	runs, err := p.jobRuns(ctx, unit, 1)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the last build: "+err.Error())
	}
	out := &agentv1.ReadProcessBuildResponse{}
	if len(runs) > 0 && (r.GetSince() == nil || !runs[0].started.Before(r.GetSince().AsTime())) {
		// The output after the state: that of a build that ended is whole.
		entries, err := p.units.Log(ctx, unit, runs[0].id, n+1)
		if err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the build's output: "+err.Error())
		}
		out.Build = runs[0].message()
		out.Lines, out.Truncated = logLines(entries, n)
		if runs[0].state == agentv1.ProcessRun_STATE_SUCCEEDED {
			p.showRestart(ctx, id, spec)
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadProcessBuild{ReadProcessBuild: out}}
}

// showRestart has a process that a build brought back applied again, so that
// its status shows it before the next check of all (checkAll).
func (p *processes) showRestart(ctx context.Context, id string, spec *agentv1.ProcessSpec) {
	if spec.GetStopped() || spec.GetKind() == process.KindScheduled {
		return
	}
	st, err := p.units.State(ctx, processUnit(spec))
	if err == nil && st.Active == "active" && p.see(id, st.Active+"/"+st.Sub) && p.requeue != nil {
		p.requeue(process.Kind, id)
	}
	p.emptyPages(ctx, spec.GetAccount())
}

// stopBuild ends a process's build. It does not wait for the end, which may
// take 30 seconds: ReadProcessBuildRequest shows it.
func (p *processes) stopBuild(ctx context.Context, r *agentv1.StopProcessBuildRequest) *agentv1.AgentResponse {
	spec, _, bad := p.findManaged(r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	unit := buildUnit(spec)
	st, err := p.units.State(ctx, unit)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the build's state: "+err.Error())
	}
	if !goesOn(st) {
		return refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is not being built")
	}
	if err := p.units.Systemctl(ctx, "stop", "--no-block", unit); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the build did not stop: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StopProcessBuild{StopProcessBuild: &agentv1.StopProcessBuildResponse{}}}
}
