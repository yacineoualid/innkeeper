// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// containerApps will run projects' container apps with rootless Podman
// (ADR-0026). Until then it says so, and lets removed ones go, so that
// their names and ports come free.
type containerApps struct{}

func (containerApps) Apply(context.Context, *agentv1.DesiredObject) Result {
	return degraded("ContainersNotRunYet", "this version of the agent does not run containers yet; the next one does")
}

func (containerApps) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }
