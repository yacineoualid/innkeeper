// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"io/fs"
	"os"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/filecheck"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

const (
	// VirusScannerKind is the kind of ClamAV's object, whose ID is the node's. It is there
	// where somebody turned it on.
	VirusScannerKind = "virus_scanner"
	// scannerMemory is what a node needs for it: 4 GB, of which its system takes a part.
	scannerMemory = 3500 << 20
)

// virusScanner has ClamAV look at the projects' files, besides the agent's own looks
// (ADR-0041, decision 6).
type virusScanner struct {
	clamav *filecheck.ClamAV
	checks *fileChecks
	isRoot func() bool
	memory func() uint64
}

func newVirusScanner(checks *fileChecks) *virusScanner {
	return &virusScanner{
		clamav: &filecheck.ClamAV{Root: checks.host.Root, Run: webstack.ExecRunner{}, Owner: checks.host.Owner, Chown: checks.host.Chown, Now: time.Now},
		checks: checks, isRoot: func() bool { return os.Geteuid() == 0 },
		memory: func() uint64 {
			b, err := fs.ReadFile(os.DirFS("/"), "proc/meminfo")
			if err != nil {
				return 0
			}
			return parseMemTotal(string(b))
		},
	}
}

// lane: its signatures take a minute or more to come.
func (v *virusScanner) lane(*agentv1.DesiredObject) (string, bool) { return VirusScannerKind, true }

func (v *virusScanner) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	if !obj.GetVirusScanner().GetOn() {
		return v.Delete(ctx, obj)
	}
	if !v.isRoot() {
		return failed("NotRoot", "the agent must run as root to install ClamAV")
	}
	if v.memory() < scannerMemory {
		v.checks.useClamAV(nil)
		return failed("NotEnoughMemory", "ClamAV needs a gigabyte of memory for its signatures, and is there for servers with 4 GB and more")
	}
	if err := v.clamav.Install(ctx); err != nil {
		r := failed("SystemError", oneLine(err))
		if v.clamav.Signatures().IsZero() {
			return r
		}
		// It goes on with those that it has.
		r.State = agentv1.ObjectState_OBJECT_STATE_DEGRADED
		r.VirusScanner = &agentv1.VirusScannerReport{SignaturesAt: timestamppb.New(v.clamav.Signatures())}
		v.checks.useClamAV(v.clamav)
		return r
	}
	v.checks.useClamAV(v.clamav)
	r := ready()
	r.VirusScanner = &agentv1.VirusScannerReport{SignaturesAt: timestamppb.New(v.clamav.Signatures())}
	return r
}

func (v *virusScanner) Delete(context.Context, *agentv1.DesiredObject) Result {
	v.checks.useClamAV(nil)
	if err := v.clamav.Remove(); err != nil {
		return failed("SystemError", err.Error())
	}
	return deleted()
}
