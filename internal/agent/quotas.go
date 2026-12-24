// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/quota"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

// QuotasKind is the kind of the disk quotas' object, whose ID is the node's.
const QuotasKind = "quotas"

// quotas has the node's kernel hold projects to their disk space (ADR-0031).
type quotas struct {
	host *quota.Host
	run  func(ctx context.Context, name string, args ...string) error
}

func newQuotas() *quotas {
	return &quotas{host: quota.NewHost(webstack.ExecRunner{}), run: run}
}

// lane: preparing a node installs a package and builds its initramfs again,
// which takes a minute.
func (q *quotas) lane(*agentv1.DesiredObject) (string, bool) { return QuotasKind, true }

// Apply prepares the node for quotas that are on or off after its next start.
func (q *quotas) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetQuotas()
	if spec == nil {
		return failed("BadSpec", "the object has no quotas spec")
	}
	return q.ensure(ctx, spec.GetOn())
}

func (q *quotas) ensure(ctx context.Context, on bool) Result {
	st, err := q.host.Ensure(ctx, on)
	r := ready()
	if err != nil {
		r = failed("SystemError", err.Error())
	}
	r.Quotas = &agentv1.QuotasReport{
		On: st.On, Restart: st.Restart, FileSystem: st.FileSystem, Mount: st.Mount,
		Impossible: st.Impossible, KernelsWithout: st.KernelsWithout, LastStart: st.LastStart, Boot: st.Boot,
	}
	return r
}

// Delete turns the quotas off at the next start.
func (q *quotas) Delete(ctx context.Context, _ *agentv1.DesiredObject) Result {
	if r := q.ensure(ctx, false); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		return r
	}
	return deleted()
}

// answer restarts the node, a moment after it said so.
func (q *quotas) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if req.GetRestartNode() == nil {
		return nil, false
	}
	if err := q.run(ctx, "systemd-run", "--quiet", "--collect", "--on-active=2s", "--timer-property=AccuracySec=100ms",
		"--description=Innkeeper: restart the server", "/usr/bin/systemctl", "reboot"); err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "the server could not restart: "+err.Error()), true
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_RestartNode{RestartNode: &agentv1.RestartNodeResponse{}}}, true
}
