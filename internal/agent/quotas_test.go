// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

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
	h := &quota.Host{Root: root, Run: runner(func() error { return fails })}
	q := &quotas{host: h, projects: &quota.Projects{Host: h}}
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

// kernel is a file system with quotas, on which everything counts.
type kernel struct {
	mu     sync.Mutex
	limits map[uint32]uint64
	marked map[string]bool
	fails  error
}

func (k *kernel) Use(string, uint32) (quota.Use, error) { return quota.Use{Bytes: 1 << 20}, nil }

func (k *kernel) Limit(_ string, id uint32, bytes, _ uint64) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.limits[id] = bytes
	return nil
}

func (k *kernel) Marked(dir string, _ uint32) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.marked[filepath.Base(dir)], nil
}

func (k *kernel) Mark(_ context.Context, dir string, _ uint32) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if filepath.Base(dir) == "bad" && k.fails != nil {
		return k.fails
	}
	k.marked[filepath.Base(dir)] = true
	return nil
}

func (k *kernel) Space(string) (unix.Statfs_t, error) {
	return unix.Statfs_t{Bsize: 4096, Blocks: 25 << 20, Bavail: 20 << 20}, nil
}

func (k *kernel) limit(id uint32) uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.limits[id]
}

// Projects are held to their limits as soon as they are there, and to others
// when these change. While its data is put back, a project's own does not hold.
func TestProjectsHeld(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"proc/self/mountinfo": "22 1 252:4 / / rw - xfs /dev/vda4 rw,prjquota\n", "home/shop/x": "", "home/bad/x": "",
		"proc/sys/kernel/random/boot_id": "1", "usr/sbin/update-grub": "", "proc/cmdline": "ro",
	} {
		p := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(body), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	h := &quota.Host{Root: root, Run: runner(func() error { return nil })}
	k := &kernel{limits: map[uint32]uint64{}, marked: map[string]bool{}, fails: errors.New("input/output error")}
	var mu sync.Mutex
	shop := &agentv1.AccountSpec{Name: "shop", Uid: 100001, Held: true, Limits: &agentv1.AccountLimits{DiskMaxBytes: 1 << 30}}
	objects := func(kind string) []*agentv1.DesiredObject {
		mu.Lock()
		defer mu.Unlock()
		if kind == QuotasKind {
			return []*agentv1.DesiredObject{{Kind: QuotasKind, Id: "node"}}
		}
		return []*agentv1.DesiredObject{
			{Id: "a", Spec: &agentv1.DesiredObject_Account{Account: proto.CloneOf(shop)}},
			{Id: "b", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "bad", Uid: 100002}}},
			{Id: "c", Deleted: true, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "gone", Uid: 100003}}},
			{Id: "d", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "../x", Uid: 100004}}},
		}
	}
	again := make(chan string, 10)
	q := &quotas{
		host: h, projects: &quota.Projects{Host: h, Kernel: k, Now: time.Now}, log: slog.New(slog.DiscardHandler), look: make(chan struct{}, 1),
		objects: objects, requeue: func(kind, id string) { again <- kind + "/" + id },
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.background(ctx)
	}()
	defer func() {
		stop()
		<-done
	}()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	// 80 of 100 GiB are free, and 5 are the reserve.
	wait("shop has no limit from the disk", func() bool { return k.limit(100001) == 75<<30+1<<20 })
	mu.Lock()
	shop.Held = false
	mu.Unlock()
	q.changed()
	wait("shop has no limit of its own", func() bool { return k.limit(100001) == 1<<30 })
	if u := q.projects.Uses(); len(u) != 1 || u[100001].Bytes != 1<<20 {
		t.Errorf("uses %v", u)
	}
	select {
	case o := <-again:
		if o != "quotas/node" {
			t.Errorf("it looked at %s again", o)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody hears of the project that is not counted")
	}
	r := q.Apply(bg, &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Quotas{Quotas: &agentv1.QuotasSpec{On: true}}})
	if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "NotAllCounted" || r.Message != "Not all files of bad are counted: input/output error." || !r.Quotas.GetOn() {
		t.Errorf("%+v", r)
	}
}
