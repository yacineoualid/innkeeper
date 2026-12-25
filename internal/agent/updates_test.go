// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func TestUpdates(t *testing.T) {
	var ran []string
	said, fails, atWork := "", error(nil), ""
	u := &updates{dir: t.TempDir(), log: slog.New(slog.DiscardHandler), atWork: func() string { return atWork }, run: func(_ context.Context, name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return said, fails
	}}
	if _, ok := u.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartNode{}}); ok {
		t.Error("it answered another request")
	}
	start := &agentv1.AgentRequest{Id: "1", Body: &agentv1.AgentRequest_StartUpdate{StartUpdate: &agentv1.StartUpdateRequest{Version: "0.3.0"}}}
	if resp, ok := u.answer(bg, start); !ok || resp.GetStartUpdate() == nil || !slices.Equal(ran, []string{"/usr/libexec/innkeeper/ik-update start 0.3.0"}) {
		t.Errorf("%v, %q", resp, ran)
	}
	said, fails = "ik-update: 0.3.0 is not newer than 0.3.0, which runs", errors.New("exit status 1")
	if resp, _ := u.answer(bg, start); resp.GetError().GetCode() != agentv1.AgentError_CODE_FAILED || resp.GetError().GetMessage() != "0.3.0 is not newer than 0.3.0, which runs" {
		t.Errorf("%v", resp)
	}
	said = ""
	if resp, _ := u.answer(bg, start); resp.GetError().GetMessage() != "exit status 1" {
		t.Errorf("%v", resp)
	}
	ran, atWork = nil, "a backup is being made"
	if resp, _ := u.answer(bg, start); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY || len(ran) != 0 {
		t.Errorf("%v, %q", resp, ran)
	}

	fails = nil
	read := &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadUpdate{ReadUpdate: &agentv1.ReadUpdateRequest{}}}
	if resp, ok := u.answer(bg, read); !ok || resp.GetReadUpdate() == nil || resp.GetReadUpdate().GetUpdate() != nil {
		t.Errorf("without an update: %v", resp)
	}
	u.resume(bg)
	if len(ran) != 0 {
		t.Errorf("without an update it ran %q", ran)
	}
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	st := state.State{Version: "0.3.0", Before: "0.2.0", Step: state.Install, StartedAt: at}
	if err := state.Write(u.dir, st); err != nil {
		t.Fatal(err)
	}
	resp, _ := u.answer(bg, read)
	if got := resp.GetReadUpdate().GetUpdate(); got.GetVersion() != "0.3.0" || got.GetBefore() != "0.2.0" || got.GetStep() != agentv1.UpdateStep_UPDATE_STEP_INSTALL ||
		got.GetResult() != agentv1.UpdateResult_UPDATE_RESULT_UNSPECIFIED || !got.GetStartedAt().AsTime().Equal(at) || got.GetEndedAt() != nil {
		t.Errorf("%v", got)
	}
	// The server was turned off meanwhile.
	u.resume(bg)
	if !slices.Equal(ran, []string{"systemctl start --no-block innkeeper-update.service"}) {
		t.Errorf("it ran %q", ran)
	}
	end := at.Add(time.Minute)
	st.Step, st.Result, st.Problem, st.EndedAt = state.Back, state.WentBack, "why", &end
	if err := state.Write(u.dir, st); err != nil {
		t.Fatal(err)
	}
	ran = nil
	u.resume(bg)
	resp, _ = u.answer(bg, read)
	if got := resp.GetReadUpdate().GetUpdate(); len(ran) != 0 || got.GetStep() != agentv1.UpdateStep_UPDATE_STEP_BACK ||
		got.GetResult() != agentv1.UpdateResult_UPDATE_RESULT_WENT_BACK || got.GetProblem() != "why" || !got.GetEndedAt().AsTime().Equal(end) {
		t.Errorf("%v, and ran %q", got, ran)
	}
	if err := os.WriteFile(filepath.Join(u.dir, "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if resp, _ := u.answer(bg, read); resp.GetError() == nil {
		t.Errorf("a state that cannot be read: %v", resp)
	}
}

func TestAtWork(t *testing.T) {
	a := &accounts{backups: &backups{loaded: true, states: map[string]*backupState{"alice": {Phase: backupEnded}}}, restores: &restores{loaded: true, states: map[string]*restoreState{"bob": {Phase: restoreEnded}}}}
	if got := a.atWork(); got != "" {
		t.Errorf("nothing goes on, but %q", got)
	}
	a.restores.states["carol"] = &restoreState{Phase: restoreFetching}
	if got := a.atWork(); !strings.Contains(got, "put back") {
		t.Errorf("a restore: %q", got)
	}
	a.backups.states[".innkeeper"] = &backupState{Phase: backupStarted}
	if got := a.atWork(); !strings.Contains(got, "is being made") {
		t.Errorf("a backup: %q", got)
	}
}

func TestNoteConnected(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if err := noteConnected(dir, "0.3.0", at); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "connected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c state.Connected
	if err := json.Unmarshal(b, &c); err != nil || c != (state.Connected{Agent: version.Version, ControlPlane: "0.3.0", At: at}) {
		t.Errorf("%+v, %v", c, err)
	}
}
