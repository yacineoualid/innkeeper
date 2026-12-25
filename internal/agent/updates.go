// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// updates has the server install newer versions of Innkeeper (ADR-0033). It is
// ik-update that does: the agent itself is replaced on the way.
type updates struct {
	// dir is where ik-update says how far it is.
	dir string
	// run runs a program, and returns what it says.
	run func(ctx context.Context, name string, args ...string) (string, error)
	// atWork says what must end before the agent is replaced; nil for nothing.
	atWork func() string
	log    *slog.Logger
}

func newUpdates() *updates {
	return &updates{dir: state.Dir, log: slog.Default(), run: func(ctx context.Context, name string, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // no shell
		return strings.TrimSpace(string(out)), err
	}}
}

func (u *updates) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_StartUpdate:
		if u.atWork != nil {
			if what := u.atWork(); what != "" {
				return requestError(req, agentv1.AgentError_CODE_BUSY, what), true
			}
		}
		if said, err := u.run(ctx, state.Program, "start", b.StartUpdate.GetVersion()); err != nil {
			if said == "" {
				said = err.Error()
			}
			return requestError(req, agentv1.AgentError_CODE_FAILED, strings.TrimPrefix(said, "ik-update: ")), true
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartUpdate{StartUpdate: &agentv1.StartUpdateResponse{}}}, true
	case *agentv1.AgentRequest_ReadUpdate:
		st, ok, err := state.Read(u.dir)
		if err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error()), true
		}
		out := &agentv1.ReadUpdateResponse{}
		if ok {
			out.Update = updateMessage(st)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadUpdate{ReadUpdate: out}}, true
	}
	return nil, false
}

var updateSteps = map[state.Step]agentv1.UpdateStep{
	state.Look:    agentv1.UpdateStep_UPDATE_STEP_LOOK,
	state.Load:    agentv1.UpdateStep_UPDATE_STEP_LOAD,
	state.Install: agentv1.UpdateStep_UPDATE_STEP_INSTALL,
	state.Check:   agentv1.UpdateStep_UPDATE_STEP_CHECK,
	state.Back:    agentv1.UpdateStep_UPDATE_STEP_BACK,
}

var updateResults = map[state.Result]agentv1.UpdateResult{
	state.Installed: agentv1.UpdateResult_UPDATE_RESULT_INSTALLED,
	state.Refused:   agentv1.UpdateResult_UPDATE_RESULT_REFUSED,
	state.WentBack:  agentv1.UpdateResult_UPDATE_RESULT_WENT_BACK,
	state.Broken:    agentv1.UpdateResult_UPDATE_RESULT_BROKEN,
}

func updateMessage(st state.State) *agentv1.Update {
	out := &agentv1.Update{
		Version: st.Version, Before: st.Before, Step: updateSteps[st.Step], Result: updateResults[st.Result],
		Problem: st.Problem, StartedAt: timestamppb.New(st.StartedAt),
	}
	if st.EndedAt != nil {
		out.EndedAt = timestamppb.New(*st.EndedAt)
	}
	return out
}

// background has an update go on that was cut off, such as when the server was
// turned off.
func (u *updates) background(ctx context.Context) {
	for ctx.Err() == nil {
		u.resume(ctx)
		sleep(ctx, time.Minute)
	}
}

// resume starts the service of an update that has not ended. While that runs,
// systemd does nothing.
func (u *updates) resume(ctx context.Context) {
	st, ok, err := state.Read(u.dir)
	if err != nil {
		u.log.Error("cannot tell how the last update ended", "error", err)
	}
	if !ok || st.Result != "" {
		return
	}
	if said, err := u.run(ctx, "systemctl", "start", "--no-block", state.Unit); err != nil {
		u.log.Error("cannot go on with the update", "error", err, "said", said)
	}
}

// noteConnected leaves word for ik-update that the control plane has answered.
func noteConnected(dir, controlPlane string, now time.Time) error {
	b, err := json.Marshal(state.Connected{Agent: version.Version, ControlPlane: controlPlane, At: now})
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, state.ConnectedFile), append(b, '\n'))
}

// atWork says what is not to be interrupted by an update, if anything.
func (a *accounts) atWork() string {
	if a.backups != nil && a.backups.goesOnAnywhere() {
		return "a backup is being made: try again once it has ended"
	}
	if a.restores != nil && a.restores.goesOnAnywhere() {
		return "a backup is being put back: try again once that has ended"
	}
	return ""
}
