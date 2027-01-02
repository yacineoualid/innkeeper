// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"log/slog"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/agent/quota"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// QuotasKind is the kind of the disk quotas' object, whose ID is the node's.
const QuotasKind = "quotas"

// quotas has the node's kernel hold projects to their disk space (ADR-0031).
type quotas struct {
	host     *quota.Host
	run      func(ctx context.Context, name string, args ...string) error
	projects *quota.Projects
	log      *slog.Logger

	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)
	// look has the projects held to their limits now: something changed.
	look chan struct{}
}

func newQuotas() *quotas {
	h := quota.NewHost(webstack.ExecRunner{})
	return &quotas{host: h, run: run, projects: quota.NewProjects(h), log: slog.Default(), look: make(chan struct{}, 1)}
}

func (q *quotas) useDesired(objects func(kind string) []*agentv1.DesiredObject) { q.objects = objects }

func (q *quotas) useRequeue(requeue func(kind, id string)) { q.requeue = requeue }

// changed says that a project came, went or has other limits.
func (q *quotas) changed() {
	select {
	case q.look <- struct{}{}:
	default:
	}
}

// background holds the projects to their limits while the agent runs.
func (q *quotas) background(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	// The files of one project after the other are marked beside this, as it
	// takes a while where there are many.
	todo, idle := make(chan []quota.Project), make(chan struct{}, 1)
	defer close(todo)
	wg.Go(func() {
		for list := range todo {
			for _, pr := range list {
				if err := q.projects.Mark(ctx, pr); err != nil && ctx.Err() == nil {
					q.log.WarnContext(ctx, "could not count all files of a project", "account", pr.Name, "error", err)
				}
				q.changed()
			}
			idle <- struct{}{}
		}
	})
	tick := time.NewTicker(quota.Every)
	defer tick.Stop()
	marking, said, problem := false, "", ""
	for {
		waiting, err := q.projects.Hold(q.list())
		// The same trouble comes again every few seconds.
		text := ""
		if err != nil {
			text = err.Error()
		}
		if text != said {
			if said = text; text != "" {
				q.log.WarnContext(ctx, "could not hold all projects to their disk space", "error", text)
			}
		}
		if now := q.projects.Problem(); now != problem {
			problem = now
			q.again()
		}
		if !marking && len(waiting) > 0 {
			marking = true
			todo <- waiting
		}
		select {
		case <-ctx.Done():
			return
		case <-idle:
			marking = false
		case <-q.look:
		case <-tick.C:
		}
	}
}

// again has the node say anew how it is with its quotas.
func (q *quotas) again() {
	for _, o := range q.objects(QuotasKind) {
		q.requeue(QuotasKind, o.GetId())
	}
}

// list returns the node's projects with their limits.
func (q *quotas) list() []quota.Project {
	var out []quota.Project
	for _, o := range q.objects(account.Kind) {
		a, bad := accountOf(o)
		if o.GetDeleted() || bad != nil {
			continue
		}
		pr := quota.Project{
			Name: a.GetName(), ID: a.GetUid(), Limit: a.GetLimits().GetDiskMaxBytes(),
			Folders: []string{account.Home(a.GetName()), podman.StoreDir + "/" + a.GetName(), webstack.TempDir + "/" + a.GetName(), mailserver.Folder(a.GetName())},
		}
		if a.GetHeld() {
			// Its data is being put back, however much it is. Its limit holds
			// once that is done.
			pr.Limit = 0
		}
		out = append(out, pr)
	}
	return out
}

// left is how many bytes more a project may use, by its user's ID; false if the
// kernel holds it to no limit.
func (q *quotas) left(uid uint32) (uint64, bool) {
	u, ok := q.projects.Uses()[uid]
	if !ok || u.BytesLimit == 0 {
		return 0, false
	}
	return u.BytesLimit - min(u.Bytes, u.BytesLimit), true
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
	} else if text := q.projects.Problem(); text != "" && st.On {
		r = degraded("NotAllCounted", text)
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
