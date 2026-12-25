// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/compose"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A project's container apps: Compose files that this service reads into a
// plain list of services, which its server runs with rootless Podman
// (ADR-0026), and the project's logins for image registries. What was read
// is stored when an app is saved, so that nothing that runs changes with a
// new version of the reader. Secrets are sealed, as those of processes are.

// EventContainerAppChanged is published when a container app, or a login it
// uses, changes. Its subject is the app's ID.
const EventContainerAppChanged = "hosting.container_app_changed"

// maxAppSpec bounds what a server gets of an app, in bytes.
const maxAppSpec = 1 << 20

var errNoContainerApp = connect.NewError(connect.CodeNotFound, "this project has no such container app; it may have been removed")

type containerHandler struct{ s *Service }

// variableAAD binds a sealed variable to its app and name, and registryAAD
// a sealed password to its project and registry.
func variableAAD(appID uuid.UUID, name string) []byte {
	return []byte("innkeeper container app variable " + appID.String() + "/" + name)
}

func registryAAD(accountID uuid.UUID, server string) []byte {
	return []byte("innkeeper registry login " + accountID.String() + "/" + server)
}

func (h containerHandler) ListContainerApps(ctx context.Context, req *hostingv1.ListContainerAppsRequest) (*hostingv1.ListContainerAppsResponse, error) {
	q := h.s.store.Queries()
	accountID, err := h.project(ctx, q, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	rows, err := q.ListContainerApps(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list container apps", err)
	}
	vars, err := q.ListProjectContainerVariables(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list the variables of container apps", err)
	}
	logins, err := q.ListRegistryLogins(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list registry logins", err)
	}
	byApp := map[uuid.UUID][]*hostingv1.EnvironmentVariable{}
	for _, v := range vars {
		m := &hostingv1.EnvironmentVariable{Name: v.Name, Secret: v.Sealed != nil, UpdatedAt: timestamppb.New(v.UpdatedAt)}
		if v.Value != nil {
			m.Value = *v.Value
		}
		byApp[v.AppID] = append(byApp[v.AppID], m)
	}
	res := &hostingv1.ListContainerAppsResponse{}
	for _, r := range rows {
		m, err := containerAppMessage(r)
		if err != nil {
			return nil, h.s.fail(ctx, "read a container app", err)
		}
		m.Variables = byApp[r.ID]
		m.Catalog = h.s.catalogOrigin(r)
		res.Apps = append(res.Apps, m)
	}
	for _, l := range logins {
		res.RegistryLogins = append(res.RegistryLogins, &hostingv1.RegistryLogin{
			Server: l.Server, Username: l.Username, UpdatedAt: timestamppb.New(l.UpdatedAt),
		})
	}
	return res, nil
}

// project checks a project's ID, and that it is there.
func (h containerHandler) project(ctx context.Context, q *db.Queries, rawID string) (uuid.UUID, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return id, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := q.GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return id, errNoProject
	}
	if err != nil {
		return id, h.s.fail(ctx, "read the project", err)
	}
	return id, nil
}

func containerAppMessage(r db.ListContainerAppsRow) (*hostingv1.ContainerApp, error) {
	var spec agentv1.ContainerAppSpec
	if err := proto.Unmarshal(r.Services, &spec); err != nil {
		return nil, fmt.Errorf("the services of container app %s: %w", r.ID, err)
	}
	var findings hostingv1.CheckComposeFileResponse
	if err := proto.Unmarshal(r.Findings, &findings); err != nil {
		return nil, fmt.Errorf("the findings of container app %s: %w", r.ID, err)
	}
	m := &hostingv1.ContainerApp{
		Id: r.ID.String(), ProjectId: r.AccountID.String(), Name: r.Name, File: r.File,
		Services: composeServices(spec.GetServices()), Findings: findings.GetFindings(),
		CreatedAt: timestamppb.New(r.CreatedAt), Stopped: r.Stopped,
	}
	m.State, m.Reason, m.Message = processState(r.Placed, r.Generation, r.ObservedGeneration, r.State, r.Reason, r.Message)
	if r.Stopped && m.State == hostingv1.ProcessState_PROCESS_STATE_READY {
		m.State = hostingv1.ProcessState_PROCESS_STATE_STOPPED
	}
	showReport(m, r.Report)
	return m, nil
}

// composeServices shows services as people see them.
func composeServices(specs []*agentv1.ContainerServiceSpec) []*hostingv1.ComposeService {
	out := make([]*hostingv1.ComposeService, 0, len(specs))
	for _, s := range specs {
		m := &hostingv1.ComposeService{Name: s.GetName(), Image: s.GetImage()}
		for _, p := range s.GetPorts() {
			m.Ports = append(m.Ports, &hostingv1.ComposePort{ContainerPort: p.GetContainerPort(), Port: p.GetPort()})
		}
		for _, v := range s.GetMounts() {
			switch v.GetKind() {
			case "volume":
				m.Volumes = append(m.Volumes, v.GetSource())
			case "folder":
				m.Folders = append(m.Folders, v.GetSource())
			}
		}
		slices.Sort(m.Volumes)
		slices.Sort(m.Folders)
		m.Volumes, m.Folders = slices.Compact(m.Volumes), slices.Compact(m.Folders)
		out = append(out, m)
	}
	return out
}

// one returns an app of a project as ListContainerApps shows it.
func (h containerHandler) one(ctx context.Context, accountID, id uuid.UUID) (*hostingv1.ContainerApp, error) {
	res, err := h.ListContainerApps(ctx, &hostingv1.ListContainerAppsRequest{ProjectId: accountID.String()})
	if err != nil {
		return nil, err
	}
	for _, a := range res.GetApps() {
		if a.GetId() == id.String() {
			return a, nil
		}
	}
	return nil, errNoContainerApp
}

// variables are an app's, as the reader takes them.
type variables struct {
	settings map[string]string
	secrets  map[string]*agentv1.SealedValue
}

func appVariables(rows []db.ContainerAppVariable) variables {
	v := variables{settings: map[string]string{}, secrets: map[string]*agentv1.SealedValue{}}
	for _, r := range rows {
		if r.Value != nil {
			v.settings[r.Name] = *r.Value
		} else {
			v.secrets[r.Name] = &agentv1.SealedValue{Sealed: r.Sealed, Aad: variableAAD(r.AppID, r.Name)}
		}
	}
	return v
}

func (v variables) remove(name string) {
	delete(v.settings, name)
	delete(v.secrets, name)
}

func (h containerHandler) CheckComposeFile(ctx context.Context, req *hostingv1.CheckComposeFileRequest) (*hostingv1.CheckComposeFileResponse, error) {
	q := h.s.store.Queries()
	accountID, err := h.project(ctx, q, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	vars := appVariables(nil)
	if req.GetAppId() != "" {
		id, err := uuid.Parse(req.GetAppId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the container app's ID is not valid")
		}
		app, err := q.GetContainerApp(ctx, id)
		if store.IsNotFound(err) || (err == nil && (app.RemovedAt != nil || app.AccountID != accountID)) {
			return nil, errNoContainerApp
		}
		if err != nil {
			return nil, h.s.fail(ctx, "read a container app", err)
		}
		rows, err := q.ListContainerAppVariables(ctx, id)
		if err != nil {
			return nil, h.s.fail(ctx, "read the variables of a container app", err)
		}
		vars = appVariables(rows)
	}
	for _, name := range req.GetRemoveVariables() {
		vars.remove(name)
	}
	for _, v := range req.GetSetVariables() {
		// A secret's value is not needed here, so it may be left out.
		if err := container.CheckVariable(v.GetName(), v.GetValue(), false); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		vars.remove(v.GetName())
		if v.GetSecret() {
			vars.secrets[v.GetName()] = nil
		} else {
			vars.settings[v.GetName()] = v.GetValue()
		}
	}
	r := compose.Read(ctx, compose.Input{File: req.GetFile(), Settings: vars.settings, Secrets: vars.secrets})
	return &hostingv1.CheckComposeFileResponse{
		Services: composeServices(r.Services), Findings: r.Findings, Variables: r.Variables,
	}, nil
}

// save changes an app's variables and reads its file with them, gives its
// services their ports, and returns what to store. The caller holds the
// project's lock, and the app is in the table already if it has ports.
func (h containerHandler) save(ctx context.Context, q *db.Queries, a db.HostingAccount, appID uuid.UUID, file string,
	set []*hostingv1.VariableInput, remove []string, by uuid.UUID, now time.Time,
) (spec *agentv1.ContainerAppSpec, services, findings []byte, err error) {
	r, err := h.reading(ctx, q, appID, file, set, remove, by, now)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := keepsPorts(ctx, q, appID, r.Services); err != nil {
		return nil, nil, nil, err
	}
	// The server's lock keeps two apps from taking one port, and two
	// projects from taking one range of IDs.
	if _, err := nodes.LockNode(ctx, q, a.NodeID); err != nil {
		return nil, nil, nil, err
	}
	if err := giveIDs(ctx, q, a); err != nil {
		return nil, nil, nil, err
	}
	if err := givePorts(ctx, q, a.NodeID, appID, r.Services); err != nil {
		return nil, nil, nil, err
	}
	spec = &agentv1.ContainerAppSpec{Services: r.Services, Volumes: r.Volumes}
	if services, err = proto.Marshal(spec); err != nil {
		return nil, nil, nil, err
	}
	if len(services) > maxAppSpec {
		return nil, nil, nil, connect.NewError(connect.CodeInvalidArgument, "the app is too large: its configs and variables hold more than 1 MiB")
	}
	findings, err = proto.Marshal(&hostingv1.CheckComposeFileResponse{Findings: r.Findings})
	return spec, services, findings, err
}

// reading changes an app's variables and reads its file with them.
func (h containerHandler) reading(ctx context.Context, q *db.Queries, appID uuid.UUID, file string,
	set []*hostingv1.VariableInput, remove []string, by uuid.UUID, now time.Time,
) (*compose.Reading, error) {
	for _, name := range remove {
		if _, err := q.DeleteContainerAppVariable(ctx, db.DeleteContainerAppVariableParams{AppID: appID, Name: name}); err != nil {
			return nil, err
		}
	}
	for _, v := range set {
		if err := container.CheckVariable(v.GetName(), v.GetValue(), v.GetSecret()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		params := db.SetContainerAppVariableParams{AppID: appID, Name: v.GetName(), UpdatedBy: &by, Now: now}
		if v.GetSecret() {
			sealed, err := h.seal(v.GetValue(), variableAAD(appID, v.GetName()))
			if err != nil {
				return nil, err
			}
			params.Sealed = sealed
		} else {
			value := v.GetValue()
			params.Value = &value
		}
		if err := q.SetContainerAppVariable(ctx, params); err != nil {
			return nil, err
		}
	}
	rows, err := q.ListContainerAppVariables(ctx, appID)
	if err != nil {
		return nil, err
	}
	if len(rows) > container.MaxVariables {
		return nil, connect.NewError(connect.CodeResourceExhausted,
			"a container app may have "+strconv.Itoa(container.MaxVariables)+" variables; remove one first")
	}
	vars := appVariables(rows)
	r := compose.Read(ctx, compose.Input{File: file, Settings: vars.settings, Secrets: vars.secrets})
	if refused := r.Refused(); len(refused) > 0 {
		const shown = 3
		var why []string
		for _, f := range refused[:min(shown, len(refused))] {
			why = append(why, compose.Describe(f))
		}
		msg := "the Compose file cannot be used. " + strings.Join(why, "; ")
		if more := len(refused) - shown; more > 0 {
			msg += "; and " + strconv.Itoa(more) + " more"
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, msg)
	}
	return r, nil
}

func (h containerHandler) seal(value string, aad []byte) ([]byte, error) {
	if h.s.cfg.Keyring == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this control plane has no key-encryption key to seal secrets with")
	}
	return h.s.cfg.Keyring.Seal([]byte(value), aad)
}

var errNoIDsLeft = connect.NewError(connect.CodeResourceExhausted, "this server has no range of user IDs left for another project with container apps")

// giveIDs gives a project its range of IDs with its first container app.
// The caller holds the server's lock.
func giveIDs(ctx context.Context, q *db.Queries, a db.HostingAccount) error {
	if a.ContainerIds.Valid {
		return nil
	}
	used, err := q.UsedContainerIDs(ctx, a.NodeID)
	if err != nil {
		return err
	}
	free := lowestFree(used, 0)
	if free >= container.IDRanges {
		return errNoIDsLeft
	}
	return q.SetContainerIDs(ctx, db.SetContainerIDsParams{ID: a.ID, ContainerIds: free})
}

// lowestFree returns the lowest number from first up that is not used; used
// is in order.
func lowestFree(used []int32, first int32) int32 {
	free := first
	for _, u := range used {
		if u == free {
			free++
		} else if u > free {
			break
		}
	}
	return free
}

// givePorts gives the services' ports their ports of the server. A port
// that the app has already stays the same; one that it no longer needs is
// free again. The caller holds the server's lock.
func givePorts(ctx context.Context, q *db.Queries, node, appID uuid.UUID, services []*agentv1.ContainerServiceSpec) error {
	type key struct {
		service string
		port    uint32
	}
	rows, err := q.ListContainerAppPorts(ctx, appID)
	if err != nil {
		return err
	}
	had := map[key]int32{}
	for _, r := range rows {
		had[key{r.Service, uint32(r.ContainerPort)}] = r.Port //nolint:gosec // 1 to 65535
	}
	var missing []key
	give := map[key]*agentv1.ContainerPort{}
	for _, s := range services {
		for _, p := range s.GetPorts() {
			k := key{s.GetName(), p.GetContainerPort()}
			if port, ok := had[k]; ok {
				p.Port = uint32(port) //nolint:gosec // 20000 to 29999
				delete(had, k)
				continue
			}
			missing, give[k] = append(missing, k), p
		}
	}
	// Looked for before the others are freed, so that a port does not go
	// from one service to another at once.
	free, err := freePorts(ctx, q, node, len(missing))
	if err != nil {
		return err
	}
	for _, port := range had {
		if err := q.DeleteContainerAppPort(ctx, db.DeleteContainerAppPortParams{AppID: appID, Port: port}); err != nil {
			return err
		}
	}
	for i, k := range missing {
		give[k].Port = uint32(free[i]) //nolint:gosec // 20000 to 29999
		if err := q.InsertContainerAppPort(ctx, db.InsertContainerAppPortParams{
			AppID: appID, NodeID: node, Service: k.service, ContainerPort: int32(k.port), Port: free[i], //nolint:gosec // 1 to 65535
		}); err != nil {
			return err
		}
	}
	return nil
}

// appDetails are what the audit log says of a changed app: its services,
// and the names of the variables that changed.
func appDetails(project, name string, spec *agentv1.ContainerAppSpec, set []*hostingv1.VariableInput, remove []string) map[string]string {
	d := map[string]string{"project": project, "name": name}
	services := make([]string, 0, len(spec.GetServices()))
	for _, s := range spec.GetServices() {
		services = append(services, s.GetName()+" ("+s.GetImage()+")")
	}
	d["services"] = short(services)
	var settings, secrets []string
	for _, v := range set {
		if v.GetSecret() {
			secrets = append(secrets, v.GetName())
		} else {
			settings = append(settings, v.GetName())
		}
	}
	for key, names := range map[string][]string{"variables_set": settings, "secrets_set": secrets, "variables_removed": remove} {
		if len(names) > 0 {
			d[key] = short(names)
		}
	}
	return d
}

// short joins names for the audit log, up to a length.
func short(names []string) string {
	const limit = 1000
	s := strings.Join(names, ", ")
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "…"
	}
	return s
}

func (h containerHandler) CreateContainerApp(ctx context.Context, req *hostingv1.CreateContainerAppRequest) (*hostingv1.CreateContainerAppResponse, error) {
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
	n := newApp{
		id: uuid.New(), name: req.GetName(), file: req.GetFile(), set: req.GetSetVariables(),
		by: p.UserID, ip: auth.PeerAddr(ctx), now: s.cfg.Now(),
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		return h.insert(ctx, tx, q, a, n)
	})
	if err != nil {
		return nil, s.fail(ctx, "create container app", err)
	}
	m, err := h.one(ctx, accountID, n.id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateContainerAppResponse{App: m}, nil
}

// newApp is a container app to make, with a checked name.
type newApp struct {
	id         uuid.UUID
	name, file string
	set        []*hostingv1.VariableInput
	// catalog is the app of the catalogue that the file is from, if any.
	catalog *catalog.App
	by      uuid.UUID
	ip      netip.Addr
	now     time.Time
}

// insert makes a container app. The caller holds the project's lock.
func (h containerHandler) insert(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, n newApp) error {
	if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.ContainerApps: 1}); err != nil {
		return err
	}
	count, err := q.CountContainerApps(ctx, a.ID)
	if err != nil {
		return err
	}
	if count >= container.MaxPerProject {
		return connect.NewError(connect.CodeResourceExhausted,
			"a project may have "+strconv.Itoa(container.MaxPerProject)+" container apps; remove one first")
	}
	networks, err := q.UsedContainerNetworks(ctx, a.ID)
	if err != nil {
		return err
	}
	network := lowestFree(networks, 1)
	if network > container.LastNetwork {
		return connect.NewError(connect.CodeResourceExhausted, "too many removed container apps wait for the project's server; try again once it is connected")
	}
	// First without its services: its variables and ports refer to it.
	if err := q.InsertContainerApp(ctx, db.InsertContainerAppParams{
		ID: n.id, AccountID: a.ID, NodeID: a.NodeID, Name: n.name, Services: []byte{}, Findings: []byte{},
		Network: network, CreatedBy: &n.by, Now: n.now,
	}); store.IsUniqueViolation(err) {
		return connect.NewError(connect.CodeAlreadyExists,
			"this project has a container app named "+n.name+" already, or it is still being removed")
	} else if err != nil {
		return err
	}
	spec, services, findings, err := h.save(ctx, q, a, n.id, n.file, n.set, nil, n.by, n.now)
	if err != nil {
		return err
	}
	if _, err := q.UpdateContainerApp(ctx, db.UpdateContainerAppParams{
		ID: n.id, File: n.file, Services: services, Findings: findings, Now: n.now,
	}); err != nil {
		return err
	}
	details := appDetails(a.Name, n.name, spec, n.set, nil)
	if n.catalog != nil {
		if err := q.SetContainerAppCatalog(ctx, catalogParams(n.id, *n.catalog)); err != nil {
			return err
		}
		details["catalog"] = catalogDetail(*n.catalog)
	}
	if _, err := audit.Append(ctx, q, n.now, audit.Event{
		Action: audit.ActionContainerAppCreated, ActorUserID: &n.by, ActorIP: &n.ip,
		TargetType: "container_app", TargetID: n.id.String(), Details: details,
	}); err != nil {
		return err
	}
	return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventContainerAppChanged, Subject: n.id.String()})
}

// lockContainerApp locks an app's project and returns both; a removed one
// is not found.
func lockContainerApp(ctx context.Context, q *db.Queries, rawID string) (db.GetContainerAppRow, db.HostingAccount, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.GetContainerAppRow{}, db.HostingAccount{}, connect.NewError(connect.CodeInvalidArgument, "the container app's ID is not valid")
	}
	app, err := q.GetContainerApp(ctx, id)
	if store.IsNotFound(err) || (err == nil && app.RemovedAt != nil) {
		return app, db.HostingAccount{}, errNoContainerApp
	}
	if err != nil {
		return app, db.HostingAccount{}, err
	}
	a, err := lockProject(ctx, q, app.AccountID)
	if err != nil {
		return app, a, err
	}
	// Read again under the lock: it may have gone meanwhile.
	if app, err = q.GetContainerApp(ctx, id); err != nil || app.RemovedAt != nil {
		return app, a, cmp.Or(err, error(errNoContainerApp))
	}
	return app, a, nil
}

func (h containerHandler) UpdateContainerApp(ctx context.Context, req *hostingv1.UpdateContainerAppRequest) (*hostingv1.UpdateContainerAppResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var app db.GetContainerAppRow
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var a db.HostingAccount
		var err error
		if app, a, err = lockContainerApp(ctx, q, req.GetId()); err != nil {
			return err
		}
		return h.change(ctx, tx, q, a, app, change{
			file: req.GetFile(), set: req.GetSetVariables(), remove: req.GetRemoveVariables(), by: p.UserID, ip: ip, now: now,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "change container app", err)
	}
	m, err := h.one(ctx, app.AccountID, app.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateContainerAppResponse{App: m}, nil
}

// change is a new file for an app, and what changes in its variables.
type change struct {
	file   string
	set    []*hostingv1.VariableInput
	remove []string
	// catalog is the app of the catalogue that the file is from now, if it
	// is a new one.
	catalog *catalog.App
	by      uuid.UUID
	ip      netip.Addr
	now     time.Time
}

// change changes an app. The caller holds the project's lock.
func (h containerHandler) change(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, app db.GetContainerAppRow, c change) error {
	spec, services, findings, err := h.save(ctx, q, a, app.ID, c.file, c.set, c.remove, c.by, c.now)
	if err != nil {
		return err
	}
	if _, err := q.UpdateContainerApp(ctx, db.UpdateContainerAppParams{
		ID: app.ID, File: c.file, Services: services, Findings: findings, Now: c.now,
	}); err != nil {
		return err
	}
	details := appDetails(a.Name, app.Name, spec, c.set, c.remove)
	if c.catalog != nil {
		if err := q.SetContainerAppCatalog(ctx, catalogParams(app.ID, *c.catalog)); err != nil {
			return err
		}
		details["catalog"] = catalogDetail(*c.catalog)
	}
	if _, err := audit.Append(ctx, q, c.now, audit.Event{
		Action: audit.ActionContainerAppUpdated, ActorUserID: &c.by, ActorIP: &c.ip,
		TargetType: "container_app", TargetID: app.ID.String(), Details: details,
	}); err != nil {
		return err
	}
	return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventContainerAppChanged, Subject: app.ID.String()})
}

func (h containerHandler) RemoveContainerApp(ctx context.Context, req *hostingv1.RemoveContainerAppRequest) (*hostingv1.RemoveContainerAppResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		app, a, err := lockContainerApp(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		var spec agentv1.ContainerAppSpec
		if err := proto.Unmarshal(app.Services, &spec); err != nil {
			return fmt.Errorf("the services of container app %s: %w", app.ID, err)
		}
		if req.GetRemoveSites() {
			ids, err := q.AppSitesOfContainerApp(ctx, app.ID)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := (siteHandler{s}).remove(ctx, tx, q, id, p.UserID, ip, now); err != nil {
					return err
				}
			}
		}
		if err := appServes(ctx, q, app); err != nil {
			return err
		}
		if _, err := q.RemoveContainerApp(ctx, db.RemoveContainerAppParams{
			ID: app.ID, DeleteVolumes: req.GetDeleteVolumes(), KeptVolumes: !req.GetDeleteVolumes() && len(spec.GetVolumes()) > 0, Now: now,
		}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionContainerAppRemoved, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "container_app", TargetID: app.ID.String(),
			Details: map[string]string{"project": a.Name, "name": app.Name, "volumes_deleted": strconv.FormatBool(req.GetDeleteVolumes())},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventContainerAppChanged, Subject: app.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove container app", err)
	}
	return &hostingv1.RemoveContainerAppResponse{}, nil
}

func (h containerHandler) SetRegistryLogin(ctx context.Context, req *hostingv1.SetRegistryLoginRequest) (*hostingv1.SetRegistryLoginResponse, error) {
	server, err := container.CleanRegistry(req.GetServer())
	if err == nil {
		err = container.CheckLogin(req.GetUsername(), req.GetPassword())
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	err = h.changeLogin(ctx, req.GetProjectId(), server, func(q *db.Queries, a db.HostingAccount, by uuid.UUID, now time.Time) (audit.Event, error) {
		sealed, err := h.seal(req.GetPassword(), registryAAD(a.ID, server))
		if err != nil {
			return audit.Event{}, err
		}
		if err := q.SetRegistryLogin(ctx, db.SetRegistryLoginParams{
			AccountID: a.ID, Server: server, Username: req.GetUsername(), SealedPassword: sealed, UpdatedBy: &by, Now: now,
		}); err != nil {
			return audit.Event{}, err
		}
		logins, err := q.ListRegistryLogins(ctx, a.ID)
		if err != nil {
			return audit.Event{}, err
		}
		if len(logins) > container.MaxLogins {
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted,
				"a project may have "+strconv.Itoa(container.MaxLogins)+" registry logins; remove one first")
		}
		return audit.Event{
			Action:  audit.ActionRegistryLoginSet,
			Details: map[string]string{"project": a.Name, "registry": server, "username": req.GetUsername()},
		}, nil
	})
	if err != nil {
		return nil, h.s.fail(ctx, "set a registry login", err)
	}
	return &hostingv1.SetRegistryLoginResponse{}, nil
}

func (h containerHandler) RemoveRegistryLogin(ctx context.Context, req *hostingv1.RemoveRegistryLoginRequest) (*hostingv1.RemoveRegistryLoginResponse, error) {
	server, err := container.CleanRegistry(req.GetServer())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	err = h.changeLogin(ctx, req.GetProjectId(), server, func(q *db.Queries, a db.HostingAccount, _ uuid.UUID, _ time.Time) (audit.Event, error) {
		n, err := q.DeleteRegistryLogin(ctx, db.DeleteRegistryLoginParams{AccountID: a.ID, Server: server})
		if err != nil {
			return audit.Event{}, err
		}
		if n == 0 {
			return audit.Event{}, connect.NewError(connect.CodeNotFound, "this project has no login for "+server)
		}
		return audit.Event{Action: audit.ActionRegistryLoginRemoved, Details: map[string]string{"project": a.Name, "registry": server}}, nil
	})
	if err != nil {
		return nil, h.s.fail(ctx, "remove a registry login", err)
	}
	return &hostingv1.RemoveRegistryLoginResponse{}, nil
}

// changeLogin changes a project's login for a registry, records it, and has
// the servers of the apps with images from there get it.
func (h containerHandler) changeLogin(ctx context.Context, projectID, server string,
	change func(q *db.Queries, a db.HostingAccount, by uuid.UUID, now time.Time) (audit.Event, error),
) error {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(projectID)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		e, err := change(q, a, p.UserID, now)
		if err != nil {
			return err
		}
		e.ActorUserID, e.ActorIP, e.TargetType, e.TargetID = &p.UserID, &ip, "hosting_account", a.ID.String()
		if _, err := audit.Append(ctx, q, now, e); err != nil {
			return err
		}
		apps, err := q.ListContainerApps(ctx, a.ID)
		if err != nil {
			return err
		}
		for _, app := range apps {
			var spec agentv1.ContainerAppSpec
			if err := proto.Unmarshal(app.Services, &spec); err != nil {
				return err
			}
			if !registries(&spec)[server] {
				continue
			}
			if err := q.BumpContainerApp(ctx, db.BumpContainerAppParams{ID: app.ID, Now: now}); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventContainerAppChanged, Subject: app.ID.String()}); err != nil {
				return err
			}
		}
		return nil
	})
}

// registries are those that an app's images come from.
func registries(spec *agentv1.ContainerAppSpec) map[string]bool {
	out := map[string]bool{}
	for _, s := range spec.GetServices() {
		out[compose.Registry(s.GetImage())] = true
	}
	return out
}

// syncContainerApp writes an app's spec into its server's desired state, or
// a tombstone once it is removed. Its secrets stay sealed there.
func (s *Service) syncContainerApp(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a container app event without an ID", "subject", e.Subject)
		return nil
	}
	return s.syncObject(ctx, container.Kind, id, func(q *db.Queries) (placement, error) {
		app, err := q.GetContainerApp(ctx, id)
		if err != nil {
			return placement{}, err
		}
		o := placement{
			node: app.NodeID, generation: app.Generation, removed: app.RemovedAt != nil, deleted: app.DeletedAt != nil,
			markDeleted: func() error { return s.containerAppDeleted(ctx, q, id, s.cfg.Now()) },
			tombstone: func(last *agentv1.DesiredObject) {
				last.GetContainerApp().DeleteVolumes = app.DeleteVolumes
			},
		}
		if o.removed {
			return o, nil // its last spec is used
		}
		spec, err := containerAppSpec(ctx, q, app)
		if err != nil {
			return placement{}, err
		}
		o.spec = &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_ContainerApp{ContainerApp: spec}}
		return o, nil
	})
}

// containerAppSpec is what the server gets of an app: what was read from its
// file when it was saved, for its project, with the logins its images need.
func containerAppSpec(ctx context.Context, q *db.Queries, app db.GetContainerAppRow) (*agentv1.ContainerAppSpec, error) {
	spec := &agentv1.ContainerAppSpec{}
	if err := proto.Unmarshal(app.Services, spec); err != nil {
		return nil, fmt.Errorf("the services of container app %s: %w", app.ID, err)
	}
	if !app.ContainerIds.Valid {
		return nil, fmt.Errorf("the project of container app %s has no range of IDs", app.ID)
	}
	spec.Account, spec.Uid, spec.Name = app.AccountName, uint32(app.AccountUid), app.Name //nolint:gosec // from the reserved range
	spec.IdBase, spec.IdCount = container.IDBase(app.ContainerIds.Int32), container.IDCount
	spec.Network = uint32(app.Network) //nolint:gosec // 1 to 250
	spec.Stopped = app.Stopped
	logins, err := q.ListRegistryLogins(ctx, app.AccountID)
	if err != nil {
		return nil, err
	}
	needed := registries(spec)
	for _, l := range logins {
		if needed[l.Server] {
			spec.RegistryLogins = append(spec.RegistryLogins, &agentv1.RegistryLoginSpec{
				Server: l.Server, Username: l.Username,
				Password: &agentv1.SealedValue{Sealed: l.SealedPassword, Aad: registryAAD(l.AccountID, l.Server)},
			})
		}
	}
	return spec, nil
}

// containerAppDeleted runs when the server confirms that it removed an app:
// its name, network and ports are free again. Its variables go, unless its
// project can come back.
func (s *Service) containerAppDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	kept, err := q.MarkContainerAppDeleted(ctx, db.MarkContainerAppDeletedParams{ID: id, Now: now})
	if store.IsNotFound(err) {
		return nil // it was known already
	}
	if err != nil {
		return err
	}
	if err := q.DeleteContainerAppPorts(ctx, id); err != nil || kept {
		return err
	}
	return q.DeleteContainerAppVariables(ctx, id)
}

// removeAccountContainerApps removes the container apps of an account that is
// being removed, in its transaction, and its registry logins unless they are to
// be kept.
func (s *Service) removeAccountContainerApps(ctx context.Context, tx pgx.Tx, q *db.Queries, accountID uuid.UUID, keep bool, now time.Time) error {
	if !keep {
		if err := q.DeleteAccountRegistryLogins(ctx, accountID); err != nil {
			return err
		}
	}
	ids, err := q.RemoveAccountContainerApps(ctx, db.RemoveAccountContainerAppsParams{AccountID: accountID, Now: now})
	if err != nil {
		return err
	}
	events := make([]jobs.Event, 0, len(ids))
	for _, id := range ids {
		events = append(events, jobs.Event{Type: EventContainerAppChanged, Subject: id.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}
