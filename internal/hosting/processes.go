// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A project's processes: web apps, workers and scheduled jobs, which its
// server runs as the project's user in its cage (ADR-0025), and the
// environment they get. Secrets are sealed with the key-encryption key and
// never shown again; the stored desired state holds them sealed too, and
// the nodes service opens them as it sends the desired state.

// EventProcessChanged is published when a process, or the environment it
// gets, changes. Its subject is the process's ID.
const EventProcessChanged = "hosting.process_changed"

// nextRuns is how many of a scheduled job's next runs the panel shows.
const nextRuns = 5

var errNoProcess = connect.NewError(connect.CodeNotFound, "this project has no such process; it may have been removed")

type processHandler struct{ s *Service }

var processKinds = map[hostingv1.ProcessKind]string{
	hostingv1.ProcessKind_PROCESS_KIND_WEB:       process.KindWeb,
	hostingv1.ProcessKind_PROCESS_KIND_WORKER:    process.KindWorker,
	hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED: process.KindScheduled,
}

var runtimeKinds = map[hostingv1.RuntimeKind]string{
	hostingv1.RuntimeKind_RUNTIME_KIND_NONE:   "none",
	hostingv1.RuntimeKind_RUNTIME_KIND_NODE:   "node",
	hostingv1.RuntimeKind_RUNTIME_KIND_PYTHON: "python",
	hostingv1.RuntimeKind_RUNTIME_KIND_PHP:    "php",
}

func processKindMessage(k string) hostingv1.ProcessKind {
	for m, s := range processKinds {
		if s == k {
			return m
		}
	}
	return hostingv1.ProcessKind_PROCESS_KIND_UNSPECIFIED
}

func runtimeMessage(kind, version string) *hostingv1.Runtime {
	r := &hostingv1.Runtime{Version: version}
	for m, s := range runtimeKinds {
		if s == kind {
			r.Kind = m
		}
	}
	return r
}

// phpVersions are the PHP versions a process may use: those of PHP sites.
func phpVersions() []string {
	out := make([]string, 0, len(site.PHPVersions))
	for _, v := range site.PHPVersions {
		out = append(out, v.Version)
	}
	return out
}

// settings are a process's checked settings.
type settings struct {
	command, folder, runtimeKind, runtimeVersion string
	memory                                       int64
	healthPath, schedule, timeZone               string
	timeLimit                                    int32
	buildCommand                                 string
}

// checkSettings checks what people chose for a process of a kind, in a
// project whose memory limit is memoryLimit.
func checkSettings(kind string, in *hostingv1.ProcessSettings, memoryLimit int64) (settings, error) {
	invalid := func(err error) (settings, error) {
		return settings{}, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	var st settings
	if err := process.CheckCommand("the command", in.GetCommand()); err != nil {
		return invalid(err)
	}
	st.command = in.GetCommand()
	folder, err := process.CleanFolder(in.GetFolder())
	if err != nil {
		return invalid(err)
	}
	st.folder = folder
	rk, ok := runtimeKinds[in.GetRuntime().GetKind()]
	if in.GetRuntime() == nil {
		rk, ok = "none", true
	}
	if !ok {
		return invalid(errors.New("choose a runtime: Node.js, Python, PHP or none"))
	}
	r := process.Runtime{Kind: rk, Version: in.GetRuntime().GetVersion()}
	if err := process.CheckRuntime(r, phpVersions()); err != nil {
		return invalid(err)
	}
	st.runtimeKind, st.runtimeVersion = r.Kind, r.Version
	switch m := in.GetMemoryMaxBytes(); {
	case m == 0:
	case m < process.MinMemory:
		return invalid(errors.New("a memory cap is at least 64 MiB"))
	case m > uint64(memoryLimit): //nolint:gosec // a limit in bytes, positive
		return invalid(errors.New("a memory cap must be within the project's memory limit"))
	default:
		st.memory = int64(m) //nolint:gosec // within the project's limit
	}
	if in.GetBuildCommand() != "" {
		if err := process.CheckCommand("the build command", in.GetBuildCommand()); err != nil {
			return invalid(err)
		}
		st.buildCommand = in.GetBuildCommand()
	}
	if kind == process.KindWeb {
		if err := process.CheckHealthPath(in.GetHealthPath()); err != nil {
			return invalid(err)
		}
		st.healthPath = in.GetHealthPath()
	} else if in.GetHealthPath() != "" {
		return invalid(errors.New("only web apps have a health-check path"))
	}
	if kind != process.KindScheduled {
		if in.GetSchedule() != "" || in.GetTimeZone() != "" || in.GetTimeLimitSeconds() != 0 {
			return invalid(errors.New("only scheduled jobs have a schedule, a time zone and a time limit"))
		}
		st.timeLimit = process.DefaultTimeLimit
		return st, nil
	}
	if _, err := process.ParseSchedule(in.GetSchedule(), in.GetTimeZone()); err != nil {
		return invalid(err)
	}
	st.schedule, st.timeZone = in.GetSchedule(), in.GetTimeZone()
	switch l := in.GetTimeLimitSeconds(); {
	case l == 0:
		st.timeLimit = process.DefaultTimeLimit
	case l < process.MinTimeLimit || l > process.MaxTimeLimit:
		return invalid(errors.New("a time limit is from 60 seconds to a day"))
	default:
		st.timeLimit = int32(l) //nolint:gosec // at most a day
	}
	return st, nil
}

func (h processHandler) ListProcesses(ctx context.Context, req *hostingv1.ListProcessesRequest) (*hostingv1.ListProcessesResponse, error) {
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	q := h.s.store.Queries()
	a, err := q.GetHostingAccount(ctx, accountID)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the project", err)
	}
	rows, err := q.ListProcesses(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list processes", err)
	}
	env, err := q.ListEnvironment(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "read the environment", err)
	}
	res := &hostingv1.ListProcessesResponse{Runtimes: runtimeChoices()}
	own := map[uuid.UUID][]*hostingv1.EnvironmentVariable{}
	for _, v := range env {
		m := variableMessage(v)
		if v.ProcessID == nil {
			res.Environment = append(res.Environment, m)
		} else {
			own[*v.ProcessID] = append(own[*v.ProcessID], m)
		}
	}
	now := h.s.cfg.Now()
	for _, r := range rows {
		m := processMessage(r, now)
		m.Environment = own[r.ID]
		res.Processes = append(res.Processes, m)
	}
	return res, nil
}

// runtimeChoices are the runtimes a process may use.
func runtimeChoices() []*hostingv1.Runtime {
	out := []*hostingv1.Runtime{{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_NONE}}
	for _, v := range process.NodeVersions {
		out = append(out, &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_NODE, Version: v})
	}
	for _, v := range process.PythonVersions {
		out = append(out, &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_PYTHON, Version: v})
	}
	for _, v := range phpVersions() {
		out = append(out, &hostingv1.Runtime{Kind: hostingv1.RuntimeKind_RUNTIME_KIND_PHP, Version: v})
	}
	return out
}

func variableMessage(v db.EnvironmentVariable) *hostingv1.EnvironmentVariable {
	m := &hostingv1.EnvironmentVariable{Name: v.Name, Secret: v.Sealed != nil, UpdatedAt: timestamppb.New(v.UpdatedAt)}
	if v.Value != nil {
		m.Value = *v.Value
	}
	return m
}

func processMessage(r db.ListProcessesRow, now time.Time) *hostingv1.Process {
	m := &hostingv1.Process{
		Id: r.ID.String(), ProjectId: r.AccountID.String(), Name: r.Name, Kind: processKindMessage(r.Kind),
		Settings: &hostingv1.ProcessSettings{
			Command: r.Command, Folder: r.Folder, Runtime: runtimeMessage(r.RuntimeKind, r.RuntimeVersion),
			MemoryMaxBytes: uint64(r.MemoryMaxBytes), //nolint:gosec // never negative, checked by the database
			HealthPath:     r.HealthPath, Schedule: r.Schedule, TimeZone: r.TimeZone, BuildCommand: r.BuildCommand,
		},
		CreatedAt: timestamppb.New(r.CreatedAt),
		Stopped:   r.Stopped,
	}
	if r.Kind == process.KindScheduled {
		m.Settings.TimeLimitSeconds = uint32(r.TimeLimitSeconds) //nolint:gosec // 60 to 86400, checked by the database
		if s, err := process.ParseSchedule(r.Schedule, r.TimeZone); err == nil {
			for _, t := range s.Next(now, nextRuns) {
				m.NextRuns = append(m.NextRuns, timestamppb.New(t))
			}
		}
	}
	if r.Port.Valid {
		m.Port = uint32(r.Port.Int32) //nolint:gosec // 20000 to 29999
	}
	m.State, m.Reason, m.Message = processState(r.Placed, r.Generation, r.ObservedGeneration, r.State, r.Reason, r.Message)
	if r.Stopped && m.State == hostingv1.ProcessState_PROCESS_STATE_READY {
		// Its server applied the stop.
		m.State = hostingv1.ProcessState_PROCESS_STATE_STOPPED
	}
	return m
}

func processState(placed bool, generation, observed int64, state, reason, msg string) (hostingv1.ProcessState, string, string) {
	switch {
	case !placed:
		return hostingv1.ProcessState_PROCESS_STATE_WAITING, "", ""
	case observed < generation:
		return hostingv1.ProcessState_PROCESS_STATE_APPLYING, "", ""
	}
	switch state {
	case "ready":
		return hostingv1.ProcessState_PROCESS_STATE_READY, "", ""
	case "degraded":
		return hostingv1.ProcessState_PROCESS_STATE_DEGRADED, reason, msg
	case "failed":
		return hostingv1.ProcessState_PROCESS_STATE_FAILED, reason, msg
	}
	return hostingv1.ProcessState_PROCESS_STATE_APPLYING, "", ""
}

// one returns a process of a project as ListProcesses shows it.
func (h processHandler) one(ctx context.Context, accountID, id uuid.UUID) (*hostingv1.Process, error) {
	res, err := h.ListProcesses(ctx, &hostingv1.ListProcessesRequest{ProjectId: accountID.String()})
	if err != nil {
		return nil, err
	}
	for _, p := range res.GetProcesses() {
		if p.GetId() == id.String() {
			return p, nil
		}
	}
	return nil, errNoProcess
}

// freePorts returns the lowest n ports that nothing on the server holds. The
// caller holds the server's lock.
func freePorts(ctx context.Context, q *db.Queries, node uuid.UUID, n int) ([]int32, error) {
	used, err := q.UsedPorts(ctx, node)
	if err != nil {
		return nil, err
	}
	taken := make(map[int32]bool, len(used))
	for _, u := range used {
		taken[u] = true
	}
	out := make([]int32, 0, n)
	for port := int32(process.FirstPort); port <= process.LastPort && len(out) < n; port++ {
		if !taken[port] {
			out = append(out, port)
		}
	}
	if len(out) < n {
		return nil, connect.NewError(connect.CodeResourceExhausted, "this server has no free ports left")
	}
	return out, nil
}

func (h processHandler) CreateProcess(ctx context.Context, req *hostingv1.CreateProcessRequest) (*hostingv1.CreateProcessResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	if err := process.CheckName(req.GetName()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	kind, ok := processKinds[req.GetKind()]
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose a web app, a worker or a scheduled job")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var created db.Process
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		st, err := checkSettings(kind, req.GetSettings(), a.MemoryBytes)
		if err != nil {
			return err
		}
		n, err := q.CountProcesses(ctx, accountID)
		if err != nil {
			return err
		}
		if n >= process.MaxPerProject {
			return connect.NewError(connect.CodeResourceExhausted,
				"a project may have "+strconv.Itoa(process.MaxPerProject)+" processes; remove one first")
		}
		takes := plans.Apps
		if kind == process.KindScheduled {
			takes = plans.Jobs
		}
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{takes: 1}); err != nil {
			return err
		}
		var port pgtype.Int4
		if kind == process.KindWeb {
			// The server's lock keeps two web apps from taking one port.
			if _, err := nodes.LockNode(ctx, q, a.NodeID); err != nil {
				return err
			}
			free, err := freePorts(ctx, q, a.NodeID, 1)
			if err != nil {
				return err
			}
			port = pgtype.Int4{Int32: free[0], Valid: true}
		}
		created, err = s.insertProcess(ctx, tx, q, a, newProcess{
			name: req.GetName(), kind: kind, settings: st, port: port, by: &p.UserID, ip: &ip, now: now,
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "create process", err)
	}
	m, err := h.one(ctx, accountID, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateProcessResponse{Process: m}, nil
}

// newProcess is a process to make, already checked.
type newProcess struct {
	name, kind string
	settings   settings
	// port is a web app's.
	port pgtype.Int4
	// by is who asked for it, and ip from where, if that is known.
	by  *uuid.UUID
	ip  *netip.Addr
	now time.Time
}

// insertProcess makes a process and audits it. The caller holds the project's
// lock.
func (s *Service) insertProcess(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, p newProcess) (db.Process, error) {
	st := p.settings
	created, err := q.InsertProcess(ctx, db.InsertProcessParams{
		AccountID: a.ID, NodeID: a.NodeID, Name: p.name, Kind: p.kind,
		Command: st.command, Folder: st.folder, RuntimeKind: st.runtimeKind, RuntimeVersion: st.runtimeVersion,
		MemoryMaxBytes: st.memory, Port: p.port, HealthPath: st.healthPath, Schedule: st.schedule,
		TimeZone: st.timeZone, TimeLimitSeconds: st.timeLimit, BuildCommand: st.buildCommand,
		CreatedBy: p.by, Now: p.now,
	})
	if store.IsUniqueViolation(err) {
		return created, connect.NewError(connect.CodeAlreadyExists,
			"this project has a process named "+p.name+" already, or it is still being removed")
	}
	if err != nil {
		return created, err
	}
	details := map[string]string{"project": a.Name, "name": created.Name, "kind": p.kind, "command": st.command}
	if p.port.Valid {
		details["port"] = strconv.Itoa(int(p.port.Int32))
	}
	if st.schedule != "" {
		details["schedule"] = st.schedule
	}
	if _, err := audit.Append(ctx, q, p.now, audit.Event{
		Action: audit.ActionProcessCreated, ActorUserID: p.by, ActorIP: p.ip,
		TargetType: "process", TargetID: created.ID.String(), Details: details,
	}); err != nil {
		return created, err
	}
	return created, s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: created.ID.String()})
}

// lockProcess locks a process's project and returns both; a removed one is
// not found.
func lockProcess(ctx context.Context, q *db.Queries, rawID string) (db.GetProcessRow, db.HostingAccount, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.GetProcessRow{}, db.HostingAccount{}, connect.NewError(connect.CodeInvalidArgument, "the process ID is not valid")
	}
	pr, err := q.GetProcess(ctx, id)
	if store.IsNotFound(err) || (err == nil && pr.RemovedAt != nil) {
		return pr, db.HostingAccount{}, errNoProcess
	}
	if err != nil {
		return pr, db.HostingAccount{}, err
	}
	a, err := lockProject(ctx, q, pr.AccountID)
	if err != nil {
		return pr, a, err
	}
	// Read again under the lock: it may have gone meanwhile.
	if pr, err = q.GetProcess(ctx, id); err != nil || pr.RemovedAt != nil {
		return pr, a, cmp.Or(err, error(errNoProcess))
	}
	return pr, a, nil
}

func (h processHandler) UpdateProcess(ctx context.Context, req *hostingv1.UpdateProcessRequest) (*hostingv1.UpdateProcessResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var updated db.Process
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		pr, a, err := lockProcess(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		st, err := checkSettings(pr.Kind, req.GetSettings(), a.MemoryBytes)
		if err != nil {
			return err
		}
		updated, err = q.UpdateProcess(ctx, db.UpdateProcessParams{
			ID: pr.ID, Command: st.command, Folder: st.folder, RuntimeKind: st.runtimeKind,
			RuntimeVersion: st.runtimeVersion, MemoryMaxBytes: st.memory, HealthPath: st.healthPath,
			Schedule: st.schedule, TimeZone: st.timeZone, TimeLimitSeconds: st.timeLimit,
			BuildCommand: st.buildCommand, Now: now,
		})
		if err != nil {
			return err
		}
		details := map[string]string{"project": a.Name, "name": pr.Name, "command": st.command}
		if st.schedule != "" {
			details["schedule"] = st.schedule
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProcessUpdated, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "process", TargetID: pr.ID.String(), Details: details,
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: pr.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change process", err)
	}
	m, err := h.one(ctx, updated.AccountID, updated.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateProcessResponse{Process: m}, nil
}

func (h processHandler) RemoveProcess(ctx context.Context, req *hostingv1.RemoveProcessRequest) (*hostingv1.RemoveProcessResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		pr, a, err := lockProcess(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		// A site's requests would have nowhere to go (ADR-0025, decision 4).
		using, err := q.SitesUsingProcess(ctx, &pr.ID)
		if err != nil {
			return err
		}
		if len(using) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
				"%s serves %s: change or remove %s first", pr.Name, strings.Join(using, ", "), plural(len(using), "that site", "those sites")))
		}
		if _, err := q.RemoveProcess(ctx, db.RemoveProcessParams{ID: pr.ID, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProcessRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "process", TargetID: pr.ID.String(),
			Details: map[string]string{"project": a.Name, "name": pr.Name, "kind": pr.Kind},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventProcessChanged, Subject: pr.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove process", err)
	}
	return &hostingv1.RemoveProcessResponse{}, nil
}

// environmentAAD binds a sealed secret to its project, process and name,
// so that it cannot be moved to another.
func environmentAAD(accountID uuid.UUID, processID *uuid.UUID, name string) []byte {
	scope := "project"
	if processID != nil {
		scope = processID.String()
	}
	return []byte("innkeeper environment variable " + accountID.String() + "/" + scope + "/" + name)
}

// environmentScope checks a call's project and, if given, its process, and
// locks the project.
func environmentScope(ctx context.Context, q *db.Queries, projectID, processID string) (db.HostingAccount, *uuid.UUID, string, error) {
	accountID, err := uuid.Parse(projectID)
	if err != nil {
		return db.HostingAccount{}, nil, "", connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := lockProject(ctx, q, accountID)
	if err != nil || processID == "" {
		return a, nil, "", err
	}
	id, err := uuid.Parse(processID)
	if err != nil {
		return a, nil, "", connect.NewError(connect.CodeInvalidArgument, "the process ID is not valid")
	}
	pr, err := q.GetProcess(ctx, id)
	if store.IsNotFound(err) || (err == nil && (pr.RemovedAt != nil || pr.AccountID != accountID)) {
		return a, nil, "", errNoProcess
	}
	if err != nil {
		return a, nil, "", err
	}
	return a, &id, pr.Name, nil
}

// changedEnvironment raises the generation of the processes that get an
// environment, and publishes their events: they apply it again.
func (s *Service) changedEnvironment(ctx context.Context, tx pgx.Tx, q *db.Queries, accountID uuid.UUID, processID *uuid.UUID, now time.Time) error {
	ids, err := q.BumpProcesses(ctx, db.BumpProcessesParams{AccountID: accountID, ProcessID: processID, Now: now})
	if err != nil {
		return err
	}
	events := make([]jobs.Event, 0, len(ids))
	for _, id := range ids {
		events = append(events, jobs.Event{Type: EventProcessChanged, Subject: id.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}

func (h processHandler) SetEnvironmentVariable(ctx context.Context, req *hostingv1.SetEnvironmentVariableRequest) (*hostingv1.SetEnvironmentVariableResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if err := process.CheckVariable(req.GetName(), req.GetValue()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	if req.GetSecret() && s.cfg.Keyring == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this control plane has no key-encryption key to seal secrets with")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, processID, processName, err := environmentScope(ctx, q, req.GetProjectId(), req.GetProcessId())
		if err != nil {
			return err
		}
		n, err := q.CountEnvironment(ctx, db.CountEnvironmentParams{AccountID: a.ID, ProcessID: processID})
		if err != nil {
			return err
		}
		params := db.SetEnvironmentVariableParams{
			AccountID: a.ID, ProcessID: processID, Name: req.GetName(), UpdatedBy: &p.UserID, Now: now,
		}
		if req.GetSecret() {
			if params.Sealed, err = s.cfg.Keyring.Seal([]byte(req.GetValue()), environmentAAD(a.ID, processID, req.GetName())); err != nil {
				return err
			}
		} else {
			v := req.GetValue()
			params.Value = &v
		}
		// Replacing a variable is fine at the limit: only a new name counts.
		if n >= process.MaxVariables && !hasVariable(ctx, q, a.ID, processID, req.GetName()) {
			return connect.NewError(connect.CodeResourceExhausted,
				"an environment may have "+strconv.Itoa(process.MaxVariables)+" variables; remove one first")
		}
		if _, err := q.SetEnvironmentVariable(ctx, params); err != nil {
			return err
		}
		details := map[string]string{"project": a.Name, "name": req.GetName(), "secret": strconv.FormatBool(req.GetSecret())}
		if processName != "" {
			details["process"] = processName
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionEnvironmentSet, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: details,
		}); err != nil {
			return err
		}
		return s.changedEnvironment(ctx, tx, q, a.ID, processID, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "set an environment variable", err)
	}
	return &hostingv1.SetEnvironmentVariableResponse{}, nil
}

// hasVariable reports whether an environment has a variable of that name.
func hasVariable(ctx context.Context, q *db.Queries, accountID uuid.UUID, processID *uuid.UUID, name string) bool {
	env, err := q.ListEnvironment(ctx, accountID)
	if err != nil {
		return false
	}
	for _, v := range env {
		if v.Name == name && ((v.ProcessID == nil && processID == nil) || (v.ProcessID != nil && processID != nil && *v.ProcessID == *processID)) {
			return true
		}
	}
	return false
}

func (h processHandler) RemoveEnvironmentVariable(ctx context.Context, req *hostingv1.RemoveEnvironmentVariableRequest) (*hostingv1.RemoveEnvironmentVariableResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, processID, processName, err := environmentScope(ctx, q, req.GetProjectId(), req.GetProcessId())
		if err != nil {
			return err
		}
		n, err := q.DeleteEnvironmentVariable(ctx, db.DeleteEnvironmentVariableParams{AccountID: a.ID, ProcessID: processID, Name: req.GetName()})
		if err != nil {
			return err
		}
		if n == 0 {
			return connect.NewError(connect.CodeNotFound, "there is no variable named "+req.GetName())
		}
		details := map[string]string{"project": a.Name, "name": req.GetName()}
		if processName != "" {
			details["process"] = processName
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionEnvironmentRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: details,
		}); err != nil {
			return err
		}
		return s.changedEnvironment(ctx, tx, q, a.ID, processID, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "remove an environment variable", err)
	}
	return &hostingv1.RemoveEnvironmentVariableResponse{}, nil
}

func (h processHandler) PreviewSchedule(_ context.Context, req *hostingv1.PreviewScheduleRequest) (*hostingv1.PreviewScheduleResponse, error) {
	sch, err := process.ParseSchedule(req.GetSchedule(), req.GetTimeZone())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	res := &hostingv1.PreviewScheduleResponse{TimerLines: sch.TimerLines()}
	for _, t := range sch.Next(h.s.cfg.Now(), nextRuns) {
		res.NextRuns = append(res.NextRuns, timestamppb.New(t))
	}
	return res, nil
}

// syncProcess writes a process's spec into its server's desired state, or
// a tombstone once it is removed. Its secrets stay sealed there (ADR-0025,
// decision 6).
func (s *Service) syncProcess(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a process event without an ID", "subject", e.Subject)
		return nil
	}
	return s.syncObject(ctx, process.Kind, id, func(q *db.Queries) (placement, error) {
		pr, err := q.GetProcess(ctx, id)
		if err != nil {
			return placement{}, err
		}
		spec, err := processSpec(ctx, q, pr)
		if err != nil {
			return placement{}, err
		}
		return placement{
			node: pr.NodeID, generation: pr.Generation, removed: pr.RemovedAt != nil, deleted: pr.DeletedAt != nil,
			spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Process{Process: spec}},
			markDeleted: func() error {
				_, err := q.MarkProcessDeleted(ctx, db.MarkProcessDeletedParams{ID: id, Now: s.cfg.Now()})
				return err
			},
		}, nil
	})
}

// processSpec is what the server gets of a process: its project's
// environment, then its own.
func processSpec(ctx context.Context, q *db.Queries, pr db.GetProcessRow) (*agentv1.ProcessSpec, error) {
	spec := &agentv1.ProcessSpec{
		Account: pr.AccountName, Uid: uint32(pr.AccountUid), //nolint:gosec // from the reserved range
		Name: pr.Name, Kind: pr.Kind, Command: pr.Command,
		Folder:         path.Join(account.Home(pr.AccountName), pr.Folder),
		Runtime:        process.Runtime{Kind: pr.RuntimeKind, Version: pr.RuntimeVersion}.Name(),
		MemoryMaxBytes: uint64(pr.MemoryMaxBytes), //nolint:gosec // never negative
		HealthPath:     pr.HealthPath, BuildCommand: pr.BuildCommand,
		Stopped: pr.Stopped,
	}
	if pr.Port.Valid {
		spec.Port = uint32(pr.Port.Int32) //nolint:gosec // 20000 to 29999
	}
	if pr.Kind == process.KindScheduled {
		sch, err := process.ParseSchedule(pr.Schedule, pr.TimeZone)
		if err != nil {
			return nil, fmt.Errorf("the schedule of process %s: %w", pr.ID, err)
		}
		spec.Calendar = sch.TimerLines()
		spec.TimeLimitSeconds = uint32(pr.TimeLimitSeconds) //nolint:gosec // 60 to 86400
	}
	env, err := q.ListEnvironment(ctx, pr.AccountID)
	if err != nil {
		return nil, err
	}
	var project, own []*agentv1.EnvironmentEntry
	for _, v := range env {
		entry := &agentv1.EnvironmentEntry{Name: v.Name, Value: &agentv1.SealedValue{}}
		if v.Sealed != nil {
			entry.Value.Sealed, entry.Value.Aad = v.Sealed, environmentAAD(v.AccountID, v.ProcessID, v.Name)
		} else if v.Value != nil {
			entry.Value.Value = *v.Value
		}
		switch {
		case v.ProcessID == nil:
			project = append(project, entry)
		case *v.ProcessID == pr.ID:
			own = append(own, entry)
		}
	}
	spec.Environment = append(project, own...)
	return spec, nil
}

// processDeleted runs when the server confirms that it removed a process:
// its name and port are free again.
func (s *Service) processDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	_, err := q.MarkProcessDeleted(ctx, db.MarkProcessDeletedParams{ID: id, Now: now})
	return err
}

// removeAccountProcesses removes the processes of an account that is being
// removed, in its transaction.
func (s *Service) removeAccountProcesses(ctx context.Context, tx pgx.Tx, q *db.Queries, accountID uuid.UUID, now time.Time) error {
	ids, err := q.RemoveAccountProcesses(ctx, db.RemoveAccountProcessesParams{AccountID: accountID, Now: now})
	if err != nil {
		return err
	}
	events := make([]jobs.Event, 0, len(ids))
	for _, id := range ids {
		events = append(events, jobs.Event{Type: EventProcessChanged, Subject: id.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}

// plural picks a phrase by count.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
