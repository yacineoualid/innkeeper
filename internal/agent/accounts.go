// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// User is a Linux user, as /etc/passwd lists it.
type User struct {
	Name  string
	UID   uint32
	GID   uint32
	Home  string
	Shell string
}

// Group is a Linux group, as /etc/group lists it.
type Group struct {
	Name string
	GID  uint32
}

// Users manages Linux users and groups. The real one runs the shadow tools
// (useradd and friends); tests use a fake.
type Users interface {
	// Lookups return nil and no error when there is no match.
	UserByName(name string) (*User, error)
	UserByID(uid uint32) (*User, error)
	GroupByName(name string) (*Group, error)
	GroupByID(gid uint32) (*Group, error)
	AddGroup(ctx context.Context, g Group) error
	// AddUser creates the user and its home directory.
	AddUser(ctx context.Context, u User) error
	// ModifyUser sets the user's group, home and shell.
	ModifyUser(ctx context.Context, u User) error
	// DeleteUser deletes the user, and its home directory with removeHome.
	DeleteUser(ctx context.Context, name string, removeHome bool) error
	DeleteGroup(ctx context.Context, name string) error
}

// Systemd is the service manager, which applies a slice's limits.
type Systemd interface {
	// Running reports whether systemd runs the system.
	Running() bool
	// Reload makes systemd read changed unit files (daemon-reload).
	Reload(ctx context.Context) error
	// Stop stops a unit and, for a slice, every unit and process in it. A
	// unit systemd does not know counts as stopped.
	Stop(ctx context.Context, unit string) error
}

// Processes ends processes.
type Processes interface {
	// KillUser kills every process that runs as uid, by its real, effective
	// or saved UID, and returns once none is left.
	KillUser(ctx context.Context, uid uint32) error
}

// accounts reconciles hosting accounts: a Linux user and group with fixed
// IDs, a home directory and the limits of the user's slice (ADR-0005,
// ADR-0013).
type accounts struct {
	users     Users
	systemd   Systemd
	processes Processes
	// root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	root string
	// isRoot reports whether the agent runs as root.
	isRoot func() bool
	// chown and ownerOf set and read a file's owner; tests replace them,
	// as only root can give files away.
	chown   func(path string, uid, gid int) error
	ownerOf func(path string, fi fs.FileInfo) (uint32, bool)
}

// newAccounts returns the reconciler for a real server.
func newAccounts() *accounts {
	return &accounts{
		users:     shadowUsers{root: "/"},
		systemd:   systemdManager{root: "/"},
		processes: newProcKiller("/"),
		root:      "/",
		isRoot:    func() bool { return os.Geteuid() == 0 },
		chown:     os.Lchown,
		ownerOf:   fileOwner,
	}
}

// fileOwner returns the owner's UID from a file's information.
func fileOwner(_ string, fi fs.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// accountOf checks an account spec again before it is used in commands and
// paths.
func accountOf(obj *agentv1.DesiredObject) (*agentv1.AccountSpec, *Result) {
	spec := obj.GetAccount()
	if spec == nil {
		r := failed("BadSpec", "the object has no account spec")
		return nil, &r
	}
	if err := account.CheckName(spec.GetName()); err != nil {
		r := failed("BadSpec", fmt.Sprintf("account name %q: %v", spec.GetName(), err))
		return nil, &r
	}
	if err := account.CheckUID(spec.GetUid()); err != nil {
		r := failed("BadSpec", err.Error())
		return nil, &r
	}
	return spec, nil
}

func (a *accounts) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := accountOf(obj)
	if bad != nil {
		return *bad
	}
	if !a.isRoot() {
		return failed("NotRoot", "the agent must run as root to manage Linux users")
	}
	name, id := spec.GetName(), spec.GetUid()
	want := User{Name: name, UID: id, GID: id, Home: account.Home(name), Shell: account.Shell}

	// The group, then the user, each with the account's ID. Never take
	// over a user or group that has the name or the ID already.
	g, err := a.users.GroupByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	switch {
	case g != nil && g.GID != id:
		return failed("NameTaken", fmt.Sprintf("a group named %s already exists on this server, with GID %d", name, g.GID))
	case g == nil:
		if other, err := a.users.GroupByID(id); err != nil {
			return failed("SystemError", err.Error())
		} else if other != nil {
			return failed("IdTaken", fmt.Sprintf("GID %d belongs to the group %s on this server", id, other.Name))
		}
		if err := a.users.AddGroup(ctx, Group{Name: name, GID: id}); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	u, err := a.users.UserByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	switch {
	case u != nil && u.UID != id:
		return failed("NameTaken", fmt.Sprintf("a user named %s already exists on this server, with UID %d", name, u.UID))
	case u == nil:
		if other, err := a.users.UserByID(id); err != nil {
			return failed("SystemError", err.Error())
		} else if other != nil {
			return failed("IdTaken", fmt.Sprintf("UID %d belongs to the user %s on this server", id, other.Name))
		}
		if err := a.users.AddUser(ctx, want); err != nil {
			return failed("SystemError", err.Error())
		}
	case *u != want:
		if err := a.users.ModifyUser(ctx, want); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if err := a.ensureHome(want); err != nil {
		return failed("SystemError", err.Error())
	}

	// The limits. The drop-in is written even without systemd, which reads
	// it when it starts.
	path := a.dropIn(id)
	changed, err := writeIfChanged(path, dropInContent(spec.GetLimits()))
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if !a.systemd.Running() {
		return degraded("NoSystemd", "the Linux user is ready, but its limits are not applied: systemd is not running on this server")
	}
	if changed {
		if err := a.systemd.Reload(ctx); err != nil {
			// Without the file, the retry writes it again and reloads.
			_, _ = removeDropIn(path)
			return failed("SystemdReload", err.Error())
		}
	}
	return ready()
}

func (a *accounts) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := accountOf(obj)
	if bad != nil {
		return *bad
	}
	if !a.isRoot() {
		return failed("NotRoot", "the agent must run as root to manage Linux users")
	}
	name, id := spec.GetName(), spec.GetUid()
	home := account.Home(name)
	u, err := a.users.UserByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	own := u != nil && u.UID == id

	// userdel refuses a user that still runs processes. End them first:
	// through systemd for the account's slice, so that its services stop
	// instead of restarting, then any left outside it. Only the account's
	// own user: the UID may belong to someone else.
	if own {
		if a.systemd.Running() {
			if err := a.systemd.Stop(ctx, sliceName(id)); err != nil {
				return failed("SystemdStop", err.Error())
			}
		}
		if err := a.processes.KillUser(ctx, id); err != nil {
			return failed("ProcessesLeft", err.Error())
		}
	}

	// Then the limits, so nothing is left that names the user.
	dir := filepath.Dir(a.dropIn(id))
	removed, err := removeDropIn(a.dropIn(id))
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if removed && a.systemd.Running() {
		if err := a.systemd.Reload(ctx); err != nil {
			return failed("SystemdReload", err.Error())
		}
	}
	_ = os.Remove(dir) // only if nothing else is in it

	// The user, only if it is the account's own.
	if own {
		if err := a.users.DeleteUser(ctx, name, u.Home == home); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	// A home left by an earlier attempt, if it is still the account's.
	if err := a.removeHome(home, id); err != nil {
		return failed("SystemError", err.Error())
	}
	g, err := a.users.GroupByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if g != nil && g.GID == id {
		if err := a.users.DeleteGroup(ctx, name); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	return deleted()
}

func (a *accounts) path(p string) string { return filepath.Join(a.root, p) }

// sliceName is the systemd slice of a user's processes.
func sliceName(uid uint32) string {
	return "user-" + strconv.FormatUint(uint64(uid), 10) + ".slice"
}

// dropIn is the file that holds the limits of the account's slice.
func (a *accounts) dropIn(uid uint32) string {
	return a.path(filepath.Join("etc/systemd/system", sliceName(uid)+".d", "50-innkeeper.conf"))
}

// dropInContent is the drop-in for the limits (ADR-0005 §2). MemoryHigh,
// where the kernel starts to throttle, is 90% of the hard limit; accounts
// do not swap.
func dropInContent(l *agentv1.AccountLimits) []byte {
	var b bytes.Buffer
	b.WriteString("# Managed by Innkeeper: changes here are overwritten.\n[Slice]\n")
	fmt.Fprintf(&b, "CPUQuota=%d%%\n", l.GetCpuPercent())
	fmt.Fprintf(&b, "MemoryHigh=%d\n", l.GetMemoryMaxBytes()/10*9)
	fmt.Fprintf(&b, "MemoryMax=%d\n", l.GetMemoryMaxBytes())
	b.WriteString("MemorySwapMax=0\n")
	fmt.Fprintf(&b, "TasksMax=%d\n", l.GetTasksMax())
	return b.Bytes()
}

// ensureHome makes the home directory exist, owned by the user. Where the
// web servers' group exists it is the home's group, with mode 0710, so they
// may reach the sites in it and nothing else (ADR-0017); elsewhere the
// account's own group, with mode 0750.
func (a *accounts) ensureHome(u User) error {
	gid, mode := int(u.GID), os.FileMode(account.HomeMode)
	web, err := a.users.GroupByName(account.WebGroup)
	if err != nil {
		return fmt.Errorf("look up the %s group: %w", account.WebGroup, err)
	}
	if web != nil {
		gid, mode = int(web.GID), account.WebHomeMode
	}
	home := a.path(u.Home)
	fi, err := os.Lstat(home)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(home, mode); err != nil {
			return fmt.Errorf("create the home directory: %w", err)
		}
	case err != nil:
		return fmt.Errorf("check the home directory: %w", err)
	case !fi.IsDir():
		return fmt.Errorf("%s is not a directory", u.Home)
	}
	if err := a.chown(home, int(u.UID), gid); err != nil {
		return fmt.Errorf("set the owner of the home directory: %w", err)
	}
	if err := os.Chmod(home, mode); err != nil {
		return fmt.Errorf("set the mode of the home directory: %w", err)
	}
	return nil
}

// removeHome removes a home directory that is still owned by uid.
func (a *accounts) removeHome(home string, uid uint32) error {
	p := a.path(home)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check the home directory: %w", err)
	}
	owner, ok := a.ownerOf(p, fi)
	if !fi.IsDir() || !ok || owner != uid {
		return nil // not the account's any more: leave it
	}
	if err := os.RemoveAll(p); err != nil {
		return fmt.Errorf("remove the home directory: %w", err)
	}
	return nil
}

// writeIfChanged writes data to path, making its directory, unless the
// file holds it already.
func writeIfChanged(path string, data []byte) (bool, error) {
	old, err := os.ReadFile(path) //nolint:gosec // a path the agent builds
	if err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	// systemd unit directories are world-readable. The mode is set again
	// because the agent's service runs with a strict umask.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // see above
		return false, fmt.Errorf("create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // see above
		return false, fmt.Errorf("set the mode of %s: %w", dir, err)
	}
	if err := writeFileMode(path, data, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// removeDropIn removes a drop-in and reports whether it was there.
func removeDropIn(path string) (bool, error) {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove %s: %w", path, err)
	}
	return true, nil
}
