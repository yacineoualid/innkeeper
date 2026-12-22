// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// backend is the app that answers a site's requests, or a path prefix of
// them: a web app (ADR-0025, decision 4), or a port of a container app's
// service (ADR-0026, decision 6).
type backend struct {
	process   *uuid.UUID
	container *uuid.UUID
	service   *string
	port      pgtype.Int4
	// name is for the audit log, such as "api" or "blog: web, port 80".
	name string
}

var errNoBackend = connect.NewError(connect.CodeInvalidArgument, "choose the web app or the container app that answers the requests")

// siteBackend returns the app that a site of the project may send requests
// to. The caller holds the project's lock, so that the app does not go
// meanwhile.
func siteBackend(ctx context.Context, q *db.Queries, accountID uuid.UUID, processID string, c *hostingv1.ContainerBackend) (backend, error) {
	switch {
	case processID != "" && c != nil:
		return backend{}, connect.NewError(connect.CodeInvalidArgument, "choose one app: a web app or a container app")
	case processID != "":
		pr, err := webApp(ctx, q, accountID, processID)
		if err != nil {
			return backend{}, err
		}
		return backend{process: &pr.ID, name: pr.Name}, nil
	case c != nil:
		return containerBackend(ctx, q, accountID, c)
	}
	return backend{}, errNoBackend
}

// webApp returns the web app that a site of the project may send requests
// to: a process of the same project, not removed, of kind web. Another
// project's process reads as none.
func webApp(ctx context.Context, q *db.Queries, accountID uuid.UUID, idText string) (db.GetProcessRow, error) {
	id, err := uuid.Parse(idText)
	if err != nil {
		return db.GetProcessRow{}, connect.NewError(connect.CodeInvalidArgument, "the web app's ID is not valid")
	}
	pr, err := q.GetProcess(ctx, id)
	if store.IsNotFound(err) || (err == nil && (pr.AccountID != accountID || pr.RemovedAt != nil)) {
		return db.GetProcessRow{}, connect.NewError(connect.CodeNotFound, "the project has no web app with this ID")
	}
	if err != nil {
		return db.GetProcessRow{}, err
	}
	if pr.Kind != process.KindWeb {
		return db.GetProcessRow{}, connect.NewError(connect.CodeInvalidArgument,
			pr.Name+" is not a web app: only a web app, which listens on a port, can answer a site's requests")
	}
	return pr, nil
}

// containerBackend is webApp for a port of a container app's service.
func containerBackend(ctx context.Context, q *db.Queries, accountID uuid.UUID, c *hostingv1.ContainerBackend) (backend, error) {
	id, err := uuid.Parse(c.GetAppId())
	if err != nil {
		return backend{}, connect.NewError(connect.CodeInvalidArgument, "the container app's ID is not valid")
	}
	app, err := q.GetContainerApp(ctx, id)
	if store.IsNotFound(err) || (err == nil && (app.AccountID != accountID || app.RemovedAt != nil)) {
		return backend{}, connect.NewError(connect.CodeNotFound, "the project has no container app with this ID")
	}
	if err != nil {
		return backend{}, err
	}
	ports, err := q.ListContainerAppPorts(ctx, id)
	if err != nil {
		return backend{}, err
	}
	i := slices.IndexFunc(ports, func(p db.ContainerAppPort) bool {
		return p.Service == c.GetService() && int64(p.ContainerPort) == int64(c.GetContainerPort())
	})
	if i < 0 {
		return backend{}, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(
			"the container app %s has no such port: its Compose file must give the service the port, under ports or expose", app.Name))
	}
	return backend{
		container: &app.ID, service: &ports[i].Service, port: pgtype.Int4{Int32: ports[i].ContainerPort, Valid: true},
		name: fmt.Sprintf("%s: %s, port %d", app.Name, ports[i].Service, ports[i].ContainerPort),
	}, nil
}

// serverPort is the port on the server's loopback of the app that has one; 0
// for none.
func serverPort(ports ...pgtype.Int4) uint32 {
	for _, p := range ports {
		if p.Valid {
			return uint32(p.Int32) //nolint:gosec // 20000 to 29999, checked by the database
		}
	}
	return 0
}

// lockSite locks a site's project and the site. In this order, as whatever
// changes a project does: a site and an app of it cannot change at once.
func lockSite(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Site, error) {
	first, err := q.GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && first.RemovedAt != nil) {
		return db.Site{}, errNoSite
	}
	if err != nil {
		return db.Site{}, err
	}
	if _, err := lockProject(ctx, q, first.AccountID); err != nil {
		return db.Site{}, err
	}
	st, err := q.LockSite(ctx, id)
	if store.IsNotFound(err) {
		return st, errNoSite
	}
	return st, err
}

// containerMessage shows the container app that serves a site or a path; nil
// if none does.
func containerMessage(id *uuid.UUID, name, service *string, port pgtype.Int4) *hostingv1.ContainerBackend {
	if id == nil || name == nil || service == nil {
		return nil
	}
	return &hostingv1.ContainerBackend{
		AppId: id.String(), AppName: *name, Service: *service, ContainerPort: uint32(port.Int32), //nolint:gosec // 1 to 65535, checked by the database
	}
}

// appServes refuses a container app's removal while sites send it requests:
// they would have nowhere to go.
func appServes(ctx context.Context, q *db.Queries, app db.GetContainerAppRow) error {
	using, err := q.SitesUsingContainerApp(ctx, app.ID)
	if err != nil || len(using) == 0 {
		return err
	}
	var names []string
	for _, u := range using {
		if !slices.Contains(names, u.Site) {
			names = append(names, u.Site)
		}
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
		"%s serves %s: change or remove %s first", app.Name, strings.Join(names, ", "), plural(len(names), "that site", "those sites")))
}

// keepsPorts refuses a change of an app that takes away a port that sites
// send requests to.
func keepsPorts(ctx context.Context, q *db.Queries, appID uuid.UUID, services []*agentv1.ContainerServiceSpec) error {
	using, err := q.SitesUsingContainerApp(ctx, appID)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	key := func(service string, port int64) string { return service + ":" + strconv.FormatInt(port, 10) }
	for _, s := range services {
		for _, p := range s.GetPorts() {
			has[key(s.GetName(), int64(p.GetContainerPort()))] = true
		}
	}
	for _, u := range using {
		if !has[key(u.Service, int64(u.ContainerPort))] {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
				"the site %s sends requests to port %d of the service %s, which the file would no longer have: change the site first, or keep the port",
				u.Site, u.ContainerPort, u.Service))
		}
	}
	return nil
}
