// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Starting, stopping and restarting container apps, updating their images,
// their services' output and the size of their volumes (ADR-0026). As for processes, a stop is part
// of the desired state, and the others are agent requests (ADR-0022).

func (h containerHandler) StartContainerApp(ctx context.Context, req *hostingv1.StartContainerAppRequest) (*hostingv1.StartContainerAppResponse, error) {
	m, err := h.setStopped(ctx, req.GetId(), false)
	if err != nil {
		return nil, err
	}
	return &hostingv1.StartContainerAppResponse{App: m}, nil
}

func (h containerHandler) StopContainerApp(ctx context.Context, req *hostingv1.StopContainerAppRequest) (*hostingv1.StopContainerAppResponse, error) {
	m, err := h.setStopped(ctx, req.GetId(), true)
	if err != nil {
		return nil, err
	}
	return &hostingv1.StopContainerAppResponse{App: m}, nil
}

// setStopped stops or starts an app. Asking for what is already so changes
// nothing.
func (h containerHandler) setStopped(ctx context.Context, rawID string, stopped bool) (*hostingv1.ContainerApp, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var accountID, id uuid.UUID
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		app, a, err := lockContainerApp(ctx, q, rawID)
		if err != nil {
			return err
		}
		accountID, id = app.AccountID, app.ID
		if app.Stopped == stopped {
			return nil
		}
		if _, err := q.SetContainerAppStopped(ctx, db.SetContainerAppStoppedParams{ID: id, Stopped: stopped, Now: now}); err != nil {
			return err
		}
		action := audit.ActionContainerAppStarted
		if stopped {
			action = audit.ActionContainerAppStopped
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "container_app", TargetID: id.String(),
			Details: map[string]string{"project": a.Name, "name": app.Name},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventContainerAppChanged, Subject: id.String()})
	})
	if err != nil {
		what := "start container app"
		if stopped {
			what = "stop container app"
		}
		return nil, s.fail(ctx, what, err)
	}
	return h.one(ctx, accountID, id)
}

// live returns an app that is not removed, and checks that it has a service
// if one is named.
func (h containerHandler) live(ctx context.Context, rawID, service string) (db.GetContainerAppRow, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.GetContainerAppRow{}, connect.NewError(connect.CodeInvalidArgument, "the container app's ID is not valid")
	}
	app, err := h.s.store.Queries().GetContainerApp(ctx, id)
	if store.IsNotFound(err) || (err == nil && app.RemovedAt != nil) {
		return app, errNoContainerApp
	}
	if err != nil {
		return app, h.s.fail(ctx, "read a container app", err)
	}
	if service == "" {
		return app, nil
	}
	var spec agentv1.ContainerAppSpec
	if err := proto.Unmarshal(app.Services, &spec); err != nil {
		return app, h.s.fail(ctx, "read the services of a container app", err)
	}
	if !slices.ContainsFunc(spec.GetServices(), func(s *agentv1.ContainerServiceSpec) bool { return s.GetName() == service }) {
		return app, connect.NewError(connect.CodeNotFound, app.Name+" has no such service; its file may have changed")
	}
	return app, nil
}

// RestartContainerApp asks the app's server to restart one of its services,
// or all of them.
func (h containerHandler) RestartContainerApp(ctx context.Context, req *hostingv1.RestartContainerAppRequest) (*hostingv1.RestartContainerAppResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	app, err := h.live(ctx, req.GetId(), req.GetService())
	if err != nil {
		return nil, err
	}
	if app.Stopped {
		return nil, connect.NewError(connect.CodeFailedPrecondition, app.Name+" is stopped: start it instead")
	}
	resp, err := s.nodes.Ask(ctx, app.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartContainerApp{
		RestartContainerApp: &agentv1.RestartContainerAppRequest{Account: app.AccountName, App: app.Name, Service: req.GetService()},
	}}, 0)
	if err := s.askError(ctx, "ask the server to restart the container app", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, app, audit.ActionContainerAppRestarted, req.GetService()); err != nil {
		return nil, s.fail(ctx, "record the restart", err)
	}
	return &hostingv1.RestartContainerAppResponse{}, nil
}

// record writes what a person had an app's server do to the audit log.
func (h containerHandler) record(ctx context.Context, p *auth.Principal, app db.GetContainerAppRow, action, service string) error {
	details := map[string]string{"project": app.AccountName, "name": app.Name}
	if service != "" {
		details["service"] = service
	}
	ip := auth.PeerAddr(ctx)
	return h.s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "container_app", TargetID: app.ID.String(), Details: details,
		})
		return err
	})
}

// UpdateContainerImages asks the app's server to download the newest image
// of each tag in its file.
func (h containerHandler) UpdateContainerImages(ctx context.Context, req *hostingv1.UpdateContainerImagesRequest) (*hostingv1.UpdateContainerImagesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	app, err := h.live(ctx, req.GetId(), "")
	if err != nil {
		return nil, err
	}
	if app.Stopped {
		return nil, connect.NewError(connect.CodeFailedPrecondition, app.Name+" is stopped: start it first")
	}
	resp, err := h.s.nodes.Ask(ctx, app.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_UpdateContainerImages{
		UpdateContainerImages: &agentv1.UpdateContainerImagesRequest{Account: app.AccountName, App: app.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server to update an app's images", resp, err); err != nil {
		return nil, err
	}
	if err := h.record(ctx, p, app, audit.ActionContainerImages, ""); err != nil {
		return nil, h.s.fail(ctx, "record the update", err)
	}
	return &hostingv1.UpdateContainerImagesResponse{}, nil
}

// ReadContainerLog asks the app's server for the end of a service's output.
// It is not audited per read, as for sites' logs (ADR-0022, Q2).
func (h containerHandler) ReadContainerLog(ctx context.Context, req *hostingv1.ReadContainerLogRequest) (*hostingv1.ReadContainerLogResponse, error) {
	lines, err := logLines(req.GetLines())
	if err != nil {
		return nil, err
	}
	if req.GetService() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "say which service's output to read")
	}
	app, err := h.live(ctx, req.GetId(), req.GetService())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, app.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadContainerLog{
		ReadContainerLog: &agentv1.ReadContainerLogRequest{
			Account: app.AccountName, App: app.Name, Service: req.GetService(), Lines: lines,
			Since: timestamppb.New(app.CreatedAt.Add(-clockSlack)),
		},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for a service's output", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadContainerLog()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no output")
	}
	return &hostingv1.ReadContainerLogResponse{
		Lines: processLogLines(got.GetLines()), Truncated: got.GetTruncated(), ReadAt: timestamppb.New(h.s.cfg.Now()),
	}, nil
}

// ReadVolumeSizes asks the app's server how much its named volumes take.
func (h containerHandler) ReadVolumeSizes(ctx context.Context, req *hostingv1.ReadVolumeSizesRequest) (*hostingv1.ReadVolumeSizesResponse, error) {
	app, err := h.live(ctx, req.GetId(), "")
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, app.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadVolumeSizes{
		ReadVolumeSizes: &agentv1.ReadVolumeSizesRequest{Account: app.AccountName, App: app.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the size of volumes", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadVolumeSizes()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no sizes")
	}
	out := &hostingv1.ReadVolumeSizesResponse{ReadAt: timestamppb.New(h.s.cfg.Now())}
	for _, v := range got.GetVolumes() {
		out.Volumes = append(out.Volumes, &hostingv1.VolumeSize{Name: v.GetName(), SizeBytes: v.GetSizeBytes()})
	}
	return out, nil
}

// serviceStates are the agent's states of a service as the API's.
var serviceStates = map[agentv1.ContainerServiceStatus_State]hostingv1.ContainerServiceState{
	agentv1.ContainerServiceStatus_STATE_STOPPED:    hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_STOPPED,
	agentv1.ContainerServiceStatus_STATE_WAITING:    hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_WAITING,
	agentv1.ContainerServiceStatus_STATE_STARTING:   hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_STARTING,
	agentv1.ContainerServiceStatus_STATE_RUNNING:    hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_RUNNING,
	agentv1.ContainerServiceStatus_STATE_UNHEALTHY:  hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_UNHEALTHY,
	agentv1.ContainerServiceStatus_STATE_RESTARTING: hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_RESTARTING,
	agentv1.ContainerServiceStatus_STATE_FINISHED:   hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_FINISHED,
	agentv1.ContainerServiceStatus_STATE_FAILED:     hostingv1.ContainerServiceState_CONTAINER_SERVICE_STATE_FAILED,
}

// updateStates are the agent's states of an update of images as the API's.
var updateStates = map[agentv1.ImageUpdate_State]hostingv1.ImageUpdateState{
	agentv1.ImageUpdate_STATE_RUNNING: hostingv1.ImageUpdateState_IMAGE_UPDATE_STATE_RUNNING,
	agentv1.ImageUpdate_STATE_DONE:    hostingv1.ImageUpdateState_IMAGE_UPDATE_STATE_DONE,
	agentv1.ImageUpdate_STATE_FAILED:  hostingv1.ImageUpdateState_IMAGE_UPDATE_STATE_FAILED,
}

// showReport adds what an app's server last said of its services and images.
// A service that it did not name, such as a new one, has no state yet.
func showReport(app *hostingv1.ContainerApp, report []byte) {
	var r agentv1.ContainerAppReport
	if len(report) == 0 || proto.Unmarshal(report, &r) != nil {
		return
	}
	byName := map[string]*agentv1.ContainerServiceStatus{}
	for _, s := range r.GetServices() {
		byName[s.GetName()] = s
	}
	for _, s := range app.GetServices() {
		if st := byName[s.GetName()]; st != nil {
			s.State, s.Message = serviceStates[st.GetState()], st.GetMessage()
			s.ImageDigest, s.ImageCreatedAt = st.GetImageDigest(), st.GetImageCreatedAt()
		}
	}
	if u := r.GetImageUpdate(); u != nil {
		app.ImageUpdate = &hostingv1.ImageUpdate{State: updateStates[u.GetState()], At: u.GetAt(), Message: u.GetMessage(), Services: u.GetServices()}
	}
}
