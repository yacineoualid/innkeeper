// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Bwrap is bubblewrap, where Ubuntu and AlmaLinux install it. The launcher
// runs this program and no other: on Ubuntu its AppArmor profile lets it
// make a user namespace, which must not pass to a program the account
// chose, such as a "bwrap" earlier in its PATH.
const Bwrap = "/usr/bin/bwrap"

// passwdFile is where Current reads login shells. Tests change it.
var passwdFile = "/etc/passwd"

// passEnv are the variables the launcher passes into the cage.
var passEnv = []string{"TERM", "LANG", "LC_ALL", "XDG_RUNTIME_DIR"}

// LaunchOptions change how Launch runs the cage.
type LaunchOptions struct {
	// Bwrap is the bubblewrap program; the constant Bwrap when empty. Only
	// the spike sets it.
	Bwrap string
	// Interactive keeps the terminal session, for a login shell.
	Interactive bool
	// ShellCommand, if set, is run by the account's shell with -c, in place
	// of cmd.
	ShellCommand string
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
}

// Current returns the account that runs this process, with its login
// shell from /etc/passwd, or /bin/sh when it has none or it is nologin.
func Current() (Account, error) {
	u, err := user.Current()
	if err != nil {
		return Account{}, fmt.Errorf("cage: who is running: %w", err)
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return Account{}, fmt.Errorf("cage: user ID %q: %w", u.Uid, err)
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return Account{}, fmt.Errorf("cage: group ID %q: %w", u.Gid, err)
	}
	return Account{
		Name:  u.Username,
		UID:   uint32(uid),
		GID:   uint32(gid),
		Home:  u.HomeDir,
		Shell: loginShell(u.Username),
	}, nil
}

// Launch is ik-cage. Run as an account, it runs cmd in the account's cage,
// or the account's login shell when cmd is empty, and returns the exit
// status of what ran in the cage.
func Launch(cmd []string, o LaunchOptions) (int, error) {
	a, err := Current()
	if err != nil {
		return 0, err
	}
	env := map[string]string{}
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	if o.ShellCommand != "" {
		cmd = []string{a.Shell, "-c", o.ShellCommand}
	}
	plan, err := Build(a, cmd, Options{Interactive: o.Interactive, Env: env})
	if err != nil {
		return 0, err
	}
	bwrap := o.Bwrap
	if bwrap == "" {
		bwrap = Bwrap
	}

	c := exec.Command(bwrap, plan.Args...) //nolint:gosec,noctx // a fixed program; the cage lasts as long as its command
	c.Stdin, c.Stdout, c.Stderr = o.Stdin, o.Stdout, o.Stderr
	for i, content := range plan.Files {
		f, err := memfile(fmt.Sprintf("ik-cage-%d", i), content)
		if err != nil {
			return 0, err
		}
		defer func() { _ = f.Close() }() // bubblewrap has its own copy
		c.ExtraFiles = append(c.ExtraFiles, f)
	}
	err = c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("cage: bubblewrap: %w", err)
	}
	return 0, nil
}

// memfile returns an anonymous file that holds content, read from the
// start, for bubblewrap's --file and --seccomp.
func memfile(name string, content []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate(name, unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("cage: memfd: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cage: write %s: %w", name, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cage: seek %s: %w", name, err)
	}
	return f, nil
}

// loginShell reads the user's shell from /etc/passwd, which os/user does
// not report, for use inside the cage. Where the login shell is the cage
// itself, or nologin, or missing, the cage runs bash, or /bin/sh where
// there is no bash.
func loginShell(name string) string {
	fallback := Shell
	if _, err := os.Stat(Shell); err != nil {
		fallback = "/bin/sh"
	}
	b, err := os.ReadFile(passwdFile)
	if err != nil {
		return fallback
	}
	for l := range strings.SplitSeq(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) == 7 && f[0] == name && strings.HasPrefix(f[6], "/") &&
			!strings.HasSuffix(f[6], "nologin") && path.Base(f[6]) != path.Base(Path) {
			return f[6]
		}
	}
	return fallback
}
