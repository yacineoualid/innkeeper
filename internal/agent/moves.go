// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"cmp"
	"compress/gzip"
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

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/archives"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// moves bring the accounts of other servers here (ADR-0060). Their archives lie
// in a folder where only root can write. First somebody has the agent look into
// one, which writes nothing. Then what is in it goes into a project that is held
// (held.go), one move at a time per server.
//
// An archive is hostile. The agent, as root, only reads it. The project itself
// writes its files, in its cage, and its databases' owners load the dumps.
//
// A move reads the archive once from its beginning to its end. One that is cut
// short begins anew: nothing in the project is worth keeping yet.
//
// An account of a running server comes in the same way (ADR-0063, movesource.go). What
// is not in its archive, which are files and mail, comes with rsync.
type moves struct {
	restores *restores
	// folder is where the archives are, and state where a move's are kept.
	folder, state string
	lim           cpmove.Limits
	// archives reads archives, where that does no harm.
	archives *archives.Reader
	uploads  *uploads
	// unpack writes a home into a folder, as the project in its cage.
	unpack func(ctx context.Context, uid uint32, dir string, archive io.Reader) (backup.Unpacked, error)
	log    *slog.Logger
	wake   chan struct{}
	// looking has room for as many looks as may go on at once.
	looking chan struct{}
	// waitMailbox is for how long a move waits for its mailboxes.
	waitMailbox time.Duration
	// old are the running servers, and copying has room for as many accounts of theirs as
	// may be packed at once.
	old     *oldServers
	packing chan struct{}
	copier  copier
	// waits are the times between tries to go on with a copy that broke off.
	waits []time.Duration
	// image opens the image of a mailbox, and fetching reports whether its mail is being
	// fetched in another way; nil without a mail server.
	image    func(box mailserver.Mailbox) (mailImage, error)
	fetching func(box string) bool
	// forgetMail deletes all mail of a project; nil without a mail server.
	forgetMail func(project string) error

	mu     sync.Mutex
	ctx    context.Context // of the background, for looks; nil before it
	looks  []*look         // the latest last
	states map[string]*moveState
	loaded bool
	going  map[string]*moving // by the project
}

// moving is a move that goes on.
type moving struct {
	going
	st *moveState
	// at is what it is at, and source the archive that it reads. Without one, read and size
	// say how much of its files came, and how much there is.
	at string
	// from is the packed account that it reads.
	from       string
	source     *cpmove.Archive
	read, size int64
}

const (
	arrivalsDir = "arrivals"
	movesDir    = "/var/lib/innkeeper/moves"
	// maxLooks is how many of them are kept, and maxArrivals how many archives
	// are listed.
	maxLooks    = 200
	maxArrivals = 1000
	// maxFromServers is how many accounts of running servers come at once. Whoever asks
	// says how many it is to be. Archives are read one at a time, as they wait for the disk.
	maxFromServers = 5
)

// copyWaits: a server that is started again is back after some minutes.
var copyWaits = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute, 10 * time.Minute}

// look is a look into an archive.
type look struct {
	id, name           string
	cancel             context.CancelFunc
	source             *cpmove.Archive
	done               bool
	problem            string
	trouble            agentv1.OldServerTrouble
	at                 string
	size, came         int64
	manifest, contents []byte
	// notes are what went wrong before it was read.
	notes []string
}

// moveState is a project's last move. What was asked is kept beside it, while it
// goes on.
type moveState struct {
	ID    string `json:"id"`
	Ended bool   `json:"ended,omitempty"`
	// From says that the account is one of a running server.
	From bool `json:"from,omitempty"`
	// Result is a MoveResult.
	Result json.RawMessage `json:"result,omitempty"`
}

func newMoves(r *restores, old *oldServers, stateDir string) *moves {
	m := &moves{
		archives: &archives.Reader{Root: r.host.Root}, uploads: &uploads{folder: filepath.Join(stateDir, uploadsDir), space: spaceOf}, restores: r, folder: filepath.Join(stateDir, arrivalsDir), state: filepath.Join(r.host.Root, movesDir),
		unpack: unpackForeignInCage(systemdManager{root: "/"}), log: r.log, wake: make(chan struct{}, 1), looking: make(chan struct{}, 2), waitMailbox: waitMailbox,
		packing: make(chan struct{}, maxFromServers), copier: cageCopier{systemd: systemdManager{root: "/"}}, waits: copyWaits, going: map[string]*moving{},
	}
	m.old, r.moving = old, m.goesOn
	return m
}

func (m *moves) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetListArrivals() != nil:
		return m.list(), true
	case req.GetDeleteArrival() != nil:
		if from := req.GetDeleteArrival().GetFrom(); from != nil {
			return m.deletePacked(from), true
		}
		if id := req.GetDeleteArrival().GetUploaded(); id != "" {
			return m.deleteUploaded(id), true
		}
		return m.deleteArrival(req.GetDeleteArrival().GetName()), true
	case req.GetUploadArchive() != nil:
		return m.uploads.take(req.GetUploadArchive()), true
	case req.GetStartLook() != nil:
		return m.startLook(req.GetStartLook()), true
	case req.GetReadLook() != nil:
		return m.readLook(req.GetReadLook()), true
	case req.GetStartMove() != nil:
		return m.start(req.GetStartMove()), true
	case req.GetReadMove() != nil:
		return m.read(req.GetReadMove()), true
	}
	return nil, false
}

// makeFolder makes the folder for archives, which nobody but root can enter.
func (m *moves) makeFolder() error {
	if err := os.MkdirAll(m.folder, 0o700); err != nil {
		return err
	}
	return os.Chmod(m.folder, 0o700) //nolint:gosec // root alone
}

func (m *moves) list() *agentv1.AgentResponse {
	if err := m.makeFolder(); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	entries, err := os.ReadDir(m.folder)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	out := &agentv1.ListArrivalsResponse{Folder: m.folder}
	split := map[string]*agentv1.Arrival{}
	for _, e := range entries { // by name
		if checkArrival(e.Name()) != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() && !fi.IsDir() {
			continue
		}
		a := &agentv1.Arrival{Name: e.Name(), ModifiedAt: timestamppb.New(fi.ModTime()), Folder: fi.IsDir()}
		if !a.GetFolder() {
			a.Bytes = uint64(fi.Size()) //nolint:gosec // never negative
		}
		if whole := cpmove.PartOf(e.Name()); whole != "" && !a.GetFolder() {
			a.Parts = 1
			if first := split[whole]; first != nil {
				first.Parts++
				first.Bytes += a.GetBytes()
				if fi.ModTime().After(first.GetModifiedAt().AsTime()) {
					first.ModifiedAt = a.GetModifiedAt()
				}
				continue
			}
			split[whole] = a
		}
		if len(out.GetArrivals()) == maxArrivals {
			out.More = true
			break
		}
		out.Arrivals = append(out.Arrivals, a)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListArrivals{ListArrivals: out}}
}

// checkArrival checks the name of a file or folder in the folder for archives.
func checkArrival(name string) error {
	if name == "" || len(name) > 255 || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\\x00") || strings.ToValidUTF8(name, "") != name {
		return errors.New("the name of the archive is not valid")
	}
	for _, r := range name {
		if r < ' ' || r == 0x7f {
			return errors.New("the name of the archive is not valid")
		}
	}
	return nil
}

// path is where an archive is. It is there, and no link.
func (m *moves) path(name string) (string, error) {
	if err := checkArrival(name); err != nil {
		return "", err
	}
	p := filepath.Join(m.folder, name)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() && !fi.IsDir() {
		return "", fmt.Errorf("%s is not in %s", name, m.folder)
	}
	return p, nil
}

func (m *moves) deleteArrival(name string) *agentv1.AgentResponse {
	p, err := m.path(name)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, err.Error())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	for acct, st := range m.states {
		if q, err := m.asked(acct); !st.Ended && (err != nil || q.GetName() == name) {
			return refusal(agentv1.AgentError_CODE_BUSY, "it is being moved here")
		}
	}
	all := []string{p}
	if whole := cpmove.PartOf(name); whole != "" {
		entries, err := os.ReadDir(m.folder)
		if err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
		}
		for _, e := range entries {
			if cpmove.PartOf(e.Name()) == whole && e.Name() != name {
				all = append(all, filepath.Join(m.folder, e.Name()))
			}
		}
	}
	// Whoever reads it still has it open, and it would keep its space until then.
	m.endLooks(name)
	for _, p := range all {
		if err := os.RemoveAll(p); err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
}

// uploadedPrefix begins the names of looks at archives that customers uploaded. No other
// archive is called so.
const uploadedPrefix = "uploaded/"

// at is where an archive lies that is not one of a running server.
func (m *moves) at(name, uploaded string) (string, error) {
	switch {
	case uploaded == "":
		return m.path(name)
	case name != "":
		return "", errors.New("an archive has a name, or was uploaded")
	}
	return m.uploads.whole(uploaded)
}

// deleteUploaded deletes what a customer uploaded, and ends what reads it.
func (m *moves) deleteUploaded(id string) *agentv1.AgentResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	for acct, st := range m.states {
		if q, err := m.asked(acct); !st.Ended && err == nil && q.GetUploaded() == id {
			return refusal(agentv1.AgentError_CODE_BUSY, "it is being moved here")
		}
	}
	m.endLooks(uploadedPrefix + id)
	if err := m.uploads.remove(id); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
}

// endLooks ends the looks into an archive that go on. m.mu is held.
func (m *moves) endLooks(name string) {
	for _, l := range m.looks {
		if l.name == name && !l.done {
			l.cancel()
		}
	}
}

func (m *moves) startLook(q *agentv1.StartLookRequest) *agentv1.AgentResponse {
	if u, err := uuid.Parse(q.GetId()); err != nil || u.String() != q.GetId() {
		return refusal(agentv1.AgentError_CODE_INVALID, "the look's ID is not valid")
	}
	var find func(ctx context.Context, l *look) (archives.Place, error)
	name := q.GetName()
	if q.GetFrom() != nil {
		if err := m.checkOld(q.GetFrom(), name); err != nil {
			return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
		}
		name = packedName(q.GetFrom())
		find = func(ctx context.Context, l *look) (archives.Place, error) { return m.pack(ctx, l, q.GetFrom()) }
	} else {
		p, err := m.at(name, q.GetUploaded())
		if err != nil {
			return refusal(agentv1.AgentError_CODE_NOT_FOUND, err.Error())
		}
		if q.GetUploaded() != "" {
			name = uploadedPrefix + q.GetUploaded()
		}
		find = func(context.Context, *look) (archives.Place, error) { return archives.Place{Path: p}, nil }
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartLook{StartLook: &agentv1.StartLookResponse{}}}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.ctx.Err() != nil {
		return refusal(agentv1.AgentError_CODE_BUSY, "the agent is starting: try again")
	}
	if slices.ContainsFunc(m.looks, func(l *look) bool { return l.id == q.GetId() }) {
		return started
	}
	if q.GetFrom() != nil && slices.ContainsFunc(m.looks, func(l *look) bool { return l.name == name && !l.done }) {
		return refusal(agentv1.AgentError_CODE_BUSY, "the account is being packed already")
	}
	if len(m.looks) == maxLooks {
		old := slices.IndexFunc(m.looks, func(l *look) bool { return l.done })
		if old < 0 {
			return refusal(agentv1.AgentError_CODE_BUSY, "the agent is looking into many archives already")
		}
		m.looks = slices.Delete(m.looks, old, old+1)
	}
	// Nobody waits for the one before any more.
	m.endLooks(name)
	ctx, cancel := context.WithCancel(m.ctx)
	l := &look{id: q.GetId(), name: name, cancel: cancel}
	m.looks = append(m.looks, l)
	go m.look(ctx, l, find)
	return started
}

// look reads an archive and keeps what is in it.
func (m *moves) look(ctx context.Context, l *look, find func(context.Context, *look) (archives.Place, error)) {
	defer l.cancel()
	manifest, contents, err := func() ([]byte, []byte, error) {
		p, err := find(ctx, l)
		if err != nil {
			return nil, nil, err
		}
		select {
		case m.looking <- struct{}{}:
			defer func() { <-m.looking }()
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		a, err := m.archives.Look(ctx, p, m.lim)
		if err != nil {
			return nil, nil, err
		}
		defer a.Close()
		m.mu.Lock()
		l.source, l.size, l.at = a.Archive, a.Size, atReading
		m.mu.Unlock()
		manifest, contents, err := a.All()
		if err != nil {
			return nil, nil, err
		}
		manifest.Warnings = append(manifest.Warnings, l.notes...)
		x, err := packed(manifest)
		if err != nil {
			return nil, nil, err
		}
		y, err := packed(contents)
		return x, y, err
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	l.done, l.source, l.manifest, l.contents = true, nil, manifest, contents
	if err != nil {
		l.problem = oneLine(err)
		if strings.HasPrefix(l.name, oldPrefix) {
			l.trouble = troubleOf(err)
		}
	}
}

// maxPacked leaves room for the rest of an answer.
const maxPacked = 900 << 10

// packed is a value as JSON, compressed.
func packed(v any) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := errors.Join(json.NewEncoder(z).Encode(v), z.Close()); err != nil {
		return nil, err
	}
	if b.Len() > maxPacked {
		return nil, errors.New("the account has more domains, mailboxes and databases than can be moved at once")
	}
	return b.Bytes(), nil
}

func (m *moves) readLook(q *agentv1.ReadLookRequest) *agentv1.AgentResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.looks, func(l *look) bool { return l.id == q.GetId() })
	if i < 0 {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this look: look again")
	}
	l := m.looks[i]
	out := &agentv1.ReadLookResponse{Done: l.done, Problem: l.problem, Trouble: l.trouble, Bytes: uint64(l.size), BytesRead: uint64(l.came), At: l.at} //nolint:gosec // never negative
	switch {
	case l.source != nil:
		out.BytesRead = uint64(l.source.Position()) //nolint:gosec // as above
	case l.done && q.GetContents():
		out.Contents = l.contents
	case l.done:
		out.Manifest = l.manifest
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadLook{ReadLook: out}}
}

func (m *moves) dir(acct string, name ...string) string {
	return filepath.Join(append([]string{m.state, acct}, name...)...)
}

// load reads the states from disk, the first time. The caller holds mu.
func (m *moves) load() {
	if m.loaded {
		return
	}
	m.loaded, m.states = true, map[string]*moveState{}
	files, _ := filepath.Glob(m.dir("*", restoreStateFile))
	for _, f := range files {
		acct := filepath.Base(filepath.Dir(f))
		var st moveState
		body, err := readTo(f, 4<<20)
		if err == nil {
			err = json.Unmarshal(body, &st)
		}
		if err != nil {
			m.log.Error("a move's state cannot be read", "account", acct, "error", err)
			continue
		}
		m.states[acct] = &st
	}
}

func (m *moves) save(acct string, st *moveState) error {
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(m.dir(acct, restoreStateFile), body)
}

// asked is what a move was asked to do, while it goes on.
func (m *moves) asked(acct string) (*agentv1.StartMoveRequest, error) {
	q := &agentv1.StartMoveRequest{}
	body, err := readTo(m.dir(acct, restoreRequestFile), 4<<20)
	if err == nil {
		err = proto.Unmarshal(body, q)
	}
	return q, err
}

// goesOn reports whether an account is moved here, or any with "".
func (m *moves) goesOn(acct string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	for a, st := range m.states {
		if !st.Ended && (acct == "" || a == acct) {
			return true
		}
	}
	return false
}

// check checks what a move is asked to do.
func (m *moves) check(q *agentv1.StartMoveRequest) error {
	acct := q.GetAccount()
	if u, err := uuid.Parse(q.GetId()); err != nil || u.String() != q.GetId() {
		return errors.New("the move's ID is not valid")
	}
	if err := cmp.Or(account.CheckName(acct), account.CheckOldHome("", q.GetOldHome())); err != nil {
		return err
	}
	if q.GetFrom() != nil {
		if err := m.checkOld(q.GetFrom(), q.GetName()); err != nil {
			return err
		}
	} else if q.GetAgain() {
		return errors.New("an archive is read once")
	}
	if q.GetNothing() && (q.GetFrom() != nil || q.GetName()+q.GetUploaded() != "" || len(q.GetDatabases())+len(q.GetMailboxes()) > 0) {
		return errors.New("a project is emptied, or filled")
	}
	if q.GetMailOnly() && (!q.GetAgain() || q.GetOldHome() != "" || len(q.GetDatabases())+len(q.GetPasswords())+len(q.GetCertificates()) > 0) {
		return errors.New("only the mail of an account that has been here is fetched alone")
	}
	seen := map[string]bool{}
	for _, d := range q.GetDatabases() {
		if err := cmp.Or(database.CheckEngine(d.GetEngine()), database.CheckFullName(acct, d.GetTo())); err != nil {
			return err
		}
		if d.GetName() == "" || seen[d.GetEngine()+" "+d.GetTo()] {
			return errors.New("a database has no name, or is there twice")
		}
		seen[d.GetEngine()+" "+d.GetTo()] = true
	}
	return nil
}

func (m *moves) start(q *agentv1.StartMoveRequest) *agentv1.AgentResponse {
	if err := m.check(q); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	if q.GetFrom() == nil && !q.GetNothing() {
		if _, err := m.at(q.GetName(), q.GetUploaded()); err != nil {
			return refusal(agentv1.AgentError_CODE_NOT_FOUND, err.Error())
		}
	}
	acct := q.GetAccount()
	switch {
	case q.GetMailOnly():
		if _, known := m.restores.backups.factsOf(acct); !known || heldAccounts(m.restores.objects)[acct] {
			return refusal(agentv1.AgentError_CODE_BUSY, "the server does not have the project yet")
		}
	case q.GetAgain():
		if !arrivingAccounts(m.restores.objects)[acct] {
			return refusal(agentv1.AgentError_CODE_INVALID, notArriving)
		}
	case !heldAccounts(m.restores.objects)[acct]:
		if _, known := m.restores.backups.factsOf(acct); !known {
			return refusal(agentv1.AgentError_CODE_BUSY, "the server does not know the project yet")
		}
		return refusal(agentv1.AgentError_CODE_INVALID, "only a project that is held can be filled")
	case !m.restores.made(acct):
		return refusal(agentv1.AgentError_CODE_BUSY, notMade)
	}
	started := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartMove{StartMove: &agentv1.StartMoveResponse{}}}
	if m.restores.puts(acct) {
		return refusal(agentv1.AgentError_CODE_BUSY, "a backup is being put back into the project")
	}
	body, err := proto.Marshal(q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if old := m.states[acct]; old != nil && old.ID == q.GetId() {
		return started
	} else if old != nil && !old.Ended {
		return refusal(agentv1.AgentError_CODE_BUSY, "the project is being filled already")
	}
	if q.GetFrom() != nil && !q.GetMailOnly() {
		if _, err := os.Stat(m.packedDir(q.GetFrom())); err != nil {
			return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the account has not been packed: look into it again")
		}
	}
	st := &moveState{ID: q.GetId(), From: q.GetFrom() != nil}
	err = os.MkdirAll(m.dir(acct), 0o700)
	if err == nil {
		err = writeFileAtomic(m.dir(acct, restoreRequestFile), body)
	}
	if err == nil {
		err = m.save(acct, st)
	}
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	m.states[acct] = st
	m.wakeUp()
	return started
}

func (m *moves) read(q *agentv1.ReadMoveRequest) *agentv1.AgentResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	st := m.states[q.GetAccount()]
	if st == nil || st.ID != q.GetId() {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this move")
	}
	out := &agentv1.ReadMoveResponse{}
	switch {
	case st.Ended:
		out.Result = &agentv1.MoveResult{}
		if err := protojson.Unmarshal(st.Result, out.GetResult()); err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, "what came of the move cannot be read: "+oneLine(err))
		}
	case m.going[q.GetAccount()] != nil:
		g := m.going[q.GetAccount()]
		out.At, out.Bytes, out.BytesRead = g.at, uint64(g.size), uint64(g.read) //nolint:gosec // never negative
		if g.source != nil {
			out.Bytes, out.BytesRead = uint64(g.source.Size), uint64(g.source.Position()) //nolint:gosec // as above
		}
	default:
		out.At = "waiting"
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadMove{ReadMove: out}}
}

// background does the moves, those from before a restart of the agent too.
func (m *moves) background(ctx context.Context) {
	if !m.restores.isRoot() || !m.restores.backups.units.Running() {
		return
	}
	if err := m.makeFolder(); err != nil {
		m.log.Error("make the folder for the archives of other servers", "error", err)
	}
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		m.begin(ctx, &wg, m.do)
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		}
	}
}

// begin has all moves done that may begin now. When one ends, another may.
func (m *moves) begin(ctx context.Context, wg *sync.WaitGroup, do func(context.Context, *moving)) {
	for {
		its, g := m.next(ctx) // that of the one move alone
		if g == nil {
			return
		}
		wg.Go(func() {
			do(its, g)
			m.wakeUp()
		})
	}
}

func (m *moves) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// step does a move that has not ended, and reports whether there was one.
func (m *moves) step(ctx context.Context) bool {
	ctx, g := m.next(ctx)
	if g == nil {
		return false
	}
	m.do(ctx, g)
	return true
}

// next takes a move that has not ended, and that may begin now; nil for none. do has to
// follow, with the context that it returns.
func (m *moves) next(ctx context.Context) (context.Context, *moving) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if ctx.Err() != nil {
		return ctx, nil
	}
	reads, comes := 0, 0
	for _, g := range m.going {
		if g.st.From {
			comes++
		} else {
			reads++
		}
	}
	for _, acct := range slices.Sorted(maps.Keys(m.states)) {
		st := m.states[acct]
		if st.Ended || m.going[acct] != nil || st.From && comes >= maxFromServers || !st.From && reads > 0 {
			continue
		}
		ctx, cancel := context.WithCancel(ctx)
		g := &moving{going: going{acct: acct, cancel: cancel, done: make(chan struct{})}, st: st, at: "starting"}
		m.going[acct] = g
		return ctx, g
	}
	return ctx, nil
}

// do does a move.
func (m *moves) do(ctx context.Context, g *moving) {
	acct, st := g.acct, g.st
	defer g.cancel()
	defer func() {
		m.mu.Lock()
		delete(m.going, acct)
		m.mu.Unlock()
		close(g.done)
	}()
	began := time.Now()
	res := &agentv1.MoveResult{}
	q, err := m.asked(acct)
	if err != nil {
		err = fmt.Errorf("what was asked cannot be read any longer: %w", err)
	} else {
		err = m.run(ctx, g, q, res)
	}
	if ctx.Err() != nil {
		return // the agent stops, and the next one begins anew; or the account goes
	}
	if err != nil {
		res.Problem = sentences(oneLine(err))
	}
	body, err := protojson.Marshal(res)
	if err != nil {
		body = []byte(`{"problem":"What came of the move cannot be written down."}`)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.states[acct] != st {
		return
	}
	st.Ended, st.Result = true, body
	if err := m.save(acct, st); err != nil {
		m.log.Error("keep what came of a move", "account", acct, "error", err)
	}
	// It has hashes of passwords.
	if err := os.RemoveAll(m.dir(acct, restoreRequestFile)); err != nil {
		m.log.Error("remove what a move was asked", "account", acct, "error", err)
	}
	m.log.Info("a move ended", "account", acct, "problem", res.GetProblem(), "files", res.GetFiles(), "bytes", res.GetBytes(), "took", time.Since(began).Round(time.Second))
}

// is notes what a move is at.
func (j *moveJob) is(at string) {
	j.m.mu.Lock()
	defer j.m.mu.Unlock()
	j.g.at = at
}

// removeAccount ends an account's move and forgets it, with the certificates
// that came along.
func (m *moves) removeAccount(ctx context.Context, acct string) error {
	m.mu.Lock()
	m.load()
	known := m.states[acct] != nil
	delete(m.states, acct)
	g := m.going[acct]
	m.mu.Unlock()
	if g != nil { // it would write to what is removed
		g.cancel()
		select {
		case <-g.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if known && m.restores.sites != nil && m.restores.sites.edge != nil {
		if err := m.restores.sites.edge.ForgetBrought(ctx, acct); err != nil {
			m.log.Warn("forget the certificates that came along with a project", "account", acct, "error", err)
		}
	}
	return os.RemoveAll(m.dir(acct))
}

// unpackForeignInCage runs `innkeeperd backup unpack --foreign` as an account, in
// its cage and its slice.
func unpackForeignInCage(sd Systemd) func(ctx context.Context, uid uint32, dir string, archive io.Reader) (backup.Unpacked, error) {
	return func(ctx context.Context, uid uint32, dir string, archive io.Reader) (backup.Unpacked, error) {
		var out backup.Unpacked
		said := &bytes.Buffer{}
		//nolint:contextcheck // it is stopped when ctx ends
		sh := inCage(sd, uid, "innkeeper-move-"+randomHex(6), "TERM=dumb", append([]string{"--"}, backup.UnpackForeignCommand(dir)...)...)
		if err := runUnpack(ctx, sh, archive, said); err != nil {
			return out, err
		}
		if err := json.Unmarshal(said.Bytes(), &out); err != nil {
			return out, fmt.Errorf("what came of the files cannot be read: %w", err)
		}
		return out, nil
	}
}
