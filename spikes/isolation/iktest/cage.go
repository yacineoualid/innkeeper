// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/cage"
)

// cageCmd is the ik-cage prototype: run as the account, it starts
// bubblewrap with the cage that internal/cage builds.
func cageCmd(args []string) int {
	fs := flag.NewFlagSet("cage", flag.ExitOnError)
	interactive := fs.Bool("interactive", false, "keep the terminal session, for a login shell")
	bwrap := fs.String("bwrap", "bwrap", "the bubblewrap program")
	show := fs.Bool("show", false, "print the bubblewrap command line and stop")
	_ = fs.Parse(args)

	u, err := user.Current()
	if err != nil {
		return fail("who am I: %v", err)
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)
	shell := loginShell(u.Username)
	a := cage.Account{Name: u.Username, UID: uint32(uid), GID: uint32(gid), Home: u.HomeDir, Shell: shell}
	env := map[string]string{}
	for _, k := range []string{"TERM", "LANG", "LC_ALL", "XDG_RUNTIME_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	plan, err := cage.Build(a, fs.Args(), cage.Options{Interactive: *interactive, Env: env})
	if err != nil {
		return fail("%v", err)
	}
	if *show {
		fmt.Println(*bwrap, strings.Join(plan.Args, " "))
		return 0
	}

	cmd := exec.Command(*bwrap, plan.Args...) //nolint:gosec,noctx // the spike's own launcher
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	for i, content := range plan.Files {
		f, err := memfile(fmt.Sprintf("ik-cage-%d", i), content)
		if err != nil {
			return fail("%v", err)
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, f)
	}
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return fail("bubblewrap: %v", err)
	}
	return 0
}

// memfile returns an anonymous file that holds content, read from the
// start.
func memfile(name string, content []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate(name, 0)
	if err != nil {
		return nil, fmt.Errorf("memfd: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err := f.Write(content); err != nil {
		return nil, fmt.Errorf("write %s: %w", name, err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, fmt.Errorf("seek %s: %w", name, err)
	}
	return f, nil
}

// loginShell reads the user's shell from /etc/passwd, which os/user does
// not report.
func loginShell(name string) string {
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "/bin/sh"
	}
	for l := range strings.SplitSeq(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) == 7 && f[0] == name && strings.HasPrefix(f[6], "/") && !strings.HasSuffix(f[6], "nologin") {
			return f[6]
		}
	}
	return "/bin/sh"
}
