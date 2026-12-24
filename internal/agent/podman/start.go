// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// Start is what a service needs as it starts, besides its unit. The agent
// writes it where only root reads it; Prepare, which the unit runs as root,
// carries it out at each start, also after a restart of the server and
// without the agent.
type Start struct {
	Account string `json:"account"`
	UID     uint32 `json:"uid"`
	App     string `json:"app"`
	Service string `json:"service"`
	// Hosts is the container's /etc/hosts.
	Hosts string `json:"hosts"`
	// Folders are paths from the app's folder, mounted in this order as
	// folder0, folder1 and so on.
	Folders []string `json:"folders,omitempty"`
	// Files are written as file0, file1 and so on.
	Files []File `json:"files,omitempty"`
	// Secrets is how many of its variables Podman gets as secrets of its own,
	// besides the file of variables.
	Secrets int `json:"secrets,omitempty"`
	// WaitFor are the services it starts after.
	WaitFor []Wait `json:"wait_for,omitempty"`
	// Health is the service's own check; nil for none.
	Health *Health `json:"health,omitempty"`
	// SELinux is whether what root writes needs a label for containers.
	SELinux bool `json:"selinux,omitempty"`
}

// File is a small file for a container.
type File struct {
	Content string `json:"content"`
	Mode    uint32 `json:"mode"`
}

// Wait is a service to wait for, until it is "started", "healthy" or
// "completed".
type Wait struct {
	Service   string `json:"service"`
	Condition string `json:"condition"`
}

func startFile(acct, app, service string) string {
	return filepath.Join(appDir(acct, app), service+".start.json")
}

// load reads a service's Start. The names come from the unit's command line.
func load(root, acct, app, service string) (Start, error) {
	var s Start
	if account.CheckName(acct) != nil || process.CheckName(app) != nil || service == "" || strings.ContainsAny(service, "/\x00") || service[0] == '.' {
		return s, errors.New("not an account, an app and a service")
	}
	b, err := os.ReadFile(filepath.Join(root, startFile(acct, app, service))) //nolint:gosec // checked names
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("read what the service starts with: %w", err)
	}
	return s, nil
}

// Main is `innkeeperd container prepare|started|clean ACCOUNT APP SERVICE`,
// which the services' units run as root, and `innkeeperd container hold
// ACCOUNT UID`, which the unit of an account's network runs. Both run
// `innkeeperd container run NAME ARGUMENTS`, as the account, to start their
// container (see launch). Its lines go to the unit's log.
func Main(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 3 && args[0] == "hold" {
		uid, err := strconv.ParseUint(args[2], 10, 32)
		if err != nil || account.CheckName(args[1]) != nil {
			return errors.New("not an account and its user ID")
		}
		return clearState("/", Account{Name: args[1], UID: uint32(uid)})
	}
	if len(args) > 2 && args[0] == "run" {
		return launch(ctx, Program, args[1], args[2:])
	}
	if len(args) == 5 && args[0] == "free" {
		return free(ctx, os.Getenv("XDG_RUNTIME_DIR"), args[1:], time.Now(), removeContainer, out)
	}
	if len(args) != 4 || !slices.Contains([]string{"prepare", "started", "clean"}, args[0]) {
		return errors.New("usage: innkeeperd container prepare|started|clean ACCOUNT APP SERVICE (systemd runs this)")
	}
	s, err := load("/", args[1], args[2], args[3])
	if args[0] != "prepare" && errors.Is(err, os.ErrNotExist) {
		return nil // the app was removed, and the agent cleans
	}
	if err != nil {
		return err
	}
	switch args[0] {
	case "started":
		return forgetEnvironment("/", s)
	case "clean":
		return Clean("/", s.Account, s.App, s.Service)
	}
	if err := waitAndPrepare(ctx, "/", s, systemdUnits{}, out); err != nil {
		return err
	}
	return clearPause("/", Account{Name: s.Account, UID: s.UID})
}

// waitAndPrepare waits first, which may take long: what Prepare hands over,
// such as the environment, is there only as Podman is about to take it. The
// service may have changed meanwhile.
func waitAndPrepare(ctx context.Context, root string, s Start, units unitStates, out io.Writer) error {
	if err := wait(ctx, s, units, out); err != nil {
		return err
	}
	s, err := load(root, s.Account, s.App, s.Service)
	if err != nil {
		return err
	}
	return Prepare(root, s)
}

// Prepare writes a service's files and mounts its folders, in place of what
// an earlier start left.
func Prepare(root string, s Start) error {
	if err := Clean(root, s.Account, s.App, s.Service); err != nil {
		return err
	}
	dir := filepath.Join(root, mountsOf(s.Account, s.App, s.Service))
	// Only the account, and Podman as it, gets past the first folder of its
	// own.
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // see the modes below
		return err
	}
	for _, d := range []struct {
		path string
		mode os.FileMode
		gid  int
	}{
		{MountsDir, 0o711, 0},
		{filepath.Join(MountsDir, s.Account), 0o710, int(s.UID)},
		{filepath.Join(MountsDir, s.Account, s.App), 0o755, 0},
		{mountsOf(s.Account, s.App, s.Service), 0o755, 0},
	} {
		p := filepath.Join(root, d.path)
		if err := chown(p, 0, d.gid); err != nil {
			return err
		}
		if err := os.Chmod(p, d.mode); err != nil {
			return err
		}
	}
	if err := writeOwned(filepath.Join(dir, "hosts"), []byte(s.Hosts), 0o644, 0, s.SELinux); err != nil {
		return err
	}
	for i := -1; i < s.Secrets; i++ {
		name := envName(i)
		b, err := os.ReadFile(filepath.Join(root, appDir(s.Account, s.App), s.Service+"."+name)) //nolint:gosec // root's own folder
		if err != nil {
			return err
		}
		// Podman runs as the account.
		if err := writeOwned(filepath.Join(dir, name), b, 0o400, int(s.UID), false); err != nil {
			return err
		}
	}
	for i, f := range s.Files {
		// The container's root owns it: that is the account.
		if err := writeOwned(filepath.Join(dir, "file"+strconv.Itoa(i)), []byte(f.Content), os.FileMode(f.Mode&0o777), int(s.UID), s.SELinux); err != nil {
			return err
		}
	}
	for i, folder := range s.Folders {
		if err := mountFolder(root, s.Account, s.UID, s.App, folder, filepath.Join(dir, "folder"+strconv.Itoa(i))); err != nil {
			return fmt.Errorf("the folder ~/containers/%s: %w", filepath.Join(s.App, folder), err)
		}
	}
	return nil
}

// envName is the name of the file of variables, for -1, and of those that go
// to Podman as secrets of its own.
func envName(i int) string {
	if i < 0 {
		return "env"
	}
	return "env" + strconv.Itoa(i)
}

// forgetEnvironment removes a service's environment from what Prepare made:
// its container has it, and nothing else reads it.
func forgetEnvironment(root string, s Start) error {
	for i := -1; i < s.Secrets; i++ {
		err := os.Remove(filepath.Join(root, mountsOf(s.Account, s.App, s.Service), envName(i)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Clean takes away what Prepare made for a service.
func Clean(root, acct, app, service string) error {
	dir := filepath.Join(root, mountsOf(acct, app, service))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if strings.HasPrefix(e.Name(), "folder") {
			// Off the tree at once; gone when the last that uses it is. Not
			// mounted is fine.
			if err := unix.Unmount(p, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOENT) {
				return fmt.Errorf("unmount %s: %w", p, err)
			}
		}
		// Never with what is in it: a folder that is still mounted is the
		// project's.
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(dir)
	for _, d := range []string{filepath.Dir(dir), filepath.Dir(filepath.Dir(dir))} {
		_ = os.Remove(d) // only if nothing else is in it
	}
	return nil
}

// UpdateHosts replaces the text of a running service's /etc/hosts in place:
// its container has the file itself mounted.
func UpdateHosts(root, acct, app, service, hosts string) error {
	f, err := os.OpenFile(filepath.Join(root, mountsOf(acct, app, service), "hosts"), os.O_WRONLY, 0) //nolint:gosec // root's own folder
	if errors.Is(err, os.ErrNotExist) {
		return nil // it does not run; Prepare writes the file
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt([]byte(hosts), 0); err != nil {
		return err
	}
	return f.Truncate(int64(len(hosts)))
}

// chown is os.Lchown for root; tests run without the right to give files
// away.
func chown(path string, uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Lchown(path, uid, gid)
}

// containerLabel is SELinux's label of files that containers may use.
const containerLabel = "system_u:object_r:container_file_t:s0"

func writeOwned(path string, body []byte, mode os.FileMode, uid int, selinux bool) error {
	if err := os.WriteFile(path, body, 0o600); err != nil { //nolint:gosec // in a folder of root's
		return err
	}
	if err := chown(path, uid, uid); err != nil {
		return err
	}
	if selinux {
		if err := unix.Lsetxattr(path, "security.selinux", []byte(containerLabel+"\x00"), 0); err != nil {
			return fmt.Errorf("label %s: %w", path, err)
		}
	}
	return os.Chmod(path, mode)
}

// unitStates asks systemd for units' states; tests replace it.
type unitStates interface {
	State(ctx context.Context, unit string) (State, error)
}

// State is what wait needs to know of a unit.
type State struct {
	Active, Result string
	// Ended is whether its container ended since the server started.
	Ended bool
	// Cgroup is its control group, from the root of the tree.
	Cgroup string
}

const (
	// waitEvery is how often wait looks, and waitSays how often it repeats
	// what it waits for in the log.
	waitEvery = time.Second
	waitSays  = 5 * time.Minute
)

// wait returns once every service that this one starts after is as it should
// be. It has no limit: what is missing may come when someone corrects the
// other service, and the panel says meanwhile what this one waits for.
func wait(ctx context.Context, s Start, units unitStates, out io.Writer) error {
	for _, w := range s.WaitFor {
		var said time.Time
		for {
			why := waitsFor(ctx, s, w, units)
			if why == "" {
				break
			}
			if time.Since(said) >= waitSays {
				_, _ = fmt.Fprintf(out, "Waiting for the service %s: %s\n", w.Service, why)
				said = time.Now()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(waitEvery):
			}
		}
	}
	return nil
}

// waitsFor says why a service is not as another needs it, or "".
func waitsFor(ctx context.Context, s Start, w Wait, units unitStates) string {
	unit := ServiceUnit(s.Account, s.App, w.Service)
	st, err := units.State(ctx, unit)
	if err != nil {
		return err.Error()
	}
	if w.Condition == "completed" {
		switch {
		case st.Active == "inactive" && st.Ended && st.Result == "success":
			return ""
		case st.Active == "failed":
			return "it failed"
		}
		return "it has not completed yet"
	}
	if st.Active != "active" {
		return "it does not run yet"
	}
	if w.Condition != "healthy" {
		return ""
	}
	other, err := load("/", s.Account, s.App, w.Service)
	if err != nil {
		return err.Error()
	}
	if other.Health == nil {
		return "it has no health check, neither in the Compose file nor in its image"
	}
	if err := Check(ctx, s.Account, s.UID, st.Cgroup, ContainerName(s.App, w.Service), *other.Health); err != nil {
		return "it is not healthy yet: " + err.Error()
	}
	return ""
}
