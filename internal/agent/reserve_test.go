// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

func TestForProjects(t *testing.T) {
	const mib = 1 << 20
	for total, want := range map[uint64]uint64{
		1000 * mib:    500 * mib,    // never more than half is kept
		1950 * mib:    975 * mib,    // a server sold with 2 GB
		3900 * mib:    2876 * mib,   // at least 1 GiB
		16384 * mib:   12288 * mib,  // a quarter
		131072 * mib:  122880 * mib, // at most 8 GiB
		1048576 * mib: 1040384 * mib,
	} {
		if got := forProjects(total); got != want {
			t.Errorf("of %d MiB, projects may use %d MiB, want %d", total/mib, got/mib, want/mib)
		}
	}
}

func TestReserve(t *testing.T) {
	a, _, sd, _ := testAccounts(t)
	memory := func(kb string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(a.root, "proc"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(a.root, "proc/meminfo"), []byte("MemTotal: "+kb+" kB\nMemFree: 1 kB\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shop, blog := accountObj("a", "shop", 100000, 1, false), accountObj("b", "blog", 100001, 1, false)
	a.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{shop, blog} })
	apply := func(o *agentv1.DesiredObject, reloads int) {
		t.Helper()
		if r := a.Apply(bg, o); r.State != agentv1.ObjectState_OBJECT_STATE_READY || sd.reloads != reloads {
			t.Fatalf("Apply = %+v, %d reloads, want %d", r, sd.reloads, reloads)
		}
	}
	file := filepath.Join(a.root, "etc/systemd/system/user.slice.d/50-innkeeper.conf")
	has := func(want string) {
		t.Helper()
		if b, err := os.ReadFile(file); err != nil || !strings.HasSuffix(string(b), "[Slice]\nMemoryMax="+want+"\n") {
			t.Errorf("the limit on all projects: %q, %v; want %s", b, err, want)
		}
	}

	memory("16777216")
	apply(shop, 1)
	has("12884901888")
	apply(blog, 2)
	apply(blog, 2) // nothing changed
	// The server got more memory: any project's check notices.
	memory("33554432")
	apply(shop, 3)
	has("25769803776")

	// If systemd does not read it, the next try writes it again.
	memory("16777216")
	sd.fail = errors.New("it is busy")
	if r := a.Apply(bg, shop); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED {
		t.Errorf("with a systemd that fails: %+v", r)
	}
	apply(shop, sd.reloads+1)
	has("12884901888")

	// It goes with the last project.
	shop.Deleted = true
	if r := a.Delete(bg, shop); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	has("12884901888")
	blog.Deleted = true
	if r := a.Delete(bg, blog); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the limit is still there without projects: %v", err)
	}
}
