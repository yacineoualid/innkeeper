// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
)

// allocate writes an address as Podman does.
func allocate(t *testing.T, db, network, subnet, address, container string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := bbolt.Open(db, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Update(func(tx *bbolt.Tx) error {
		n, err := tx.CreateBucketIfNotExists([]byte(network))
		if err != nil {
			return err
		}
		s, err := n.CreateBucketIfNotExists([]byte(subnet))
		if err != nil {
			return err
		}
		ids, err := n.CreateBucketIfNotExists([]byte("ids"))
		if err != nil {
			return err
		}
		ip := net.ParseIP(address).To4()
		ips, err := json.Marshal([]net.IP{ip})
		return errors.Join(err, s.Put(ip, []byte(container)), ids.Put([]byte(container), ips))
	}); err != nil {
		t.Fatal(err)
	}
}

// containers returns whose addresses are in the list, both ways.
func containers(t *testing.T, db, network, subnet string) (byAddress, byID []string) {
	t.Helper()
	d, err := bbolt.Open(db, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.View(func(tx *bbolt.Tx) error {
		n := tx.Bucket([]byte(network))
		return errors.Join(
			n.Bucket([]byte(subnet)).ForEach(func(_, id []byte) error { byAddress = append(byAddress, string(id)); return nil }),
			n.Bucket([]byte("ids")).ForEach(func(id, _ []byte) error { byID = append(byID, string(id)); return nil }))
	}); err != nil {
		t.Fatal(err)
	}
	return byAddress, byID
}

func TestFreeAddress(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "containers/networks/ipam.db")
	args := []string{"shop.web", "shop.net", "10.223.7.0/24", "10.223.7.12"}
	var removed []string
	remove := func(_ context.Context, name string) error { removed = append(removed, name); return nil }
	run := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := free(context.Background(), dir, args, time.Now(), remove, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// No list yet, and none is made: that is for Podman.
	if out := run(); out != "" || removed != nil {
		t.Errorf("without a list: %q, removed %v", out, removed)
	}
	if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a list was made: %v", err)
	}
	// Others' addresses, on this network and another, stay.
	allocate(t, db, "shop.net", "10.223.7.0/24", "10.223.7.11", "db")
	allocate(t, db, "blog.net", "10.223.8.0/24", "10.223.8.12", "blog")
	if out := run(); out != "" || removed != nil {
		t.Errorf("a free address: %q, removed %v", out, removed)
	}
	allocate(t, db, "shop.net", "10.223.7.0/24", "10.223.7.12", "gone")
	if out := run(); !strings.Contains(out, "cut short") || len(removed) != 1 || removed[0] != "shop.web" {
		t.Errorf("a taken address: %q, removed %v", out, removed)
	}
	if a, i := containers(t, db, "shop.net", "10.223.7.0/24"); len(a) != 1 || a[0] != "db" || len(i) != 1 || i[0] != "db" {
		t.Errorf("on the network: %v %v", a, i)
	}
	if a, _ := containers(t, db, "blog.net", "10.223.8.0/24"); len(a) != 1 {
		t.Errorf("on the other network: %v", a)
	}
	// A container that Podman cannot remove keeps its address.
	allocate(t, db, "shop.net", "10.223.7.0/24", "10.223.7.12", "stuck")
	failing := func(context.Context, string) error { return errors.New("no") }
	if err := free(context.Background(), dir, args, time.Now(), failing, &bytes.Buffer{}); err == nil {
		t.Error("the address was freed though its container is there")
	}
	if a, _ := containers(t, db, "shop.net", "10.223.7.0/24"); len(a) != 2 {
		t.Errorf("then on the network: %v", a)
	}
	for _, bad := range []string{"", "x", "::1"} {
		if err := free(context.Background(), dir, []string{"a", "b", "c", bad}, time.Now(), remove, &bytes.Buffer{}); err == nil {
			t.Errorf("address %q accepted", bad)
		}
	}
}

// TestFreeNamespace removes the network namespace that has the service's
// address, and no other.
func TestFreeNamespace(t *testing.T) {
	canMount(t)
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("no ip command")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "netns"), 0o700); err != nil {
		t.Fatal(err)
	}
	made := func(name, address string) string {
		file := filepath.Join(dir, "netns", name)
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan error)
		go func() {
			runtime.LockOSThread() // and never unlocked: it stays in the namespace
			if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
				done <- err
				return
			}
			if address != "" {
				out, err := exec.Command("ip", "addr", "add", address, "dev", "lo").CombinedOutput() //nolint:gosec // a test's
				if err != nil {
					done <- errors.New(string(out))
					return
				}
			}
			done <- unix.Mount("/proc/thread-self/ns/net", file, "", unix.MS_BIND, "")
		}()
		if err := <-done; err != nil {
			t.Skipf("no network namespace here: %v", err)
		}
		t.Cleanup(func() { _ = unix.Unmount(file, unix.MNT_DETACH) })
		return file
	}
	other := made("netns-db", "10.223.7.11/24")
	old := made("netns-old", "10.223.7.12/24")
	// Without an address: made for a container that starts, or left.
	empty, file := made("netns-empty", ""), filepath.Join(dir, "netns", "netns-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	there := func(name string) bool { _, err := os.Lstat(name); return err == nil }
	var out bytes.Buffer
	remove := func(context.Context, string) error { return nil }
	args := []string{"shop.web", "shop.net", "10.223.7.0/24", "10.223.7.12"}
	if err := free(context.Background(), dir, args, time.Now(), remove, &out); err != nil || out.Len() == 0 {
		t.Fatalf("%q, %v", out.String(), err)
	}
	if there(old) || !there(empty) || !there(file) {
		t.Errorf("the old one is there: %v; the new ones: %v, %v", there(old), there(empty), there(file))
	}
	// Nothing has the address now, and the others are old.
	out.Reset()
	if err := free(context.Background(), dir, args, time.Now().Add(emptyFor+time.Minute), remove, &out); err != nil || out.Len() != 0 {
		t.Fatalf("%q, %v", out.String(), err)
	}
	if there(empty) || there(file) {
		t.Error("an old namespace without an address is there")
	}
	if got := addressesIn(other); len(got) != 1 || got[0].String() != "10.223.7.11" {
		t.Errorf("the other service's namespace has %v", got)
	}
	// This thread is where it was.
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if strings.HasPrefix(a.String(), "10.223.7.") {
			t.Errorf("the test ended in another namespace: %v", a)
		}
	}
}
