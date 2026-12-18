// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// insideCmd checks what the current process can see and do, and prints one
// line per check: "name=ok detail" when isolation holds, "name=FAIL
// detail" when it does not, "name=skip detail" when it does not apply.
func insideCmd(args []string) int {
	fs := flag.NewFlagSet("inside", flag.ExitOnError)
	other := fs.String("other", "", "another account's home directory")
	secret := fs.String("secret", "", "a file of the other account's")
	marker := fs.String("marker", "", "a file in the host's /tmp that the process must not see")
	fifoDir := fs.String("fifo-dir", "", "where to try to make a FIFO (default: $HOME, else /tmp)")
	only := fs.String("checks", "", "comma-separated checks to run (default: all)")
	_ = fs.Parse(args)

	want := func(name string) bool {
		return *only == "" || slices.Contains(strings.Split(*only, ","), name)
	}
	out := bufio.NewWriter(os.Stdout)
	defer func() { _ = out.Flush() }()
	line := func(name, verdict, detail string) {
		fmt.Fprintf(out, "%s=%s %s\n", name, verdict, detail)
	}
	uid := os.Getuid()

	if want("identity") {
		status, _ := os.ReadFile("/proc/self/status")
		line("identity", "info", fmt.Sprintf("uid %d, seccomp %s, no_new_privs %s",
			uid, statusField(status, "Seccomp"), statusField(status, "NoNewPrivs")))
	}
	if want("homes") && *other != "" {
		parent := filepath.Dir(*other)
		entries, err := os.ReadDir(parent)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		switch {
		case err != nil:
			line("homes", "ok", fmt.Sprintf("%s cannot be listed (%v)", parent, short(err)))
		case slices.Contains(names, filepath.Base(*other)):
			line("homes", "FAIL", fmt.Sprintf("%s lists %d entries, the other account's included", parent, len(names)))
		default:
			line("homes", "ok", fmt.Sprintf("%s lists %d entries: %s", parent, len(names), strings.Join(names, " ")))
		}
	}
	if want("other-home") && *other != "" {
		if _, err := os.ReadDir(*other); err != nil {
			line("other-home", "ok", short(err))
		} else {
			line("other-home", "FAIL", "the other home can be listed")
		}
	}
	if want("other-secret") && *secret != "" {
		if _, err := os.ReadFile(*secret); err != nil {
			line("other-secret", "ok", short(err))
		} else {
			line("other-secret", "FAIL", "the other account's file can be read")
		}
	}
	if want("shadow") {
		if _, err := os.ReadFile("/etc/shadow"); err != nil {
			line("shadow", "ok", short(err))
		} else {
			line("shadow", "FAIL", "/etc/shadow can be read")
		}
	}
	if want("passwd") {
		b, err := os.ReadFile("/etc/passwd")
		n := strings.Count(string(b), "\n")
		switch {
		case err != nil:
			line("passwd", "ok", short(err))
		case *other != "" && strings.Contains(string(b), ":"+*other+":"):
			line("passwd", "FAIL", fmt.Sprintf("%d users, the other account's included", n))
		default:
			line("passwd", "ok", fmt.Sprintf("%d users", n))
		}
	}
	if want("procs") {
		total, foreign := processes(uid)
		verdict := "ok"
		if foreign > 0 {
			verdict = "FAIL"
		}
		line("procs", verdict, fmt.Sprintf("%d processes visible, %d of other users", total, foreign))
	}
	if want("tmp") && *marker != "" {
		if _, err := os.Lstat(*marker); err != nil {
			line("tmp", "ok", "private")
		} else {
			line("tmp", "FAIL", "the host's /tmp is shared")
		}
	}
	if want("mkfifo") {
		dir := *fifoDir
		if dir == "" {
			dir = os.Getenv("HOME")
		}
		if dir == "" || unix.Access(dir, unix.W_OK) != nil {
			dir = os.TempDir()
		}
		p := filepath.Join(dir, fmt.Sprintf(".ik-spike-fifo-%d", os.Getpid()))
		err := unix.Mkfifo(p, 0o600)
		switch {
		case errors.Is(err, unix.EPERM):
			line("mkfifo", "ok", "refused (EPERM)")
		case err != nil:
			line("mkfifo", "ok", "refused ("+short(err)+")")
		default:
			_ = os.Remove(p) //nolint:gosec // the spike's own FIFO
			line("mkfifo", "FAIL", "a FIFO was made in "+dir)
		}
	}
	return 0
}

// processes counts the processes in /proc and those owned by another user.
func processes(uid int) (total, foreign int) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		var st unix.Stat_t
		if unix.Stat("/proc/"+e.Name(), &st) != nil {
			continue
		}
		total++
		if int(st.Uid) != uid {
			foreign++
		}
	}
	return total, foreign
}

func statusField(status []byte, name string) string {
	for l := range strings.SplitSeq(string(status), "\n") {
		if v, ok := strings.CutPrefix(l, name+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return "?"
}

// short returns the last part of an error, such as "permission denied".
func short(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}
