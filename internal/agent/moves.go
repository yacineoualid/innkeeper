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
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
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
type moves struct {
	restores *restores
	// folder is where the archives are, and state where a move's are kept.
	folder, state string
	lim           cpmove.Limits
	// unpack writes a home into a folder, as the project in its cage.
	unpack func(ctx context.Context, uid uint32, dir string, archive io.Reader) (backup.Unpacked, error)
	log    *slog.Logger
	wake   chan struct{}
	// looking has room for as many looks as may go on at once.
	looking chan struct{}
	// waitMailbox is for how long a move waits for its mailboxes.
	waitMailbox time.Duration

	mu     sync.Mutex
	ctx    context.Context // of the background, for looks; nil before it
	looks  []*look         // the latest last
	states map[string]*moveState
	loaded bool
	going  *going
	// source is the archive that a move reads, and at what it is at.
	source *cpmove.Archive
	at     string
}

const (
	arrivalsDir = "arrivals"
	movesDir    = "/var/lib/innkeeper/moves"
	// maxLooks is how many of them are kept, and maxArrivals how many archives
	// are listed.
	maxLooks    = 200
	maxArrivals = 1000
)

// look is a look into an archive.
type look struct {
	id, name           string
	cancel             context.CancelFunc
	source             *cpmove.Archive
	done               bool
	problem            string
	size               int64
	manifest, contents []byte
}

// moveState is a project's last move. What was asked is kept beside it, while it
// goes on.
type moveState struct {
	ID    string `json:"id"`
	Ended bool   `json:"ended,omitempty"`
	// Result is a MoveResult.
	Result json.RawMessage `json:"result,omitempty"`
}

func newMoves(r *restores, stateDir string) *moves {
	m := &moves{
		restores: r, folder: filepath.Join(stateDir, arrivalsDir), state: filepath.Join(r.host.Root, movesDir),
		unpack: unpackForeignInCage(systemdManager{root: "/"}), log: r.log, wake: make(chan struct{}, 1), looking: make(chan struct{}, 2), waitMailbox: waitMailbox,
	}
	r.moving = m.goesOn
	return m
}

func (m *moves) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetListArrivals() != nil:
		return m.list(), true
	case req.GetDeleteArrival() != nil:
		return m.deleteArrival(req.GetDeleteArrival().GetName()), true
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
	for _, p := range all {
		if err := os.RemoveAll(p); err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
}

func (m *moves) startLook(q *agentv1.StartLookRequest) *agentv1.AgentResponse {
	if u, err := uuid.Parse(q.GetId()); err != nil || u.String() != q.GetId() {
		return refusal(agentv1.AgentError_CODE_INVALID, "the look's ID is not valid")
	}
	p, err := m.path(q.GetName())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, err.Error())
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
	if len(m.looks) == maxLooks {
		old := slices.IndexFunc(m.looks, func(l *look) bool { return l.done })
		if old < 0 {
			return refusal(agentv1.AgentError_CODE_BUSY, "the agent is looking into many archives already")
		}
		m.looks = slices.Delete(m.looks, old, old+1)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	l := &look{id: q.GetId(), name: q.GetName(), cancel: cancel}
	m.looks = append(m.looks, l)
	go m.look(ctx, l, p)
	return started
}

// look reads an archive and keeps what is in it.
func (m *moves) look(ctx context.Context, l *look, p string) {
	defer l.cancel()
	manifest, contents, err := func() ([]byte, []byte, error) {
		select {
		case m.looking <- struct{}{}:
			defer func() { <-m.looking }()
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		a, err := cpmove.Open(p)
		if err != nil {
			return nil, nil, err
		}
		defer a.Close()
		m.mu.Lock()
		l.source, l.size = a, a.Size
		m.mu.Unlock()
		manifest, contents, err := a.ReadAll(m.lim)
		if err != nil {
			return nil, nil, err
		}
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
	out := &agentv1.ReadLookResponse{Done: l.done, Problem: l.problem, Bytes: uint64(l.size)} //nolint:gosec // never negative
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
	if _, err := m.path(q.GetName()); err != nil {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, err.Error())
	}
	acct := q.GetAccount()
	if !heldAccounts(m.restores.objects)[acct] {
		if _, known := m.restores.backups.factsOf(acct); !known {
			return refusal(agentv1.AgentError_CODE_BUSY, "the server does not know the project yet")
		}
		return refusal(agentv1.AgentError_CODE_INVALID, "only a project that is held can be filled")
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
	st := &moveState{ID: q.GetId()}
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
	select {
	case m.wake <- struct{}{}:
	default:
	}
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
	case m.going != nil && m.going.acct == q.GetAccount():
		out.At = m.at
		if m.source != nil {
			out.Bytes, out.BytesRead = uint64(m.source.Size), uint64(m.source.Position()) //nolint:gosec // never negative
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
	for {
		for m.step(ctx) && ctx.Err() == nil {
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		}
	}
}

// step does a move that has not ended, and reports whether there was one.
func (m *moves) step(ctx context.Context) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	m.load()
	acct := ""
	for _, a := range slices.Sorted(maps.Keys(m.states)) {
		if !m.states[a].Ended {
			acct = a
			break
		}
	}
	if acct == "" {
		m.mu.Unlock()
		return false
	}
	st := m.states[acct]
	g := &going{acct: acct, cancel: cancel, done: make(chan struct{})}
	m.going, m.at = g, "starting"
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.going, m.source, m.at = nil, nil, ""
		m.mu.Unlock()
		close(g.done)
	}()
	began := time.Now()
	res := &agentv1.MoveResult{}
	q, err := m.asked(acct)
	if err != nil {
		err = fmt.Errorf("what was asked cannot be read any longer: %w", err)
	} else {
		err = m.run(ctx, q, res)
	}
	if ctx.Err() != nil {
		return true // the agent stops, and the next one begins anew; or the account goes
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
		return true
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
	return true
}

// is notes what a move is at.
func (m *moves) is(at string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = at
}

// removeAccount ends an account's move and forgets it, with the certificates
// that came along.
func (m *moves) removeAccount(ctx context.Context, acct string) error {
	m.mu.Lock()
	m.load()
	known := m.states[acct] != nil
	delete(m.states, acct)
	g := m.going
	m.mu.Unlock()
	if g != nil && g.acct == acct { // it would write to what is removed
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
