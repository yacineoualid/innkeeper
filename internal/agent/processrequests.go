// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

const (
	// maxLogLines is the most lines a log read returns.
	maxLogLines = 1000
	// maxLogLine is the longest line it returns, in bytes, so that 1000
	// lines fit in one answer (maxAnswerSize).
	maxLogLine = 900
)

// logEntry is a line of a unit's output, from the journal.
type logEntry struct {
	time time.Time
	text string
}

// answer reads a process's output, restarts and builds a process, and runs a
// scheduled job and lists its runs, for the control plane (ADR-0022,
// ADR-0025, decisions 7 to 9). All are for a process of the node's desired
// state only.
func (p *processes) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetReadProcessLog() != nil:
		return p.readLog(ctx, req.GetReadProcessLog()), true
	case req.GetRestartProcess() != nil:
		return p.restart(ctx, req.GetRestartProcess()), true
	case req.GetRunProcess() != nil:
		return p.runJob(ctx, req.GetRunProcess()), true
	case req.GetListProcessRuns() != nil:
		return p.listRuns(ctx, req.GetListProcessRuns()), true
	case req.GetBuildProcess() != nil:
		return p.build(ctx, req.GetBuildProcess()), true
	case req.GetReadProcessBuild() != nil:
		return p.readBuild(ctx, req.GetReadProcessBuild()), true
	case req.GetStopProcessBuild() != nil:
		return p.stopBuild(ctx, req.GetStopProcessBuild()), true
	}
	return nil, false
}

func refusal(code agentv1.AgentError_Code, msg string) *agentv1.AgentResponse {
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: code, Message: msg}}}
}

// find returns a process of the node's desired state, by its account and
// name, with its object's ID; or a refusal.
func (p *processes) find(acct, name string) (*agentv1.ProcessSpec, string, *agentv1.AgentResponse) {
	if account.CheckName(acct) != nil || process.CheckName(name) != nil {
		return nil, "", refusal(agentv1.AgentError_CODE_INVALID, "the account or process name is not valid")
	}
	for id, spec := range p.live() {
		if spec.GetAccount() == acct && spec.GetName() == name {
			return spec, id, nil
		}
	}
	return nil, "", refusal(agentv1.AgentError_CODE_NOT_FOUND, fmt.Sprintf("this server has no process %s of %s", name, acct))
}

// findManaged is find for a request that needs systemd.
func (p *processes) findManaged(acct, name string) (*agentv1.ProcessSpec, string, *agentv1.AgentResponse) {
	spec, id, bad := p.find(acct, name)
	if bad == nil && (!p.isRoot() || !p.units.Running()) {
		return nil, "", refusal(agentv1.AgentError_CODE_FAILED, "processes run as systemd services, and the agent cannot manage them here")
	}
	return spec, id, bad
}

func (p *processes) readLog(ctx context.Context, r *agentv1.ReadProcessLogRequest) *agentv1.AgentResponse {
	n := int(r.GetLines())
	if n < 1 || n > maxLogLines {
		return refusal(agentv1.AgentError_CODE_INVALID, "ask for 1 to 1000 lines")
	}
	if r.GetRun() != "" && !invocationID.MatchString(r.GetRun()) {
		return refusal(agentv1.AgentError_CODE_INVALID, "the run's ID is not valid")
	}
	spec, _, bad := p.find(r.GetAccount(), r.GetName())
	if bad != nil {
		return bad
	}
	// One more than asked tells whether older lines exist.
	entries, err := p.units.Log(ctx, processUnit(spec), r.GetRun(), n+1)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the process's output: "+err.Error())
	}
	if r.GetSince() != nil {
		since := r.GetSince().AsTime()
		entries = slices.DeleteFunc(entries, func(e logEntry) bool { return e.time.Before(since) })
	}
	out := &agentv1.ReadProcessLogResponse{}
	out.Lines, out.Truncated = logLines(entries, n)
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadProcessLog{ReadProcessLog: out}}
}

// logLines returns the last n of the entries as an answer's lines, and
// whether there were more.
func logLines(entries []logEntry, n int) ([]*agentv1.ProcessLogLine, bool) {
	truncated := len(entries) > n
	if truncated {
		entries = entries[len(entries)-n:]
	}
	lines := make([]*agentv1.ProcessLogLine, len(entries))
	for i, e := range entries {
		lines[i] = &agentv1.ProcessLogLine{Time: timestamppb.New(e.time), Text: e.text}
	}
	return lines, truncated
}

func (p *processes) restart(ctx context.Context, r *agentv1.RestartProcessRequest) *agentv1.AgentResponse {
	spec, id, bad := p.find(r.GetAccount(), r.GetName())
	switch {
	case bad != nil:
		return bad
	case spec.GetStopped():
		return refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is stopped: start it instead")
	case spec.GetKind() == process.KindScheduled:
		return refusal(agentv1.AgentError_CODE_INVALID, "a scheduled job runs on its schedule")
	case !p.isRoot() || !p.units.Running():
		return refusal(agentv1.AgentError_CODE_FAILED, "processes run as systemd services, and the agent cannot manage them here")
	}
	unit := processUnit(spec)
	_ = p.units.Systemctl(ctx, "reset-failed", unit) // one that failed may start again
	if err := p.units.Systemctl(ctx, "restart", unit); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the restart failed: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
	p.markStarted(id)
	p.forgetHealth(id)
	p.emptyPages(ctx, spec.GetAccount())
	if p.requeue != nil {
		p.requeue(process.Kind, id)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_RestartProcess{RestartProcess: &agentv1.RestartProcessResponse{}}}
}

// Log reads a unit's last n lines of output from the journal, oldest first,
// with systemd's own lines about the unit, as journalctl -u shows them; for
// a run, those of that run of this unit.
func (systemctlUnits) Log(ctx context.Context, unit, run string, n int) ([]logEntry, error) {
	args := []string{"--lines=" + strconv.Itoa(n), "--output=json", "--output-fields=MESSAGE", "--no-pager", "--quiet"}
	if run == "" {
		args = append(args, "--unit="+unit)
	} else {
		// The unit too: a run's ID alone could be another account's.
		args = append(args, "_SYSTEMD_UNIT="+unit, "_SYSTEMD_INVOCATION_ID="+run, "+", "_PID=1", "UNIT="+unit, "INVOCATION_ID="+run)
	}
	return readEntries(ctx, args, n)
}

// ContainerLog reads the last n lines about a unit that runs a container:
// the container's own, what the programs that start it say, and systemd's.
// The container's monitor, conmon, writes warnings that are not for people
// to the system log, which is left out.
func (systemctlUnits) ContainerLog(ctx context.Context, unit, name string, n int) ([]logEntry, error) {
	return readEntries(ctx, []string{
		"--lines=" + strconv.Itoa(n), "--output=json", "--output-fields=MESSAGE", "--no-pager", "--quiet",
		// The unit each time: another account's container may have the name.
		"_SYSTEMD_UNIT=" + unit, "CONTAINER_NAME=" + name, "+",
		"_SYSTEMD_UNIT=" + unit, "_TRANSPORT=stdout", "+", // the standard error too
		"_PID=1", "UNIT=" + unit,
	}, n)
}

func readEntries(ctx context.Context, args []string, n int) ([]logEntry, error) {
	var entries []logEntry
	err := readJournal(ctx, args, func(r io.Reader) error {
		var err error
		entries, err = parseJournal(r, n)
		return err
	})
	return entries, err
}

// readJournal runs journalctl and gives its output to read as it comes, so
// that a long log is never held whole.
func readJournal(ctx context.Context, args []string, read func(io.Reader) error) error {
	cmd := exec.CommandContext(ctx, "journalctl", args...) //nolint:gosec // the agent's own unit names, checked IDs and numbers
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errs strings.Builder
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		return err
	}
	perr := read(stdout)
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if msg := strings.TrimSpace(errs.String()); msg != "" {
			return fmt.Errorf("journalctl: %s", msg)
		}
		return fmt.Errorf("journalctl: %w", err)
	}
	return perr
}

// parseJournal reads journalctl's JSON output: an object per line, whose
// MESSAGE is a string, an array of bytes for text that is not UTF-8, or
// null, and whose __REALTIME_TIMESTAMP is microseconds since the epoch. It
// keeps at most n entries, each cut to maxLogLine bytes.
func parseJournal(r io.Reader, n int) ([]logEntry, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out []logEntry
	for sc.Scan() && len(out) < n {
		var rec struct {
			Message  json.RawMessage `json:"MESSAGE"`
			Realtime string          `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		var e logEntry
		if us, err := strconv.ParseInt(rec.Realtime, 10, 64); err == nil {
			e.time = time.UnixMicro(us).UTC()
		}
		var text string
		var raw []byte
		switch {
		case json.Unmarshal(rec.Message, &text) == nil:
		case json.Unmarshal(rec.Message, &raw) == nil:
			text = string(raw)
		}
		text = strings.ToValidUTF8(strings.TrimRight(text, "\r\n"), "\uFFFD")
		if len(text) > maxLogLine {
			text = strings.ToValidUTF8(text[:maxLogLine], "") + "…"
		}
		e.text = text
		out = append(out, e)
	}
	return out, sc.Err()
}
