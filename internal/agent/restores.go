// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// restores puts parts of backups back (ADR-0028, decision 7), one restore at a
// time per server. Everything is fetched first, beside where it goes: files
// into a hidden folder of the project's, databases into files of the agent's.
// Until all of it is there, nothing is changed. Then container apps whose data
// comes back are stopped, the databases are loaded, and last, each folder takes
// its place in one step.
//
// A whole project comes back in the same way, into one that is held (held.go):
// nothing of it is there yet that would have to be kept.
//
// How far it is, is kept on disk. An agent that starts again goes on from
// there; fetching begins anew.
type restores struct {
	host       *backup.Host
	backups    *backups
	databases  *databases
	sites      *sites
	procs      *processes
	containers *containerApps
	objects    func(kind string) []*agentv1.DesiredObject
	isRoot     func() bool
	// unpack writes an archive into a folder, as the project in its cage; and
	// unpackVolume as root of its containers.
	unpack       func(ctx context.Context, uid uint32, dir string, how backup.Unpacking, archive io.Reader) error
	unpackVolume func(ctx context.Context, a podman.Account, dir string, how backup.Unpacking, archive io.Reader) error
	// preparePodman makes what an account's volumes need.
	preparePodman func(ctx context.Context, a podman.Account) error
	// mailbox opens a mailbox for mail that comes back; nil without a mail server.
	mailbox func(box mailserver.Mailbox, id string) (*mailserver.Return, error)
	// webmail has what mailboxes have in it; nil without webmail.
	webmail boxKeeper
	// downloads has room for as many as may go on at once.
	downloads chan struct{}
	log       *slog.Logger
	wake      chan struct{}
	// waitDatabase is how long a new database may take to be there.
	waitDatabase time.Duration

	// moving reports whether an account is moved here, or any with "".
	moving func(acct string) bool
	// settled reports whether something of an account may run (accounts.isMade); nil for all that have a home.
	settled func(acct string) bool

	mu     sync.Mutex // taken after backups.mu
	states map[string]*restoreState
	loaded bool
	going  *going
}

// going is the restore that goes on, and what ends it.
type going struct {
	acct   string
	cancel context.CancelFunc
	done   chan struct{}
}

// restoreDir has a folder for each account, root's: the last restore's state,
// and while it goes on, what was asked, with the repository's password, and the
// databases' files.
const restoreDir = "/var/lib/innkeeper/restore"

const (
	restoreStateFile   = "state"
	restoreRequestFile = "request"
)

// Where a restore is.
const (
	restoreFetching = "fetching"
	restoreChanging = "changing"
	restoreEnded    = "ended"
)

// restoreState is an account's last restore.
type restoreState struct {
	ID      string `json:"id"`
	Phase   string `json:"phase"`
	InPlace bool   `json:"in_place,omitempty"`
	// Whole says that all of the project comes back: the last item is its home.
	Whole bool          `json:"whole,omitempty"`
	Items []restoreItem `json:"items,omitempty"`
	// Undo says why the databases get back what they had.
	Undo string `json:"undo,omitempty"`
	// Open says that the databases' users have their rights again.
	Open bool `json:"open,omitempty"`
	// Folder is the new folder in the home, once it has its name.
	Folder string         `json:"folder,omitempty"`
	Result *restoreResult `json:"result,omitempty"`
}

// undoable reports whether a database that cannot be loaded gets back what it
// had, and the others with it.
func (st *restoreState) undoable() bool { return st.InPlace && !st.Whole }

// restoreItem is how far a part of a restore is.
type restoreItem struct {
	// App is the container app whose Volumes come back, in the place of what is
	// there.
	App      string          `json:"app,omitempty"`
	Volumes  []restoreVolume `json:"volumes,omitempty"`
	Engine   string          `json:"engine,omitempty"`
	Database string          `json:"database,omitempty"` // the one that is filled
	Stage    string          `json:"stage,omitempty"`
	// Before says that there is a copy of the database as it was.
	Before bool `json:"before,omitempty"`
	// Inode is the fetched file's or folder's, to tell it from the one that it
	// takes the place of.
	Inode uint64 `json:"inode,omitempty"`
	// Messages is how many go into a mailbox.
	Messages uint64 `json:"messages,omitempty"`
	// Missing says what could not be made again, and Problem why it failed.
	Missing string `json:"missing,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// restoreVolume is how far a volume of an app is.
type restoreVolume struct {
	Name  string `json:"name"`
	Inode uint64 `json:"inode,omitempty"` // as in restoreItem
	Done  bool   `json:"done,omitempty"`
}

// The stages of an item.
const (
	itemChanging = "changing"
	itemDone     = "done"
	itemBack     = "back" // it has again what it had
)

type restoreResult struct {
	Problem  string `json:"problem,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Missing  string `json:"missing,omitempty"`
	Messages uint64 `json:"messages,omitempty"`
}

func newRestores(b *backups, web *sites, procs *processes, containers *containerApps) *restores {
	r := &restores{
		host: b.host, backups: b, databases: b.databases, sites: web, procs: procs, containers: containers,
		isRoot: b.isRoot, unpack: unpackInCage(systemdManager{root: "/"}), unpackVolume: unpackInNamespace,
		preparePodman: containers.preparePodman,
		log:           b.log, wake: make(chan struct{}, 1), waitDatabase: 10 * time.Minute, downloads: make(chan struct{}, maxBackupDownloads),
	}
	b.restoring, b.idBase, b.databases.closed, containers.held = r.goesOn, containers.host.IDBase, r.closed, r.holds
	return r
}

func (r *restores) dir(acct string, name ...string) string {
	return filepath.Join(append([]string{r.host.Root, restoreDir, acct}, name...)...)
}

// load reads the states from disk, the first time. The caller holds mu.
func (r *restores) load() {
	if r.loaded {
		return
	}
	r.loaded, r.states = true, map[string]*restoreState{}
	files, _ := filepath.Glob(r.dir("*", restoreStateFile))
	for _, f := range files {
		acct := filepath.Base(filepath.Dir(f))
		var st restoreState
		body, err := readTo(f, 1<<20)
		if err == nil {
			err = json.Unmarshal(body, &st)
		}
		if err != nil {
			r.log.Error("a restore's state cannot be read", "account", acct, "error", err)
			continue
		}
		r.states[acct] = &st
	}
}

// save writes an account's state. The caller holds mu.
func (r *restores) save(acct string, st *restoreState) error {
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.dir(acct), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(r.dir(acct, restoreStateFile), body)
}

// change sets a restore's state, and fails if that cannot be kept: what is done
// next could not be told from what was done before.
func (r *restores) change(acct string, st *restoreState, change func()) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.states[acct] != st {
		return errRemoved
	}
	change()
	if err := r.save(acct, st); err != nil {
		return fmt.Errorf("keep how far the restore is: %w", err)
	}
	return nil
}

var errRemoved = errors.New("the project was removed")

// goesOn reports whether something is put back into an account, or all of it is
// moved here.
func (r *restores) goesOn(acct string) bool {
	return r.moving != nil && r.moving(acct) || r.puts(acct)
}

// puts reports whether something of a backup is put back into an account, and
// nothing else.
func (r *restores) puts(acct string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	st := r.states[acct]
	return st != nil && st.Phase != restoreEnded
}

// goesOnAnywhere reports whether anything is being put back.
func (r *restores) goesOnAnywhere() bool {
	if r.moving != nil && r.moving("") {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	for _, st := range r.states {
		if st.Phase != restoreEnded {
			return true
		}
	}
	return false
}

// ended reports whether an account's last restore ended.
func (r *restores) ended(acct string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	st := r.states[acct]
	return st != nil && st.Phase == restoreEnded
}

// closed reports whether a database's users are to be kept out of it: it is
// emptied and loaded, and a site that saw it empty may offer strangers its
// installer. Nothing else is to work on it either, as loading may take long.
func (r *restores) closed(db string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	for _, st := range r.states {
		if st.Phase == restoreChanging && !st.Open &&
			slices.ContainsFunc(st.Items, func(i restoreItem) bool { return i.Database == db }) {
			return true
		}
	}
	return false
}

// holds reports whether an app is to stay stopped, as its data comes back.
func (r *restores) holds(acct, app string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	st := r.states[acct]
	return st != nil && st.Phase == restoreChanging && !st.Open &&
		slices.ContainsFunc(st.Items, func(i restoreItem) bool { return i.App == app }) || restingAccounts(r.objects)[acct]
}

func (r *restores) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetListBackupFiles() != nil:
		return r.list(ctx, req.GetListBackupFiles()), true
	case req.GetListBackupMailboxes() != nil:
		return r.listMail(ctx, req.GetListBackupMailboxes()), true
	case req.GetStartRestore() != nil:
		return r.start(req.GetStartRestore()), true
	case req.GetReadRestore() != nil:
		return r.read(req.GetReadRestore()), true
	case req.GetDownloadBackup() != nil:
		return r.download(ctx, req), true
	}
	return nil, false
}

// reader returns what reads from the backup that a request names, or a refusal.
func (r *restores) reader(ctx context.Context, src *agentv1.BackupSource) (*backup.Reader, *agentv1.AgentResponse) {
	reader, bad := r.source(src)
	if bad != nil {
		return nil, bad
	}
	if err := r.host.EnsureTool(ctx); err != nil {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return reader, nil
}

// source checks what a request says of a backup.
func (r *restores) source(src *agentv1.BackupSource) (*backup.Reader, *agentv1.AgentResponse) {
	p, ok := backupPlaceOf(src.GetPlace())
	if !ok {
		return nil, refusal(agentv1.AgentError_CODE_INVALID, "this agent does not know the kind of place; update it")
	}
	reader, err := r.host.Reader(backup.Source{
		Account: src.GetAccount(), Repository: src.GetRepository(), Password: src.GetPassword(), Snapshot: src.GetSnapshot(), Place: p,
	})
	if err != nil {
		return nil, refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	if _, ok := r.backups.factsOf(src.GetAccount()); !ok {
		return nil, refusal(agentv1.AgentError_CODE_NOT_FOUND, "the account is not on this server")
	}
	if !r.isRoot() || !r.backups.units.Running() {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, "backups are read by systemd services, and need an agent that runs as root")
	}
	return reader, nil
}

var backupTypes = map[string]agentv1.BackupFileType{
	backup.TypeFile: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, backup.TypeFolder: agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER,
	backup.TypeLink: agentv1.BackupFileType_BACKUP_FILE_TYPE_LINK,
}

// maxListed bounds a list's size in the answer, which has room for 1 MiB.
const maxListed = 900 << 10

var errEnough = errors.New("the answer is full")

func (r *restores) list(ctx context.Context, q *agentv1.ListBackupFilesRequest) *agentv1.AgentResponse {
	reader, bad := r.reader(ctx, q.GetSource())
	if bad != nil {
		return bad
	}
	out := &agentv1.ListBackupFilesResponse{}
	size, found, folder := 0, false, false
	sizes := map[string]*agentv1.BackupFile{}
	sum := q.GetFolderSizes() && !q.GetBelow()
	err := reader.List(ctx, q.GetPath(), q.GetBelow() || sum, func(n backup.Node) error {
		if n.Path == q.GetPath() {
			found, folder = true, n.Type == backup.TypeFolder
			return nil
		}
		if first, _, in := strings.Cut(strings.TrimPrefix(n.Path, q.GetPath()+"/"), "/"); sum && in {
			if f := sizes[first]; f != nil {
				f.Size += n.Size
			}
			return nil
		}
		f := &agentv1.BackupFile{
			Path: strings.ToValidUTF8(strings.TrimPrefix(n.Path, q.GetPath()+"/"), "\uFFFD"), Size: n.Size, ModifiedAt: timestamppb.New(n.Time),
			Type: cmp.Or(backupTypes[n.Type], agentv1.BackupFileType_BACKUP_FILE_TYPE_OTHER),
		}
		if size += proto.Size(f) + 8; size > maxListed {
			out.Truncated = true
			return errEnough
		}
		out.Files = append(out.Files, f)
		if sum && n.Type == backup.TypeFolder {
			sizes[path.Base(n.Path)] = f
		}
		return nil
	})
	switch {
	case err != nil && !errors.Is(err, errEnough):
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	case !found || !folder:
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the backup has no such folder")
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListBackupFiles{ListBackupFiles: out}}
}

// maxRestoreItems is how many parts one restore puts back, and maxWholeItems
// how many databases, container apps and mailboxes a whole project has.
const (
	maxRestoreItems = 50
	maxWholeItems   = 5000
)

var restoreFolderForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// checkRestoreItems returns the state of a new restore, or why it cannot be.
func (r *restores) checkRestoreItems(q *agentv1.StartRestoreRequest) (*restoreState, error) {
	acct := q.GetSource().GetAccount()
	st := &restoreState{ID: q.GetId(), Phase: restoreFetching, InPlace: q.GetFolder() == "", Whole: q.GetWhole()}
	most := maxRestoreItems
	if st.Whole {
		most = maxWholeItems
	}
	switch n := len(q.GetItems()); {
	case !st.InPlace && !restoreFolderForm.MatchString(q.GetFolder()):
		return nil, errors.New("the new folder's name is not valid")
	case n == 0 || n > most:
		return nil, fmt.Errorf("a restore puts back 1 to %d parts of a backup", most)
	case st.Whole && !st.InPlace:
		return nil, errors.New("a whole project does not go into a folder")
	case st.Whole && !heldAccounts(r.objects)[acct]:
		return nil, errors.New("the project does not wait for its data: all of it cannot be put back while it runs")
	}
	var files, dbs, apps []string
	var mailboxes []*agentv1.RestoreMailbox
	for _, i := range q.GetItems() {
		switch i := i.GetItem().(type) {
		case *agentv1.RestoreItem_File:
			if err := checkRestoreFile(i.File, st.InPlace); err != nil && (!st.Whole || i.File != "") {
				return nil, err
			}
			for _, f := range files {
				if overlap(f, i.File) {
					return nil, fmt.Errorf("%s and %s are one in the other", f, i.File)
				}
			}
			files = append(files, i.File)
			st.Items = append(st.Items, restoreItem{})
		case *agentv1.RestoreItem_Database:
			d := i.Database
			if err := errors.Join(database.CheckEngine(d.GetEngine()), database.CheckFullName(acct, d.GetName()), database.CheckFullName(acct, d.GetTo())); err != nil {
				return nil, err
			}
			if st.InPlace != (d.GetName() == d.GetTo()) || slices.Contains(dbs, d.GetEngine()+d.GetTo()) {
				return nil, fmt.Errorf("the database %s cannot go into %s", d.GetName(), d.GetTo())
			}
			dbs = append(dbs, d.GetEngine()+d.GetTo())
			st.Items = append(st.Items, restoreItem{Engine: d.GetEngine(), Database: d.GetTo()})
		case *agentv1.RestoreItem_ContainerApp:
			if process.CheckName(i.ContainerApp) != nil || slices.Contains(apps, i.ContainerApp) {
				return nil, fmt.Errorf("the container app %q cannot be put back", i.ContainerApp)
			}
			apps = append(apps, i.ContainerApp)
			item := restoreItem{}
			if st.Whole {
				item.App = i.ContainerApp // its server may only just get it
			} else if st.InPlace {
				if _, _, bad := r.containers.find(acct, i.ContainerApp, ""); bad != nil {
					return nil, errors.New(bad.GetError().GetMessage())
				}
				item.App = i.ContainerApp
			}
			st.Items = append(st.Items, item)
		case *agentv1.RestoreItem_Mailbox:
			m := i.Mailbox
			if _, _, ok := r.liveMailbox(acct, m.GetTo()); !ok {
				return nil, fmt.Errorf("there is no mailbox %s on this server", m.GetAddress())
			}
			for _, o := range mailboxes {
				if o.GetTo() == m.GetTo() && (o.GetFolder() == m.GetFolder() || o.GetFolder() == "" || m.GetFolder() == "") {
					return nil, fmt.Errorf("%s is named twice", m.GetAddress())
				}
			}
			mailboxes = append(mailboxes, m)
			st.Items = append(st.Items, restoreItem{})
		default:
			return nil, errors.New("this agent does not know a part that is to be put back; update it")
		}
	}
	return st, nil
}

// checkRestoreFile checks a path from the home.
func checkRestoreFile(p string, inPlace bool) error {
	if p != "" && (!filepath.IsLocal(p) || path.Clean(p) != p || p == "." || strings.ContainsRune(p, 0)) {
		return errors.New("a path is not valid")
	}
	if !inPlace {
		return nil
	}
	switch first, _, _ := strings.Cut(p, "/"); {
	case p == "" || p == "sites":
		return errors.New("choose single sites or folders to put back in place, or put them beside what is there")
	case first == ".innkeeper":
		return errors.New("what is in .innkeeper is the server's own, and is not put back in place")
	}
	return nil
}

// overlap reports whether one of two paths is the other, or in it.
func overlap(a, b string) bool {
	return a == b || a == "" || b == "" || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

const notMade = "the server has not made the project yet"

// made reports whether a project is made: it has its home, and all else that it needs. The control plane knows of one
// before the agent has come to it: with a hundred new ones, or while the server installs something for the first of them,
// that takes minutes.
func (r *restores) made(acct string) bool {
	if r.settled != nil && !r.settled(acct) {
		return false
	}
	fi, err := os.Lstat(filepath.Join(r.sites.root, account.Home(acct)))
	return err == nil && fi.IsDir()
}

func (r *restores) start(q *agentv1.StartRestoreRequest) *agentv1.AgentResponse {
	acct := q.GetSource().GetAccount()
	if u, err := uuid.Parse(q.GetId()); err != nil || u.String() != q.GetId() {
		return refusal(agentv1.AgentError_CODE_INVALID, "the restore's ID is not valid")
	}
	if _, bad := r.source(q.GetSource()); bad != nil {
		return bad
	}
	if q.GetWhole() {
		q = proto.CloneOf(q)
		q.Items = append(q.Items, &agentv1.RestoreItem{Item: &agentv1.RestoreItem_File{File: ""}})
	}
	st, err := r.checkRestoreItems(q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	body, err := proto.Marshal(q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartRestore{StartRestore: &agentv1.StartRestoreResponse{}}}
	r.backups.mu.Lock()
	defer r.backups.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if old := r.states[acct]; old != nil && old.ID == q.GetId() {
		return started
	}
	for _, other := range r.states {
		if other.Phase != restoreEnded {
			return refusal(agentv1.AgentError_CODE_BUSY, "another restore runs on this server")
		}
	}
	if r.backups.goesOnLocked(acct) {
		return refusal(agentv1.AgentError_CODE_BUSY, "the project is being backed up")
	}
	if st.Whole && !r.made(acct) {
		return refusal(agentv1.AgentError_CODE_BUSY, notMade)
	}
	if r.moving != nil && r.moving(acct) {
		return refusal(agentv1.AgentError_CODE_BUSY, "the project is being moved here")
	}
	err = os.RemoveAll(r.dir(acct))
	if err == nil {
		err = os.MkdirAll(r.dir(acct), 0o700)
	}
	if err == nil {
		err = os.WriteFile(r.dir(acct, restoreRequestFile), body, 0o600)
	}
	if err == nil {
		err = r.save(acct, st)
	}
	if err != nil {
		_ = os.RemoveAll(r.dir(acct))
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	r.states[acct] = st
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return started
}

func (r *restores) read(q *agentv1.ReadRestoreRequest) *agentv1.AgentResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	st := r.states[q.GetAccount()]
	if st == nil || st.ID != q.GetId() {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this restore")
	}
	out := &agentv1.ReadRestoreResponse{}
	if res := st.Result; res != nil {
		out.Result = &agentv1.RestoreResult{Problem: res.Problem, Folder: res.Folder, Missing: res.Missing, Messages: res.Messages}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadRestore{ReadRestore: out}}
}

// background does the restores, those from before a restart of the agent too.
func (r *restores) background(ctx context.Context) {
	if !r.isRoot() || !r.backups.units.Running() {
		return
	}
	r.sweep()
	for {
		for r.step(ctx) && ctx.Err() == nil {
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
	}
}

// sweep removes what a restore gathered whose agent was cut short between its
// end and that, and what readings left.
func (r *restores) sweep() {
	r.host.SweepReadings()
	r.mu.Lock()
	r.load()
	ended := map[string]*restoreState{}
	for acct, st := range r.states {
		if st.Phase == restoreEnded {
			ended[acct] = st
		}
	}
	r.mu.Unlock()
	for acct, st := range ended {
		if j, err := r.job(acct, st); err == nil {
			j.clean()
		}
	}
}

// step does a restore that has not ended, and reports whether there was one.
func (r *restores) step(ctx context.Context) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.load()
	acct := ""
	for _, a := range slices.Sorted(maps.Keys(r.states)) {
		if r.states[a].Phase != restoreEnded {
			acct = a
			break
		}
	}
	if acct == "" {
		r.mu.Unlock()
		return false
	}
	st := r.states[acct]
	g := &going{acct: acct, cancel: cancel, done: make(chan struct{})}
	r.going = g
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.going = nil
		r.mu.Unlock()
		close(g.done)
	}()
	res := r.run(ctx, acct, st)
	if ctx.Err() != nil || res == nil {
		return true // the agent stops, and the next one goes on; or the account goes
	}
	// First what came of it, then what it gathered goes: the other way round, an
	// agent that is cut short in between could not tell.
	if err := r.change(acct, st, func() { st.Phase, st.Open, st.Result = restoreEnded, true, res }); err != nil {
		r.log.Error("end a restore", "account", acct, "error", err)
	}
	if r.sites != nil {
		r.sites.emptyPages(ctx, acct)
	}
	if j, err := r.job(acct, st); err == nil {
		j.clean()
	}
	r.log.Info("a restore ended", "account", acct, "problem", res.Problem, "missing", res.Missing)
	return true
}

// removeAccount ends an account's restore and forgets it.
func (r *restores) removeAccount(ctx context.Context, acct string) error {
	r.mu.Lock()
	r.load()
	delete(r.states, acct)
	g := r.going
	r.mu.Unlock()
	if g != nil && g.acct == acct { // it would write to what is removed
		g.cancel()
		select {
		case <-g.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return os.RemoveAll(r.dir(acct))
}

// restoreJob is a restore while it runs.
type restoreJob struct {
	*restores
	acct   string
	uid    uint32
	st     *restoreState
	req    *agentv1.StartRestoreRequest
	reader *backup.Reader
	// web is the web servers' group here, and webBefore in the backup.
	web, webBefore uint32
	// owners are the numbers that the project's users have in the backup.
	owners backup.Owners
	// server is what the backup says of itself.
	server backup.ServerFacts
}

// job returns a restore with what was asked, for as long as that is kept.
func (r *restores) job(acct string, st *restoreState) (*restoreJob, error) {
	j := &restoreJob{restores: r, acct: acct, st: st, req: &agentv1.StartRestoreRequest{}}
	body, err := readTo(r.dir(acct, restoreRequestFile), 4<<20)
	if err == nil {
		err = proto.Unmarshal(body, j.req)
	}
	return j, err
}

func (r *restores) run(ctx context.Context, acct string, st *restoreState) *restoreResult {
	fail := func(err error) *restoreResult {
		if ctx.Err() != nil {
			return nil // the agent stops, and the next one goes on
		}
		return &restoreResult{Problem: sentences(oneLine(err), "Nothing was changed")}
	}
	j, err := r.job(acct, st)
	if err != nil {
		return fail(fmt.Errorf("what was asked cannot be read any longer: %w", err))
	}
	facts, ok := r.backups.factsOf(acct)
	if !ok {
		return fail(errRemoved)
	}
	j.uid, j.web = facts.UID, facts.WebGID
	reader, bad := r.reader(ctx, j.req.GetSource())
	if bad != nil {
		return fail(errors.New(bad.GetError().GetMessage()))
	}
	j.reader = reader
	if st.Phase == restoreFetching {
		if err := j.fetch(ctx); err != nil {
			return fail(err)
		}
		if err := r.change(acct, st, func() { st.Phase = restoreChanging }); err != nil {
			return fail(err)
		}
	}
	return j.put(ctx)
}

// clean removes what a restore gathered.
func (j *restoreJob) clean() {
	if err := errors.Join(j.removeFetched(), j.removeMail()); err != nil {
		j.log.Error("remove what a restore gathered", "account", j.acct, "error", err)
	}
	if err := errors.Join(j.removeDumps(), os.RemoveAll(j.dir(j.acct, restoreRequestFile))); err != nil {
		j.log.Error("remove what a restore kept", "account", j.acct, "error", err)
	}
}

// removeDumps removes the databases' copies.
func (j *restoreJob) removeDumps() error {
	var errs []error
	for n := range j.st.Items {
		errs = append(errs, os.RemoveAll(j.dir(j.acct, fmt.Sprint(n))), os.RemoveAll(j.dir(j.acct, fmt.Sprint(n)+".before")))
	}
	return errors.Join(errs...)
}

// fetch gets everything from the backup, beside where it goes.
func (j *restoreJob) fetch(ctx context.Context) error {
	if err := errors.Join(j.removeFetched(), j.removeMail(), j.removeDumps()); err != nil { // of a try that was cut short
		return err
	}
	server, err := j.reader.Server(ctx)
	if err != nil {
		return err
	}
	j.server = server
	// One that lacks a number is from an earlier agent, so of this server.
	j.webBefore = cmp.Or(server.WebGID, j.web)
	j.owners = backup.Owners{UID: cmp.Or(server.UID, j.uid), IDBase: cmp.Or(server.IDBase, j.containers.host.IDBase(j.acct))}
	// lacks notes that the backup does not have a part of a whole project, which
	// stays empty. That is a problem, not something that is missing: the project
	// must not run by itself then.
	lacks := func(n int, err error, what string) error {
		if !j.st.Whole || !errors.Is(err, errNotInBackup) {
			return err
		}
		return j.change(j.acct, j.st, func() { j.st.Items[n].Stage, j.st.Items[n].Problem = itemDone, what })
	}
	for n, i := range j.req.GetItems() {
		switch i := i.GetItem().(type) {
		case *agentv1.RestoreItem_Database:
			name := i.Database.GetName()
			if err := lacks(n, j.fetchDatabase(ctx, n, i.Database), "The backup does not have the "+engineName(i.Database.GetEngine())+" database "+name+", which is empty"); err != nil {
				return fmt.Errorf("the database %s: %w", name, err)
			}
		case *agentv1.RestoreItem_ContainerApp:
			if j.st.Whole {
				if err := j.readyApp(ctx, i.ContainerApp); err != nil {
					return fmt.Errorf("the container app %s: %w", i.ContainerApp, err)
				}
			}
			if err := lacks(n, j.fetchApp(ctx, n, i.ContainerApp), "The backup has no data of the container app "+i.ContainerApp); err != nil {
				return fmt.Errorf("the data of %s: %w", i.ContainerApp, err)
			}
		case *agentv1.RestoreItem_Mailbox:
			err := j.fetchMail(ctx, n, i.Mailbox)
			if errors.Is(err, errNotInBackup) && j.st.Whole {
				// It is newer than the backup.
				err = j.change(j.acct, j.st, func() { j.st.Items[n].Stage = itemDone })
			}
			if err != nil {
				what := i.Mailbox.GetAddress()
				if f := i.Mailbox.GetFolder(); f != "" {
					what = f + " of " + what
				}
				return fmt.Errorf("%s: %w", what, err)
			}
		case *agentv1.RestoreItem_File:
			inode, err := j.fetchFile(ctx, n, path.Join(backup.InFiles, i.File), i.File)
			if err != nil {
				return fmt.Errorf("~/%s: %w", i.File, err)
			}
			if err := j.change(j.acct, j.st, func() { j.st.Items[n].Inode = inode }); err != nil {
				return err
			}
		}
	}
	return nil
}

var errNotInBackup = errors.New("it is not in the backup")

// fetchDatabase gets the files of a database's copy.
func (j *restoreJob) fetchDatabase(ctx context.Context, n int, d *agentv1.RestoreDatabase) error {
	names, err := databaseFiles(ctx, j.reader, d.GetEngine(), d.GetName())
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return errNotInBackup
	}
	for _, name := range names {
		f, err := j.host.NewFile(j.dir(j.acct, fmt.Sprint(n), name))
		if err != nil {
			return err
		}
		if err := errors.Join(j.reader.Copy(ctx, path.Join(backup.InDatabases, d.GetEngine(), name), f), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// put changes what is there: the databases first, as they may fail, then the
// files, which only take their places. Apps whose data comes back stand still
// for all of it.
func (j *restoreJob) put(ctx context.Context) *restoreResult {
	st, res := j.st, &restoreResult{}
	err := j.haltApps(ctx)
	if err == nil {
		err = j.putDatabases(ctx)
	}
	if err == nil {
		err = j.putFiles(ctx)
	}
	if err == nil {
		err = j.putMail(ctx)
	}
	openErr := error(nil)
	if ctx.Err() == nil {
		openErr = j.open(ctx)
	}
	if ctx.Err() != nil {
		return nil // the next agent goes on
	}
	if openErr != nil {
		j.log.Error("let a restored database's users in again; that is tried again soon", "account", j.acct, "error", openErr)
	}
	if err != nil {
		res.Problem = sentences(oneLine(err))
		return res
	}
	var problems, missing []string
	for _, i := range st.Items {
		problems, missing = append(problems, i.Problem), append(missing, i.Missing)
		res.Messages += i.Messages
	}
	if st.InPlace {
		if err := j.sites.relabel(ctx, j.acct); err != nil {
			j.log.Error("label the files of an account's sites again", "account", j.acct, "error", err)
		}
	}
	if st.InPlace && !st.Whole { // nothing of a whole one runs yet
		missing = append(missing, j.restart(ctx)...)
	}
	res.Folder, res.Problem, res.Missing = st.Folder, sentences(problems...), sentences(missing...)
	return res
}

// haltApps stops the container apps whose data comes back. They are held since
// the restore began to change things, and until open.
func (j *restoreJob) haltApps(ctx context.Context) error {
	for _, i := range j.st.Items {
		if i.App == "" {
			continue
		}
		if err := j.containers.halt(ctx, j.acct, i.App); err != nil {
			changed := ". Nothing was changed"
			if slices.ContainsFunc(j.st.Items, func(i restoreItem) bool { return i.Stage != "" }) {
				changed = "" // it was cut short before
			}
			return fmt.Errorf("the container app %s could not be stopped: %w%s", i.App, err, changed)
		}
	}
	return nil
}

func (j *restoreJob) putDatabases(ctx context.Context) error {
	st := j.st
	as, err := j.host.DumpAs()
	if err != nil {
		return err
	}
	for n, i := range j.req.GetItems() {
		d := i.GetDatabase()
		if d == nil || st.Undo != "" || st.Items[n].Stage == itemDone {
			continue
		}
		err := j.putDatabase(ctx, n, d, as)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			continue
		}
		why := fmt.Sprintf("The database %s could not be loaded: %s", d.GetName(), strings.TrimRight(oneLine(err), "."))
		if err := j.change(j.acct, st, func() {
			if st.undoable() {
				st.Undo = why
			} else {
				// Nothing else depends on a new database, and there is nothing
				// that one of a whole project could go back to.
				st.Items[n].Stage, st.Items[n].Problem = itemDone, why+". "+d.GetTo()+" is empty"
			}
		}); err != nil {
			return err
		}
	}
	if st.Undo == "" {
		return nil
	}
	// All of them, so that they fit together.
	lost := ""
	for n, i := range j.req.GetItems() {
		d, item := i.GetDatabase(), &st.Items[n]
		if d == nil || item.Stage != itemChanging && item.Stage != itemDone {
			continue
		}
		e := j.databases.engines[d.GetEngine()]
		err := e.Reset(ctx, d.GetTo())
		if err == nil && !item.Before {
			err = errors.New("it could not be read before the restore either")
		}
		if err == nil {
			err = e.Load(ctx, j.loadRequest(n, ".before", d.GetTo(), d.GetTo(), as))
		}
		var partial *dump.PartialError
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && !errors.As(err, &partial) {
			lost += fmt.Sprintf(" The database %s could not get back what it had, and is empty now: %s. The backup that was made before this restore has it.", d.GetTo(), strings.TrimRight(oneLine(err), "."))
		}
		if err := j.change(j.acct, st, func() { item.Stage = itemBack }); err != nil {
			return err
		}
	}
	if lost != "" {
		return errors.New(st.Undo + "." + lost)
	}
	return errors.New(st.Undo + ". Everything is as it was before")
}

func (j *restoreJob) loadRequest(n int, suffix, name, to string, as *syscall.Credential) dump.LoadRequest {
	return dump.LoadRequest{Database: to, As: as, Open: func(kind string) (*os.File, error) {
		return os.Open(j.dir(j.acct, fmt.Sprint(n)+suffix, name+kind))
	}}
}

// putDatabase empties a database and loads it.
func (j *restoreJob) putDatabase(ctx context.Context, n int, d *agentv1.RestoreDatabase, as *syscall.Credential) error {
	e, item := j.databases.engines[d.GetEngine()], &j.st.Items[n]
	if e == nil {
		return errors.New("this agent does not run " + engineName(d.GetEngine()))
	}
	if err := j.waitFor(ctx, d); err != nil {
		return err
	}
	if err := e.Ensure(ctx); err != nil {
		return err
	}
	if item.Stage == "" && j.st.undoable() {
		// Nobody writes to it from here on, so that nothing is lost if it must
		// get back what it had.
		if err := errors.Join(j.databases.applyUsers(ctx, j.acct, d.GetEngine(), d.GetTo()), e.EndSessions(ctx, d.GetTo())); err != nil {
			return err
		}
		dir := fmt.Sprint(n) + ".before"
		if err := os.RemoveAll(j.dir(j.acct, dir)); err != nil {
			return err
		}
		before := true
		j.databases.dump(ctx, d.GetEngine(), []string{d.GetTo()}, as, j.host.Now(), func(db, suffix string) (io.WriteCloser, error) {
			return j.host.NewFile(j.dir(j.acct, dir, db+suffix))
		}, func(db string, err error) {
			var partial *dump.PartialError
			before = errors.As(err, &partial)
			j.log.Warn("a database that is about to be restored cannot be read as a whole", "database", db, "error", err)
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := j.change(j.acct, j.st, func() { item.Stage, item.Before = itemChanging, before }); err != nil {
			return err
		}
	}
	if err := e.Reset(ctx, d.GetTo()); err != nil {
		return err
	}
	err := e.Load(ctx, j.loadRequest(n, "", d.GetName(), d.GetTo(), as))
	missing := ""
	var partial *dump.PartialError
	if errors.As(err, &partial) {
		err, missing = nil, fmt.Sprintf("Of the %s database %s, this could not be made again: %s", engineName(d.GetEngine()), d.GetName(), oneLine(partial))
	}
	if err != nil {
		if !j.st.undoable() && ctx.Err() == nil {
			_ = e.Reset(ctx, d.GetTo()) // no half of it stays
		}
		return err
	}
	return j.change(j.acct, j.st, func() { item.Stage, item.Missing = itemDone, missing })
}

// waitFor waits until a database is in the desired state: the control plane
// adds a new one as it asks for the restore.
func (j *restoreJob) waitFor(ctx context.Context, d *agentv1.RestoreDatabase) error {
	for end := time.Now().Add(j.waitDatabase); ; {
		if slices.Contains(j.databases.accountDatabases(j.acct)[d.GetEngine()], d.GetTo()) {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("the database %s is not on this server", d.GetTo())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// open gives the databases' users their rights again, and has the container
// apps that were stopped run.
func (j *restoreJob) open(ctx context.Context) error {
	if err := j.change(j.acct, j.st, func() { j.st.Open = true }); err != nil {
		return err
	}
	var errs []error
	for _, i := range j.st.Items {
		if i.Database != "" {
			errs = append(errs, j.databases.applyUsers(ctx, j.acct, i.Engine, i.Database))
		}
	}
	for _, i := range j.st.Items {
		if i.App != "" {
			j.containers.release(j.acct, i.App)
		}
	}
	return errors.Join(errs...)
}
