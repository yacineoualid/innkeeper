// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

var jdoe = Account{Name: "jdoe", UID: 100001, GID: 100001, Home: "/home/jdoe", Shell: "/bin/bash"}

// pairs returns the values that follow each occurrence of flag in args.
func pairs(args []string, flag string, n int) [][]string {
	var out [][]string
	for i := 0; i+n < len(args); i++ {
		if args[i] == flag {
			out = append(out, args[i+1:i+1+n])
		}
	}
	return out
}

func TestBuild(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("usr/bin", filepath.Join(root, "bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := Build(jdoe, []string{"/usr/lib/openssh/sftp-server"}, Options{
		Root: root,
		Env:  map[string]string{"TERM": "xterm", "LD_PRELOAD": "", "BAD=NAME": "x", "HOME": "/root"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := p.Args

	for _, want := range []string{"--unshare-user", "--unshare-pid", "--unshare-ipc", "--die-with-parent", "--new-session", "--clearenv"} {
		if !slices.Contains(a, want) {
			t.Errorf("no %s in %q", want, a)
		}
	}
	if got := a[len(a)-2:]; !slices.Equal(got, []string{"--", "/usr/lib/openssh/sftp-server"}) {
		t.Errorf("the command is %q", got)
	}
	if !slices.Equal(p.Command, []string{"/usr/lib/openssh/sftp-server"}) || len(p.Options()) != len(a)-2 {
		t.Errorf("command %q, options end %q", p.Command, p.Options()[len(p.Options())-2:])
	}
	if !slices.ContainsFunc(pairs(a, "--chdir", 1), func(p []string) bool { return p[0] == "/home/jdoe" }) {
		t.Errorf("starts in %q", pairs(a, "--chdir", 1))
	}
	if !slices.ContainsFunc(pairs(a, "--symlink", 2), func(p []string) bool { return p[0] == "usr/bin" && p[1] == "/bin" }) {
		t.Errorf("/bin is not a link to usr/bin: %q", pairs(a, "--symlink", 2))
	}
	if !slices.ContainsFunc(pairs(a, "--ro-bind", 2), func(p []string) bool { return p[0] == "/lib" }) {
		t.Errorf("/lib is not shown: %q", pairs(a, "--ro-bind", 2))
	}
	for _, p := range pairs(a, "--ro-bind-try", 2) {
		if strings.Contains(p[0], "shadow") || strings.HasPrefix(p[0], "/etc/innkeeper") || p[0] == "/etc/passwd" {
			t.Errorf("the cage shows %s", p[0])
		}
	}
	// The runtimes and Remi's PHP, read-only, where they are.
	for _, d := range []string{"/opt/innkeeper/runtimes", "/opt/remi", "/etc/opt/remi"} {
		if !slices.ContainsFunc(pairs(a, "--ro-bind-try", 2), func(p []string) bool { return p[0] == d && p[1] == d }) {
			t.Errorf("%s is not shown", d)
		}
	}

	// The home: a private parent with only the account's own home in it.
	if !slices.ContainsFunc(pairs(a, "--tmpfs", 1), func(p []string) bool { return p[0] == "/home" }) {
		t.Error("/home is not a private tmpfs")
	}
	if !slices.ContainsFunc(pairs(a, "--bind", 2), func(p []string) bool { return p[0] == "/home/jdoe" && p[1] == "/home/jdoe" }) {
		t.Error("the home is not bound")
	}
	for _, d := range []string{"/tmp", "/var/tmp", "/run"} {
		if !slices.ContainsFunc(pairs(a, "--tmpfs", 1), func(p []string) bool { return p[0] == d }) {
			t.Errorf("%s is not private", d)
		}
	}
	if !slices.ContainsFunc(pairs(a, "--symlink", 2), func(p []string) bool { return p[0] == "/run" && p[1] == "/var/run" }) {
		t.Errorf("/var/run is not a link to /run: %q", pairs(a, "--symlink", 2))
	}
	// The cage's runtime directory is its own, in its private /run: the
	// account's real one, where a user manager would keep its sockets, is
	// not shown (ADR-0024, decision 3).
	if run := pairs(a, "--bind-try", 2); len(run) != 0 {
		t.Errorf("binds: %q", run)
	}
	if !slices.ContainsFunc(pairs(a, "--dir", 1), func(p []string) bool { return p[0] == "/run/user/100001" }) {
		t.Error("no runtime directory")
	}
	if i, j := slices.Index(a, "/run"), slices.Index(a, "/run/user/100001"); i < 0 || j < i {
		t.Error("the runtime directory is made before /run is replaced")
	}
	// Only the account's own cgroup is shown in /sys.
	var sys [][]string
	for _, p := range pairs(a, "--ro-bind-try", 2) {
		if strings.HasPrefix(p[0], "/sys") || strings.HasPrefix(p[1], "/sys") {
			sys = append(sys, p)
		}
	}
	if len(sys) != 1 || sys[0][0] != "/sys/fs/cgroup/user.slice/user-100001.slice" || sys[0][1] != "/sys/fs/cgroup" {
		t.Errorf("/sys binds: %q", sys)
	}
	if slices.Contains(a, "--sys") || slices.ContainsFunc(pairs(a, "--ro-bind", 2), func(p []string) bool { return p[0] == "/sys" }) {
		t.Error("the host's /sys is shown")
	}

	env := map[string]string{}
	for _, p := range pairs(a, "--setenv", 2) {
		env[p[0]] = p[1]
	}
	if env["HOME"] != "/home/jdoe" || env["USER"] != "jdoe" || env["TERM"] != "xterm" || env["PATH"] == "" {
		t.Errorf("environment = %v", env)
	}
	if _, ok := env["BAD=NAME"]; ok {
		t.Errorf("an invalid name was passed: %v", env)
	}
	if env["PATH"] != DefaultPath {
		t.Errorf("PATH = %q", env["PATH"])
	}

	// The files: passwd, group and the filter, in that order.
	if len(p.Files) != 3 {
		t.Fatalf("%d files, want 3", len(p.Files))
	}
	files := map[string]string{}
	for _, f := range pairs(a, "--file", 2) {
		files[f[1]] = f[0]
	}
	if files["/etc/passwd"] != "3" || files["/etc/group"] != "4" || pairs(a, "--seccomp", 1)[0][0] != "5" {
		t.Errorf("file descriptors: %v, seccomp %q", files, pairs(a, "--seccomp", 1))
	}
	if string(p.Files[2]) != string(Filter()) {
		t.Error("the third file is not the filter")
	}
}

// TestBuildSockets checks that the cage shows only the database sockets
// that the account can reach: bubblewrap stops at one it may not reach.
func TestBuildSockets(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"run/mysqld", "var/lib/mysql"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(root, "var/lib/mysql/mysql.sock")
	if err := os.Symlink("/run/mysqld/mysqld.sock", old); err != nil {
		t.Fatal(err)
	}
	links := func() []string {
		t.Helper()
		p, err := Build(jdoe, nil, Options{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range pairs(p.Args, "--symlink", 2) {
			if b[1] == oldSocket {
				return b
			}
		}
		return nil
	}
	shown := func() []string {
		t.Helper()
		p, err := Build(jdoe, nil, Options{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range pairs(p.Args, "--ro-bind-try", 2) {
			if slices.Contains(sockets, b[0]) {
				out = append(out, b[0])
			}
		}
		return out
	}
	// /run/postgresql is missing.
	if got := shown(); !slices.Equal(got, []string{"/run/mysqld"}) {
		t.Errorf("sockets shown: %q", got)
	}
	// The old place of MariaDB's socket leads into its folder, in the cage too,
	// and nowhere else.
	if got := links(); !slices.Equal(got, []string{"/run/mysqld/mysqld.sock", oldSocket}) {
		t.Errorf("links: %q", got)
	}
	for _, to := range []string{"/etc/shadow", "../../../run/mysqld/mysqld.sock"} {
		if err := errors.Join(os.Remove(old), os.Symlink(to, old)); err != nil {
			t.Fatal(err)
		}
		if got := links(); got != nil {
			t.Errorf("a link to %s: %q", to, got)
		}
	}

	// A socket in a directory the account may not enter. Root enters
	// every directory, so this part needs another user.
	if os.Geteuid() == 0 {
		t.Skip("root can reach every path; run as another user to check an unreachable socket")
	}
	for _, d := range []string{"var/lib/mysql", "run"} {
		if err := os.Chmod(filepath.Join(root, d), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, d), 0o755) })
	}
	if got := shown(); len(got) != 0 || links() != nil {
		t.Errorf("shown with the folders closed: %q, %q", got, links())
	}
}

func TestBuildShell(t *testing.T) {
	p, err := Build(jdoe, nil, Options{Interactive: true, Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.Args, "--new-session") {
		t.Error("an interactive shell gets a new session, which takes its job control")
	}
	if got := p.Args[len(p.Args)-3:]; !slices.Equal(got, []string{"--", "/bin/bash", "-l"}) {
		t.Errorf("the command is %q", got)
	}
}

// TestBuildOldHome shows the home where it was on another server, too.
func TestBuildOldHome(t *testing.T) {
	for old, folder := range map[string]string{"/home2/jd": "/home2", "/home/oldname": ""} {
		a := jdoe
		a.OldHome = old
		p, err := Build(a, nil, Options{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		binds := pairs(p.Args, "--bind", 2)
		if !slices.ContainsFunc(binds, func(b []string) bool { return b[0] == "/home/jdoe" && b[1] == old }) {
			t.Errorf("%s: the home is not there: %q", old, binds)
		}
		empty := pairs(p.Args, "--tmpfs", 1)
		if got := slices.ContainsFunc(empty, func(b []string) bool { return b[0] == folder }); got != (folder != "") {
			t.Errorf("%s: the folders that are empty are %q", old, empty)
		}
	}
}

func TestBuildRefuses(t *testing.T) {
	cases := map[string]Account{
		"old home":     {Name: "abc", UID: 1, GID: 1, Home: "/home/abc", OldHome: "/etc", Shell: "/bin/bash"},
		"old home up":  {Name: "abc", UID: 1, GID: 1, Home: "/home/abc", OldHome: "/home/../etc", Shell: "/bin/bash"},
		"root":         {Name: "root", UID: 0, GID: 0, Home: "/root", Shell: "/bin/bash"},
		"bad name":     {Name: "../x", UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"relative":     {Name: "x", UID: 1, GID: 1, Home: "home/x", Shell: "/bin/bash"},
		"unclean":      {Name: "x", UID: 1, GID: 1, Home: "/home/../etc", Shell: "/bin/bash"},
		"top level":    {Name: "x", UID: 1, GID: 1, Home: "/x", Shell: "/bin/bash"},
		"root dir":     {Name: "x", UID: 1, GID: 1, Home: "/", Shell: "/bin/bash"},
		"shell":        {Name: "x", UID: 1, GID: 1, Home: "/home/x", Shell: "bash"},
		"uppercase":    {Name: "X", UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"empty name":   {UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"group root":   {Name: "x", UID: 1, GID: 0, Home: "/home/x", Shell: "/bin/bash"},
		"long name":    {Name: strings.Repeat("a", 33), UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"space":        {Name: "a b", UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"digit first":  {Name: "1ab", UID: 1, GID: 1, Home: "/home/x", Shell: "/bin/bash"},
		"dot dot home": {Name: "x", UID: 1, GID: 1, Home: "/home/x/..", Shell: "/bin/bash"},
	}
	for name, a := range cases {
		if _, err := Build(a, nil, Options{}); err == nil {
			t.Errorf("%s: Build accepted %+v", name, a)
		}
	}
}

func TestPasswdAndGroup(t *testing.T) {
	pw := string(Passwd(jdoe))
	if !strings.Contains(pw, "jdoe:x:100001:100001::/home/jdoe:/bin/bash\n") || strings.Count(pw, "\n") != 3 {
		t.Errorf("passwd = %q", pw)
	}
	if g := string(Group(jdoe)); !strings.Contains(g, "jdoe:x:100001:\n") || strings.Count(g, "\n") != 3 {
		t.Errorf("group = %q", g)
	}
}

func TestFilterRefuses(t *testing.T) {
	const (
		x8664   = 0xc000003e
		i386    = 0x40000003
		aarch64 = 0xc00000b7
		arm     = 0x40000028
	)
	cases := []struct {
		name    string
		arch    uint32
		nr      uint32
		refused bool
	}{
		{"x86_64 mknod", x8664, 133, true},
		{"x86_64 mknodat", x8664, 259, true},
		{"x86_64 openat", x8664, 257, false},
		{"x86_64 read", x8664, 0, false},
		{"x86_64 mkdirat", x8664, 258, false},
		{"x32 mknod", x8664, x32Bit | 133, true},
		{"x32 mknodat", x8664, x32Bit | 259, true},
		{"x32 openat", x8664, x32Bit | 257, false},
		{"i386 mknod", i386, 14, true},
		{"i386 mknodat", i386, 297, true},
		{"i386 open", i386, 5, false},
		{"aarch64 mknodat", aarch64, 33, true},
		{"aarch64 openat", aarch64, 56, false},
		{"aarch64 mkdirat", aarch64, 34, false},
		{"arm mknod", arm, 14, true},
		{"arm mknodat", arm, 324, true},
		{"arm open", arm, 5, false},
		{"unknown architecture", 0x4000000f, 5, true},
	}
	for _, c := range cases {
		if got := Refused(c.arch, c.nr); got != c.refused {
			t.Errorf("%s: refused = %v, want %v", c.name, got, c.refused)
		}
	}
	if len(Filter()) != 8*len(program()) {
		t.Errorf("the filter is %d bytes for %d instructions", len(Filter()), len(program()))
	}
	if len(Arches()) != 4 {
		t.Errorf("arches = %v", Arches())
	}
}

// TestFilterInKernel loads the filter into a child process and checks that
// the kernel refuses mknod with EPERM and still allows other calls.
func TestFilterInKernel(t *testing.T) {
	if dir := os.Getenv("IK_CAGE_FILTER_CHILD"); dir != "" {
		filterChild(dir)
		return
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("the filter is for amd64 and arm64")
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestFilterInKernel$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), "IK_CAGE_FILTER_CHILD="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	for _, want := range []string{"mknodat: operation not permitted", "file: ok"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in the child's output:\n%s", want, out)
		}
	}
	if runtime.GOARCH == "amd64" && !strings.Contains(string(out), "mknod: operation not permitted") {
		t.Errorf("mknod was not refused:\n%s", out)
	}
	if _, err := os.Lstat(filepath.Join(dir, "fifo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a FIFO was made: %v", err)
	}
}

func filterChild(dir string) {
	runtime.LockOSThread() // the filter applies to this thread only
	report := func(what string, err error) {
		if err == nil {
			_, _ = os.Stdout.WriteString(what + ": ok\n")
			return
		}
		_, _ = os.Stdout.WriteString(what + ": " + err.Error() + "\n")
	}
	raw := Filter()
	prog := make([]unix.SockFilter, len(raw)/8)
	for i := range prog {
		in := program()[i]
		prog[i] = unix.SockFilter{Code: in.code, Jt: in.jt, Jf: in.jf, K: in.k}
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]} //nolint:gosec // a few instructions
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		report("no_new_privs", err)
		os.Exit(1)
	}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&fprog)), 0, 0); err != nil {
		report("seccomp", err)
		os.Exit(1)
	}
	report("mknodat", unix.Mknodat(unix.AT_FDCWD, filepath.Join(dir, "fifo"), unix.S_IFIFO|0o600, 0))
	if runtime.GOARCH == "amd64" {
		p, _ := unix.BytePtrFromString(filepath.Join(dir, "fifo"))
		_, _, errno := unix.Syscall(133, uintptr(unsafe.Pointer(p)), unix.S_IFIFO|0o600, 0) // mknod
		if errno != 0 {
			report("mknod", errno)
		} else {
			report("mknod", nil)
		}
	}
	fd, err := unix.Open(filepath.Join(dir, "file"), unix.O_CREAT|unix.O_WRONLY, 0o600)
	if err == nil {
		_ = unix.Close(fd)
	}
	report("file", err)
	os.Exit(0)
}

// TestBuildFolder checks the folder a command starts in, and a PATH of the
// caller's.
func TestBuildFolder(t *testing.T) {
	p, err := Build(jdoe, []string{"node", "server.js"}, Options{
		Dir: "/home/jdoe/apps/api", Env: map[string]string{"PATH": "/opt/node/bin:/usr/bin", "HOME": "/elsewhere"},
	})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, p := range pairs(p.Args, "--setenv", 2) {
		env[p[0]] = p[1]
	}
	if env["PATH"] != "/opt/node/bin:/usr/bin" || env["HOME"] != "/home/jdoe" {
		t.Errorf("environment = %v", env)
	}
	if got := pairs(p.Args, "--chdir", 1); len(got) != 1 || got[0][0] != "/home/jdoe/apps/api" {
		t.Errorf("starts in %q", got)
	}
	for _, dir := range []string{"/home/other", "/home/jdoe2", "/home/jdoe/../other", "apps", "/home/jdoe/"} {
		if _, err := Build(jdoe, nil, Options{Dir: dir}); err == nil {
			t.Errorf("Build with folder %q passed", dir)
		}
	}
}

func TestService(t *testing.T) {
	s := Service{Command: "npm start", Folder: "/home/jdoe/app", Env: map[string]string{"B": "2", "A": "line\nnext\x01"}}
	b := s.Marshal()
	if string(b) != string(s.Marshal()) {
		t.Error("Marshal is not stable")
	}
	got, err := ReadService(strings.NewReader(string(b)))
	if err != nil || got.Command != s.Command || got.Folder != s.Folder || got.Env["A"] != s.Env["A"] || len(got.Env) != 2 {
		t.Errorf("ReadService = %+v, %v", got, err)
	}
	if (Service{Command: "ls"}).line() != "ls" {
		t.Error("a command without a folder")
	}
	for name, in := range map[string]string{
		"no command":    `{"command":" ","folder":"/home/jdoe"}`,
		"unknown field": `{"command":"x","folder":"/home/jdoe","user":"root"}`,
		"not JSON":      `command=x`,
		"too large":     `{"command":"` + strings.Repeat("x", maxService) + `"}`,
	} {
		if _, err := ReadService(strings.NewReader(in)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

// TestServiceFolder runs commands in a login shell whose profile goes
// elsewhere, as people's profiles do.
func TestServiceFolder(t *testing.T) {
	if _, err := os.Stat(Shell); err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	folder := filepath.Join(home, "it's an app")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("cd /\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(s Service) (string, error) {
		cmd := exec.CommandContext(t.Context(), Shell, "-l", "-c", s.line()) //nolint:gosec // this test's own commands
		cmd.Env, cmd.Dir = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}, home
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	for _, command := range []string{"pwd", "true && pwd", "echo x >/dev/null; pwd"} {
		if got, err := run(Service{Command: command, Folder: folder}); err != nil || got != folder {
			t.Errorf("%s: in %q, %v", command, got, err)
		}
	}
	// The shell gives its place to the command.
	if got, err := run(Service{Command: "ps -o comm= -p $$", Folder: folder}); err != nil || got != "ps" {
		t.Errorf("the command's process is %q, %v", got, err)
	}
	// Nothing runs elsewhere when its folder went.
	if got, err := run(Service{Command: "pwd", Folder: folder + "/gone"}); err == nil || got != "" {
		t.Errorf("without its folder it ran in %q", got)
	}
}
