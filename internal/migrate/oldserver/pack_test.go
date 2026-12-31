// SPDX-License-Identifier: AGPL-3.0-only

package oldserver_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

const serverID = "5f3c1f0e-3a43-4d38-9d0f-2d0b63b6a001"

func carla() cpmovetest.Account {
	return cpmovetest.Account{
		User: "carla", Domain: "carla.example", Plan: "small", Owner: "root", PHP: "ea-php82", Contact: "c@else.example", Home: "/home2/carla", Addons: []string{"second.example"},
		Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 3}, {Name: "bert", Messages: 1, Quota: 1 << 28}},
		Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 20}},
		SSHKeys:   []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl carla"},
		Files: map[string]string{
			"homedir/mail/cur/1700000000.M1P1.old:2,S": "Subject: own\n\nx\n", "homedir/.autorespond/info@carla.example": "Subject: Away\n\nBack in June.\n",
			"homedir/etc/carla.example/huge": strings.Repeat("x", 1000), "homedir/public_html/odd\nname.txt": "x",
		},
	}
}

type packing struct {
	t      *testing.T
	w      *oldservertest.World
	server *oldservertest.Server
	conn   *oldserver.Conn
	stages []string
	busy   map[string]bool
}

func newPacking(t *testing.T, a cpmovetest.Account) *packing {
	t.Helper()
	p := &packing{t: t, w: &oldservertest.World{Dir: t.TempDir(), Accounts: []cpmovetest.Account{a}}, busy: map[string]bool{}}
	if err := p.w.Plant(); err != nil {
		t.Fatal(err)
	}
	p.server = oldservertest.Serve(t, p.w)
	at, private := meet(t, p.server)
	c, err := p.server.Reacher().Connect(t.Context(), at, private)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	p.conn = c
	return p
}

func (p *packing) pack(user string) (string, error) {
	p.t.Helper()
	to := p.t.TempDir()
	return to, oldserver.CPanel{}.Pack(p.t.Context(), p.conn, oldserver.Packing{
		User: user, Server: serverID, Folders: &sync.Mutex{}, To: to,
		Busy: func(f string) bool {
			was := p.busy[f]
			p.busy[f] = true
			return was
		},
		At: func(stage string, _ int64) {
			if !slices.Contains(p.stages, stage) {
				p.stages = append(p.stages, stage)
			}
		},
	})
}

// left are the folders of ours on the old server.
func (p *packing) left() []string {
	all, _ := filepath.Glob(filepath.Join(p.w.Dir, "home*", "innkeeper-*"))
	return all
}

func TestPack(t *testing.T) {
	a := carla()
	p := newPacking(t, a)
	home := filepath.Join(p.w.Dir, "home2/carla")
	if err := errors.Join(os.Symlink("/etc/passwd", filepath.Join(home, "etc", "carla.example", "link")), os.Symlink("nowhere", filepath.Join(home, "broken")), exec.Command("mkfifo", filepath.Join(home, "pipe")).Run()); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	// Something that an agent left which was cut short, and what another one works in.
	for _, n := range []string{"innkeeper-5f3c1f0e-abcdefgh", "innkeeper-5f3c1f0e-busybusy", "innkeeper-99999999-abcdefgh"} {
		if err := os.MkdirAll(filepath.Join(p.w.Dir, "home2", n, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p.busy["/home2/innkeeper-5f3c1f0e-busybusy"] = true
	to, err := p.pack("carla")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.left(); len(got) != 2 || !strings.HasSuffix(got[0], "busybusy") || !strings.HasSuffix(got[1], "99999999-abcdefgh") {
		t.Errorf("left there: %v", got)
	}
	if !slices.Equal(p.stages, []string{oldserver.StagePacking, oldserver.StageFetching}) {
		t.Errorf("stages: %v", p.stages)
	}

	got, facts, err := oldserver.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	m, contents, err := got.ReadAll(cpmove.Limits{})
	got.Close()
	if err != nil {
		t.Fatal(err)
	}
	// It is as if the home had come along.
	var b bytes.Buffer
	if err := a.Write(&b, "cpmove-carla", true); err != nil {
		t.Fatal(err)
	}
	whole, err := cpmove.Stream(&b)
	if err != nil {
		t.Fatal(err)
	}
	wantM, wantC, err := whole.ReadAll(cpmove.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	m.Items, wantM.Items = nil, nil
	for _, all := range [][]cpmove.TLS{m.TLS, wantM.TLS} { // certificates are made anew each time
		for i := range all {
			all[i].NotAfter = time.Time{}
		}
	}
	inMail := int64(0)
	for _, n := range facts.Mail {
		inMail += n.Files
	}
	if m.Home.Files != wantM.Home.Files-inMail || inMail < 5 || m.Home.Symlinks != 2 || m.Home.Special != 1 || m.Home.Bytes == 0 {
		t.Errorf("home: %+v, and in the archive %+v; mail: %+v", m.Home, wantM.Home, facts.Mail)
	}
	m.Home, wantM.Home = cpmove.Home{}, cpmove.Home{}
	if g, w := asJSON(t, m), asJSON(t, wantM); g != w {
		t.Errorf("manifest\n got %s\nwant %s", g, w)
	}
	if g, w := asJSON(t, contents), asJSON(t, wantC); g != w {
		t.Errorf("contents\n got %s\nwant %s", g, w)
	}
	if facts.Path != "/home2/carla" || !slices.Contains(facts.Top, "public_html") || !slices.Contains(facts.Top, "mail") || slices.Contains(facts.Top, "carla.example") || len(facts.Closed) > 0 || !slices.Equal(facts.Odd, []string{"pipe"}) || len(facts.Notes) > 0 {
		t.Errorf("facts: %+v", facts)
	}
	if box := facts.Mail["carla.example/info"]; box.Messages != 4 {
		t.Errorf("info's mailbox: %+v", box)
	}

	// Only what the guide says runs there, and only as the account's own user in its home.
	allowed := regexp.MustCompile(`^exec /bin/sh -c 'printf '\\''%s\\n'\\'' innkeeper-[0-9a-f]{24}; exec nice -n 19 ionice -c 3 ` + `(.*)'$`)
	var ran []string
	for _, line := range p.server.Commands() {
		f := allowed.FindStringSubmatch(line)
		if f == nil {
			t.Fatalf("ran %s", line)
		}
		ran = append(ran, regexp.MustCompile(`innkeeper-5f3c1f0e-[A-Za-z0-9]{8}`).ReplaceAllString(strings.ReplaceAll(f[1], `'\''`, "'"), "innkeeper-5f3c1f0e-X"))
	}
	want := []string{
		"'getent' 'passwd' 'carla'",
		`'runuser' '-u' 'carla' '--' 'find' '/home2/carla' '-mindepth' '1' '(' '!' '-type' 'l' '!' '-readable' '-printf' 'x%y %s %P\0' ')' '-o' '-printf' '-%y %s %P\0'`,
		`'find' '/home2' '-mindepth' '1' '-maxdepth' '1' '-type' 'd' '-name' 'innkeeper-5f3c1f0e-????????' '-printf' '%f\0'`,
		"'rm' '-rf' '--' '/home2/innkeeper-5f3c1f0e-X'",
		"'df' '-Pk' '--' '/home2'",
		"'mktemp' '-d' '/home2/innkeeper-5f3c1f0e-X'",
		"'/usr/local/cpanel/scripts/pkgacct' '--skiphomedir' '--skiplogs' '--skipbwdata' 'carla' '/home2/innkeeper-5f3c1f0e-X'",
		`'find' '/home2/innkeeper-5f3c1f0e-X' '-mindepth' '1' '-maxdepth' '1' '-type' 'f' '-size' '+0' '-printf' '%s %f\0'`,
		"'cat' '/home2/innkeeper-5f3c1f0e-X/cpmove-carla.tar.gz'",
		"'rm' '-rf' '--' '/home2/innkeeper-5f3c1f0e-X'",
		"'runuser' '-u' 'carla' '--' 'tar' '-C' '/home2/carla' '--no-recursion' '--null' '--files-from=-' '-cf' '-'",
	}
	if !slices.Equal(ran, want) {
		t.Errorf("ran\n%s\nwant\n%s", strings.Join(ran, "\n"), strings.Join(want, "\n"))
	}
}

func TestPackFails(t *testing.T) {
	p := newPacking(t, carla())
	here := func(name string) string { return filepath.Join(p.w.Dir, "usr/local/cpanel/made-up", name) }
	touch := func(name string) {
		t.Helper()
		if err := os.WriteFile(here(name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fails := func(what, user, why string) {
		t.Helper()
		_, err := p.pack(user)
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", what, err)
		}
		if got := p.left(); len(got) > 0 {
			t.Errorf("%s: left there: %v", what, got)
		}
	}
	fails("an account that is gone", "bert", "has no account bert any more")
	fails("root", "root", "the account's name is not valid")
	fails("a name that is an option", "-u", "the account's name is not valid")

	touch("broken-carla")
	fails("pkgacct is out of order", "carla", "pkgacct is out of order")
	if err := os.Remove(here("broken-carla")); err != nil {
		t.Fatal(err)
	}

	// One database could not be copied. The rest comes along, and somebody hears of it.
	touch("no-database-carla")
	to, err := p.pack("carla")
	if err != nil {
		t.Fatal(err)
	}
	a, facts, err := oldserver.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	if len(facts.Notes) != 1 || !strings.Contains(facts.Notes[0], "could not copy all of the databases") {
		t.Errorf("notes: %q", facts.Notes)
	}
	if err := os.Remove(here("no-database-carla")); err != nil {
		t.Fatal(err)
	}

	// Its list of users says something odd.
	for home, why := range map[string]string{"/": "where Innkeeper does not look", "/etc": "where Innkeeper does not look", "/home2/../etc/x y": "where Innkeeper does not look", "carla": "where Innkeeper does not look"} {
		if err := os.WriteFile(filepath.Join(p.w.Dir, "etc/passwd"), []byte("carla:x:1001:1001::"+home+":/bin/sh\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fails("the home "+home, "carla", why)
	}
	if err := os.WriteFile(filepath.Join(p.w.Dir, "etc/passwd"), []byte("carla:x:0:0::/home2/carla:/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fails("another root", "carla", "is no account of a customer's")
}

// What a home's own user cannot read does not come along, and is named.
func TestPackClosed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	p := newPacking(t, carla())
	home := filepath.Join(p.w.Dir, "home2/carla")
	if err := errors.Join(os.Chmod(filepath.Join(home, "public_html/config.php"), 0), os.Mkdir(filepath.Join(home, "closed"), 0)); err != nil {
		t.Fatal(err)
	}
	to, err := p.pack("carla")
	if err != nil {
		t.Fatal(err)
	}
	a, facts, err := oldserver.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	slices.Sort(facts.Closed)
	if !slices.Equal(facts.Closed, []string{"closed", "public_html/config.php"}) {
		t.Errorf("closed: %q", facts.Closed)
	}
}

func TestSender(t *testing.T) {
	for _, c := range []struct {
		name, from, word string
		ok               bool
	}{
		{"carla", "/home2/carla", "-lHtpre.iLsfxCIvu", true},
		{"carla", "/home2/carla/mail/a b's", "-ltre.LsfxC", true},
		{"root", "/home2/carla", "-re.iLsfxCIvu", false},
		{"carla", "/home2/carla/../bert", "-re.iLsfxCIvu", false},
		{"carla", "home2", "-re.iLsfxCIvu", false},
		{"carla", "/home2/carla", "--remove-source-files", false},
		{"carla", "/home2/carla", "-Lre.iLsfxCIvu", false},
		{"carla", "/home2/carla", "-re.iLsfxCIvu --log-file=x", false},
		{"carla", "/home2/carla", "", false},
	} {
		got, err := oldserver.Sender(c.name, c.from, c.word)
		if (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
		if c.ok && !slices.Equal(got.Argv, []string{"runuser", "-u", c.name, "--", "rsync", "--server", "--sender", c.word, "--timeout=900", ".", c.from + "/"}) {
			t.Errorf("%+v: %q", c, got.Argv)
		}
	}
}

// stopped is a runner that stops what goes on when pkgacct begins.
type stopped struct {
	oldserver.Runner
	stop context.CancelFunc
}

func (s stopped) Run(ctx context.Context, c oldserver.Command, in io.Reader, out io.Writer) error {
	if strings.HasSuffix(c.Argv[0], "pkgacct") {
		s.stop()
	}
	return s.Runner.Run(ctx, c, in, out)
}

// Somebody who gives up while an account is packed leaves nothing there.
func TestPackStopped(t *testing.T) {
	p := newPacking(t, carla())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := oldserver.CPanel{}.Pack(ctx, stopped{p.conn, cancel}, oldserver.Packing{User: "carla", Server: serverID, Folders: &sync.Mutex{}, To: t.TempDir(), Busy: func(string) bool { return false }, At: func(string, int64) {}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if got := p.left(); len(got) > 0 {
		t.Errorf("left there: %v", got)
	}
}

// meets is a runner that waits after it made a folder, until another one has looked for folders or has had the time to.
type meets struct {
	oldserver.Runner
	made   chan struct{}
	looked chan struct{}
}

func (m meets) Run(ctx context.Context, c oldserver.Command, in io.Reader, out io.Writer) error {
	err := m.Runner.Run(ctx, c, in, out)
	switch {
	case c.Argv[0] == "mktemp" && m.made != nil:
		close(m.made)
		select {
		case <-m.looked:
		case <-time.After(500 * time.Millisecond):
		}
	case c.Argv[0] == "rm" && m.made == nil:
		close(m.looked)
	}
	return err
}

// TestPackTogether: a folder that was just made is not taken for one that was left behind.
func TestPackTogether(t *testing.T) {
	a, b := carla(), carla()
	b.User, b.Domain = "berta", "berta.example"
	p := newPacking(t, a)
	p.w.Accounts = append(p.w.Accounts, b)
	if err := p.w.Plant(); err != nil {
		t.Fatal(err)
	}
	var mu, folders sync.Mutex
	busy := func(f string) bool {
		mu.Lock()
		defer mu.Unlock()
		was := p.busy[f]
		p.busy[f] = true
		return was
	}
	made, looked := make(chan struct{}), make(chan struct{})
	pack := func(user string, m meets) error {
		return oldserver.CPanel{}.Pack(t.Context(), m, oldserver.Packing{User: user, Server: serverID, Folders: &folders, To: t.TempDir(), Busy: busy, At: func(string, int64) {}})
	}
	first := make(chan error, 1)
	go func() { first <- pack("carla", meets{p.conn, made, looked}) }()
	<-made
	if err := pack("berta", meets{p.conn, nil, looked}); err != nil {
		t.Error(err)
	}
	if err := <-first; err != nil {
		t.Error(err)
	}
	if got := p.left(); len(got) > 0 {
		t.Errorf("left there: %v", got)
	}
}

// goes is an old server on which a folder goes while find looks for those left behind.
type goes struct {
	oldserver.Runner
	status int
}

func (g goes) Run(ctx context.Context, c oldserver.Command, in io.Reader, out io.Writer) error {
	err := g.Runner.Run(ctx, c, in, out)
	if err == nil && c.Argv[0] == "find" && slices.Contains(c.Argv, "d") {
		return &oldserver.FailedError{Program: "find", Status: g.status, Said: "find: '/home2/innkeeper-5f3c1f0e-goneaway': No such file or directory"}
	}
	return err
}

// TestPackWhileOthersGo: what another account's work takes away meanwhile stops nobody, and
// what was left behind goes all the same.
func TestPackWhileOthersGo(t *testing.T) {
	for status, comes := range map[int]bool{1: true, 127: false} {
		p := newPacking(t, carla())
		if err := os.MkdirAll(filepath.Join(p.w.Dir, "home2/innkeeper-5f3c1f0e-abcdefgh/x"), 0o700); err != nil {
			t.Fatal(err)
		}
		err := oldserver.CPanel{}.Pack(t.Context(), goes{p.conn, status}, oldserver.Packing{User: "carla", Server: serverID, Folders: &sync.Mutex{}, To: t.TempDir(), Busy: func(string) bool { return false }, At: func(string, int64) {}})
		if (err == nil) != comes || (len(p.left()) == 0) != comes {
			t.Errorf("with status %d: %v; left there: %v", status, err, p.left())
		}
	}
}

// nearlyFull is an old server that says how little space it has, in KiB.
type nearlyFull struct {
	oldserver.Runner
	free string
	ran  []string
}

func (n *nearlyFull) Run(ctx context.Context, c oldserver.Command, in io.Reader, out io.Writer) error {
	if c.Argv[0] == "df" {
		_, err := io.WriteString(out, "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 100000000 98000000 "+n.free+" 98% /home2\n")
		return err
	}
	n.ran = append(n.ran, path.Base(c.Argv[0]))
	return n.Runner.Run(ctx, c, in, out)
}

// TestPackLeavesRoom packs nothing where the old server's own sites need the space.
func TestPackLeavesRoom(t *testing.T) {
	p := newPacking(t, carla())
	for free, want := range map[string]error{"2097151": oldserver.ErrFull, "0": oldserver.ErrFull, "2097152": nil} {
		n := &nearlyFull{Runner: p.conn, free: free}
		err := oldserver.CPanel{}.Pack(t.Context(), n, oldserver.Packing{User: "carla", Server: serverID, Folders: &sync.Mutex{}, To: t.TempDir(), Busy: func(string) bool { return false }, At: func(string, int64) {}})
		if !errors.Is(err, want) || slices.Contains(n.ran, "pkgacct") != (want == nil) || slices.Contains(n.ran, "mktemp") != (want == nil) {
			t.Errorf("with %s KiB: %v; it ran %v", free, err, n.ran)
		}
	}
}
