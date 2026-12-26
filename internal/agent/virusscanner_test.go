// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/filecheck"
	"github.com/yacineoualid/innkeeper/internal/scan"
)

// clamRunner plays the packages and freshclam.
type clamRunner struct {
	root string
	runs []string
	fail string
}

func (r *clamRunner) Run(_ context.Context, _ []string, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	r.runs = append(r.runs, line)
	if r.fail != "" && strings.Contains(line, r.fail) {
		return errors.New("no way there")
	}
	var files []string
	switch {
	case strings.Contains(line, "install") && strings.HasSuffix(line, "clamav-freshclam"):
		files = []string{"usr/bin/clamscan", "usr/bin/freshclam"}
	case strings.HasSuffix(line, filecheck.SignaturesService):
		files = []string{"var/lib/innkeeper/clamav/main.cvd", "var/lib/innkeeper/clamav/freshclam.dat"}
	}
	for _, f := range files {
		p := filepath.Join(r.root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // the test's own
			return err
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func TestVirusScanner(t *testing.T) {
	c, home, clock, _ := aCheck(t)
	run := &clamRunner{root: c.host.Root}
	memory := uint64(2 << 30)
	v := &virusScanner{
		clamav: &filecheck.ClamAV{Root: c.host.Root, Run: run, Owner: c.host.Owner, Chown: c.host.Chown, Now: c.now},
		checks: c, isRoot: func() bool { return true }, memory: func() uint64 { return memory },
	}
	for _, d := range []string{"usr/bin", "etc/systemd/system", "etc/innkeeper", "var/lib/innkeeper"} {
		if err := os.MkdirAll(filepath.Join(c.host.Root, d), 0o755); err != nil { //nolint:gosec // the test's own
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(c.host.Root, "usr/bin/apt-get"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	on := &agentv1.DesiredObject{Kind: VirusScannerKind, Id: "n", Spec: &agentv1.DesiredObject_VirusScanner{VirusScanner: &agentv1.VirusScannerSpec{On: true}}}
	if r := v.Apply(t.Context(), on); r.Reason != "NotEnoughMemory" || len(run.runs) != 0 {
		t.Errorf("on a small server: %+v, %q", r, run.runs)
	}
	memory = 8 << 30
	run.fail = filecheck.SignaturesService
	if r := v.Apply(t.Context(), on); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || c.clamav != nil {
		t.Errorf("without signatures: %+v", r)
	}
	run.fail = ""
	if r := v.Apply(t.Context(), on); r.State != agentv1.ObjectState_OBJECT_STATE_READY || r.VirusScanner.GetSignaturesAt() == nil || c.clamav == nil {
		t.Fatalf("%+v", r)
	}
	if to, err := os.Readlink(filepath.Join(c.host.Root, "etc/systemd/system/clamav-freshclam.service")); err != nil || to != "/dev/null" {
		t.Errorf("the package's own service: %q, %v", to, err)
	}
	*clock = v.clamav.Signatures().Add(1) // the files have the real time
	n := len(run.runs)
	if v.Apply(t.Context(), on); len(run.runs) != n {
		t.Errorf("again, it runs %q", run.runs[n:])
	}

	// A look has ClamAV look at what is new, and at all once a month.
	inHome(t, home, "sites/a/public/setup.exe", "MZ")
	var steps []string
	works, broken := c.host.Start, false
	c.host.Start = func(ctx context.Context, acct string) error {
		b, err := os.ReadFile(filepath.Join(c.host.Root, filecheck.Dir, acct, scan.TaskFile)) //nolint:gosec // the test's own
		if err != nil {
			return err
		}
		steps = append(steps, string(b))
		if err := os.WriteFile(filepath.Join(c.host.Root, filecheck.Dir, acct, "out", scan.ListFile), []byte("/files/x\n"), 0o600); err != nil {
			return err
		}
		return works(ctx, acct)
	}
	c.host.StartClamAV = func(context.Context, string) error {
		steps = append(steps, "clamscan")
		if broken {
			return errors.New("out of memory")
		}
		return nil
	}
	look := func(want ...string) {
		t.Helper()
		steps = nil
		if c.look(t.Context(), "shop", "id"); !slices.Equal(steps, want) {
			t.Errorf("steps %q, want %q", steps, want)
		}
	}
	look("find", "look-all", "clamscan", "viruses")
	look("find", "look-new", "clamscan", "viruses")
	broken = true
	look("find", "look-new", "clamscan")
	if r := c.report("shop"); r.GetProblem() != "" || r.GetLookedAt() == nil {
		t.Errorf("without ClamAV, the rest stands: %v", r)
	}
	broken = false
	look("find", "look-all", "clamscan", "viruses") // it missed some
	n = len(run.runs)
	*clock = clock.Add(31 * 24 * 60 * 60 * 1e9)
	look("find", "look-all", "clamscan", "viruses")
	if len(run.runs) != n+1 {
		t.Errorf("new signatures: %q", run.runs[n:])
	}

	if r := v.Delete(t.Context(), on); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("off: %+v", r)
	}
	look("find", "look")
	if _, err := os.Stat(filepath.Join(c.host.Root, "var/lib/innkeeper/clamav")); !os.IsNotExist(err) {
		t.Errorf("the signatures are there still: %v", err)
	}
}
