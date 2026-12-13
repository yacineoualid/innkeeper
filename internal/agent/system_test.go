// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

func TestShadowUsersLookup(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	passwd := "root:x:0:0:root:/root:/bin/bash\n" +
		"# a comment\n" +
		"+@nis\n" +
		"bad:x:notanumber:0::/:/bin/sh\n" +
		"shop:x:100000:100000:Innkeeper account:/home/shop:/usr/sbin/nologin\n"
	group := "root:x:0:\nshop:x:100000:\nwww-data:x:33:shop\n"
	for name, data := range map[string]string{"passwd": passwd, "group": group} {
		if err := os.WriteFile(filepath.Join(root, "etc", name), []byte(data), 0o644); err != nil { //nolint:gosec // test data
			t.Fatal(err)
		}
	}
	s := shadowUsers{root: root}
	u, err := s.UserByName("shop")
	want := User{Name: "shop", UID: 100000, GID: 100000, Home: "/home/shop", Shell: "/usr/sbin/nologin"}
	if err != nil || u == nil || *u != want {
		t.Errorf("UserByName = %+v, %v", u, err)
	}
	if u, err := s.UserByID(0); err != nil || u == nil || u.Name != "root" {
		t.Errorf("UserByID(0) = %+v, %v", u, err)
	}
	if u, err := s.UserByName("bad"); err != nil || u != nil {
		t.Errorf("a malformed line was read: %+v, %v", u, err)
	}
	if u, err := s.UserByName("nobody"); err != nil || u != nil {
		t.Errorf("UserByName(nobody) = %+v, %v", u, err)
	}
	if g, err := s.GroupByName("www-data"); err != nil || g == nil || g.GID != 33 {
		t.Errorf("GroupByName = %+v, %v", g, err)
	}
	if g, err := s.GroupByID(100000); err != nil || g == nil || g.Name != "shop" {
		t.Errorf("GroupByID = %+v, %v", g, err)
	}
	if g, err := (shadowUsers{root: t.TempDir()}).GroupByID(0); err != nil || g != nil {
		t.Errorf("without /etc/group: %+v, %v", g, err)
	}
	if (systemdManager{root: root}).Running() {
		t.Error("systemd is running in an empty directory")
	}
}

// TestRealAccount creates and deletes a real Linux user with the shadow
// tools. It changes the machine, so it runs only when asked, as root.
func TestRealAccount(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_SYSTEM") == "" {
		t.Skip("set INNKEEPER_TEST_SYSTEM=1 to create a real Linux user (as root, on a throwaway machine)")
	}
	if os.Geteuid() != 0 {
		t.Skip("creating a Linux user needs root")
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	name := "iktest" + hex.EncodeToString(b)
	n, _ := rand.Int(rand.Reader, big.NewInt(999))
	uid := uint32(199000 + n.Int64()) //nolint:gosec // in range
	a := newAccounts()
	if u, _ := a.users.UserByID(uid); u != nil {
		t.Skipf("UID %d is in use here", uid)
	}
	t.Cleanup(func() {
		_ = exec.Command("userdel", "--remove", name).Run() //nolint:gosec // a name made above
		_ = exec.Command("groupdel", name).Run()            //nolint:gosec // a name made above
	})

	obj := accountObj("real", name, uid, 1, false)
	wantState := agentv1.ObjectState_OBJECT_STATE_READY
	if !a.systemd.Running() {
		wantState = agentv1.ObjectState_OBJECT_STATE_DEGRADED
	}
	for range 2 {
		if r := a.Apply(bg, obj); r.State != wantState {
			t.Fatalf("Apply = %+v, want %v", r, wantState)
		}
	}
	u, err := a.users.UserByName(name)
	want := User{Name: name, UID: uid, GID: uid, Home: account.Home(name), Shell: account.Shell}
	if err != nil || u == nil || *u != want {
		t.Errorf("user %+v, %v; want %+v", u, err, want)
	}
	if g, err := a.users.GroupByName(name); err != nil || g == nil || g.GID != uid {
		t.Errorf("group %+v, %v", g, err)
	}
	info, err := os.Stat(account.Home(name))
	if err != nil {
		t.Fatal(err)
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != account.HomeMode || st == nil || st.Uid != uid || st.Gid != uid {
		t.Errorf("home %v, mode %v, owner %+v", info.Name(), info.Mode().Perm(), st)
	}

	if _, err := os.Stat(a.dropIn(uid)); err != nil {
		t.Errorf("the drop-in is missing: %v", err)
	}

	obj.Deleted = true
	obj.Generation = 2
	for range 2 {
		if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
			t.Fatalf("Delete = %+v", r)
		}
	}
	if u, _ := a.users.UserByName(name); u != nil {
		t.Error("the user is still there")
	}
	if g, _ := a.users.GroupByName(name); g != nil {
		t.Error("the group is still there")
	}
	for _, p := range []string{account.Home(name), filepath.Dir(a.dropIn(uid))} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
}
