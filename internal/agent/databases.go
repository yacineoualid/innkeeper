// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/dbtools"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/mariadb"
	"github.com/yacineoualid/innkeeper/internal/agent/postgres"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Engine makes one engine's databases and users (ADR-0023);
// *mariadb.Server and *postgres.Server are engines.
type Engine interface {
	Installed() bool
	Ensure(ctx context.Context) error
	ApplyDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	ApplyUser(ctx context.Context, u database.User) error
	DropUser(ctx context.Context, name string) error
	Sizes(ctx context.Context, names []string) (map[string]uint64, error)
	// CreateTemporaryUser makes a user for a database tool, with all
	// privileges on the databases, until it expires.
	CreateTemporaryUser(ctx context.Context, databases []string, expires time.Time) (name, password string, err error)
	// DropExpiredTemporaryUsers drops those that expired by now.
	DropExpiredTemporaryUsers(ctx context.Context, now time.Time) (int, error)
	// DropTemporaryUser drops one at once.
	DropTemporaryUser(ctx context.Context, name string) error
	// Dump writes a database to files, as a temporary user of it
	// (ADR-0028). A *dump.PartialError says what they lack.
	Dump(ctx context.Context, r dump.Request) error
	// EndSessions ends the sessions that use a database.
	EndSessions(ctx context.Context, name string) error
	// Reset empties a database, and shuts its users out until ApplyUser.
	Reset(ctx context.Context, name string) error
	// Load fills an empty database from a dump, with the project's rights
	// only. A *dump.PartialError says what could not be made.
	Load(ctx context.Context, r dump.LoadRequest) error
	// LoadForeign fills an empty database from what another server's program
	// wrote, with the project's rights only. It goes on after what fails. The
	// Linux user runs the engine's program.
	LoadForeign(ctx context.Context, name string, from io.Reader, as *syscall.Credential) (dump.Foreign, error)
	// Script writes a dump as one file of SQL. It asks no server.
	Script(ctx context.Context, r dump.ScriptRequest, w io.Writer) error
	// Unit is the systemd unit that it runs in.
	Unit() string
	// Watch starts a session for looks at who works on what.
	Watch(ctx context.Context) (database.Watcher, error)
}

// databases reconciles databases and their users (ADR-0023). It installs
// an engine with a project's first database of it.
type databases struct {
	engines map[string]Engine
	objects func(kind string) []*agentv1.DesiredObject
	// root is where the file system starts: "/" on a server.
	root string
	now  func() time.Time
	log  *slog.Logger
	// sweeping keeps one sweep running: the reconciler serves two kinds,
	// so the agent starts its background twice.
	sweeping atomic.Bool
	// toolsOwner is the database tools' system user, who reads and
	// deletes tickets; nil looks up dbtools.User.
	toolsOwner func() (uid, gid int, ok bool)
	// waiting are the users that could not be applied, by object ID: one
	// may have come before its database, which the control plane sends on
	// its own. Only the worker, which applies one object at a time, uses it.
	waiting map[string]bool
	requeue func(kind, id string) // set by useRequeue
	// closed reports whether a database is being restored, so that its users
	// are kept out of it; nil for never.
	closed func(db string) bool
	// share holds projects to their share of the engines; nil for not at all.
	share *dbShare
}

func (d *databases) isClosed(db string) bool { return d.closed != nil && d.closed(db) }

// newDatabases returns the reconciler for a real server.
func newDatabases() *databases {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	d := &databases{root: "/", now: time.Now, log: slog.Default(), engines: map[string]Engine{
		database.MariaDB: mariadb.New(
			mariadb.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename},
			webstack.ExecRunner{}),
		database.PostgreSQL: postgres.New(
			postgres.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename},
			webstack.ExecRunner{}),
	}}
	d.share = newDBShare(d.engines)
	return d
}

func (d *databases) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	d.objects = objects
	if d.share != nil {
		d.share.objects = objects
	}
}

// useRequeue lets a database that is ready have the users that wait for it
// applied again at once, rather than at the worker's next try.
func (d *databases) useRequeue(requeue func(kind, id string)) { d.requeue = requeue }

// engineName is an engine's name in reasons and messages.
func engineName(engine string) string {
	if engine == database.PostgreSQL {
		return "PostgreSQL"
	}
	return "MariaDB"
}

func (d *databases) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return failed("InvalidSpec", err.Error())
	}
	e := d.engines[engine]
	if e == nil {
		return degraded("EngineNotAvailable", "this agent does not run "+engineName(engine))
	}
	if err := e.Ensure(ctx); err != nil {
		return failed(engineName(engine), err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		if d.isClosed(spec.GetName()) {
			return ready() // it is being loaded, which may take long
		}
		if err := e.ApplyDatabase(ctx, spec.GetName()); err != nil {
			return failed(engineName(engine), err.Error())
		}
		if d.requeue != nil {
			for id := range d.waiting {
				d.requeue(database.UserKind, id)
			}
		}
		clear(d.waiting)
		return ready()
	}
	if err := e.ApplyUser(ctx, d.userOf(obj.GetDatabaseUser())); err != nil {
		if d.waiting == nil {
			d.waiting = map[string]bool{}
		}
		d.waiting[obj.GetId()] = true
		return failed(engineName(engine), err.Error())
	}
	delete(d.waiting, obj.GetId())
	return ready()
}

// userOf is a user as it is to be now: without rights on a database that is
// being restored.
func (d *databases) userOf(spec *agentv1.DatabaseUserSpec) database.User {
	u := userOf(spec)
	if n := d.connections(spec.GetAccount()); n > 0 {
		u.ConnectionLimit = n
	}
	maps.DeleteFunc(u.Grants, func(db, _ string) bool { return d.isClosed(db) })
	return u
}

// connections is how many connections an account's users may have together, or 0
// for no such limit. One user may have them all: then the server itself refuses
// more, with an answer that says so.
func (d *databases) connections(acct string) uint32 {
	if d.objects == nil {
		return 0
	}
	for _, o := range d.objects(account.Kind) {
		if a := o.GetAccount(); a.GetName() == acct && !o.GetDeleted() {
			return min(a.GetLimits().GetDatabaseConnections(), 1000)
		}
	}
	return 0
}

// applyUsers applies the users of an account that have rights on a database.
func (d *databases) applyUsers(ctx context.Context, acct, engine, db string) error {
	if d.objects == nil {
		return nil
	}
	var errs []error
	for _, o := range d.objects(database.UserKind) {
		spec := o.GetDatabaseUser()
		if o.GetDeleted() || spec.GetAccount() != acct || spec.GetEngine() != engine || database.CheckFullName(acct, spec.GetName()) != nil {
			continue
		}
		if !slices.ContainsFunc(spec.GetGrants(), func(g *agentv1.DatabaseGrantSpec) bool { return g.GetDatabase() == db }) {
			continue
		}
		if err := d.engines[engine].ApplyUser(ctx, d.userOf(spec)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", spec.GetName(), err))
			if d.requeue != nil {
				d.requeue(database.UserKind, o.GetId())
			}
		}
	}
	return errors.Join(errs...)
}

// dump writes databases of one account to files, as a temporary user with
// rights on them alone. as is the Linux user that the engine's programs run
// as. failed is told of each that could not be, or with a *dump.PartialError,
// of what its files lack.
func (d *databases) dump(ctx context.Context, engine string, names []string, as *syscall.Credential, now time.Time,
	create func(db, suffix string) (io.WriteCloser, error), failed func(db string, err error),
) {
	all := func(err error) {
		for _, n := range names {
			failed(n, err)
		}
	}
	e := d.engines[engine]
	if e == nil || !e.Installed() {
		all(errors.New(engineName(engine) + " is not on the server yet"))
		return
	}
	user, password, err := e.CreateTemporaryUser(ctx, names, now.Add(2*dumpLimit))
	if err != nil {
		all(err)
		return
	}
	for _, n := range names {
		if err := e.Dump(ctx, dump.Request{
			Database: n, User: user, Password: password, As: as,
			Create: func(suffix string) (io.WriteCloser, error) { return create(n, suffix) },
		}); err != nil {
			failed(n, err)
		}
	}
	if err := e.DropTemporaryUser(context.WithoutCancel(ctx), user); err != nil {
		d.log.Warn("drop the user that copied databases; it goes when it expires", "engine", engine, "error", err)
	}
}

func userOf(spec *agentv1.DatabaseUserSpec) database.User {
	u := database.User{
		Name: spec.GetName(), Verifier: spec.GetVerifier(), ConnectionLimit: spec.GetConnectionLimit(),
		Grants: make(map[string]string, len(spec.GetGrants())),
	}
	for _, g := range spec.GetGrants() {
		u.Grants[g.GetDatabase()] = g.GetPreset()
	}
	return u
}

// Delete drops a database with its data, or a user. A spec the agent never
// applied, or an engine that is not installed, leaves nothing to drop.
func (d *databases) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return deleted()
	}
	e := d.engines[engine]
	if e == nil || !e.Installed() {
		return deleted()
	}
	if err := e.Ensure(ctx); err != nil {
		return failed(engineName(engine), err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		if d.isClosed(spec.GetName()) {
			return failed("Restoring", "the database is being put back from a backup; it goes once that is done")
		}
		err = e.DropDatabase(ctx, spec.GetName())
	} else {
		err = e.DropUser(ctx, obj.GetDatabaseUser().GetName())
	}
	if err != nil {
		return failed(engineName(engine), err.Error())
	}
	return deleted()
}

// answer reads the sizes of an account's databases, or opens a database
// tool's sign-on: only for databases in this node's desired state.
func (d *databases) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if ot := req.GetOpenDatabaseTool(); ot != nil {
		return d.openTool(ctx, req, ot), true
	}
	if ct := req.GetCloseDatabaseTool(); ct != nil {
		return d.closeTool(ctx, req, ct), true
	}
	rs := req.GetReadDatabaseSizes()
	if rs == nil {
		return nil, false
	}
	if err := account.CheckName(rs.GetAccount()); err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, err.Error()), true
	}
	byEngine := d.accountDatabases(rs.GetAccount())
	out := &agentv1.ReadDatabaseSizesResponse{}
	for _, engine := range slices.Sorted(maps.Keys(byEngine)) {
		e := d.engines[engine]
		if e == nil || !e.Installed() {
			continue
		}
		sizes, err := e.Sizes(ctx, byEngine[engine])
		if err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, engineName(engine)+": "+err.Error()), true
		}
		for _, n := range slices.Sorted(maps.Keys(sizes)) {
			out.Sizes = append(out.Sizes, &agentv1.DatabaseSize{Name: n, Engine: engine, Bytes: sizes[n]})
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadDatabaseSizes{ReadDatabaseSizes: out}}, true
}

// accountDatabases returns an account's databases in this node's desired
// state that are not removed, by engine.
func (d *databases) accountDatabases(acct string) map[string][]string {
	out := map[string][]string{}
	if d.objects == nil {
		return out
	}
	for _, o := range d.objects(database.Kind) {
		spec := o.GetDatabase()
		if o.GetDeleted() || spec.GetAccount() != acct {
			continue
		}
		if database.CheckFullName(spec.GetAccount(), spec.GetName()) == nil {
			out[spec.GetEngine()] = append(out[spec.GetEngine()], spec.GetName())
		}
	}
	return out
}

// The one-time tickets of database tools' sign-ons (ADR-0023, decision 7),
// on tmpfs: the tool's sign-on page reads one, deletes it, and signs in
// with what it holds.
const ticketLifetime = time.Minute

// ticketFile is what a ticket's file holds; its name is the SHA-256 of the
// ticket, so the files do not hold the tickets themselves.
type ticketFile struct {
	Engine    string   `json:"engine"`
	User      string   `json:"user"`
	Password  string   `json:"password"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	Databases []string `json:"databases"`
	// Expires is when the ticket stops working; SessionExpires, the user.
	Expires        int64 `json:"expires"`
	SessionExpires int64 `json:"session_expires"`
}

// openTool makes a temporary user on the account's databases of an engine
// and a ticket for it.
func (d *databases) openTool(ctx context.Context, req *agentv1.AgentRequest, ot *agentv1.OpenDatabaseToolRequest) *agentv1.AgentResponse {
	if err := account.CheckName(ot.GetAccount()); err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, err.Error())
	}
	engine := ot.GetEngine()
	if err := database.CheckEngine(engine); err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, err.Error())
	}
	names := d.accountDatabases(ot.GetAccount())[engine]
	e := d.engines[engine]
	if len(names) == 0 || e == nil || !e.Installed() {
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "the project has no "+engineName(engine)+" database on this server")
	}
	slices.Sort(names)
	now := d.now()
	session := now.Add(database.TemporaryLifetime).Truncate(time.Second)
	if err := e.Ensure(ctx); err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	user, password, err := e.CreateTemporaryUser(ctx, names, session)
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	t := ticketFile{
		Engine: engine, User: user, Password: password, Databases: names,
		Host: database.MariaDBHost, Port: database.MariaDBPort,
		Expires: now.Add(ticketLifetime).Unix(), SessionExpires: session.Unix(),
	}
	if engine == database.PostgreSQL {
		t.Host, t.Port = postgres.SocketDir, database.PostgreSQLPort
	}
	ticket, err := d.writeTicket(t)
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "write the ticket: "+err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenDatabaseTool{OpenDatabaseTool: &agentv1.OpenDatabaseToolResponse{
		Ticket: ticket, TicketExpiresAt: timestamppb.New(time.Unix(t.Expires, 0)), SessionExpiresAt: timestamppb.New(session), User: user,
	}}}
}

// closeTool drops a tool's temporary user before its time, which ends its
// session, and its ticket if nobody took it yet.
func (d *databases) closeTool(ctx context.Context, req *agentv1.AgentRequest, ct *agentv1.CloseDatabaseToolRequest) *agentv1.AgentResponse {
	if err := errors.Join(account.CheckName(ct.GetAccount()), database.CheckEngine(ct.GetEngine())); err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, err.Error())
	}
	dir := filepath.Join(d.root, dbtools.TicketDir)
	entries, _ := os.ReadDir(dir) // there may be none
	for _, e := range entries {
		if t, err := readTicket(filepath.Join(dir, e.Name())); err == nil && t.User == ct.GetUser() {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	if e := d.engines[ct.GetEngine()]; e != nil && e.Installed() {
		if err := e.DropTemporaryUser(ctx, ct.GetUser()); err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CloseDatabaseTool{CloseDatabaseTool: &agentv1.CloseDatabaseToolResponse{}}}
}

// writeTicket writes a ticket's file, readable by the tools' user only,
// who takes it, and returns the ticket: 256 random bits.
func (d *databases) writeTicket(t ticketFile) (string, error) {
	owner := d.toolsOwner
	if owner == nil {
		owner = dbtools.LookupUser
	}
	uid, gid, ok := owner()
	if !ok {
		return "", dbtools.ErrNoUser
	}
	// The tools' user deletes the tickets it takes, in its own folder.
	if err := dbtools.MakeDirs(d.root, uid, gid); err != nil {
		return "", err
	}
	dir := filepath.Join(d.root, dbtools.TicketDir)
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	// The tool needs the temporary password; the file is root's only and
	// goes within a minute.
	body, err := json.Marshal(t) //nolint:gosec // see above
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(ticket))
	f, err := os.OpenFile(filepath.Join(dir, hex.EncodeToString(sum[:])), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a name made here
	if err != nil {
		return "", err
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		return "", err
	}
	if os.Geteuid() == 0 {
		if err := f.Chown(uid, gid); err != nil {
			_ = f.Close()
			return "", err
		}
	}
	return ticket, f.Close()
}

// background drops expired temporary users and tickets: once at start, so
// that none outlives a stopped agent long, then every minute.
func (d *databases) background(ctx context.Context) {
	if !d.sweeping.CompareAndSwap(false, true) {
		return
	}
	defer d.sweeping.Store(false)
	var wg sync.WaitGroup
	defer wg.Wait()
	if d.share != nil {
		wg.Go(func() { d.share.run(ctx) })
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		d.sweep(ctx, d.now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *databases) sweep(ctx context.Context, now time.Time) {
	for _, engine := range slices.Sorted(maps.Keys(d.engines)) {
		e := d.engines[engine]
		if !e.Installed() {
			continue
		}
		if n, err := e.DropExpiredTemporaryUsers(ctx, now); err != nil {
			d.log.Warn("drop expired temporary database users", "engine", engine, "error", err)
		} else if n > 0 {
			d.log.Info("dropped expired temporary database users", "engine", engine, "count", n)
		}
	}
	// The folder is the tools' user's: what is in it may be anything.
	dir := filepath.Join(d.root, dbtools.TicketDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if t, err := readTicket(path); err == nil && now.Unix() < t.Expires {
			continue
		}
		_ = os.Remove(path)
	}
}

// readTicket reads a ticket's file. It follows no link, reads only a
// regular file, and at most 64 KiB.
func readTicket(path string) (ticketFile, error) {
	var t ticketFile
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return t, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return t, errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(b, &t)
}

// checkDatabaseObject checks a database's or user's spec: its names belong
// to its account, its engine and presets are known, and its verifier has
// the engine's form. It returns the engine.
func checkDatabaseObject(obj *agentv1.DesiredObject) (string, error) {
	switch {
	case obj.GetDatabase() != nil:
		d := obj.GetDatabase()
		if err := database.CheckEngine(d.GetEngine()); err != nil {
			return "", err
		}
		return d.GetEngine(), database.CheckFullName(d.GetAccount(), d.GetName())
	case obj.GetDatabaseUser() != nil:
		u := obj.GetDatabaseUser()
		if err := database.CheckEngine(u.GetEngine()); err != nil {
			return "", err
		}
		if err := database.CheckFullName(u.GetAccount(), u.GetName()); err != nil {
			return "", err
		}
		if err := database.CheckVerifier(u.GetEngine(), u.GetVerifier()); err != nil {
			return "", err
		}
		if l := u.GetConnectionLimit(); l < 1 || l > 1000 {
			return "", fmt.Errorf("connection limit %d is not between 1 and 1000", l)
		}
		for _, g := range u.GetGrants() {
			if err := database.CheckFullName(u.GetAccount(), g.GetDatabase()); err != nil {
				return "", err
			}
			if err := database.CheckPreset(g.GetPreset()); err != nil {
				return "", err
			}
		}
		return u.GetEngine(), nil
	}
	return "", fmt.Errorf("the object of kind %s has no database spec", obj.GetKind())
}
