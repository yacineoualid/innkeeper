// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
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
	// Service, if set, runs a project's process as a systemd service: its
	// command by the account's login shell, in place of cmd, in its folder
	// and with its environment (ADR-0025). The launcher then passes the
	// signals that stop a service (SIGTERM, SIGINT and SIGHUP) to the
	// command's process group in the cage, and waits for it to finish.
	Service *Service
	// Only, if set, is the one folder of the home that the cage shows, as a path in
	// the home such as "sites/blog" (ADR-0062). It is made if it is not there.
	// ReadOnly shows it, or the home, without the right to write.
	Only     string
	ReadOnly bool
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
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
		Name:    u.Username,
		UID:     uint32(uid),
		GID:     uint32(gid),
		Home:    u.HomeDir,
		OldHome: oldHome(u.Username),
		Shell:   loginShell(u.Username),
	}, nil
}

// oldHomesDir is where the agent writes down old homes. Tests change it.
var oldHomesDir = account.OldHomesDir

// oldHome returns where the account's home was elsewhere, as the agent wrote it
// down, or "". One that is not valid is none: the account's shell should not
// depend on it.
func oldHome(name string) string {
	b, err := os.ReadFile(path.Join(oldHomesDir, name)) //nolint:gosec // root's own folder, and the name of a user that there is
	if err != nil {
		return ""
	}
	old := strings.TrimSpace(string(b))
	if account.CheckOldHome(name, old) != nil {
		return ""
	}
	return old
}

// Launch is ik-cage. Run as an account, it runs cmd in the account's cage,
// or the account's login shell when cmd is empty, and returns the exit
// status of what ran in the cage.
func Launch(cmd []string, o LaunchOptions) (int, error) {
	a, err := Current()
	if err != nil {
		return 0, err
	}
	return launch(a, cmd, o)
}

func launch(a Account, cmd []string, o LaunchOptions) (int, error) {
	env := map[string]string{}
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	opts := Options{Interactive: o.Interactive, Env: env, ReadOnly: o.ReadOnly}
	var folder *os.File
	if o.Only != "" {
		var err error
		if folder, err = openFolder(a.Home, o.Only); err != nil {
			return 0, err
		}
		defer func() { _ = folder.Close() }()
		opts.Only = path.Join(a.Home, o.Only)
	}
	switch s := o.Service; {
	case s != nil:
		cmd = []string{a.Shell, "-l", "-c", s.line()}
		maps.Copy(env, s.Env)
		opts.Dir = s.Folder
	case o.ShellCommand != "":
		cmd = []string{a.Shell, "-c", o.ShellCommand}
	}
	plan, err := Build(a, cmd, opts)
	if err != nil {
		return 0, err
	}
	bwrap := o.Bwrap
	if bwrap == "" {
		bwrap = Bwrap
	}

	// The options go to bubblewrap through a file, NUL-separated, and only
	// the command on its command line, which other users may read: the
	// environment can hold secrets. They are not put in bubblewrap's own
	// environment either, where the dynamic loader would act on some, such
	// as LD_PRELOAD, before the cage exists.
	options := plan.Options()
	var info *os.File
	if o.Service != nil {
		// bubblewrap writes the cage's first process here, through which
		// stop signals reach the command.
		r, w, err := os.Pipe()
		if err != nil {
			return 0, fmt.Errorf("cage: pipe: %w", err)
		}
		defer func() { _ = r.Close() }()
		info = w
		options = append(slices.Clip(options), "--info-fd", strconv.Itoa(plan.firstFile()+len(plan.Files)+1))
		// Caught from now on, and so never fatal to the launcher.
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, stopSignals...)
		defer func() { signal.Stop(stop); close(stop) }()
		go forwardStops(r, stop)
	}
	var args bytes.Buffer
	for _, arg := range options {
		args.WriteString(arg)
		args.WriteByte(0)
	}
	files := slices.Concat(plan.Files, [][]byte{args.Bytes()})
	argv := append([]string{"--args", strconv.Itoa(plan.firstFile() - 1 + len(files)), "--"}, plan.Command...)
	c := exec.Command(bwrap, argv...) //nolint:gosec,noctx // a fixed program; the cage lasts as long as its command
	c.Stdin, c.Stdout, c.Stderr = o.Stdin, o.Stdout, o.Stderr
	if folder != nil {
		c.ExtraFiles = append(c.ExtraFiles, folder)
	}
	for i, content := range files {
		f, err := memfile(fmt.Sprintf("ik-cage-%d", i), content)
		if err != nil {
			return 0, err
		}
		defer func() { _ = f.Close() }() // bubblewrap has its own copy
		c.ExtraFiles = append(c.ExtraFiles, f)
	}
	if info != nil {
		c.ExtraFiles = append(c.ExtraFiles, info)
	}
	err = c.Start()
	if info != nil {
		_ = info.Close() // bubblewrap's copy is the one left: its end is the end of the information
	}
	if err == nil {
		err = c.Wait()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("cage: bubblewrap: %w", err)
	}
	return 0, nil
}

// openFolder opens a folder of the home, and makes it first if it is not there. Links
// may lead to it, but not out of the home.
func openFolder(home, folder string) (*os.File, error) {
	if path.IsAbs(folder) || path.Clean(folder) != folder || folder == "." || strings.HasPrefix(folder, "..") {
		return nil, fmt.Errorf("cage: %q is not a folder in the home", folder)
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, fmt.Errorf("cage: open the home: %w", err)
	}
	defer func() { _ = root.Close() }()
	if fi, err := root.Stat(folder); errors.Is(err, os.ErrNotExist) {
		if err := makeFolders(root, folder); err != nil {
			return nil, fmt.Errorf("cage: make the folder: %w", err)
		}
	} else if err == nil && !fi.IsDir() {
		return nil, fmt.Errorf("cage: %s is not a folder", folder)
	}
	f, err := root.Open(folder)
	if err != nil {
		return nil, fmt.Errorf("cage: open the folder: %w", err)
	}
	return f, nil
}

// makeFolders makes a folder and those above it, open to the web servers whatever the
// umask is, as the agent's lets nobody else in.
func makeFolders(root *os.Root, folder string) error {
	at := ""
	for part := range strings.SplitSeq(folder, "/") {
		at = path.Join(at, part)
		err := root.Mkdir(at, 0o755)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		fi, err := root.Stat(at)
		if err != nil {
			return err
		}
		// With the bit that hands the group of the folder above on, if it came along.
		if err := root.Chmod(at, 0o755|fi.Mode()&os.ModeSetgid); err != nil {
			return err
		}
	}
	return nil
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

// stopSignals are the signals that the launcher passes on to a service's
// command.
var stopSignals = []os.Signal{unix.SIGTERM, unix.SIGINT, unix.SIGHUP}

// forwardStops passes stop signals on to the command in the cage. It reads
// the cage's first process from bubblewrap's information, as systemd's
// signals reach only the launcher (KillMode=mixed): the cage's first
// process ignores them, as a PID namespace's init does, and bubblewrap
// would end the cage at once if they reached it. The command is the
// first process's child, the leader of its own session and group.
func forwardStops(info io.Reader, stop <-chan os.Signal) {
	var cage struct {
		ChildPID int `json:"child-pid"`
	}
	b, _ := io.ReadAll(io.LimitReader(info, 64<<10))
	if err := json.Unmarshal(b, &cage); err != nil || cage.ChildPID <= 0 {
		for range stop { // no cage: the launcher ends with bubblewrap
		}
		return
	}
	for sig := range stop {
		if pid := childOf(cage.ChildPID); pid > 0 {
			s, _ := sig.(unix.Signal)
			if unix.Kill(-pid, s) != nil {
				_ = unix.Kill(pid, s)
			}
		}
	}
}

// childOf returns the first child of a process, or 0.
func childOf(pid int) int {
	p := strconv.Itoa(pid)
	if b, err := os.ReadFile("/proc/" + p + "/task/" + p + "/children"); err == nil { //nolint:gosec // a process's file in /proc
		if f := strings.Fields(string(b)); len(f) > 0 {
			n, _ := strconv.Atoi(f[0])
			return n
		}
		return 0
	}
	// Kernels without CONFIG_PROC_CHILDREN: each process's parent.
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat") //nolint:gosec // a process's file in /proc
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...: comm may hold spaces and parentheses.
		s := string(b)
		if i := strings.LastIndexByte(s, ')'); i >= 0 {
			if f := strings.Fields(s[i+1:]); len(f) > 1 && f[1] == p {
				return n
			}
		}
	}
	return 0
}
