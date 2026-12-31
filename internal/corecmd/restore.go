// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/backups"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/rebuild"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// restoreStep is the half of `restore` that it runs as the control plane's own
// user, who alone may use the database.
const restoreStep = "restore-database"

type restoreOptions struct {
	kit, repository, region, accessKey, secretFile string
	panelCert, panelKey                            string
	yes, withoutCopy, detach, follow               bool
}

func (r *restoreOptions) flags(fs *flag.FlagSet) {
	fs.StringVar(&r.kit, "kit", "", "restore: file with the recovery kit, or - for standard input; without it, what is needed is asked for")
	fs.StringVar(&r.repository, "repository", "", "restore: where the backups are now, if that is another place than the kit says: a directory, or the address of Innkeeper's own backup")
	fs.StringVar(&r.accessKey, "s3-access-key", "", "restore: access key ID of the bucket, if it is another than the kit says")
	fs.StringVar(&r.secretFile, "s3-secret-file", "", "restore: file holding the secret key of the bucket's access key")
	fs.StringVar(&r.region, "s3-region", "", "restore: region of the bucket, if the kit does not say it")
	fs.StringVar(&r.panelCert, "panel-cert", "", "restore: file with a new certificate for the panel, with its chain")
	fs.StringVar(&r.panelKey, "panel-key", "", "restore: file with its private key")
	fs.BoolVar(&r.yes, "yes", false, "restore: go on without asking")
	fs.BoolVar(&r.withoutCopy, "without-copy", false, "restore: replace Innkeeper's database even if it cannot be copied first, as when it is damaged")
	fs.BoolVar(&r.detach, "detach", false, "restore: end once Innkeeper runs; the projects come back by themselves")
	fs.BoolVar(&r.follow, "follow", false, "restore: do nothing, but say how the projects come back")
}

// restore puts Innkeeper back from its own backup.
func restore(ctx context.Context, o options, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "innkeeper-core:", err)
		return 1
	}
	r := o.restore
	if (r.panelCert == "") != (r.panelKey == "") {
		fmt.Fprintln(stderr, "innkeeper-core: --panel-cert and --panel-key go together")
		return 2
	}
	if os.Geteuid() != 0 {
		return fail(errors.New("restore must run as root: sudo innkeeper-core restore …"))
	}
	if _, err := os.Stat(agentProgram); err != nil {
		return fail(errors.New("the innkeeper-agent package is missing: install Innkeeper first, with its installer"))
	}
	// It goes on without its terminal, such as after a lost SSH connection:
	// as far as after Ctrl+C.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	sys := &server{o: o}
	follow := func() int {
		if err := sys.step(ctx, nil, stdout, "--follow"); err != nil && ctx.Err() == nil {
			return fail(fmt.Errorf("the console shows how the projects come back; it could not be found out here: %w", err))
		}
		return 0
	}
	if r.follow {
		return follow()
	}
	opts := rebuild.Options{
		Address: r.repository, Region: r.region, AccessKeyID: r.accessKey, PanelCert: r.panelCert, PanelKey: r.panelKey, Yes: r.yes, WithoutCopy: r.withoutCopy,
		KeyFile: o.keyFile, EnvFile: o.envFile, DatabaseURL: o.databaseURL, AgentListen: o.agentListen,
	}
	if r.kit != "" {
		text, err := readInput(r.kit, os.Stdin)
		if err != nil {
			return fail(fmt.Errorf("read the recovery kit: %w", err))
		}
		if opts.Kit = ownbackup.ParseKit(string(text)); opts.Kit.Key == "" {
			return fail(fmt.Errorf("%s has no recovery key: is it the recovery kit?", r.kit))
		}
	}
	if r.secretFile != "" {
		var err error
		if opts.Secret, err = readSecret(r.secretFile); err != nil {
			return fail(fmt.Errorf("read the bucket's secret key: %w", err))
		}
	}
	host := backup.NewHost((&runtimes.Manager{Root: "/"}).EnsureTool)
	host.Beside = true
	c := &rebuild.Command{Options: opts, Reader: reader{host}, System: sys, Root: "/", Out: stdout, Version: version.Version}
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		defer func() { _ = tty.Close() }()
		c.Ask = func(question string, hidden bool) (string, error) { return askOn(ctx, tty, question, hidden) }
	}
	if err := c.Run(ctx); err != nil {
		return fail(err)
	}
	if r.detach {
		return 0
	}
	fmt.Fprintln(stdout)
	return follow()
}

// askOn asks on a terminal, until ctx ends.
func askOn(ctx context.Context, tty *os.File, question string, hidden bool) (string, error) {
	fmt.Fprintf(tty, "%s: ", question)
	if hidden {
		fd := int(tty.Fd()) //nolint:gosec // a file's number
		before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err != nil {
			return "", err
		}
		quiet := *before
		quiet.Lflag &^= unix.ECHO
		if err := unix.IoctlSetTermios(fd, unix.TCSETS, &quiet); err != nil {
			return "", err
		}
		defer func() {
			_ = unix.IoctlSetTermios(fd, unix.TCSETS, before)
			fmt.Fprintln(tty) // the one that was typed was not shown either
		}()
	}
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := readLine(tty)
		got <- answer{line, err}
	}()
	select {
	case a := <-got:
		return a.line, a.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// readLine reads one line, and nothing of the next.
func readLine(r io.Reader) (string, error) {
	var line []byte
	for one := make([]byte, 1); ; {
		n, err := r.Read(one)
		if n == 1 && one[0] != '\n' {
			line = append(line, one[0])
			continue
		}
		if err != nil && (len(line) == 0 || !errors.Is(err, io.EOF)) {
			return "", err
		}
		return string(line), nil
	}
}

// reader is a backup.Host for a restore.
type reader struct{ *backup.Host }

func (r reader) Folder(ctx context.Context, src backup.Source, name string, w io.Writer) error {
	from, err := r.Reader(src)
	if err != nil {
		return err
	}
	return from.CopyFolder(ctx, name, backup.Tar, w)
}

// agentProgram is innkeeperd, which knows what the agent has on the server.
const agentProgram = "/usr/bin/innkeeperd"

// server is the server that the command runs on.
type server struct{ o options }

func (s *server) Look(ctx context.Context) (ownbackup.Present, error) {
	var p ownbackup.Present
	out, err := output(ctx, nil, agentProgram, "rebuild", "look")
	if err == nil {
		err = json.Unmarshal(out, &p)
	}
	return p, err
}

func (s *server) TakeIdentity(ctx context.Context, id ownbackup.Identity) error {
	b, err := json.Marshal(id)
	if err == nil {
		_, err = output(ctx, bytes.NewReader(b), agentProgram, "rebuild", "identity")
	}
	return err
}

func (s *server) Systemctl(ctx context.Context, args ...string) error {
	_, err := output(ctx, nil, "/usr/bin/systemctl", args...)
	return err
}

// output runs a program, and returns what it printed. If it fails, the error is
// what it said.
func output(ctx context.Context, stdin io.Reader, program string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // no shell, and our own programs
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ctrl+C is ours to handle
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			err = errors.New(said)
		}
		return nil, fmt.Errorf("%s %s: %w", program, strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

// coreUser is the control plane's, from the innkeeper package.
const coreUser = "innkeeper"

func (s *server) Owner() (uid, gid int, err error) {
	u, err := user.Lookup(coreUser)
	if err != nil {
		return 0, 0, fmt.Errorf("the %s user is missing: install the innkeeper package again", coreUser)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	return uid, gid, errors.Join(err1, err2)
}

func (s *server) Chown(name string, uid, gid int) error { return os.Lchown(name, uid, gid) }

func (s *server) Addresses() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

func (s *server) Answers(ctx context.Context, port string) bool {
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return false
	}
	return c.Close() == nil
}

func (s *server) Database(ctx context.Context, order rebuild.Order) (rebuild.Done, error) {
	var done rebuild.Done
	b, err := json.Marshal(order)
	if err != nil {
		return done, err
	}
	var out bytes.Buffer
	err = s.step(ctx, bytes.NewReader(b), &out)
	// It says what it did even if it could not do all of it.
	if bad := json.Unmarshal(out.Bytes(), &done); err == nil {
		err = bad
	}
	return done, err
}

// step runs this program again, as the control plane's user.
func (s *server) step(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	uid, gid, err := s.Owner()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, self, append([]string{restoreStep, "--env-file", s.o.envFile, "--log-level", "error"}, args...)...) //nolint:gosec // this very program
	cmd.Dir = "/"
	// This server's own, whatever its settings say. Others see a program's
	// arguments, but not its environment.
	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "TZ=" + os.Getenv("TZ"), "HOME=/",
		"INNKEEPER_DATABASE_URL=" + s.o.databaseURL, "INNKEEPER_KEY_FILE=" + s.o.keyFile,
	}
	if os.Getenv("TZ") == "" {
		cmd.Env = append(cmd.Env[:2], cmd.Env[3:]...) // empty would be UTC
	}
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}} //nolint:gosec // IDs
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			return errors.New(said)
		}
		return err
	}
	return nil
}

// restoreDatabase does what restore asks of the database, as the control plane's
// user.
func restoreDatabase(ctx context.Context, o options, log *slog.Logger, stdin io.Reader, stdout io.Writer) int {
	var err error
	if o.restore.follow {
		err = followProjects(ctx, o, log, stdout)
	} else {
		var order rebuild.Order
		if err = json.NewDecoder(stdin).Decode(&order); err == nil {
			var done rebuild.Done
			err = putDatabaseBack(ctx, o, log, order, &done)
			err = errors.Join(err, json.NewEncoder(stdout).Encode(done))
		}
	}
	if err != nil {
		// Only the message: restore shows it to people.
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func putDatabaseBack(ctx context.Context, o options, log *slog.Logger, order rebuild.Order, done *rebuild.Done) error {
	keyring, err := secrets.Load(o.keyFile)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, o.databaseURL)
	if err != nil {
		return err
	}
	done.Copy, err = st.CopyBeforeRestore(ctx, o.databaseURL, order.Copies, time.Now())
	st.Close()
	if err != nil && !order.WithoutCopy {
		return fmt.Errorf("it could not be copied first. To replace it without a copy, add --without-copy. This is why: %w", err)
	}
	done.Replaced = true
	if err := store.Load(ctx, o.databaseURL, order.Dump); err != nil {
		return err
	}
	if st, err = openStore(ctx, o, log); err != nil {
		return err
	}
	defer st.Close()
	all, err := newServices(ctx, o, st, brands.NewBook(st, o.publicURL, log), keyring, log)
	if err != nil {
		return err
	}
	made, err := all.backups.Rebuild(ctx, all.nodes, all.setup, order.Rebuild)
	if err != nil {
		return err
	}
	if made.Key != nil {
		key, err := x509.MarshalPKCS8PrivateKey(made.Key)
		if err != nil {
			return err
		}
		done.Identity = ownbackup.Identity{NodeID: order.Rebuild.Server.String(), CA: all.nodes.CA().Raw, Certificate: made.Certificate.Raw, Key: key}
	}
	done.Projects, done.Addresses, done.Servers, done.BillingHeld = made.Projects, made.Addresses, made.Servers, made.BillingHeld
	return nil
}

const (
	// followEvery is how often the projects are looked at, and stillEvery how
	// often it says that it goes on.
	followEvery = 2 * time.Second
	stillEvery  = time.Minute
)

// followProjects says how the projects come back, until all that can has.
func followProjects(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) error {
	st, err := store.Open(ctx, o.databaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	return follow(ctx, backups.New(st, backups.Config{}, log).Returning, stdout, followEvery, stillEvery)
}

func follow(ctx context.Context, returning func(context.Context) ([]backups.Returning, error), stdout io.Writer, every, still time.Duration) error {
	waits := map[string]bool{}
	closed := map[string]bool{}
	said := time.Now()
	for first := true; ; first = false {
		list, err := returning(ctx)
		if err != nil {
			return err
		}
		now := map[string]bool{}
		for _, p := range list {
			if !p.Done {
				now[p.Name] = true
			} else if !closed[p.Name] {
				closed[p.Name] = true
				fmt.Fprintf(stdout, "%s  %s stays closed: %s\n", time.Now().Format(time.TimeOnly), p.Name, p.Problem)
				said = time.Now()
			}
		}
		if first && len(now) > 0 {
			fmt.Fprintf(stdout, "%s First, this server gets what is needed, which takes a few minutes.\n"+
				"You can leave this with Ctrl+C: it goes on by itself, and the console shows how far it is.\n\n", comeBack(len(now)))
		}
		for name := range waits {
			if !now[name] && !closed[name] {
				fmt.Fprintf(stdout, "%s  %s is back\n", time.Now().Format(time.TimeOnly), name)
				said = time.Now()
			}
		}
		waits = now
		if len(waits) == 0 {
			break
		}
		if time.Since(said) > still {
			fmt.Fprintf(stdout, "%s  … %d to go\n", time.Now().Format(time.TimeOnly), len(waits))
			said = time.Now()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
	if len(closed) > 0 {
		fmt.Fprintln(stdout, "\nThe projects that stay closed wait for you in the Customer panel: try again there, or let them run as they are.")
		return nil
	}
	fmt.Fprintln(stdout, "All projects are there.")
	return nil
}

func comeBack(n int) string {
	if n == 1 {
		return "One project comes back now."
	}
	return fmt.Sprintf("%d projects come back now, one after the other.", n)
}

const loadCopyCommand = "load-copy"

// loadCopy puts the database back into the state of one of the copies that are
// made before updates and restores. A control plane that runs would not notice.
func loadCopy(ctx context.Context, o options, stdout, stderr io.Writer) int {
	err := noneConnected(ctx, o.databaseURL)
	if err == nil {
		err = store.Load(ctx, o.databaseURL, o.copyFile)
	}
	if err != nil {
		fmt.Fprintln(stderr, "innkeeper-core:", err)
		return 1
	}
	fmt.Fprintf(stdout, "The database is as it was in %s.\n", filepath.Base(o.copyFile))
	held, err := holdBilling(ctx, o)
	if err != nil {
		fmt.Fprintln(stderr, "innkeeper-core: turn automatic billing off:", err)
		return 1
	}
	if held {
		fmt.Fprintln(stdout, "It does not know the bills since. So they no longer come by themselves, and the shop is closed: see Bills → Renewals.")
	}
	return 0
}

// freshCopy is how old a copy may be so that no bill was sent since: an update that did not
// go well puts it back after a few minutes, and billing waits longer than that.
const freshCopy = 15 * time.Minute

// holdBilling turns automatic billing off in a database that was put back from an older
// copy. It would send the bills since then again. Nor is anything fetched from old servers
// by itself any more: projects may have gone live since.
func holdBilling(ctx context.Context, o options) (bool, error) {
	info, err := os.Stat(o.copyFile)
	if err != nil || time.Since(info.ModTime()) < freshCopy {
		return false, err
	}
	st, err := store.Open(ctx, o.databaseURL)
	if err != nil {
		return false, err
	}
	defer st.Close()
	if err := st.Queries().HoldMoves(ctx); err != nil && !store.IsUnknownToSchema(err) {
		return false, err
	}
	held, err := billing.Hold(ctx, st.Queries(), info.ModTime())
	if store.IsUnknownToSchema(err) {
		return false, nil // it is from before there were bills
	}
	if err != nil {
		return false, err
	}
	if err := billing.Missed(ctx, st.Queries(), info.ModTime()); err != nil && !store.IsUnknownToSchema(err) {
		return false, err
	}
	return held, nil
}

// noneConnected returns an error while a control plane uses the database. One
// that has just stopped gets a moment.
func noneConnected(ctx context.Context, url string) error {
	st, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer st.Close()
	for range 10 {
		n, err := st.Others(ctx)
		if err != nil || n == 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errors.New("the control plane still runs: stop it first, with systemctl stop innkeeper-core")
}
