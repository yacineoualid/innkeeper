// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// User is a Linux user, as /etc/passwd lists it.
type User struct {
	Name  string
	UID   uint32
	GID   uint32
	Home  string
	Shell string
	// Groups are its supplementary groups, as /etc/group lists them:
	// sorted, joined by commas.
	Groups string
}

// Group is a Linux group, as /etc/group lists it.
type Group struct {
	Name string
	GID  uint32
}

// Users manages Linux users and groups. The real one runs the shadow tools
// (useradd and friends); tests use a fake.
type Users interface {
	// Lookups return nil and no error when there is no match.
	UserByName(name string) (*User, error)
	UserByID(uid uint32) (*User, error)
	GroupByName(name string) (*Group, error)
	GroupByID(gid uint32) (*Group, error)
	AddGroup(ctx context.Context, g Group) error
	// AddSystemGroup creates a group with a GID from the system range.
	AddSystemGroup(ctx context.Context, name string) error
	// AddUser creates the user and its home directory.
	AddUser(ctx context.Context, u User) error
	// ModifyUser sets the user's group, home, shell and supplementary
	// groups.
	ModifyUser(ctx context.Context, u User) error
	// DeleteUser deletes the user, and its home directory with removeHome.
	DeleteUser(ctx context.Context, name string, removeHome bool) error
	DeleteGroup(ctx context.Context, name string) error
}

// Systemd is the service manager, which applies a slice's limits.
type Systemd interface {
	// Running reports whether systemd runs the system.
	Running() bool
	// Reload makes systemd read changed unit files (daemon-reload).
	Reload(ctx context.Context) error
	// Stop stops a unit and, for a slice, every unit and process in it. A
	// unit systemd does not know counts as stopped.
	Stop(ctx context.Context, unit string) error
}

// Processes ends processes.
type Processes interface {
	// KillUser kills every process that runs as uid, by its real, effective
	// or saved UID, and returns once none is left.
	KillUser(ctx context.Context, uid uint32) error
}

// accounts reconciles hosting accounts: a Linux user and group with fixed
// IDs, a home directory and the limits of the user's slice (ADR-0005,
// ADR-0013).
type accounts struct {
	users     Users
	systemd   Systemd
	processes Processes
	// root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	root string
	// isRoot reports whether the agent runs as root.
	isRoot func() bool
	// chown and ownerOf set and read a file's owner; tests replace them,
	// as only root can give files away.
	chown   func(path string, uid, gid int) error
	ownerOf func(path string, fi fs.FileInfo) (uint32, bool)
	// ssh sets up the accounts' SSH logins (ADR-0024).
	ssh *sshAccess
	// terminals runs the panel's terminals (ADR-0024, decision 5), and
	// files its file manager's work (decision 6).
	terminals *terminals
	files     *files
	// unpacks fill new sites from ZIP files (ADR-0081).
	unpacks *unpacks
	// removeContainers removes what is left of an account's containers,
	// once nothing of it runs (ADR-0026); nil for nothing.
	removeContainers func(ctx context.Context, name string, uid uint32) error
	// closePHP keeps visitors from starting an account's PHP; nil for nothing.
	closePHP func(ctx context.Context, name string) error
	// forgetMail deletes what is left of an account's mail, which is not in its
	// home either; nil for none.
	forgetMail func(name string) error
	// backups backs the accounts up (ADR-0028); nil for none.
	backups *backups
	// restores puts parts of backups back; nil for none.
	restores *restores
	moves    *moves
	old      *oldServers
	// compares compare projects with the accounts that they came from.
	compares *comparisons
	// oldTasks are what is done on old servers when accounts are switched over.
	oldTasks *oldTasks
	// written counts what is new in projects.
	written *writtenCount
	// checks look for harmful files (ADR-0041); nil for none.
	checks *fileChecks
	// objects are the node's, and requeue has one looked at again (useDesired,
	// useRequeue).
	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)

	// outbound limits what accounts send out; nil for nothing.
	outbound *outbound
	// apart keeps the projects from each other; nil for nothing.
	apart *apart

	// changed is told of each account that was applied or removed; nil for
	// nothing.
	changed func()

	mu sync.Mutex
	// resting are the accounts of which nothing ran when they were last
	// looked at (held.go), and why.
	resting map[string]string
	// shares are the limits of each account that others than its slice need, as
	// they were when it was last applied.
	shares map[string]accountShare
	// made are those that were applied since the agent started: their limits are in place.
	made map[string]bool
}

// isMade reports whether something of an account may run. It has a home before its slice has our settings. Until then,
// nothing limits what runs in it, and systemd takes the slice away as soon as nothing does: with it, whatever starts in
// just that moment.
func (a *accounts) isMade(acct string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.made[acct]
}

func (a *accounts) setMade(acct string, is bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.made == nil {
		a.made = map[string]bool{}
	}
	a.made[acct] = is
}

// accountShare is what an account may have of PHP and of the databases.
type accountShare struct {
	memory           uint64
	php, connections uint32
}

// useDesired gives the terminals the node's accounts, which a terminal
// must be for.
func (a *accounts) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	a.objects = objects
	if a.terminals != nil {
		a.terminals.objects = objects
	}
	if a.files != nil {
		a.files.objects = objects
	}
	if a.unpacks != nil {
		a.unpacks.objects = objects
	}
	if a.backups != nil {
		a.backups.objects = objects
	}
	if a.restores != nil {
		a.restores.objects = objects
	}
	if a.checks != nil {
		a.checks.objects = objects
	}
}

func (a *accounts) background(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	if a.outbound != nil {
		wg.Go(func() { a.outbound.background(ctx) })
	}
	if a.apart != nil {
		wg.Go(func() { a.apart.background(ctx) })
	}
	if a.restores != nil {
		wg.Go(func() { a.restores.background(ctx) })
	}
	if a.moves != nil {
		wg.Go(func() { a.moves.background(ctx) })
	}
	if a.old != nil {
		a.old.begin(ctx)
	}
	if a.compares != nil {
		a.compares.begin(ctx)
	}
	if a.oldTasks != nil {
		a.oldTasks.begin(ctx)
	}
	if a.checks != nil {
		wg.Go(func() { a.checks.background(ctx) })
	}
	if a.backups != nil {
		a.backups.background(ctx)
	}
}

// answer opens terminals, works on files, backs accounts up, and says how much
// room there is for them.
func (a *accounts) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if req.GetReadDiskSpace() != nil {
		space, err := diskSpace(filepath.Join(a.root, "home"))
		if err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, "read the free disk space: "+err.Error()), true
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadDiskSpace{ReadDiskSpace: space}}, true
	}
	if ot := req.GetOpenTerminal(); ot != nil && a.terminals != nil {
		return a.terminals.open(ctx, req, ot), true
	}
	if fr := req.GetFile(); fr != nil && a.files != nil {
		return a.files.answer(ctx, req, fr), true
	}
	if q := req.GetFindDatabaseUses(); q != nil && a.files != nil && a.files.own != nil {
		return a.files.own.uses(ctx, a.objects, q), true
	}
	if a.unpacks != nil {
		if resp, ok := a.unpacks.answer(req); ok { //nolint:contextcheck // unpacking outlives the request
			return resp, true
		}
	}
	if a.checks != nil {
		if resp, ok := a.checks.answer(ctx, req); ok {
			return resp, true
		}
		if req.GetCheckFiles() != nil && a.checks.loose != nil {
			return a.checks.loose.answer(ctx, req), true
		}
	}
	if a.restores != nil {
		if resp, ok := a.restores.answer(ctx, req); ok {
			return resp, true
		}
	}
	if a.old != nil {
		if resp, ok := a.old.answer(ctx, req); ok {
			return resp, true
		}
	}
	if a.written != nil {
		if resp, ok := a.written.answer(ctx, req); ok {
			return resp, true
		}
	}
	if a.oldTasks != nil {
		if resp, ok := a.oldTasks.answer(req); ok { //nolint:contextcheck // so is a task
			return resp, true
		}
	}
	if a.compares != nil {
		if resp, ok := a.compares.answer(req); ok { //nolint:contextcheck // as is a comparison
			return resp, true
		}
	}
	if a.moves != nil {
		if resp, ok := a.moves.answer(req); ok { //nolint:contextcheck // a look outlives the request
			return resp, true
		}
	}
	if a.backups != nil {
		return a.backups.answer(ctx, req)
	}
	return nil, false
}

// diskSpace is that of the file system that has the homes. The containers'
// images and volumes are on it too (ADR-0026, decision 4).
func diskSpace(dir string) (*agentv1.ReadDiskSpaceResponse, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return nil, err
	}
	block := uint64(st.Bsize) //nolint:gosec // positive
	return &agentv1.ReadDiskSpaceResponse{FreeBytes: st.Bavail * block, SizeBytes: st.Blocks * block}, nil
}

// newAccounts returns the reconciler for a real server.
func newAccounts() *accounts {
	return &accounts{
		users:     shadowUsers{root: "/"},
		systemd:   systemdManager{root: "/"},
		processes: newProcKiller("/"),
		root:      "/",
		isRoot:    func() bool { return os.Geteuid() == 0 },
		chown:     os.Lchown,
		ownerOf:   fileOwner,
		ssh:       &sshAccess{root: "/", sshd: openSSH{root: "/"}},
		outbound:  newOutbound(),
		apart:     newApart(),
		terminals: newTerminals(systemdManager{root: "/"}, slog.Default()),
		files:     newFiles(systemdManager{root: "/"}, slog.Default()),
		unpacks:   newUnpacks(systemdManager{root: "/"}, slog.Default()),
		removeContainers: func(ctx context.Context, name string, uid uint32) error {
			return removeStorage(ctx, newPodmanHost(), name, uid)
		},
	}
}

// fileOwner returns the owner's UID from a file's information.
func fileOwner(_ string, fi fs.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// accountOf checks an account spec again before it is used in commands and
// paths.
func accountOf(obj *agentv1.DesiredObject) (*agentv1.AccountSpec, *Result) {
	spec := obj.GetAccount()
	if spec == nil {
		r := failed("BadSpec", "the object has no account spec")
		return nil, &r
	}
	if err := account.CheckName(spec.GetName()); err != nil {
		r := failed("BadSpec", fmt.Sprintf("account name %q: %v", spec.GetName(), err))
		return nil, &r
	}
	if err := account.CheckUID(spec.GetUid()); err != nil {
		r := failed("BadSpec", err.Error())
		return nil, &r
	}
	if err := account.CheckOldHome(spec.GetName(), spec.GetOldHome()); err != nil {
		r := failed("BadSpec", err.Error())
		return nil, &r
	}
	return spec, nil
}

// Apply makes the account, and says what the last look through its files found.
func (a *accounts) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	r := a.apply(ctx, obj)
	if a.checks != nil {
		r.FileCheck = a.checks.report(obj.GetAccount().GetName())
	}
	return r
}

func (a *accounts) apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := accountOf(obj)
	if bad != nil {
		return *bad
	}
	// Of a project that is held from the beginning, nothing runs yet.
	news := a.setResting(spec.GetName(), restsFor(spec))
	stops := news && spec.GetSuspended()
	if stops || news && !rests(spec) {
		defer a.lookAgain(spec.GetName())
	}
	if !a.isRoot() {
		return failed("NotRoot", "the agent must run as root to manage Linux users")
	}
	if a.changed != nil {
		defer a.changed()
	}
	defer a.shareChanged(spec)
	name, id := spec.GetName(), spec.GetUid()
	// The cage is the login shell, and the accounts' group is what the
	// sshd drop-in matches (ADR-0024).
	want := User{Name: name, UID: id, GID: id, Home: account.Home(name), Shell: account.Shell, Groups: account.Group}
	if err := a.ensureAccountsGroup(ctx); err != nil {
		return failed("SystemError", err.Error())
	}

	// The group, then the user, each with the account's ID. Never take
	// over a user or group that has the name or the ID already.
	g, err := a.users.GroupByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	switch {
	case g != nil && g.GID != id:
		return failed("NameTaken", fmt.Sprintf("a group named %s already exists on this server, with GID %d", name, g.GID))
	case g == nil:
		if other, err := a.users.GroupByID(id); err != nil {
			return failed("SystemError", err.Error())
		} else if other != nil {
			return failed("IdTaken", fmt.Sprintf("GID %d belongs to the group %s on this server", id, other.Name))
		}
		if err := a.users.AddGroup(ctx, Group{Name: name, GID: id}); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	u, err := a.users.UserByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	switch {
	case u != nil && u.UID != id:
		return failed("NameTaken", fmt.Sprintf("a user named %s already exists on this server, with UID %d", name, u.UID))
	case u == nil:
		if other, err := a.users.UserByID(id); err != nil {
			return failed("SystemError", err.Error())
		} else if other != nil {
			return failed("IdTaken", fmt.Sprintf("UID %d belongs to the user %s on this server", id, other.Name))
		}
		if err := a.users.AddUser(ctx, want); err != nil {
			return failed("SystemError", err.Error())
		}
	case *u != want:
		if err := a.users.ModifyUser(ctx, want); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if err := a.ensureHome(want); err != nil {
		return failed("SystemError", err.Error())
	}
	if err := a.noteOldHome(name, spec.GetOldHome()); err != nil {
		return failed("SystemError", err.Error())
	}

	// SSH (ADR-0024): no systemd user manager, which would run outside the
	// cage; the account's keys in root's file; sshd's drop-in.
	masked, err := maskUserManager(a.root, id)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	keys := spec.GetSshKeys()
	if rests(spec) {
		keys = nil
	}
	if err := a.ssh.writeKeys(name, keys); err != nil {
		return failed("SshKeys", err.Error())
	}
	if stops {
		if reason, err := a.endAll(ctx, name, id); err != nil {
			a.setResting(name, "") // it is tried again
			return failed(reason, "the project is suspended, and something of it still runs: "+err.Error())
		}
	}
	sshProblem := a.sshState(ctx, name, len(keys) > 0)

	// The limits. The drop-in is written even without systemd, which reads
	// it when it starts.
	path := a.dropIn(id)
	changed, err := writeIfChanged(path, dropInContent(spec.GetLimits()))
	if err != nil {
		return failed("SystemError", err.Error())
	}
	reserved, err := a.ensureReserve()
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if !a.systemd.Running() {
		a.setMade(name, true)
		return degraded("NoSystemd", "the Linux user is ready, but its limits are not applied: systemd is not running on this server")
	}
	if changed || masked || reserved {
		if err := a.systemd.Reload(ctx); err != nil {
			// Without the files, the retry writes them again and reloads.
			_, _ = removeDropIn(path)
			_, _ = removeDropIn(a.reserveFile())
			_, _ = unmaskUserManager(a.root, id)
			return failed("SystemdReload", err.Error())
		}
	}
	a.setMade(name, true)
	if err := a.limitOutbound(ctx); err != nil {
		return degraded("OutboundLimits", "the account is ready, but nothing limits what it sends to other servers: "+err.Error())
	}
	if err := a.keepApart(); err != nil {
		return degraded("Neighbours", "the account is ready, but programs of other projects on this server can reach what its programs open there: "+err.Error())
	}
	if sshProblem != nil {
		return *sshProblem
	}
	return ready()
}

// limitOutbound applies the limits on what all accounts send out.
func (a *accounts) limitOutbound(ctx context.Context) error {
	if a.outbound == nil || a.objects == nil {
		return nil
	}
	return a.outbound.keep(ctx, a.objects(account.Kind), a.objects(FirewallKind))
}

func (a *accounts) keepApart() error {
	if a.apart == nil || a.objects == nil {
		return nil
	}
	return a.apart.keep(a.objects(account.Kind))
}

// shareChanged has what depends on an account's limits applied again once they
// are others: its sites, as its share of PHP is in the pools and in the edge's
// routes, and its database users, which have its number of connections.
func (a *accounts) shareChanged(spec *agentv1.AccountSpec) {
	l := spec.GetLimits()
	now := accountShare{memory: l.GetMemoryMaxBytes(), php: l.GetPhpRequests(), connections: l.GetDatabaseConnections()}
	a.mu.Lock()
	before, known := a.shares[spec.GetName()]
	if a.shares == nil {
		a.shares = map[string]accountShare{}
	}
	a.shares[spec.GetName()] = now
	a.mu.Unlock()
	if !known || before == now || a.objects == nil || a.requeue == nil {
		return
	}
	if before.connections != now.connections {
		for _, o := range a.objects(database.UserKind) {
			if !o.GetDeleted() && o.GetDatabaseUser().GetAccount() == spec.GetName() {
				a.requeue(database.UserKind, o.GetId())
			}
		}
		before.connections = now.connections
	}
	if before == now {
		return
	}
	for _, o := range a.objects(site.Kind) {
		if !o.GetDeleted() && o.GetSite().GetAccount() == spec.GetName() {
			a.requeue(site.Kind, o.GetId())
			return // one applies all
		}
	}
}

// ensureAccountsGroup makes the group that every account is in, if the
// agent's package has not.
func (a *accounts) ensureAccountsGroup(ctx context.Context) error {
	g, err := a.users.GroupByName(account.Group)
	if err != nil || g != nil {
		return err
	}
	return a.users.AddSystemGroup(ctx, account.Group)
}

// sshState sets up sshd for accounts and checks that its settings apply to
// this one. A server without OpenSSH's server is a problem only for an
// account with keys. Settings that override Innkeeper's are one for every
// account: a key planted in a home could then sign in.
func (a *accounts) sshState(ctx context.Context, name string, hasKeys bool) *Result {
	err := a.ssh.ensure(ctx)
	switch {
	case errors.Is(err, errNoSSHD):
		if hasKeys {
			r := degraded("SshNotAvailable", err.Error())
			return &r
		}
		return nil
	case err != nil:
		r := degraded("SshNotConfigured", err.Error())
		return &r
	}
	if err := a.ssh.check(ctx, name); err != nil {
		r := degraded("SshOverridden", err.Error())
		return &r
	}
	return nil
}

// lane has an account wait until nothing works on its containers.
func (a *accounts) lane(obj *agentv1.DesiredObject) (string, bool) {
	return obj.GetAccount().GetName(), false
}

func (a *accounts) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := accountOf(obj)
	if bad != nil {
		return *bad
	}
	if !a.isRoot() {
		return failed("NotRoot", "the agent must run as root to manage Linux users")
	}
	name, id := spec.GetName(), spec.GetUid()
	home := account.Home(name)
	a.setMade(name, false)
	u, err := a.users.UserByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	own := u != nil && u.UID == id

	// userdel refuses a user that still runs processes. End them first:
	// through systemd for the account's slice, so that its services stop
	// instead of restarting, then any left outside it. Only the account's
	// own user: the UID may belong to someone else.
	if own {
		if reason, err := a.endAll(ctx, name, id); err != nil {
			return failed(reason, err.Error())
		}
	}

	// Nothing reads the home any longer, nor writes to it.
	if a.moves != nil {
		if err := a.moves.removeAccount(ctx, name); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if a.restores != nil {
		if err := a.restores.removeAccount(ctx, name); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if a.backups != nil {
		if err := a.backups.removeAccount(ctx, name); err != nil {
			return failed("SystemError", err.Error())
		}
	}

	// Its containers' storage is outside its home.
	if a.removeContainers != nil {
		if err := a.removeContainers(ctx, name, id); err != nil {
			return failed("SystemError", err.Error())
		}
	}

	if a.forgetMail != nil {
		if err := a.forgetMail(name); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if a.checks != nil {
		if err := a.checks.forget(name); err != nil {
			return failed("SystemError", err.Error())
		}
	}

	if err := os.RemoveAll(a.path(webstack.TempDir + "/" + name)); err != nil {
		return failed("SystemError", err.Error())
	}

	// Then its keys, the mask of its user manager and the limits, so
	// nothing is left that names the user.
	if err := a.noteOldHome(name, ""); err != nil {
		return failed("SystemError", err.Error())
	}
	if err := a.ssh.removeKeys(name); err != nil {
		return failed("SystemError", err.Error())
	}
	unmasked, err := unmaskUserManager(a.root, id)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	dir := filepath.Dir(a.dropIn(id))
	removed, err := removeDropIn(a.dropIn(id))
	if err != nil {
		return failed("SystemError", err.Error())
	}
	unreserved, err := a.dropReserve(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if (removed || unmasked || unreserved) && a.systemd.Running() {
		if err := a.systemd.Reload(ctx); err != nil {
			return failed("SystemdReload", err.Error())
		}
	}
	_ = os.Remove(dir) // only if nothing else is in it

	if err := a.limitOutbound(ctx); err != nil {
		return failed("OutboundLimits", err.Error())
	}
	if err := a.keepApart(); err != nil {
		return failed("Neighbours", err.Error())
	}

	// The user, only if it is the account's own.
	if own {
		if err := a.users.DeleteUser(ctx, name, u.Home == home); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	// A home left by an earlier attempt, if it is still the account's.
	if err := a.removeHome(home, id); err != nil {
		return failed("SystemError", err.Error())
	}
	g, err := a.users.GroupByName(name)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if g != nil && g.GID == id {
		if err := a.users.DeleteGroup(ctx, name); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	return deleted()
}

func (a *accounts) path(p string) string { return filepath.Join(a.root, p) }

// sliceName is the systemd slice of a user's processes.
func sliceName(uid uint32) string {
	return "user-" + strconv.FormatUint(uint64(uid), 10) + ".slice"
}

// dropIn is the file that holds the limits of the account's slice.
func (a *accounts) dropIn(uid uint32) string {
	return a.path(filepath.Join("etc/systemd/system", sliceName(uid)+".d", "50-innkeeper.conf"))
}

// dropInContent is the drop-in for the limits (ADR-0005 §2). MemoryHigh,
// where the kernel starts to throttle, is 90% of the hard limit; accounts
// do not swap.
func dropInContent(l *agentv1.AccountLimits) []byte {
	var b bytes.Buffer
	b.WriteString("# Managed by Innkeeper: changes here are overwritten.\n")
	// systemd ends the slices of users who are away. While it does so, nothing can begin
	// in them: a session or a job that comes right after another would fail.
	b.WriteString("[Unit]\nStopWhenUnneeded=no\n[Slice]\n")
	fmt.Fprintf(&b, "CPUQuota=%d%%\n", l.GetCpuPercent())
	fmt.Fprintf(&b, "MemoryHigh=%d\n", l.GetMemoryMaxBytes()/10*9)
	fmt.Fprintf(&b, "MemoryMax=%d\n", l.GetMemoryMaxBytes())
	b.WriteString("MemorySwapMax=0\n")
	fmt.Fprintf(&b, "TasksMax=%d\n", l.GetTasksMax())
	// The disk that has the homes. A weight instead of a limit does not help
	// against somebody who writes a big file (ADR-0035, decision 12).
	if n := l.GetDiskBytesPerSecond(); n > 0 {
		fmt.Fprintf(&b, "IOReadBandwidthMax=/home %[1]d\nIOWriteBandwidthMax=/home %[1]d\n", n)
	}
	if n := l.GetDiskOperationsPerSecond(); n > 0 {
		fmt.Fprintf(&b, "IOReadIOPSMax=/home %[1]d\nIOWriteIOPSMax=/home %[1]d\n", n)
	}
	return b.Bytes()
}

// ensureHome makes the home directory exist, owned by the user. Where the
// web servers' group exists it is the home's group, with mode 0710, so they
// may reach the sites in it and nothing else (ADR-0017); elsewhere the
// account's own group, with mode 0750.
func (a *accounts) ensureHome(u User) error {
	gid, mode := int(u.GID), os.FileMode(account.HomeMode)
	web, err := a.users.GroupByName(account.WebGroup)
	if err != nil {
		return fmt.Errorf("look up the %s group: %w", account.WebGroup, err)
	}
	if web != nil {
		gid, mode = int(web.GID), account.WebHomeMode
	}
	home := a.path(u.Home)
	fi, err := os.Lstat(home)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(home, mode); err != nil {
			return fmt.Errorf("create the home directory: %w", err)
		}
	case err != nil:
		return fmt.Errorf("check the home directory: %w", err)
	case !fi.IsDir():
		return fmt.Errorf("%s is not a directory", u.Home)
	}
	if err := a.chown(home, int(u.UID), gid); err != nil {
		return fmt.Errorf("set the owner of the home directory: %w", err)
	}
	if err := os.Chmod(home, mode); err != nil {
		return fmt.Errorf("set the mode of the home directory: %w", err)
	}
	return nil
}

// removeHome removes a home directory that is still owned by uid.
func (a *accounts) removeHome(home string, uid uint32) error {
	p := a.path(home)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check the home directory: %w", err)
	}
	owner, ok := a.ownerOf(p, fi)
	if !fi.IsDir() || !ok || owner != uid {
		return nil // not the account's any more: leave it
	}
	if err := os.RemoveAll(p); err != nil {
		return fmt.Errorf("remove the home directory: %w", err)
	}
	return nil
}

// noteOldHome writes down for the cage where an account's home was elsewhere.
func (a *accounts) noteOldHome(name, oldHome string) error {
	p := a.path(account.OldHomesDir + "/" + name)
	if oldHome == "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	_, err := writeIfChanged(p, []byte(oldHome+"\n"))
	return err
}

// writeIfChanged writes data to path, making its directory, unless the
// file holds it already.
func writeIfChanged(path string, data []byte) (bool, error) {
	old, err := os.ReadFile(path) //nolint:gosec // a path the agent builds
	if err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	// systemd unit directories are world-readable. The mode is set again
	// because the agent's service runs with a strict umask.
	dir := filepath.Dir(path)
	if err := sysfile.MkdirAll(dir); err != nil {
		return false, fmt.Errorf("create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // see above
		return false, fmt.Errorf("set the mode of %s: %w", dir, err)
	}
	if err := writeFileMode(path, data, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// removeDropIn removes a drop-in and reports whether it was there.
func removeDropIn(path string) (bool, error) {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove %s: %w", path, err)
	}
	return true, nil
}
