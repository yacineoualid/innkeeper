// SPDX-License-Identifier: AGPL-3.0-only

// Package cage builds the sandbox in which a hosting account's shells and
// SFTP sessions run, the "ik-cage" of ADR-0005. It uses bubblewrap, run by
// the account itself:
//
//   - system directories are shown read-only, and /etc only in part;
//   - /etc/passwd and /etc/group list the account and a few system users;
//   - the account sees its own home and no other;
//   - /tmp and /var/tmp are private, and /proc shows only the account's own
//     processes;
//   - a seccomp filter refuses mknod and mknodat, so that the account cannot
//     make named pipes that would block the web server (ADR-0017).
//
// PHP-FPM gets a similar view from systemd's sandboxing options instead.
// A project's apps, workers and scheduled jobs run in the cage, inside a
// systemd service (ADR-0025).
package cage

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// Account is the account that the cage is for.
type Account struct {
	Name string
	UID  uint32
	GID  uint32
	Home string // absolute, such as /home/jdoe
	// OldHome is where the home was on the server that the account comes from,
	// such as /home2/jdoe: the cage shows it there, too. Empty for nowhere.
	OldHome string
	Shell   string // the login shell inside the cage, such as /bin/bash
}

// Options change the cage.
type Options struct {
	// Interactive keeps the caller's terminal session, for a login shell.
	// Without it the command runs in a new session, so that it cannot push
	// input into the caller's terminal.
	Interactive bool
	// Env holds variables to pass in, such as TERM and LANG. HOME, USER,
	// LOGNAME and SHELL are always set, and PATH when Env has none.
	Env map[string]string
	// Dir is the folder the command starts in: the home, or a folder in it.
	// Empty means the home.
	Dir string
	// Only is a folder in the home, as an absolute path, to be shown instead of
	// the home (ADR-0062): nothing else of it is there, and the command starts in
	// it. ReadOnly shows it without the right to write.
	Only     string
	ReadOnly bool
	// Root is the host's file system root, "/" when empty. Tests set it.
	Root string
}

// Plan is a bubblewrap command line. Args refer to file descriptors 3, 4,
// and so on, whose content is in Files: the caller passes them to
// bubblewrap as extra files, in order. Args end with "--" and Command.
type Plan struct {
	Args []string
	// Folder is the one to be opened and passed as file descriptor 3, if it is not
	// empty: that of Options.Only. Files then begin with 4.
	Folder  string
	Files   [][]byte
	Command []string
}

// firstFile is the file descriptor of the first of Files.
func (p *Plan) firstFile() int {
	if p.Folder != "" {
		return 4
	}
	return 3
}

// Options returns the arguments before "--" and the command.
func (p *Plan) Options() []string { return p.Args[:len(p.Args)-1-len(p.Command)] }

// etcFiles are the parts of /etc that a shell needs, shown read-only when
// the host has them. Anything else in /etc, such as shadow, ssh host keys
// and Innkeeper's own settings, is not there.
var etcFiles = []string{
	"alternatives", "bash.bashrc", "bashrc", "ca-certificates", "crypto-policies",
	"gitconfig", "host.conf", "hosts", "inputrc", "ld.so.cache", "ld.so.conf",
	"ld.so.conf.d", "locale.alias", "locale.conf", "localtime", "lsb-release",
	"mime.types", "nanorc", "nsswitch.conf", "os-release", "php", "php.d", "php.ini",
	"pki", "profile", "profile.d", "protocols", "resolv.conf", "services", "skel",
	"ssl", "terminfo", "timezone", "vim", "vimrc", "wgetrc",
}

// shared are folders of programs that the cage shows read-only when the
// host has them: the runtimes Innkeeper installs for processes (ADR-0025),
// and on AlmaLinux Remi's PHP versions with their settings, whose
// command-line programs processes and terminals may run.
var shared = []string{"/opt/innkeeper/runtimes", "/opt/remi", "/etc/opt/remi"}

// sockets are directories of local database sockets, shown read-only:
// connecting to a socket needs no write access to its mount.
var sockets = []string{"/run/mysqld", "/run/postgresql"}

// Sendmail is the program by which the projects' programs send mail (ADR-0037).
const Sendmail = "/usr/libexec/innkeeper/sendmail"

// oldSocket is where programs on AlmaLinux look for MariaDB's socket: a link
// into one of the folders above, which the cage has too. A cage that showed the
// socket itself would keep the one of before when MariaDB restarts.
const oldSocket = "/var/lib/mysql/mysql.sock"

// topLinks are the top-level directories that merged-/usr systems (Ubuntu
// 24.04 and AlmaLinux 9) make links into /usr.
var topLinks = []string{"bin", "sbin", "lib", "lib32", "lib64", "libx32"}

// RuntimeDir is the account's runtime directory, $XDG_RUNTIME_DIR.
func RuntimeDir(a Account) string {
	return "/run/user/" + strconv.FormatUint(uint64(a.UID), 10)
}

// Slice is the account's cgroup, the user-UID.slice of ADR-0005.
func Slice(a Account) string {
	return "/sys/fs/cgroup/user.slice/user-" + strconv.FormatUint(uint64(a.UID), 10) + ".slice"
}

// Build returns the bubblewrap command line that runs cmd as the account in
// its cage. With no cmd it runs the account's shell as a login shell. Call
// it as the account: it leaves out the database sockets that the account
// cannot reach.
func Build(a Account, cmd []string, o Options) (*Plan, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	root := o.Root
	if root == "" {
		root = "/"
	}
	if o.Only != "" && (!InHome(a, o.Only) || o.Only == a.Home || o.Dir != "") {
		return nil, fmt.Errorf("cage: %q is not a folder in the home %s", o.Only, a.Home)
	}
	p := &Plan{Folder: o.Only}
	file := func(content []byte) string {
		p.Files = append(p.Files, content)
		return strconv.Itoa(p.firstFile() - 1 + len(p.Files))
	}
	add := func(args ...string) { p.Args = append(p.Args, args...) }

	add("--unshare-user", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try")
	add("--die-with-parent")
	if !o.Interactive {
		add("--new-session")
	}
	add("--cap-drop", "ALL")

	// The system, read-only.
	add("--ro-bind", "/usr", "/usr")
	// The mail server's own sendmail cannot work here, and Innkeeper's sends as
	// the project (ADR-0037).
	if to, err := filepath.EvalSymlinks(path.Join(root, "/usr/sbin/sendmail")); err == nil {
		if in := path.Join("/", strings.TrimPrefix(to, path.Clean(root))); strings.HasPrefix(in, "/usr/") {
			add("--ro-bind-try", Sendmail, in)
		}
	}
	for _, d := range topLinks {
		hostPath := path.Join(root, d)
		if target, err := os.Readlink(hostPath); err == nil {
			add("--symlink", target, "/"+d)
		} else if fi, err := os.Stat(hostPath); err == nil && fi.IsDir() {
			add("--ro-bind", "/"+d, "/"+d)
		}
	}
	for _, f := range etcFiles {
		add("--ro-bind-try", "/etc/"+f, "/etc/"+f)
	}
	for _, d := range shared {
		add("--ro-bind-try", d, d)
	}
	add("--file", file(Passwd(a)), "/etc/passwd")
	add("--file", file(Group(a)), "/etc/group")

	// Private kernel views and temporary directories.
	add("--proc", "/proc", "--dev", "/dev")
	add("--tmpfs", "/tmp", "--tmpfs", "/var/tmp", "--tmpfs", "/run")
	// Where many programs still look for sockets, such as Ubuntu's PHP for
	// MariaDB's.
	add("--symlink", "/run", "/var/run")
	for _, s := range sockets {
		if reachable(path.Join(root, s)) {
			add("--ro-bind-try", s, s)
		}
	}
	if to, err := os.Readlink(path.Join(root, oldSocket)); err == nil && slices.Contains(sockets, path.Dir(to)) {
		add("--symlink", to, oldSocket)
	}
	// A runtime directory of the cage's own, at the usual path, in the
	// cage's private /run. The account's real one is not shown: a systemd
	// user manager would keep its sockets there, and through them start
	// programs outside the cage (ADR-0024, decision 3).
	add("--dir", RuntimeDir(a))
	// The account's own cgroup, read-only, where tools look for their
	// limits (Node.js and Java size their heaps from memory.max; podman
	// checks the cgroup version). Other accounts' cgroups are not shown.
	add("--ro-bind-try", Slice(a), "/sys/fs/cgroup")

	// The account's home and nothing else under its parent.
	add("--tmpfs", path.Dir(a.Home))
	dir := a.Home
	bind := "--bind"
	if o.ReadOnly {
		bind = "--ro-bind"
	}
	if o.Only != "" {
		// By its handle: a path could have become a link to elsewhere by now.
		add(bind, "/proc/self/fd/3", o.Only)
		dir = o.Only
	} else {
		add(bind, a.Home, a.Home)
	}
	if a.OldHome != "" && o.Only == "" {
		if path.Dir(a.OldHome) != path.Dir(a.Home) {
			add("--tmpfs", path.Dir(a.OldHome))
		}
		add(bind, a.Home, a.OldHome)
	}
	if o.Dir != "" {
		if !InHome(a, o.Dir) {
			return nil, fmt.Errorf("cage: the folder %q is not in the home %s", o.Dir, a.Home)
		}
		dir = o.Dir
	}
	add("--chdir", dir)

	// A clean environment.
	add("--clearenv")
	env := map[string]string{}
	for k, v := range o.Env {
		if validEnvName(k) && !strings.ContainsRune(v, 0) {
			env[k] = v
		}
	}
	env["HOME"] = a.Home
	env["USER"] = a.Name
	env["LOGNAME"] = a.Name
	env["SHELL"] = a.Shell
	if env["PATH"] == "" {
		env["PATH"] = DefaultPath
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		add("--setenv", k, env[k])
	}

	add("--seccomp", file(Filter()))
	if len(cmd) == 0 {
		cmd = []string{a.Shell, "-l"}
	}
	if o.Only != "" {
		// bubblewrap passes the handle on. Through it, the command could walk out of
		// the folder, as /proc/self/fd/3/.. is outside of the cage.
		cmd = append([]string{"/bin/sh", "-c", `exec "$@" 3<&-`, "sh"}, cmd...)
	}
	add("--")
	add(cmd...)
	p.Command = cmd
	return p, nil
}

// DefaultPath is the cage's PATH, unless the caller gives one.
const DefaultPath = "/usr/local/bin:/usr/bin:/bin"

// InHome reports whether dir is the account's home or a folder in it, as a
// clean absolute path.
func InHome(a Account, dir string) bool {
	return path.IsAbs(dir) && path.Clean(dir) == dir && (dir == a.Home || strings.HasPrefix(dir, a.Home+"/"))
}

func (a Account) check() error {
	switch {
	case !validName(a.Name):
		return fmt.Errorf("cage: the account name %q is not valid", a.Name)
	case a.UID == 0 || a.GID == 0:
		return errors.New("cage: the account cannot be root")
	case !path.IsAbs(a.Home) || path.Clean(a.Home) != a.Home:
		return fmt.Errorf("cage: the home directory %q is not a clean absolute path", a.Home)
	case path.Dir(a.Home) == "/":
		return fmt.Errorf("cage: the home directory %q is at the top of the file system", a.Home)
	case account.CheckOldHome(a.Name, a.OldHome) != nil:
		return fmt.Errorf("cage: the old home %q is not one that can be shown", a.OldHome)
	case !path.IsAbs(a.Shell):
		return fmt.Errorf("cage: the shell %q is not an absolute path", a.Shell)
	}
	return nil
}

// reachable reports whether the caller can reach a path. bubblewrap's -try
// options skip a source that is missing, but stop at one the account may
// not reach, such as MySQL's socket in /var/lib/mysql, a mode 0700
// directory on Debian and Ubuntu.
func reachable(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Passwd returns the cage's /etc/passwd: root, nobody and the account.
func Passwd(a Account) []byte {
	return fmt.Appendf(nil, "root:x:0:0:root:/root:/usr/sbin/nologin\n"+
		"%s:x:%d:%d::%s:%s\n"+
		"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin\n",
		a.Name, a.UID, a.GID, a.Home, a.Shell)
}

// Group returns the cage's /etc/group: root, nogroup and the account's
// group.
func Group(a Account) []byte {
	return fmt.Appendf(nil, "root:x:0:\n%s:x:%d:\nnogroup:x:65534:\n", a.Name, a.GID)
}

func validName(n string) bool {
	if n == "" || len(n) > 32 || n[0] < 'a' || n[0] > 'z' {
		return false
	}
	for _, c := range []byte(n) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func validEnvName(k string) bool {
	if k == "" {
		return false
	}
	for i, c := range []byte(k) {
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}
