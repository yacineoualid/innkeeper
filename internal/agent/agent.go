// SPDX-License-Identifier: AGPL-3.0-only

// Package agent is innkeeperd, the node agent that runs on every server.
//
// The agent dials out to the control plane, receives desired state and
// reports status (ADR-0003, ADR-0004). This skeleton only collects node facts;
// enrollment and the control stream arrive in milestone P1.
package agent

import (
	"context"
	"log/slog"
	"os"
)

// Config configures the agent.
type Config struct {
	// StateDir holds the node key, certificates and cached desired state.
	StateDir string
}

// DefaultStateDir is where the agent keeps its state.
const DefaultStateDir = "/var/lib/innkeeper/agent"

// Agent is the node agent.
type Agent struct {
	cfg Config
	log *slog.Logger
}

// New returns an agent.
func New(cfg Config, log *slog.Logger) *Agent {
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir
	}
	return &Agent{cfg: cfg, log: log}
}

// Run runs the agent until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	facts := CollectFacts(os.DirFS("/"))
	a.log.Info("agent starting",
		"hostname", facts.Hostname,
		"os", facts.OS.PrettyName,
		"kernel", facts.Kernel,
		"cgroup_v2", facts.CgroupV2,
		"supported", facts.Supported,
	)
	for _, p := range facts.Problems {
		a.log.Warn("node check failed", "problem", p)
	}
	a.log.Info("node is not enrolled: enrollment arrives in milestone P1", "state_dir", a.cfg.StateDir)

	<-ctx.Done()
	a.log.Info("agent stopped")
	return nil
}
