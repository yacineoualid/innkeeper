// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// backups backs projects up when the control plane asks for it (ADR-0028). One
// goes on at a time, as a service that outlives a restart of the agent. The
// agent keeps on disk how far the last one of each account is.
type backups struct {
	host  *backup.Host
	units unitManager
	// databases knows the accounts' databases and their engines.
	databases *databases
	// restoring reports whether a backup of an account is being put back; nil
	// for never. It is asked with mu held.
	restoring func(acct string) bool
	// webGroup is the ID of the web servers' group, 0 if there is none.
	webGroup func() uint32
	// keep puts what people have in webmail beside their messages, by the IDs of their
	// mailboxes; nil without a mail server.
	keep func(acct string, uid uint32, boxes map[string]string)
	// idBase is podman.Host.IDBase.
	idBase func(acct string) uint32
	// objects are the node's desired objects of a kind.
	objects func(kind string) []*agentv1.DesiredObject
	// identity are the files with which this server proves that it is itself.
	identity []string
	isRoot   func() bool
	log      *slog.Logger
	// poll is how often a backup that goes on is looked at.
	poll time.Duration
	wake chan struct{}

	mu sync.Mutex
	// states are the last backups, by account.
	states map[string]*backupState
	loaded bool
	// dumping is the account whose databases are being dumped, if any.
	dumping *dumping
}

// dumping is what it takes to end an account's dumps.
type dumping struct {
	acct   string
	cancel context.CancelFunc
	done   chan struct{}
}

func newBackups(tool func(ctx context.Context, tool string) error, dbs *databases) *backups {
	return &backups{
		databases: dbs, host: backup.NewHost(tool), units: systemctlUnits{root: "/"}, isRoot: func() bool { return os.Geteuid() == 0 },
		log: slog.Default(), poll: 2 * time.Second, wake: make(chan struct{}, 1),
	}
}

// Where a backup is.
const (
	backupPreparing = "preparing" // its service is about to be started
	backupStarted   = "started"
	backupEnded     = "ended"
)

// backupState is an account's last backup, as it is kept on disk.
type backupState struct {
	ID    string `json:"id"`
	Phase string `json:"phase"`
	// Taken is when it was taken on, and GaveWay says that it was ended because
	// another one waited.
	Taken   time.Time `json:"taken,omitzero"`
	GaveWay bool      `json:"gave_way,omitempty"`
	// Asked is when the service was started.
	Asked time.Time `json:"asked,omitzero"`
	// Missing says which databases could not be dumped before that.
	Missing []string `json:"missing,omitempty"`
	// Result is there once it ended.
	Result *backup.Result `json:"result,omitempty"`
}

const backupStateFile = "state"

func (b *backups) stateFile(acct string) string {
	return filepath.Join(b.host.Root, backup.Dir, acct, backupStateFile)
}

// load reads the states from disk, the first time. The caller holds mu.
func (b *backups) load() {
	if b.loaded {
		return
	}
	b.loaded, b.states = true, map[string]*backupState{}
	files, _ := filepath.Glob(b.stateFile("*"))
	for _, f := range files {
		acct := filepath.Base(filepath.Dir(f))
		var st backupState
		body, err := readTo(f, 2<<20)
		if err == nil {
			err = json.Unmarshal(body, &st)
		}
		if err != nil {
			b.log.Warn("a backup's state cannot be read", "account", acct, "error", err)
			continue
		}
		b.states[acct] = &st
	}
}

// save writes an account's state. The caller holds mu.
func (b *backups) save(acct string, st *backupState) error {
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	name := b.stateFile(acct)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(name, body)
}

func (b *backups) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetTryBackupPlace() != nil:
		return b.try(ctx, req.GetTryBackupPlace()), true
	case req.GetStartBackup() != nil:
		return b.start(req.GetStartBackup()), true
	case req.GetStartOwnBackup() != nil:
		return b.startOwn(req.GetStartOwnBackup()), true
	case req.GetReadBackup() != nil:
		return b.read(req.GetReadBackup()), true
	case req.GetDeleteRepository() != nil:
		return b.deleteRepository(ctx, req.GetDeleteRepository()), true
	}
	return nil, false
}

func backupPlaceOf(p *agentv1.BackupPlace) (backup.Place, bool) {
	if s := p.GetS3(); s != nil {
		return backup.Place{S3: &backup.S3{
			Endpoint: s.GetEndpoint(), Region: s.GetRegion(), Bucket: s.GetBucket(), KeyID: s.GetAccessKeyId(), Key: s.GetSecretAccessKey(),
		}}, true
	}
	return backup.Place{Directory: p.GetDirectory()}, p.GetDirectory() != ""
}

func (b *backups) try(ctx context.Context, r *agentv1.TryBackupPlaceRequest) *agentv1.AgentResponse {
	p, ok := backupPlaceOf(r.GetPlace())
	if !ok {
		return refusal(agentv1.AgentError_CODE_INVALID, "this agent does not know the kind of place; update it")
	}
	if !b.isRoot() {
		return refusal(agentv1.AgentError_CODE_FAILED, "the agent must run as root to make backups")
	}
	found, err := b.host.Try(ctx, p)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_TryBackupPlace{TryBackupPlace: &agentv1.TryBackupPlaceResponse{
		SameDisk: found.SameDisk, KeepsOldVersions: found.KeepsOldVersions,
	}}}
}

// deleteFor is how long one request deletes a repository's files.
const deleteFor = 20 * time.Second

// deleteRepository deletes all backups of a project that is gone.
func (b *backups) deleteRepository(ctx context.Context, r *agentv1.DeleteRepositoryRequest) *agentv1.AgentResponse {
	p, ok := backupPlaceOf(r.GetPlace())
	if !ok {
		return refusal(agentv1.AgentError_CODE_INVALID, "this agent does not know the kind of place; update it")
	}
	if !b.isRoot() {
		return refusal(agentv1.AgentError_CODE_FAILED, "the agent must run as root to delete backups")
	}
	if b.objects != nil {
		for _, o := range b.objects(account.Kind) {
			if o.GetId() == r.GetRepository() {
				return refusal(agentv1.AgentError_CODE_INVALID, "the project is on this server: its backups are not deleted")
			}
		}
	}
	more, err := b.host.DeleteRepository(ctx, p, r.GetRepository(), deleteFor)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteRepository{DeleteRepository: &agentv1.DeleteRepositoryResponse{More: more}}}
}

// factsOf returns what a restore must know of an account on this server, or
// false if the account is not this node's, or is being removed.
func (b *backups) factsOf(acct string) (backup.ServerFacts, bool) {
	var facts backup.ServerFacts
	if b.objects == nil {
		return facts, false
	}
	known := false
	for _, o := range b.objects(account.Kind) {
		if o.GetAccount().GetName() == acct && !o.GetDeleted() {
			facts.UID, known = o.GetAccount().GetUid(), true
		}
	}
	for _, o := range b.objects(container.Kind) {
		if c := o.GetContainerApp(); c.GetAccount() == acct {
			facts.IDBase = c.GetIdBase()
		}
	}
	if known && facts.IDBase == 0 && b.idBase != nil {
		facts.IDBase = b.idBase(acct) // its apps are gone, but not their volumes
	}
	if known && b.webGroup != nil {
		facts.WebGID = b.webGroup()
	}
	for _, o := range b.objects(post.DomainKind) {
		d := o.GetMailDomain()
		if d.GetAccount() != acct || o.GetDeleted() {
			continue
		}
		for _, m := range d.GetMailboxes() {
			if facts.Mailboxes == nil {
				facts.Mailboxes = map[string]string{}
			}
			facts.Mailboxes[m.GetId()] = m.GetName() + "@" + d.GetName()
		}
	}
	return facts, known
}

// goesOnLocked reports whether an account is being backed up. The caller holds
// mu.
func (b *backups) goesOnLocked(acct string) bool {
	b.load()
	st := b.states[acct]
	return st != nil && st.Phase != backupEnded
}

// goesOnAnywhere reports whether anything is being backed up.
func (b *backups) goesOnAnywhere() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	for acct := range b.states {
		if b.goesOnLocked(acct) {
			return true
		}
	}
	return false
}

// start takes a backup on. Getting restic may take a while, so the background
// goes on with it.
func (b *backups) start(r *agentv1.StartBackupRequest) *agentv1.AgentResponse {
	keep := backup.Keep{Days: r.GetKeep().GetDays(), Weeks: r.GetKeep().GetWeeks(), Months: r.GetKeep().GetMonths()}
	place, ok := backupPlaceOf(r.GetPlace())
	if !ok {
		return refusal(agentv1.AgentError_CODE_INVALID, "this agent does not know the kind of place; update it")
	}
	if err := backup.Check(r.GetId(), r.GetAccount(), r.GetRepository(), r.GetPassword(), keep, r.GetCheckPart(), r.GetForget()...); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	if !json.Valid(r.GetConfiguration()) {
		return refusal(agentv1.AgentError_CODE_INVALID, "the project's configuration is not valid")
	}
	if !b.isRoot() || !b.units.Running() {
		return refusal(agentv1.AgentError_CODE_FAILED, "backups are made by systemd services, and need an agent that runs as root")
	}
	acct := r.GetAccount()
	facts, ok := b.factsOf(acct)
	if !ok {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the account is not on this server")
	}
	if fi, err := os.Lstat(filepath.Join(b.host.Root, account.Home(acct))); err != nil || !fi.IsDir() {
		return refusal(agentv1.AgentError_CODE_FAILED, "the project's home is not on the server yet; it is made in a moment")
	}
	task := backup.Task{
		ID: r.GetId(), Account: acct, Nightly: r.GetNightly(), Keep: keep, Prune: r.GetPrune(), CheckPart: r.GetCheckPart(),
		BeforeRestore: r.GetBeforeRestore(), Forget: r.GetForget(),
	}
	if b.keep != nil && len(facts.Mailboxes) > 0 {
		b.keep(acct, facts.UID, facts.Mailboxes)
	}
	return b.take(acct, r.GetId(), func() error {
		return b.host.Prepare(task, place, r.GetRepository(), r.GetPassword(), r.GetConfiguration(), facts)
	})
}

// startOwn takes a backup of Innkeeper itself on.
func (b *backups) startOwn(r *agentv1.StartOwnBackupRequest) *agentv1.AgentResponse {
	keep := backup.Keep{Days: r.GetKeep().GetDays(), Weeks: r.GetKeep().GetWeeks(), Months: r.GetKeep().GetMonths()}
	place, ok := backupPlaceOf(r.GetPlace())
	if !ok {
		return refusal(agentv1.AgentError_CODE_INVALID, "this agent does not know the kind of place; update it")
	}
	if err := backup.CheckOwn(r.GetId(), r.GetRepository(), r.GetPassword(), keep, r.GetCheckPart()); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	if !b.isRoot() || !b.units.Running() {
		return refusal(agentv1.AgentError_CODE_FAILED, "backups are made by systemd services, and need an agent that runs as root")
	}
	task := backup.Task{ID: r.GetId(), Nightly: r.GetNightly(), Keep: keep, Prune: r.GetPrune(), CheckPart: r.GetCheckPart()}
	return b.take(backup.Own, r.GetId(), func() error { return b.host.PrepareOwn(task, place, r.GetRepository(), r.GetPassword()) })
}

// take has the background go on with a backup, once prepare has written what
// its service gets, unless another runs on the server.
func (b *backups) take(acct, id string, prepare func() error) *agentv1.AgentResponse {
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartBackup{StartBackup: &agentv1.StartBackupResponse{}}}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	if st := b.states[acct]; st != nil && st.ID == id {
		return started
	}
	for other, st := range b.states {
		if st.Phase != backupEnded {
			b.giveWayLocked(other, st)
			return refusal(agentv1.AgentError_CODE_BUSY, "another backup runs on this server")
		}
	}
	if b.restoring != nil && b.restoring(acct) {
		return refusal(agentv1.AgentError_CODE_BUSY, "a backup of the project is being put back")
	}
	if err := prepare(); err != nil {
		_ = b.host.Forget(acct)
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	st := &backupState{ID: id, Phase: backupPreparing, Taken: b.host.Now()}
	if err := b.save(acct, st); err != nil {
		_ = b.host.Forget(acct)
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	b.states[acct] = st
	select {
	case b.wake <- struct{}{}:
	default:
	}
	return started
}

// turn is how long a backup may take while others wait. One runs at a time, so
// without a limit a project whose backup takes for ever, be it with files that
// say they are huge or tables that it keeps locked, would leave the others
// without any. What it copied stays, and its next one goes on from there.
const turn = 2 * time.Hour

const tookTurn = "It took more than 2 hours, and other backups waited. The next one goes on from there"

// giveWayLocked ends a backup that had its turn, now that another one waits. The
// background sees that, and says why. The caller holds mu.
func (b *backups) giveWayLocked(acct string, st *backupState) {
	if st.GaveWay || st.Taken.IsZero() || b.host.Now().Sub(st.Taken) < turn {
		return
	}
	st.GaveWay = true
	if err := b.save(acct, st); err != nil {
		b.log.Error("cannot keep a backup's state", "account", acct, "error", err)
	}
	b.log.Warn("a backup is ended, as it took long and others wait", "account", acct)
	if b.dumping != nil && b.dumping.acct == acct {
		b.dumping.cancel()
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *backups) read(r *agentv1.ReadBackupRequest) *agentv1.AgentResponse {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	acct := r.GetAccount()
	if acct == "" {
		acct = backup.Own
	}
	st := b.states[acct]
	if st == nil || st.ID != r.GetId() {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this backup")
	}
	out := &agentv1.ReadBackupResponse{}
	if got := st.Result; got != nil {
		out.Result = &agentv1.BackupResult{
			Problem: got.Problem, Snapshot: got.Snapshot, Files: got.Files, Bytes: got.Bytes, AddedBytes: got.Added, Missing: got.Missing,
			StoredBytes: got.Stored, Pruned: got.Pruned, Checked: got.Checked, Damage: got.Damage, WhileRunning: got.WhileRunning,
		}
		if got.Snapshots != nil {
			out.Result.Snapshots, out.Result.Removed = &agentv1.SnapshotList{Ids: got.Snapshots}, &agentv1.SnapshotList{Ids: got.Removed}
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadBackup{ReadBackup: out}}
}

// background goes on with backups, those from before a restart of the agent
// too.
func (b *backups) background(ctx context.Context) {
	if !b.isRoot() || !b.units.Running() {
		return
	}
	for {
		wait := b.poll
		if !b.step(ctx) {
			wait = time.Hour // until start wakes it
		}
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		case <-time.After(wait):
		}
	}
}

// step goes on with each backup that has not ended, and reports whether there
// was one.
func (b *backups) step(ctx context.Context) bool {
	b.mu.Lock()
	b.load()
	going := map[string]*backupState{}
	for acct, st := range b.states {
		if st.Phase != backupEnded {
			going[acct] = st
		}
	}
	b.mu.Unlock()
	for acct, st := range going {
		var end *backup.Result
		if st.Phase == backupPreparing {
			end = b.begin(ctx, acct, st)
		} else {
			end = b.look(ctx, acct, st)
		}
		if end != nil && ctx.Err() == nil {
			b.end(ctx, acct, st, end)
		}
	}
	return len(going) > 0
}

// change sets a backup's state, unless the account was removed meanwhile.
func (b *backups) change(acct string, st *backupState, change func()) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.states[acct] != st {
		return false
	}
	change()
	if err := b.save(acct, st); err != nil {
		b.log.Error("cannot keep a backup's state", "account", acct, "error", err)
	}
	return true
}

// begin starts a backup's service, and returns a result if that fails.
func (b *backups) begin(ctx context.Context, acct string, st *backupState) *backup.Result {
	if err := b.host.EnsureTool(ctx); err != nil {
		return &backup.Result{ID: st.ID, Problem: oneLine(err)}
	}
	var missing []string
	if acct == backup.Own {
		if err := b.host.GatherOwn(st.ID, b.identity); err != nil {
			return &backup.Result{ID: st.ID, Problem: "what belongs to Innkeeper could not be gathered: " + oneLine(err)}
		}
	} else {
		var whole bool
		if missing, whole = b.dumpAll(ctx, acct, st); !whole {
			if b.gaveWay(st) && ctx.Err() == nil {
				return &backup.Result{ID: st.ID, Problem: tookTurn}
			}
			return nil // the agent stops, and the next one begins again; or the account goes
		}
	}
	unit := backup.Unit(acct)
	_ = b.units.Systemctl(ctx, "reset-failed", unit) // from the last one
	// Set first: a service that is started and forgotten would run beside the
	// next one.
	if !b.change(acct, st, func() { st.Phase, st.Asked, st.Missing = backupStarted, b.host.Now(), missing }) {
		return nil
	}
	// Without --no-block, systemctl waits for the end.
	if err := b.units.Systemctl(ctx, "start", "--no-block", unit); err != nil {
		return &backup.Result{ID: st.ID, Problem: "the backup's service did not start: " + oneLine(err)}
	}
	return nil
}

// dumpAll is dump, unless the account is removed meanwhile, or the agent stops:
// it then returns false.
func (b *backups) dumpAll(ctx context.Context, acct string, st *backupState) (missing []string, whole bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &dumping{acct: acct, cancel: cancel, done: make(chan struct{})}
	b.mu.Lock()
	if b.states[acct] != st {
		b.mu.Unlock()
		return nil, false
	}
	b.dumping = d
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.dumping = nil
		b.mu.Unlock()
		close(d.done)
	}()
	missing = b.dump(ctx, acct)
	return missing, ctx.Err() == nil
}

// dumpLimit is how long an account's databases may take, all together.
const dumpLimit = 6 * time.Hour

// dump writes an account's databases to files, before its other files are
// read: what the database names, such as an upload, is then there. It returns
// what could not be dumped, for people. The rest is backed up all the same.
func (b *backups) dump(ctx context.Context, acct string) (missing []string) {
	if b.databases == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, dumpLimit)
	defer cancel()
	if err := b.host.RemoveDumps(acct); err != nil {
		return []string{"The databases could not be backed up: " + oneLine(err)}
	}
	as, err := b.host.DumpAs()
	if err != nil {
		return []string{"The databases could not be backed up: " + oneLine(err)}
	}
	byEngine := b.databases.accountDatabases(acct)
	for _, engine := range slices.Sorted(maps.Keys(byEngine)) {
		names := byEngine[engine]
		slices.Sort(names)
		b.databases.dump(ctx, engine, names, as, b.host.Now(), func(db, suffix string) (io.WriteCloser, error) {
			return b.host.CreateDump(acct, engine, db+suffix)
		}, func(db string, err error) {
			var partial *dump.PartialError
			if errors.As(err, &partial) {
				missing = append(missing, fmt.Sprintf("Of the %s database %s, this could not be backed up: %s", engineName(engine), db, oneLine(partial)))
				return
			}
			b.host.RemoveDump(acct, engine, db)
			if errors.Is(err, context.DeadlineExceeded) {
				err = errors.New("it took too long")
			}
			missing = append(missing, fmt.Sprintf("The %s database %s could not be backed up: %s", engineName(engine), db, oneLine(err)))
		})
	}
	return missing
}

// look returns a backup's result once its service ended.
func (b *backups) look(ctx context.Context, acct string, st *backupState) *backup.Result {
	unit := backup.Unit(acct)
	now, err := b.units.State(ctx, unit)
	if err != nil {
		b.log.Warn("look at a backup", "account", acct, "error", err)
		return nil
	}
	if goesOn(now) || now.Queued {
		if b.gaveWay(st) {
			// Without --no-block, this would wait until restic has ended.
			if err := b.units.Systemctl(ctx, "stop", "--no-block", unit); err != nil {
				b.log.Error("end a backup", "account", acct, "error", err)
			}
		}
		return nil
	}
	// The service does this itself, however it ends; but a project that stands
	// still for good is worse than anything else that can happen here.
	if acct != backup.Own {
		if err := b.host.Resume(ctx, acct); err != nil {
			b.log.Error("let a project go on after its backup", "account", acct, "error", err)
		}
	}
	got, err := b.host.Result(acct, st.ID)
	if err != nil {
		return &backup.Result{ID: st.ID, Problem: "what the backup says cannot be read: " + oneLine(err)}
	}
	if b.gaveWay(st) && (got == nil || got.Problem != "") {
		return &backup.Result{ID: st.ID, Problem: tookTurn}
	}
	if got != nil {
		if got.Problem == "" && acct != backup.Own {
			got.WhileRunning = !b.host.AtRest(acct)
			got.Missing = sentences(append(slices.Clone(st.Missing), got.Missing)...)
		}
		return got
	}
	why := "it was cut short"
	switch now.Result {
	case "timeout":
		why = "it took too long"
	case "", "success":
	default:
		why += " (" + now.Result + ")"
	}
	return &backup.Result{ID: st.ID, Problem: "The backup did not end as it should: " + why + ". The server's journal says more: journalctl -t innkeeper-backup"}
}

// gaveWay reports whether a backup had to end for another one.
func (b *backups) gaveWay(st *backupState) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return st.GaveWay
}

// sentences makes one text of several, each with its full stop.
func sentences(list ...string) string {
	var out []string
	for _, s := range list {
		if s = strings.TrimRight(s, ". "); s != "" {
			out = append(out, s+".")
		}
	}
	return strings.Join(out, " ")
}

func (b *backups) end(ctx context.Context, acct string, st *backupState, r *backup.Result) {
	if !b.change(acct, st, func() { st.Phase, st.Result = backupEnded, r }) {
		return
	}
	if err := b.host.Forget(acct); err != nil {
		b.log.Error("remove a backup's task", "account", acct, "error", err)
	}
	_ = b.units.Systemctl(ctx, "reset-failed", backup.Unit(acct)) // a failed unit stays listed until then
	b.log.Info("a backup ended", "account", acct, "problem", r.Problem, "missing", r.Missing, "damage", r.Damage)
}

// removeAccount ends an account's backup and forgets it. What was backed up
// stays where it is.
func (b *backups) removeAccount(ctx context.Context, acct string) error {
	b.mu.Lock()
	b.load()
	delete(b.states, acct)
	d := b.dumping
	b.mu.Unlock()
	if d != nil && d.acct == acct { // it would write to what is removed below
		d.cancel()
		select {
		case <-d.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if b.units.Running() {
		if err := b.units.Systemctl(ctx, "stop", backup.Unit(acct)); err != nil && !strings.Contains(err.Error(), "not loaded") {
			return err
		}
	}
	return errors.Join(
		os.RemoveAll(filepath.Join(b.host.Root, backup.Dir, acct)),
		os.RemoveAll(filepath.Join(b.host.Root, backup.CacheDir, acct)))
}
