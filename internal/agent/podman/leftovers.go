// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
)

// A start that is cut short while Podman makes the container's network, by
// a restart, a stop or the memory limit, leaves two things that Podman never
// removes, as it has no record of the container:
//
//   - the container's address in Podman's list of addresses. As a service's
//     address is always the same, it could not start again;
//   - its network namespace, still on the app's network, which answers for
//     that address beside the service's next container.
//
// A service's unit therefore has them removed before each start, and with
// them the namespaces that never got an address.

// emptyFor is how old a network namespace without an address must be to be
// removed: a younger one may be of another service that starts now.
const emptyFor = 10 * time.Minute

// place is a service's place on its app's network.
type place struct {
	container, network, subnet string
	address                    net.IP
}

// freeCommand is the step of a service's unit that frees its place, as the
// account, in the namespaces that Podman's containers share.
func (s Service) freeCommand() string {
	return command([]string{
		"unshare", agentProgram, "container", "free",
		ContainerName(s.App, s.Spec.GetName()), NetworkName(s.App), subnet(s.Network), address(s.Network, s.Host),
	})
}

// free frees a place. What it does not find is fine, and costs little.
func free(ctx context.Context, runtimeDir string, args []string, now time.Time, remove func(ctx context.Context, container string) error, out io.Writer) error {
	p := place{container: args[0], network: args[1], subnet: args[2], address: net.ParseIP(args[3]).To4()}
	if p.address == nil || !filepath.IsAbs(runtimeDir) {
		return errors.New("not an address, or no XDG_RUNTIME_DIR")
	}
	dir, db := filepath.Join(runtimeDir, "netns"), filepath.Join(runtimeDir, "containers/networks/ipam.db")
	left, empty, err := p.namespaces(dir, now)
	if err != nil {
		return err
	}
	if err := removeNamespaces(empty); err != nil {
		return err
	}
	taken, err := p.taken(db)
	if err != nil {
		return err
	}
	if len(left) == 0 && !taken {
		return nil
	}
	// A container that Podman does know goes the usual way.
	if err := remove(ctx, p.container); err != nil {
		return err
	}
	if left, _, err = p.namespaces(dir, now); err != nil {
		return err
	}
	if err := removeNamespaces(left); err != nil {
		return err
	}
	if err := p.release(db); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Cleared what a start that was cut short had left.")
	return nil
}

func removeContainer(ctx context.Context, name string) error {
	out, err := exec.CommandContext(ctx, Program, "rm", "--force", "--ignore", name).CombinedOutput() //nolint:gosec // a fixed program, a checked name
	if err != nil {
		return fmt.Errorf("remove the old container: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// namespaces returns the containers' network namespaces in dir that have the
// place's address, and those that have had none for a while.
func (p place) namespaces(dir string, now time.Time) (own, empty []string, err error) {
	names, err := filepath.Glob(filepath.Join(dir, "netns-*"))
	if err != nil {
		return nil, nil, err
	}
	for _, name := range names {
		has := addressesIn(name)
		if slices.ContainsFunc(has, p.address.Equal) {
			own = append(own, name)
		} else if len(has) == 0 {
			// Its mount's time is the kernel's, from when it was made.
			if fi, err := os.Lstat(name); err == nil && now.Sub(fi.ModTime()) > emptyFor { //nolint:gosec // a name in Podman's own folder
				empty = append(empty, name)
			}
		}
	}
	return own, empty, nil
}

func removeNamespaces(names []string) error {
	for _, name := range names {
		// The kernel ends the namespace with its last mount. EINVAL is a
		// file that nothing is mounted on.
		if err := unix.Unmount(name, unix.MNT_DETACH); err != nil && !errors.Is(err, unix.EINVAL) {
			return fmt.Errorf("unmount %s: %w", name, err)
		}
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// addressesIn enters a network namespace to see its addresses, without
// loopback's. One that cannot be entered, such as one that is just made or
// removed, has none.
func addressesIn(namespace string) []net.IP {
	f, err := os.Open(namespace) //nolint:gosec // Podman's own folder, read as its user
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	found := make(chan []net.IP)
	go func() {
		// The thread is in another namespace from here on: it is not
		// unlocked, so it ends with the goroutine.
		runtime.LockOSThread()
		if err := unix.Setns(int(f.Fd()), unix.CLONE_NEWNET); err != nil { //nolint:gosec // a descriptor
			found <- nil
			return
		}
		var ips []net.IP
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				ips = append(ips, n.IP)
			}
		}
		found <- ips
	}()
	return <-found
}

// Podman's list of addresses is a bbolt database (go.podman.io/common,
// libnetwork/netavark/ipam.go). It has a bucket for each network, and in it
// one for each subnet, from an address to its container's ID, and one, "ids",
// from an ID to its addresses.

func (p place) open(db string, readOnly bool) (*bbolt.DB, error) {
	if _, err := os.Stat(db); err != nil { //nolint:gosec // in Podman's own folder, as its user
		return nil, err
	}
	return bbolt.Open(db, 0o600, &bbolt.Options{Timeout: 10 * time.Second, ReadOnly: readOnly})
}

// taken reports whether the address is in the list.
func (p place) taken(db string) (bool, error) {
	d, err := p.open(db, true)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open Podman's addresses: %w", err)
	}
	defer func() { _ = d.Close() }()
	var taken bool
	err = d.View(func(tx *bbolt.Tx) error {
		if n := tx.Bucket([]byte(p.network)); n != nil {
			if s := n.Bucket([]byte(p.subnet)); s != nil {
				taken = s.Get(p.address) != nil
			}
		}
		return nil
	})
	return taken, err
}

// release takes the address off the list, with the containers that had it.
func (p place) release(db string) error {
	d, err := p.open(db, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open Podman's addresses: %w", err)
	}
	defer func() { _ = d.Close() }()
	return d.Update(func(tx *bbolt.Tx) error {
		n := tx.Bucket([]byte(p.network))
		if n == nil {
			return nil
		}
		if s := n.Bucket([]byte(p.subnet)); s != nil {
			if err := s.Delete(p.address); err != nil {
				return err
			}
		}
		ids := n.Bucket([]byte("ids"))
		if ids == nil {
			return nil
		}
		var gone [][]byte
		err := ids.ForEach(func(id, addresses []byte) error {
			var a []net.IP
			if json.Unmarshal(addresses, &a) == nil && len(a) == 1 && a[0].Equal(p.address) {
				gone = append(gone, id)
			}
			return nil
		})
		for _, id := range gone {
			err = errors.Join(err, ids.Delete(id))
		}
		return err
	})
}
