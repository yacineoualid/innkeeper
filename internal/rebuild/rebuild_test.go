// SPDX-License-Identifier: AGPL-3.0-only

package rebuild

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/backups"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/pki"
)

const (
	repoID   = "11111111-0000-4000-8000-000000000001"
	serverID = "22222222-0000-4000-8000-000000000001"
	otherID  = "22222222-0000-4000-8000-000000000002"
	aliceID  = "33333333-0000-4000-8000-000000000001"
	bobID    = "33333333-0000-4000-8000-000000000002"
	carolID  = "33333333-0000-4000-8000-000000000003"
	daveID   = "33333333-0000-4000-8000-000000000004"
)

var (
	ownSnapshot = strings.Repeat("a", 64)
	backupID    = uuid.NewString()
	madeAt      = time.Date(2026, 12, 23, 5, 30, 0, 0, time.Local)
)

// machine is a server with a place for backups, and what the command does to it.
type machine struct {
	t       *testing.T
	root    string
	key     string
	present ownbackup.Present
	// files are what the backup of Innkeeper itself has.
	files     map[string]string
	links     map[string]string
	snapshots map[string][]backup.Snapshot // by repository
	broken    map[string]error
	mu        sync.Mutex
	asked     []backup.Source
	calls     []string
	order     Order
	done      Done
	identity  ownbackup.Identity
	port      string // that it was asked to answer on
	fails     error
	stop      func()         // for each systemctl
	owners    map[string]int // gid by path
	addresses []netip.Addr
}

func (m *machine) EnsureTool(context.Context) error { return nil }

func (m *machine) Snapshots(_ context.Context, src backup.Source) ([]backup.Snapshot, error) {
	m.mu.Lock() // repositories are read side by side
	defer m.mu.Unlock()
	m.asked = append(m.asked, src)
	if err := m.broken[src.Repository]; err != nil {
		return nil, err
	}
	if src.Account == backup.Own && src.Password != m.key {
		return nil, errors.New("Could not read from the backup: it was made with another password")
	}
	return m.snapshots[src.Repository], nil
}

func (m *machine) HasBackups(dir string) bool {
	_, err := os.Stat(filepath.Join(m.root, dir, ".innkeeper-backups"))
	return err == nil
}

func (m *machine) Folder(_ context.Context, src backup.Source, name string, w io.Writer) error {
	if src.Snapshot != ownSnapshot || name != "/innkeeper" {
		m.t.Errorf("read %s of %s", name, src.Snapshot)
	}
	a := tar.NewWriter(w)
	folders := map[string]bool{".": true}
	var folder func(string)
	folder = func(d string) {
		if !folders[d] {
			folder(path.Dir(d))
			folders[d] = true
			_ = a.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: 0o700})
		}
	}
	for name, body := range m.files {
		folder(path.Dir(name))
		if err := a.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			return err
		}
		if _, err := io.WriteString(a, body); err != nil {
			return err
		}
	}
	for name, to := range m.links {
		folder(path.Dir(name))
		if err := a.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: to}); err != nil {
			return err
		}
	}
	return a.Close()
}

func (m *machine) Look(context.Context) (ownbackup.Present, error) { return m.present, nil }

func (m *machine) TakeIdentity(_ context.Context, id ownbackup.Identity) error {
	m.calls, m.identity = append(m.calls, "identity"), id
	return nil
}

func (m *machine) Database(_ context.Context, o Order) (Done, error) {
	m.calls, m.order = append(m.calls, "database"), o
	if b, err := os.ReadFile(o.Dump); err != nil || string(b) != "the dump" {
		m.t.Errorf("the dump: %q, %v", b, err)
	}
	return m.done, m.fails
}

func (m *machine) Owner() (uid, gid int, err error) { return 990, 989, nil }

func (m *machine) Chown(name string, uid, gid int) error {
	m.owners[strings.TrimPrefix(name, m.root)] = uid*1000 + gid
	return nil
}

func (m *machine) Systemctl(ctx context.Context, args ...string) error {
	if m.stop != nil {
		m.stop()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.calls = append(m.calls, strings.ReplaceAll(strings.Join(args, " "), ".service", ""))
	return nil
}

func (m *machine) Addresses() []netip.Addr { return m.addresses }

func (m *machine) Answers(_ context.Context, port string) bool {
	m.port = port
	return true
}

func (m *machine) write(name, body string) {
	m.t.Helper()
	name = filepath.Join(m.root, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o755), os.WriteFile(name, []byte(body), 0o600)); err != nil { //nolint:gosec // a test's
		m.t.Fatal(err)
	}
}

func (m *machine) read(name string) string {
	m.t.Helper()
	b, err := os.ReadFile(filepath.Join(m.root, name)) //nolint:gosec // a test's
	if err != nil {
		m.t.Fatal(err)
	}
	return string(b)
}

// about sets what the backup says of the installation.
func (m *machine) about(change func(*ownbackup.Installation)) {
	m.t.Helper()
	i := ownbackup.Installation{
		Format: 1, Innkeeper: "0.3.0", Database: 27, PublicURL: "https://panel.example.com:8443", Server: "web1", ServerID: serverID, MadeAt: madeAt,
		Repository: "/srv/old/control-plane/" + repoID,
		Projects: []ownbackup.Project{
			{ID: aliceID, Name: "alice", UID: 100001, ServerID: serverID},
			{ID: bobID, Name: "bob", UID: 100002, ServerID: serverID},
			{ID: carolID, Name: "carol", UID: 100003, ServerID: otherID},
			{ID: daveID, Name: "dave", UID: 100004, ServerID: serverID},
		},
	}
	if change != nil {
		change(&i)
	}
	b, err := json.Marshal(i)
	if err != nil {
		m.t.Fatal(err)
	}
	m.files["installation.json"] = string(b)
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	m := &machine{
		t: t, root: t.TempDir(), key: ownbackup.NewKey(), broken: map[string]error{}, links: map[string]string{}, owners: map[string]int{},
		addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("8.8.4.4")},
		snapshots: map[string][]backup.Snapshot{
			repoID:  {{ID: ownSnapshot, Backup: backupID, Nightly: true, At: madeAt, EndedAt: madeAt}, {ID: strings.Repeat("b", 64), Backup: uuid.NewString(), At: madeAt.Add(-24 * time.Hour)}},
			aliceID: {{ID: strings.Repeat("c", 64), Backup: uuid.NewString(), At: madeAt.Add(8 * time.Hour), EndedAt: madeAt.Add(8 * time.Hour), Files: 3}},
			carolID: {},
		},
		done: Done{Identity: ownbackup.Identity{NodeID: serverID, Key: []byte("a key")}},
	}
	m.files = map[string]string{
		"database.dump": "the dump", "kek": "the old key", "README.txt": "x", "agent/node.pem": "x",
		"etc/core.env":                 "# Settings\nINNKEEPER_PUBLIC_URL=https://panel.example.com:8443\nINNKEEPER_DATABASE_URL=postgres://elsewhere\nINNKEEPER_AGENT_ADDRESS='1.2.3.4:8444'\n",
		"etc/edge.env":                 "ROOT=/etc/innkeeper/test-ca.pem\n",
		"etc/test-ca.pem":              "a certificate",
		"etc/processes/alice/web.json": "the agent's",
		"repositories.json": fmt.Sprintf(`{"format":1,"repositories":[
			{"project":"alice","project_id":%q,"repository":"/srv/old/projects/%s","password":"pa"},
			{"project":"bob","project_id":%q,"repository":"/srv/gone/projects/%s","password":"pb"},
			{"project":"carol","project_id":%q,"repository":"/srv/old/projects/%s","password":"pc"},
			{"project":"old","project_id":"44444444-0000-4000-8000-000000000001","removed":true,"repository":"/srv/old/projects/44444444-0000-4000-8000-000000000001","password":"po"}
		]}`, aliceID, aliceID, bobID, bobID, carolID, carolID),
	}
	m.about(nil)
	if err := os.MkdirAll(filepath.Join(m.root, "/srv/old/control-plane", repoID), 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	m.write("/etc/innkeeper/core.env", "INNKEEPER_AGENT_ADDRESS=8.8.4.4:8444\n")
	m.write("/var/lib/innkeeper/core/kek", "the new key")
	return m
}

func (m *machine) command(change func(*Command)) (*Command, *bytes.Buffer) {
	out := &bytes.Buffer{}
	c := &Command{
		Options: Options{
			Kit: ownbackup.Kit{Key: m.key, Repository: "/srv/old/control-plane/" + repoID}, Yes: true,
			KeyFile: "/var/lib/innkeeper/core/kek", EnvFile: "/etc/innkeeper/core.env", AgentListen: ":8444",
		},
		Reader: m, System: m, Root: m.root, Out: out, Newest: 27, Version: "0.4.0",
	}
	if change != nil {
		change(c)
	}
	return c, out
}

// TestNameOfTheOldAddress: a name of the free service leads to the address of
// the server that is gone.
func TestNameOfTheOldAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		url     string
		changed bool
		want    string
	}{
		"another address": {"https://panel.1-2-3-4.sslip.io", true, "so the panel needs a new one, and you a new passkey"},
		"the same":        {"https://panel.1-2-3-4.sslip.io", false, "Sign in there with your passkey, as before."},
		"one's own":       {"https://panel.example.com", true, "Sign in there with your passkey, as before."},
	} {
		m := newMachine(t)
		c, out := m.command(nil)
		c.about.PublicURL = tc.url
		done := Done{}
		if tc.changed {
			done.Addresses = [][2]string{{"1.2.3.4", "8.8.4.4"}}
		}
		c.report(&plan{order: Order{Rebuild: backups.Rebuild{Own: []backups.FoundBackup{{At: time.Now()}}}}}, done)
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s: %s", name, out)
		}
	}
}

const allCalls = "stop innkeeper-core innkeeperd; database; identity; enable --now innkeeper-core; enable --now innkeeper-edge; restart innkeeper-edge; enable --now innkeeperd"

func TestNewServer(t *testing.T) {
	m := newMachine(t)
	m.done.Servers = []string{"web2"}
	m.done.Addresses = [][2]string{{"1.2.3.4", "8.8.4.4"}}
	c, out := m.command(nil)
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.calls, "; "); got != allCalls {
		t.Errorf("it did %s", got)
	}
	r := m.order.Rebuild
	if r.Server.String() != serverID || !r.New || len(r.Here) != 0 || r.Repository.String() != repoID || r.Place.Directory != "/srv/old" || r.Backup.String() != backupID || len(r.Own) != 2 ||
		len(r.Projects) != 2 || r.Projects[uuid.MustParse(aliceID)][0].Files != 3 || r.Projects[uuid.MustParse(carolID)] == nil || len(r.Directories) != 0 || len(r.Addresses) != 2 {
		t.Errorf("the order is %+v", r)
	}
	if m.order.Copies != "/var/lib/innkeeper/core/copies" {
		t.Errorf("copies go to %s", m.order.Copies)
	}
	if m.identity.Address != "127.0.0.1:8444" || m.identity.NodeID != serverID || m.port != "8444" {
		t.Errorf("the identity is %+v, and the port %s", m.identity, m.port)
	}
	// The settings are the backup's, but for what is this server's; the agent's
	// files are not touched.
	if got, want := m.read("/etc/innkeeper/core.env"), "# Settings\nINNKEEPER_PUBLIC_URL=https://panel.example.com:8443\nINNKEEPER_AGENT_ADDRESS=8.8.4.4:8444\n"; got != want {
		t.Errorf("the settings are\n%s\nwant\n%s", got, want)
	}
	if m.read("/etc/innkeeper/edge.env") != "ROOT=/etc/innkeeper/test-ca.pem\n" || m.owners["/etc/innkeeper/core.env"] != 989 {
		t.Errorf("the edge's settings, or whose they are: %v", m.owners)
	}
	// The edge reads that file as its own user.
	if fi, err := os.Stat(m.root + "/etc/innkeeper/test-ca.pem"); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("the test CA's certificate: %v, %v", fi, err)
	}
	if _, err := os.Stat(m.root + "/etc/innkeeper/processes"); err == nil {
		t.Error("the agent's files came back")
	}
	if m.read("/var/lib/innkeeper/core/kek") != "the old key" || m.read("/var/lib/innkeeper/core/kek.before-restore") != "the new key" || m.owners["/var/lib/innkeeper/core/kek"] != 990989 {
		t.Error("the key is not the backup's")
	}
	if _, err := os.Stat(m.root + workDir); err == nil {
		t.Error("the backup's secrets stayed on the disk")
	}
	for _, want := range []string{
		"  alice  23 December 2026, 13:30\n", "  bob    there is no backup of it that can be opened: it comes back empty, and stays closed\n", "  dave   there is no backup of it", "As it was    on 23 December 2026, 05:30, on the server web1",
		"This server's address is 8.8.4.4; it was 1.2.3.4.", "The other servers (web2)", "Make sure that the old server is off",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "carol") || strings.Contains(out.String(), m.key) {
		t.Errorf("it says too much:\n%s", out)
	}
}

func TestSameServer(t *testing.T) {
	m := newMachine(t)
	m.present = ownbackup.Present{NodeID: serverID, Accounts: []ownbackup.PresentAccount{
		{Name: "alice", UID: 100001}, {Name: "bob", UID: 100002, Held: true}, {Name: "later", UID: 100009},
	}}
	m.write("/var/lib/innkeeper/core/kek", "the old key")
	m.present.Certificate, m.done.Identity, m.done.BillingHeld = []byte("a certificate"), ownbackup.Identity{}, true
	c, out := m.command(nil)
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if string(m.order.Rebuild.Certificate) != "a certificate" || slices.Contains(m.calls, "identity") {
		t.Errorf("the server does not keep its identity: %q", m.calls)
	}
	// Bob's data was still to come back, and dave was removed since.
	if r := m.order.Rebuild; r.New || !slices.Equal(r.Here, []uuid.UUID{uuid.MustParse(aliceID)}) {
		t.Errorf("the order is %+v", r)
	}
	if got := m.read("/etc/innkeeper/core.env"); got != "INNKEEPER_AGENT_ADDRESS=8.8.4.4:8444\n" {
		t.Errorf("the settings were changed: %s", got)
	}
	if _, err := os.Stat(m.root + "/var/lib/innkeeper/core/kek.before-restore"); err == nil {
		t.Error("the same key was replaced")
	}
	if s := out.String(); !strings.Contains(s, "stay as they are: alice\n") || !strings.Contains(s, "What was changed in Innkeeper after that is lost. Whoever") || strings.Contains(s, "later") || strings.Contains(s, "old server") {
		t.Errorf("it says\n%s", s)
	}
	if !strings.Contains(out.String(), "Bills no longer come by themselves") {
		t.Errorf("it does not say that bills were stopped:\n%s", out)
	}
	if got := strings.Join(m.calls, "; "); strings.Contains(got, "restart innkeeper-edge") {
		t.Errorf("the sites were cut off: %s", got)
	}
	// If the database cannot be put back, Innkeeper stays stopped.
	m.calls, m.fails, m.done.Copy, m.done.Replaced = nil, errors.New("the disk is full"), "/x/before.dump", true
	c, _ = m.command(nil)
	if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "the disk is full") || !strings.Contains(err.Error(), "/x/before.dump") {
		t.Errorf("a failure: %v", err)
	}
	if got := strings.Join(m.calls, "; "); got != "stop innkeeper-core innkeeperd; database" {
		t.Errorf("after a failure it did %s", got)
	}
	// If it was not touched, all goes on as before, with the key that it had.
	m.calls, m.done.Replaced = nil, false
	m.write("/var/lib/innkeeper/core/kek", "another key")
	c, _ = m.command(func(c *Command) { c.WithoutCopy = true })
	if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "the database was not changed: the disk is full") || !m.order.WithoutCopy {
		t.Errorf("a failure before anything: %v", err)
	}
	if got := strings.Join(m.calls, "; "); got != "stop innkeeper-core innkeeperd; database; start innkeeper-core innkeeperd" || m.read("/var/lib/innkeeper/core/kek") != "another key" {
		t.Errorf("after that it did %s", got)
	}
	// What was held by a first try on a new server is all to come back. It
	// has the settings by now.
	m.calls, m.fails, m.present.Accounts = nil, nil, []ownbackup.PresentAccount{{Name: "alice", UID: 100001, Held: true}}
	c, _ = m.command(nil)
	if err := c.Run(t.Context()); err != nil || m.order.Rebuild.New || len(m.order.Rebuild.Here) != 0 {
		t.Errorf("the second try: %+v, %v", m.order.Rebuild, err)
	}
	if !slices.Contains(m.calls, "enable --now innkeeper-edge") || slices.Contains(m.calls, "restart innkeeper-edge") {
		t.Errorf("the second try did %q", m.calls)
	}
}

// TestNothingChanges: what is wrong is found before anything is changed.
func TestNothingChanges(t *testing.T) {
	for name, tc := range map[string]struct {
		machine func(*machine)
		command func(*Command)
		want    string
	}{
		"another key":         {nil, func(c *Command) { c.Kit.Key = ownbackup.NewKey() }, "does not open the backup"},
		"no key":              {nil, func(c *Command) { c.Kit.Key = "" }, "give the recovery kit with --kit"},
		"a disk that is away": {nil, func(c *Command) { c.Kit.Repository = "/mnt/x/control-plane/" + repoID }, "/mnt/x is not on this server"},
		"no such directory":   {nil, func(c *Command) { c.Address = "/mnt/y" }, "/mnt/y has no backup of Innkeeper itself"},
		"no address":          {nil, func(c *Command) { c.Address = "backups" }, "not where Innkeeper's own backup is"},
		"no backup":           {func(m *machine) { m.snapshots[repoID] = nil }, nil, "there is no backup"},
		"half a backup":       {func(m *machine) { delete(m.files, "kek") }, nil, "lacks kek"},
		"a newer Innkeeper":   {func(m *machine) { m.about(func(i *ownbackup.Installation) { i.Database = 28 }) }, nil, "is of Innkeeper 0.3.0, which is newer than the one on this server, 0.4.0"},
		"another format":      {func(m *machine) { m.about(func(i *ownbackup.Installation) { i.Format = 2 }) }, nil, "newer"},
		"another's server": {func(m *machine) {
			m.present = ownbackup.Present{NodeID: otherID, Accounts: []ownbackup.PresentAccount{{Name: "eve", UID: 100000}}}
		}, nil, "projects of another installation (eve)"},
		"another's number": {func(m *machine) {
			m.present = ownbackup.Present{NodeID: serverID, Accounts: []ownbackup.PresentAccount{{Name: "eve", UID: 100001}}}
		}, nil, "stands in the way of the project alice"},
		"nobody says yes":  {nil, func(c *Command) { c.Yes = false }, "add --yes"},
		"somebody says no": {nil, func(c *Command) { c.Yes = false; c.Ask = func(string, bool) (string, error) { return "y", nil } }, "nothing was changed"},
		"no panel certificate": {func(m *machine) {
			m.files["etc/core.env"] += "INNKEEPER_TLS_CERT=/etc/ssl/p.crt\nINNKEEPER_TLS_KEY=/etc/ssl/p.key\n"
		}, nil, "/etc/ssl/p.crt is neither in the backup nor on this server"},
		"a link to nowhere": {func(m *machine) {
			m.files["etc/core.env"] += "INNKEEPER_TLS_CERT=/etc/innkeeper/tls/panel.crt\nINNKEEPER_TLS_KEY=/etc/innkeeper/tls/panel.key\n"
			m.links["etc/tls/panel.crt"] = "/etc/letsencrypt/x.pem"
		}, nil, "/etc/letsencrypt/x.pem is neither"},
		"a broken certificate": {func(m *machine) {
			m.files["etc/core.env"] += "INNKEEPER_TLS_CERT=/etc/innkeeper/tls/panel.crt\nINNKEEPER_TLS_KEY=/etc/innkeeper/tls/panel.key\n"
			m.files["etc/tls/panel.crt"], m.files["etc/tls/panel.key"] = "x", "y"
		}, nil, "cannot be used"},
		"a way out of the work": {func(m *machine) { m.files["../x"] = "x" }, nil, "it has"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			if tc.machine != nil {
				tc.machine(m)
			}
			c, _ := m.command(tc.command)
			if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
			if len(m.calls) != 0 || m.read("/var/lib/innkeeper/core/kek") != "the new key" || m.read("/etc/innkeeper/core.env") != "INNKEEPER_AGENT_ADDRESS=8.8.4.4:8444\n" {
				t.Errorf("it did %v", m.calls)
			}
			if _, err := os.Stat(m.root + workDir); err == nil {
				t.Error("the backup's secrets stayed on the disk")
			}
		})
	}
}

// TestPlaces: the backups are found where they are now.
func TestPlaces(t *testing.T) {
	m := newMachine(t)
	if err := os.Rename(m.root+"/srv/old", m.root+"/mnt"); err != nil {
		t.Fatal(err)
	}
	var questions []string
	answers := []string{" /mnt ", "yes"}
	ask := func(q string, hidden bool) (string, error) {
		questions = append(questions, fmt.Sprint(q, " ", hidden))
		a := answers[0]
		answers = answers[1:]
		return a, nil
	}
	c, out := m.command(func(c *Command) { c.Ask, c.Yes = ask, false })
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(questions) != 2 || !strings.Contains(questions[0], "directory") || !strings.Contains(out.String(), "The backups were in /srv/old, which is not on this server.") {
		t.Errorf("asked %q\n%s", questions, out)
	}
	if r := m.order.Rebuild; r.Place.Directory != "/mnt" || r.Repository.String() != repoID || len(r.Projects) != 2 {
		t.Errorf("the order is %+v", r)
	}
	for _, a := range m.asked {
		if a.Place.Directory != "/mnt" {
			t.Errorf("looked into %+v", a)
		}
	}
	// Another disk has a project's backups from before, and one repository is
	// broken.
	m.write("/srv/gone/.innkeeper-backups", "")
	m.broken[aliceID] = errors.New("it is locked")
	c, out = m.command(func(c *Command) { c.Address = "/mnt" })
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := m.order.Rebuild
	if _, there := r.Projects[uuid.MustParse(aliceID)]; there || !slices.Equal(r.Directories, []string{"/srv/gone"}) {
		t.Errorf("the order is %+v", r)
	}
	if !strings.Contains(out.String(), "  alice  it is locked\n  bob    from a place that it was backed up to before\n") {
		t.Errorf("it says\n%s", out)
	}
	// Two installations share a disk.
	other := uuid.NewString()
	if err := os.Mkdir(m.root+"/mnt/control-plane/"+other, 0o700); err != nil {
		t.Fatal(err)
	}
	c, _ = m.command(func(c *Command) { c.Address = "/mnt" })
	if err := c.locate(); err != nil || c.id != repoID {
		t.Errorf("the kit's is not taken: %s, %v", c.id, err)
	}
	c, _ = m.command(func(c *Command) { c.Address, c.Kit.Repository = "/mnt", "" })
	if err := c.locate(); err == nil || !strings.Contains(err.Error(), "several installations") {
		t.Errorf("one of two was taken: %s, %v", c.id, err)
	}
	// On paper, with everything asked for.
	bucket := "s3:https://s3.example.com/b-1/innkeeper/control-plane/" + repoID
	questions, answers = nil, []string{strings.ToLower(m.key), bucket, "AKIA1", "the secret"}
	c, _ = m.command(func(c *Command) { c.Kit, c.Ask = ownbackup.Kit{Region: "eu-1"}, ask })
	if err := c.locate(); err != nil {
		t.Fatal(err)
	}
	src := c.source(backup.Own, c.id, c.key)
	if src.Password != m.key || src.Repository != repoID || *src.Place.S3 != (backup.S3{Endpoint: "https://s3.example.com", Region: "eu-1", Bucket: "b-1", KeyID: "AKIA1", Key: "the secret"}) {
		t.Errorf("the source is %+v", src)
	}
	if len(questions) != 4 || !strings.HasSuffix(questions[3], "true") || strings.HasSuffix(questions[2], "true") {
		t.Errorf("asked %q", questions)
	}
}

// TestPanelCertificate: the panel gets its certificate back, or a new one.
func TestPanelCertificate(t *testing.T) {
	pair := func(host string) (string, string) {
		t.Helper()
		ca, err := pki.NewCA(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		cert, err := ca.ServerCertificate([]string{host}, time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return pems(t, cert)
	}
	oldCert, oldKey := pair("old.example.com")
	newCert, newKey := pair("new.example.com")
	const names = "INNKEEPER_TLS_CERT=/etc/innkeeper/tls/panel.crt\nINNKEEPER_TLS_KEY=/etc/innkeeper/mine/p.key\n"
	m := newMachine(t)
	m.files["etc/core.env"] += names
	m.files["etc/tls/panel.crt"], m.files["etc/mine/p.key"], m.files["etc/mine/other"] = oldCert, oldKey, "not named"
	c, _ := m.command(nil)
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.read("/etc/innkeeper/tls/panel.crt") != oldCert || m.read("/etc/innkeeper/mine/p.key") != oldKey || !strings.HasSuffix(m.read("/etc/innkeeper/core.env"), names+"INNKEEPER_AGENT_ADDRESS=8.8.4.4:8444\n") {
		t.Errorf("the certificate is not the old one:\n%s", m.read("/etc/innkeeper/core.env"))
	}
	if fi, err := os.Stat(m.root + "/etc/innkeeper/tls"); err != nil || fi.Mode().Perm() != 0o750 || m.owners["/etc/innkeeper/tls"] != 989 {
		t.Errorf("the folder: %v, %v", fi, err)
	}
	if _, err := os.Stat(m.root + "/etc/innkeeper/mine/other"); err == nil {
		t.Error("a file came back that no setting names")
	}

	m.write("/root/c", newCert)
	m.write("/root/k", newKey)
	c, _ = m.command(func(c *Command) { c.PanelCert, c.PanelKey = m.root+"/root/c", m.root+"/root/k" })
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.read("/etc/innkeeper/tls/panel.crt") != newCert || m.read("/etc/innkeeper/mine/p.key") != newKey {
		t.Error("the certificate is not the new one")
	}
	// A panel that had no address cannot have one.
	m.files["etc/core.env"], m.calls = "INNKEEPER_AGENT_ADDRESS=1.2.3.4:8444\n", nil
	c, _ = m.command(func(c *Command) { c.PanelCert, c.PanelKey = m.root+"/root/c", m.root+"/root/k" })
	if err := c.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "had no address") || len(m.calls) != 0 {
		t.Errorf("a certificate for a panel without an address: %v, %q", err, m.calls)
	}
	// A panel that had none, or one of another program.
	m.files["etc/core.env"] = "INNKEEPER_PUBLIC_URL=https://panel.example.com\nINNKEEPER_TLS_CERT=/etc/letsencrypt/p.crt\n"
	c, _ = m.command(func(c *Command) { c.PanelCert, c.PanelKey = m.root+"/root/c", m.root+"/root/k" })
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if env := m.read("/etc/innkeeper/core.env"); !strings.Contains(env, "INNKEEPER_TLS_CERT=/etc/innkeeper/tls/panel.crt\nINNKEEPER_TLS_KEY=/etc/innkeeper/tls/panel.key\n") || m.read("/etc/innkeeper/tls/panel.key") != newKey {
		t.Errorf("the settings are\n%s", env)
	}
	// A link that leads somewhere here stays one.
	m.write("/etc/letsencrypt/p.crt", newCert)
	m.write("/etc/letsencrypt/p.key", newKey)
	m.files["etc/core.env"] = "INNKEEPER_TLS_CERT=/etc/innkeeper/tls/l.crt\nINNKEEPER_TLS_KEY=/etc/letsencrypt/p.key\n"
	m.links["etc/tls/l.crt"] = "../../letsencrypt/p.crt"
	c, _ = m.command(nil)
	if err := c.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(m.root + "/etc/innkeeper/tls/l.crt"); err != nil || to != "../../letsencrypt/p.crt" {
		t.Errorf("the link leads to %q, %v", to, err)
	}
}

// TestStopped: Ctrl+C ends it before it changes anything, but not half-way.
func TestStopped(t *testing.T) {
	m := newMachine(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	c, _ := m.command(func(c *Command) {
		c.Yes, c.Ask = false, func(string, bool) (string, error) { stop(); return "", ctx.Err() }
	})
	if err := c.Run(ctx); !errors.Is(err, errStopped) || len(m.calls) != 0 {
		t.Errorf("stopped at the question: %v, %q", err, m.calls)
	}

	ctx, stop = context.WithCancel(t.Context())
	defer stop()
	m.stop = stop
	c, out := m.command(nil)
	if err := c.Run(ctx); err != nil || strings.Join(m.calls, "; ") != allCalls {
		t.Errorf("stopped half-way: %v, %q", err, m.calls)
	}
	for _, want := range []string{"is back", "must not stop half-way"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("it does not say %q: %s", want, out)
		}
	}
}

// TestAnotherPort: the settings of the backup have the servers connect
// elsewhere.
func TestAnotherPort(t *testing.T) {
	m := newMachine(t)
	m.files["etc/core.env"] += "INNKEEPER_AGENT_LISTEN=0.0.0.0:9444\n"
	c, _ := m.command(nil)
	if err := c.Run(t.Context()); err != nil || m.port != "9444" || m.identity.Address != "127.0.0.1:9444" {
		t.Errorf("the port is %s, the identity %+v, %v", m.port, m.identity, err)
	}
}

func TestAgentAddress(t *testing.T) {
	m := newMachine(t)
	c, _ := m.command(nil)
	for _, tc := range []struct{ was, now, want string }{
		{"panel.example.com:8444", "8.8.4.4:8444", "panel.example.com:8444"},
		{"8.8.4.4:9000", "", "8.8.4.4:9000"},
		{"1.2.3.4:9000", "", "8.8.4.4:9000"},
		{"1.2.3.4:9000", "8.8.4.4:8444", "8.8.4.4:8444"},
		{"[2001:db8::1]:8444", "", "[2001:db8::1]:8444"},
		{"", "8.8.4.4:8444", "8.8.4.4:8444"},
		{"", "", ""},
	} {
		if got := c.agentAddress(tc.was, tc.now); got != tc.want {
			t.Errorf("%q and %q: %q, want %q", tc.was, tc.now, got, tc.want)
		}
	}
}
