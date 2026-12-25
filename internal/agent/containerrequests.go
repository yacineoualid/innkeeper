// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// answer reads a service's output, restarts an app's services, updates its
// images and says how much its volumes take, for the control plane (ADR-0022, ADR-0026). All are
// for an app of the node's desired state only.
func (c *containerApps) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetReadContainerLog() != nil:
		return c.readLog(ctx, req.GetReadContainerLog()), true
	case req.GetRestartContainerApp() != nil:
		return c.restart(ctx, req.GetRestartContainerApp()), true
	case req.GetUpdateContainerImages() != nil:
		return c.updateImages(ctx, req.GetUpdateContainerImages()), true
	case req.GetReadVolumeSizes() != nil:
		return c.readSizes(ctx, req.GetReadVolumeSizes()), true
	}
	return nil, false
}

// live returns the node's container apps, by their objects' IDs.
func (c *containerApps) live() map[string]*agentv1.ContainerAppSpec {
	return liveContainerApps(c.objects)
}

// find returns an app of the node's desired state, by its account and name,
// with its object's ID; or a refusal. A service, if one is named, must be
// one of the app's.
func (c *containerApps) find(acct, name, service string) (*agentv1.ContainerAppSpec, string, *agentv1.AgentResponse) {
	if account.CheckName(acct) != nil || process.CheckName(name) != nil {
		return nil, "", refusal(agentv1.AgentError_CODE_INVALID, "the account's or the app's name is not valid")
	}
	for id, spec := range c.live() {
		if spec.GetAccount() != acct || spec.GetName() != name {
			continue
		}
		if service != "" && !slices.ContainsFunc(spec.GetServices(), func(s *agentv1.ContainerServiceSpec) bool { return s.GetName() == service }) {
			return nil, "", refusal(agentv1.AgentError_CODE_NOT_FOUND, fmt.Sprintf("the container app %s of %s has no service of that name", name, acct))
		}
		return spec, id, nil
	}
	return nil, "", refusal(agentv1.AgentError_CODE_NOT_FOUND, fmt.Sprintf("this server has no container app %s of %s", name, acct))
}

func (c *containerApps) readLog(ctx context.Context, r *agentv1.ReadContainerLogRequest) *agentv1.AgentResponse {
	n := int(r.GetLines())
	if n < 1 || n > maxLogLines {
		return refusal(agentv1.AgentError_CODE_INVALID, "ask for 1 to 1000 lines")
	}
	if r.GetService() == "" {
		return refusal(agentv1.AgentError_CODE_INVALID, "say which service's output to read")
	}
	spec, _, bad := c.find(r.GetAccount(), r.GetApp(), r.GetService())
	if bad != nil {
		return bad
	}
	// One more than asked tells whether older lines exist.
	entries, err := c.units.ContainerLog(ctx, serviceUnit(spec, r.GetService()), podman.ContainerName(spec.GetName(), r.GetService()), n+1)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot read the service's output: "+err.Error())
	}
	if r.GetSince() != nil {
		since := r.GetSince().AsTime()
		entries = slices.DeleteFunc(entries, func(e logEntry) bool { return e.time.Before(since) })
	}
	out := &agentv1.ReadContainerLogResponse{}
	out.Lines, out.Truncated = logLines(entries, n)
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadContainerLog{ReadContainerLog: out}}
}

// restart restarts a service, or all of an app's, as Compose's own restart
// does: also those that have done their work. It does not wait for them, as
// one may wait for another for long.
func (c *containerApps) restart(ctx context.Context, r *agentv1.RestartContainerAppRequest) *agentv1.AgentResponse {
	spec, id, bad := c.find(r.GetAccount(), r.GetApp(), r.GetService())
	if bad == nil {
		defer c.mayStart(id)()
		bad = c.manageable(spec)
	}
	if bad != nil {
		return bad
	}
	// Those that are in place: a new one may still wait for its image.
	app, err := c.host.LoadApp(spec.GetAccount(), spec.GetName())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	var units []string
	for _, s := range spec.GetServices() {
		if _, ok := app.Hosts[s.GetName()]; ok && (r.GetService() == "" || r.GetService() == s.GetName()) {
			units = append(units, serviceUnit(spec, s.GetName()))
		}
	}
	if len(units) == 0 {
		return refusal(agentv1.AgentError_CODE_INVALID, "nothing runs yet: the server is still putting "+spec.GetName()+" in place")
	}
	_ = c.units.Systemctl(ctx, append([]string{"reset-failed"}, units...)...) // one that failed may start again
	if err := c.units.Systemctl(ctx, append([]string{"restart", "--no-block"}, units...)...); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the restart failed: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
	c.markStarted(units)
	if c.requeue != nil {
		c.requeue(container.Kind, id)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_RestartContainerApp{RestartContainerApp: &agentv1.RestartContainerAppResponse{}}}
}

// manageable refuses what only an app that is not stopped can have done, on
// a server where the agent can do it.
func (c *containerApps) manageable(spec *agentv1.ContainerAppSpec) *agentv1.AgentResponse {
	switch {
	case spec.GetStopped():
		return refusal(agentv1.AgentError_CODE_INVALID, spec.GetName()+" is stopped: start it first")
	case c.isHeld(spec):
		return refusal(agentv1.AgentError_CODE_INVALID, "the data of "+spec.GetName()+" is being put back from a backup: it starts again once that is done")
	case !c.isRoot() || !c.units.Running():
		return refusal(agentv1.AgentError_CODE_FAILED, "containers run as systemd services, and the agent cannot manage them here")
	}
	return nil
}

func (c *containerApps) readSizes(ctx context.Context, r *agentv1.ReadVolumeSizesRequest) *agentv1.AgentResponse {
	spec, _, bad := c.find(r.GetAccount(), r.GetApp(), "")
	if bad != nil {
		return bad
	}
	sizes, err := c.host.VolumeSizes(ctx, spec.GetAccount(), spec.GetName(), spec.GetVolumes())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "cannot look through the volumes: "+err.Error())
	}
	out := &agentv1.ReadVolumeSizesResponse{}
	for _, name := range slices.Sorted(maps.Keys(sizes)) {
		out.Volumes = append(out.Volumes, &agentv1.VolumeSize{Name: name, SizeBytes: sizes[name]})
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadVolumeSizes{ReadVolumeSizes: out}}
}
