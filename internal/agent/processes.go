// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// processes will run projects' web apps, workers and scheduled jobs
// (ADR-0025). Until then it says so, and lets removed ones go, so that
// their names and ports come free.
type processes struct{}

func (processes) Apply(context.Context, *agentv1.DesiredObject) Result {
	return degraded("ProcessesNotRunYet", "this version of the agent does not run processes yet; the next one does")
}

func (processes) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }
