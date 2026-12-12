// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// shadowUsers manages users and groups with the shadow tools, which lock
// the user database, keep /etc/shadow and /etc/gshadow in step, and label
// new homes for SELinux. It reads /etc/passwd and /etc/group itself.
type shadowUsers struct{ root string }

var _ Users = shadowUsers{}

func (s shadowUsers) UserByName(name string) (*User, error) {
	return s.findUser(func(u User) bool { return u.Name == name })
}

func (s shadowUsers) UserByID(uid uint32) (*User, error) {
	return s.findUser(func(u User) bool { return u.UID == uid })
}

func (s shadowUsers) GroupByName(name string) (*Group, error) {
	return s.findGroup(func(g Group) bool { return g.Name == name })
}

func (s shadowUsers) GroupByID(gid uint32) (*Group, error) {
	return s.findGroup(func(g Group) bool { return g.GID == gid })
}

func (s shadowUsers) findUser(match func(User) bool) (*User, error) {
	var found *User
	err := scanDB(filepath.Join(s.root, "etc/passwd"), 7, func(f []string) bool {
		uid, err1 := strconv.ParseUint(f[2], 10, 32)
		gid, err2 := strconv.ParseUint(f[3], 10, 32)
		if err1 != nil || err2 != nil {
			return false
		}
		u := User{Name: f[0], UID: uint32(uid), GID: uint32(gid), Home: f[5], Shell: f[6]}
		if match(u) {
			found = &u
			return true
		}
		return false
	})
	return found, err
}

func (s shadowUsers) findGroup(match func(Group) bool) (*Group, error) {
	var found *Group
	err := scanDB(filepath.Join(s.root, "etc/group"), 4, func(f []string) bool {
		gid, err := strconv.ParseUint(f[2], 10, 32)
		if err != nil {
			return false
		}
		g := Group{Name: f[0], GID: uint32(gid)}
		if match(g) {
			found = &g
			return true
		}
		return false
	})
	return found, err
}

// scanDB reads a colon-separated file like /etc/passwd until visit returns
// true. Lines with another number of fields (NIS entries, comments) are
// skipped.
func scanDB(path string, fields int, visit func([]string) bool) error {
	f, err := os.Open(path) //nolint:gosec // a fixed system file
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ":")
		if len(parts) == fields && visit(parts) {
			return nil
		}
	}
	return sc.Err()
}

func (shadowUsers) AddGroup(ctx context.Context, g Group) error {
	return run(ctx, "groupadd", "--gid", strconv.FormatUint(uint64(g.GID), 10), g.Name)
}

func (shadowUsers) AddUser(ctx context.Context, u User) error {
	return run(ctx, "useradd",
		"--uid", strconv.FormatUint(uint64(u.UID), 10),
		"--gid", strconv.FormatUint(uint64(u.GID), 10),
		"--home-dir", u.Home, "--create-home",
		"--shell", u.Shell,
		"--comment", "Innkeeper account",
		u.Name)
}

func (shadowUsers) ModifyUser(ctx context.Context, u User) error {
	return run(ctx, "usermod",
		"--gid", strconv.FormatUint(uint64(u.GID), 10),
		"--home", u.Home,
		"--shell", u.Shell,
		u.Name)
}

func (shadowUsers) DeleteUser(ctx context.Context, name string, removeHome bool) error {
	if removeHome {
		return run(ctx, "userdel", "--remove", name)
	}
	return run(ctx, "userdel", name)
}

func (shadowUsers) DeleteGroup(ctx context.Context, name string) error {
	return run(ctx, "groupdel", name)
}

// run runs a system command; its error output becomes the error.
func run(ctx context.Context, name string, args ...string) error {
	// The commands are fixed; names and IDs in args were checked by
	// accountOf, so none starts with a dash. No shell is involved.
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // see above
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s: %s", name, msg)
	}
	return nil
}

// systemdManager talks to systemd with systemctl.
type systemdManager struct{ root string }

var _ Systemd = systemdManager{}

// Running checks for /run/systemd/system, as sd_booted does.
func (m systemdManager) Running() bool {
	fi, err := os.Stat(filepath.Join(m.root, "run/systemd/system"))
	return err == nil && fi.IsDir()
}

func (systemdManager) Reload(ctx context.Context) error {
	return run(ctx, "systemctl", "daemon-reload")
}
