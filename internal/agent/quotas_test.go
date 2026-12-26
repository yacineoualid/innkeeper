// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/quota"
)

func TestQuotas(t *testing.T) {
	root := t.TempDir()
	mounts := func(super string) {
		t.Helper()
		for name, body := range map[string]string{
			"proc/self/mountinfo":            "22 1 252:4 / / rw - xfs /dev/vda4 rw," + super + "\n",
			"proc/sys/kernel/random/boot_id": "1",
			"usr/sbin/update-grub":           "",
			"proc/cmdline":                   "ro",
		} {
			p := filepath.Join(root, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(body), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
	}
	mounts("noquota")
	var fails error
	q := &quotas{host: &quota.Host{Root: root, Run: runner(func() error { return fails })}}
	object := func(on bool) *agentv1.DesiredObject {
		return &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Quotas{Quotas: &agentv1.QuotasSpec{On: on}}}
	}
	if r := q.Apply(bg, object(true)); r.State != agentv1.ObjectState_OBJECT_STATE_READY || r.Quotas.GetOn() || !r.Quotas.GetRestart() || r.Quotas.GetFileSystem() != "xfs" || r.Quotas.GetMount() != "/" {
		t.Errorf("%+v", r)
	}
	mounts("prjquota")
	if r := q.Apply(bg, object(true)); !r.Quotas.GetOn() || r.Quotas.GetRestart() {
		t.Errorf("%+v", r)
	}
	fails = errors.New("no space")
	if r := q.Delete(bg, object(true)); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Message != "no space" || !r.Quotas.GetOn() {
		t.Errorf("%+v", r)
	}
	fails = nil
	if r := q.Delete(bg, object(true)); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("%+v", r)
	}
	if r := q.Apply(bg, &agentv1.DesiredObject{}); r.Reason != "BadSpec" {
		t.Errorf("%+v", r)
	}
}

type runner func() error

func (r runner) Run(context.Context, []string, string, ...string) error { return r() }

func TestRestartNode(t *testing.T) {
	var ran []string
	var fails error
	q := &quotas{run: func(_ context.Context, name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return fails
	}}
	if _, ok := q.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadListeners{}}); ok || len(ran) != 0 {
		t.Error("it answered another request")
	}
	req := &agentv1.AgentRequest{Body: &agentv1.AgentRequest_RestartNode{RestartNode: &agentv1.RestartNodeRequest{}}}
	// The timer is systemd's: the answer is out before the server goes.
	if resp, ok := q.answer(bg, req); !ok || resp.GetRestartNode() == nil || len(ran) != 1 || !strings.HasPrefix(ran[0], "systemd-run --quiet --collect --on-active=2s ") || !strings.HasSuffix(ran[0], " /usr/bin/systemctl reboot") {
		t.Errorf("%v, %q", resp, ran)
	}
	fails = errors.New("no bus")
	if resp, _ := q.answer(bg, req); resp.GetError().GetMessage() != "the server could not restart: no bus" {
		t.Errorf("%v", resp)
	}
}
