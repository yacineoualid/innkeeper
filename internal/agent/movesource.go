// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/archives"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/mailfetch"
	"github.com/yacineoualid/innkeeper/internal/agent/oldcopy"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// An account of a running server (ADR-0063) is packed over there without its home, and
// looked at like an archive that somebody put here. A move then loads its databases, and
// has rsync bring files and mail. All of that can be done again until the project goes
// live. Nothing is emptied for it: rsync goes on where it was.

// copier runs what brings files here, where that can do no harm.
type copier interface {
	// home is where the program finds a project's home, and image where it finds that of a
	// mailbox.
	home(acct string) string
	image(folder string) string
	files(uid uint32) oldcopy.Program
	mail(ctx context.Context, uid uint32, image string) oldcopy.Program
	tidy(ctx context.Context, uid uint32, acct, from string, users []string, settings func(name string, content []byte)) (oldcopy.Tidied, error)
	rename(ctx context.Context, uid uint32, acct string, r oldcopy.Renaming) error
}

// cageCopier runs it in the project's cage, and for mail in the sandbox of fetches.
type cageCopier struct{ systemd Systemd }

func (cageCopier) home(acct string) string { return account.Home(acct) }
func (cageCopier) image(string) string     { return mailfetch.InsideImage }

func (c cageCopier) files(uid uint32) oldcopy.Program {
	sh := inCage(c.systemd, uid, "innkeeper-move-"+randomHex(6), "TERM=dumb", append([]string{"--"}, oldcopy.Command()...)...)
	return oldcopy.Program{Cmd: sh.cmd, Stop: sh.stop}
}

func (cageCopier) mail(ctx context.Context, uid uint32, image string) oldcopy.Program {
	return oldcopy.Program{Cmd: mailfetch.Sandbox(ctx, "innkeeper-oldmail-"+randomHex(6), "", image, oldcopy.MailCommand(uid)...), Stop: func() {}}
}

func (c cageCopier) tidy(ctx context.Context, uid uint32, acct, from string, users []string, settings func(name string, content []byte)) (out oldcopy.Tidied, err error) {
	argv := oldcopy.TidyCommand(from, account.Home(acct), users...)
	//nolint:contextcheck // it is stopped when ctx ends
	sh := inCage(c.systemd, uid, "innkeeper-move-"+randomHex(6), "TERM=dumb", append([]string{"--"}, argv...)...)
	err = dump.Pipe(func(w io.Writer) error { return runUnpack(ctx, sh, nil, w) }, func(r io.Reader) error {
		var err error
		out, err = oldcopy.ReadTidied(r, settings)
		return err
	})
	return out, err
}

func (c cageCopier) rename(ctx context.Context, uid uint32, acct string, r oldcopy.Renaming) error {
	task, err := json.Marshal(r)
	if err != nil {
		return err
	}
	argv := oldcopy.RenameCommand(account.Home(acct))
	//nolint:contextcheck // it is stopped when ctx ends
	sh := inCage(c.systemd, uid, "innkeeper-move-"+randomHex(6), "TERM=dumb", append([]string{"--"}, argv...)...)
	return runUnpack(ctx, sh, bytes.NewReader(task), &bytes.Buffer{})
}

const (
	// oldPrefix begins the names of looks at such accounts. No archive is called so.
	oldPrefix = "old/"
	atReading = "reading"
	// oldStateFile has what a project's moves know from one to the next.
	oldStateFile = "old.json"
	notArriving  = "the project does not wait for anything from another server: it is live, or its data came in another way"
)

func packedName(q *agentv1.OldAccount) string {
	return oldPrefix + q.GetServer().GetId() + "/" + q.GetUser()
}

// packedDir is where the archive of such an account lies. Only root can enter.
func (m *moves) packedDir(q *agentv1.OldAccount) string {
	return filepath.Join(m.old.folder(q.GetServer().GetId()), q.GetUser())
}

// checkOld checks which account is asked for.
func (m *moves) checkOld(q *agentv1.OldAccount, name string) error {
	if name != "" {
		return errors.New("an account comes from an archive, or from a server")
	}
	if m.old == nil {
		return errors.New("this agent reaches no other servers")
	}
	s, err := serverOf(q.GetServer())
	if err == nil && s.Key == "" {
		err = errors.New("nobody has compared the old server's key")
	}
	return errors.Join(err, oldserver.CheckAccount(q.GetUser()))
}

// pack has an account packed on its server, and says where what came lies. The one before
// stays until then.
func (m *moves) pack(ctx context.Context, l *look, q *agentv1.OldAccount) (at archives.Place, err error) {
	select {
	case m.packing <- struct{}{}:
		defer func() { <-m.packing }()
	case <-ctx.Done():
		return at, ctx.Err()
	}
	c, err := m.old.connect(ctx, q.GetServer())
	if err != nil {
		return at, err
	}
	defer func() { _ = c.Close() }()
	dir := m.packedDir(q)
	next := dir + ".next"
	if err := errors.Join(os.RemoveAll(next), os.MkdirAll(next, 0o700)); err != nil {
		return at, err
	}
	defer func() { _ = os.RemoveAll(next) }()
	busy, done := m.old.workFolders()
	defer done()
	err = m.old.panel.Pack(ctx, c, oldserver.Packing{User: q.GetUser(), Server: q.GetServer().GetId(), Busy: busy, Folders: m.old.makes(q.GetServer().GetId()), To: next, At: func(stage string, n int64) {
		m.mu.Lock()
		defer m.mu.Unlock()
		l.at, l.came = stage, n
	}})
	if err != nil {
		return at, err
	}
	m.mu.Lock()
	for _, g := range m.going {
		if g.from == packedName(q) {
			err = errors.New("the account is being moved here just now")
		}
	}
	if err == nil {
		err = errors.Join(os.RemoveAll(dir), os.Rename(next, dir))
	}
	m.mu.Unlock()
	if err != nil {
		return at, err
	}
	home, err := oldserver.ReadHome(dir)
	if err != nil {
		return at, err
	}
	l.notes = home.Notes
	if n := int64(len(home.Closed)) + home.ClosedMore; n > 0 {
		l.notes = append(l.notes, fmt.Sprintf("%d files or folders do not come along: the account's own user cannot read them, such as %s.", n, strings.ToValidUTF8(home.Closed[0], "?")))
	}
	return archives.Place{Path: dir, Packed: true}, nil
}

// deletePacked removes what a look fetched, and ends one that goes on.
func (m *moves) deletePacked(q *agentv1.OldAccount) *agentv1.AgentResponse {
	if err := m.checkOld(q, ""); err != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.going {
		if g.from == packedName(q) {
			return refusal(agentv1.AgentError_CODE_BUSY, "it is being moved here")
		}
	}
	m.endLooks(packedName(q))
	if err := os.RemoveAll(m.packedDir(q)); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
}

// oldState is what a project's moves from a running server know from one to the next.
type oldState struct {
	// Began says that files of it may be here already.
	Began bool `json:"began,omitempty"`
	// Dumps are the hashes of the dumps that were loaded, by the engine and the name here.
	Dumps map[string]string `json:"dumps,omitempty"`
}

func (j *moveJob) oldState() (st oldState, err error) {
	b, err := readTo(j.m.dir(j.acct, oldStateFile), 4<<20)
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if st.Dumps == nil {
		st.Dumps = map[string]string{}
	}
	return st, err
}

func (j *moveJob) keepOldState(st oldState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(j.m.dir(j.acct, oldStateFile), b)
}

// may reports why nothing may be overwritten in the project. Between two steps, somebody
// may have let visitors in.
func (j *moveJob) may() error {
	switch {
	case j.q.GetMailOnly():
		// What comes is added to what is there.
	case !j.q.GetAgain() && !heldAccounts(j.m.restores.objects)[j.acct]:
		return errors.New("the project is no longer held")
	case j.q.GetAgain() && !arrivingAccounts(j.m.restores.objects)[j.acct]:
		return errors.New(notArriving)
	}
	return nil
}

func dumpKey(d *agentv1.MoveDatabase) string { return d.GetEngine() + " " + d.GetTo() }

// fromServer brings an account of a running server here, or what is new of it.
func (j *moveJob) fromServer(ctx context.Context) error {
	if err := j.may(); err != nil {
		return err
	}
	j.m.mu.Lock()
	j.g.from = packedName(j.q.GetFrom())
	j.m.mu.Unlock()
	if j.q.GetMailOnly() {
		return j.mailAlone(ctx)
	}
	dir := j.m.packedDir(j.q.GetFrom())
	st, err := j.oldState()
	if err != nil {
		return fmt.Errorf("what is known of the moves before cannot be read: %w", err)
	}
	home, err := oldserver.ReadHome(dir)
	if err != nil {
		return fmt.Errorf("what came of the account cannot be read: %w. Look into it again", err)
	}
	if !st.Began && !j.q.GetAgain() {
		if err := j.room(); err != nil {
			return err
		}
	}
	st.Began = true
	if err := j.keepOldState(st); err != nil {
		return err
	}
	if err := j.loadDatabases(ctx, dir, st); err != nil {
		return err
	}
	if err := j.may(); err != nil {
		return err
	}
	l := &oldLine{j: j}
	defer l.close()
	if err := j.copyFiles(ctx, l, home); err != nil {
		return err
	}
	if err := j.copyMail(ctx, l, home); err != nil {
		return err
	}
	j.bringCertificates(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// It has the databases, and hashes of passwords.
	if err := os.RemoveAll(dir); err != nil {
		j.log.Error("remove what was fetched of an account", "account", j.acct, "error", err)
	}
	return nil
}

// mailAlone brings what is new in the mailboxes, and nothing else.
func (j *moveJob) mailAlone(ctx context.Context) error {
	l := &oldLine{j: j}
	defer l.close()
	var err error
	if l.c, err = j.m.old.connect(ctx, j.q.GetFrom().GetServer()); err != nil {
		return err
	}
	home, err := j.m.old.panel.MailHome(ctx, l.c, j.q.GetFrom().GetUser())
	if err != nil {
		return err
	}
	return j.copyMail(ctx, l, home)
}

// loadDatabases loads the dumps of the archive. When this is done again, those that are
// the same as the last time are left alone.
func (j *moveJob) loadDatabases(ctx context.Context, dir string, st oldState) error {
	hashes, err := j.dumps(ctx, dir)
	if err != nil {
		return err
	}
	keep := func(d *agentv1.MoveDatabase) bool {
		if !j.q.GetAgain() {
			return false
		}
		h := hashes[dumpKey(d)]
		if h != "" && h != st.Dumps[dumpKey(d)] {
			return false
		}
		r := j.ofDatabase(d)
		if j.seen[d] = true; h == "" {
			r.Problem = "The old server gave no copy of it, so it is as it was"
		} else {
			r.Same = true
		}
		return true
	}
	if err := j.readyDatabases(ctx, keep); err != nil {
		return err
	}
	j.wantPasswords()
	a, err := j.m.archives.Entries(ctx, archives.Place{Path: dir, Packed: true}, j.m.lim)
	if err != nil {
		return err
	}
	defer a.Close()
	j.reads(a.Archive)
	err = a.Walk(j.m.lim, func(rel string, h *tar.Header, r io.Reader) error { return j.entry(ctx, rel, h, r) })
	j.reads(nil)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	j.applyUsers(ctx)
	if err != nil {
		return err
	}
	j.notSeen()
	for _, d := range j.q.GetDatabases() {
		switch r := j.ofDatabase(d); {
		case r.GetSame():
		case r.GetProblem() == "" && r.GetFailed() == 0 && !r.GetCut():
			st.Dumps[dumpKey(d)] = hashes[dumpKey(d)]
		default:
			delete(st.Dumps, dumpKey(d))
		}
	}
	return j.keepOldState(st)
}

// dumps are the hashes of the dumps that come along.
func (j *moveJob) dumps(ctx context.Context, dir string) (map[string]string, error) {
	a, err := j.m.archives.Entries(ctx, archives.Place{Path: dir, Packed: true}, j.m.lim)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	out := map[string]string{}
	err = a.Walk(j.m.lim, func(rel string, _ *tar.Header, r io.Reader) error {
		if err := ctx.Err(); err != nil || r == nil {
			return err
		}
		engine, name, ok := dumpOf(rel)
		if !ok {
			return nil
		}
		for _, d := range j.q.GetDatabases() {
			if d.GetEngine() != engine || d.GetName() != name {
				continue
			}
			h := &dumpHash{h: sha256.New()}
			if _, err := io.Copy(h, r); err != nil {
				return err
			}
			out[dumpKey(d)] = h.sum()
			break
		}
		return nil
	})
	return out, err
}

// dumpHash is that of a dump, without its last line: that says when it was made.
type dumpHash struct {
	h    hash.Hash
	tail []byte
}

const dumpTail = 512

func (d *dumpHash) Write(p []byte) (int, error) {
	d.tail = append(d.tail, p...)
	if n := len(d.tail) - dumpTail; n > 0 {
		_, _ = d.h.Write(d.tail[:n])
		d.tail = append(d.tail[:0], d.tail[n:]...)
	}
	return len(p), nil
}

func (d *dumpHash) sum() string {
	if i := bytes.LastIndex(d.tail, []byte("\n-- Dump completed")); i >= 0 {
		d.tail = d.tail[:i]
	}
	_, _ = d.h.Write(d.tail)
	return hex.EncodeToString(d.h.Sum(nil))
}

// oldLine is the connection to the old server. It is made when something needs it, and
// again when it broke off.
type oldLine struct {
	j *moveJob
	c *oldserver.Conn
}

func (l *oldLine) close() {
	if l.c != nil {
		_ = l.c.Close()
		l.c = nil
	}
}

// copy has a folder over there copied, and goes on when the connection breaks off. begin
// starts the program that writes.
func (l *oldLine) copy(ctx context.Context, begin func() oldcopy.Program, t oldcopy.Task, count func(int64)) (oldcopy.Result, error) {
	var before int64
	for try := 0; ; try++ {
		var res oldcopy.Result
		var err error
		if l.c == nil {
			l.c, err = l.j.m.old.connect(ctx, l.j.q.GetFrom().GetServer())
		}
		came := int64(0)
		if err == nil {
			res, err = oldcopy.Copy(ctx, begin(), t, func(ctx context.Context, word string, in io.Reader, out, said io.Writer) error {
				c, err := oldserver.Sender(l.j.q.GetFrom().GetUser(), t.From, word)
				if err != nil {
					return err
				}
				c.Err = said
				return l.c.Run(ctx, c, in, out)
			}, func(n int64) {
				came = n
				count(before + n)
			})
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if err == nil || try == len(l.j.m.waits) || !errors.Is(err, oldcopy.ErrBroke) && !errors.Is(err, oldserver.ErrAway) {
			return res, err
		}
		l.close()
		before += came
		l.j.log.Warn("copying from an old server broke off; it goes on soon", "account", l.j.acct, "error", err)
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-time.After(l.j.m.waits[try]):
		}
	}
}

// ownStorage is where a project's container apps keep theirs. Nothing from over there
// belongs in it, and it must not go.
const ownStorage = ".local/share/containers"

// copyFiles makes the home what the old one is, but for what does not come along.
func (j *moveJob) copyFiles(ctx context.Context, l *oldLine, home *oldserver.Home) error {
	var rules []string
	for _, n := range home.Closed {
		rules = append(rules, oldcopy.Exclude(n, true))
	}
	for _, n := range append(landing.Excluded(), ownStorage) {
		rules = append(rules, oldcopy.Exclude(n, false))
	}
	same, err := j.homeRights()
	if err != nil {
		return err
	}
	j.is("files")
	j.m.mu.Lock()
	j.g.size = home.Bytes
	j.m.mu.Unlock()
	res, err := l.copy(ctx, func() oldcopy.Program { return j.m.copier.files(j.uid) }, oldcopy.Task{From: home.Path, To: j.m.copier.home(j.acct), Rules: rules}, func(n int64) {
		j.m.mu.Lock()
		defer j.m.mu.Unlock()
		j.g.read = n
	})
	j.m.mu.Lock()
	j.g.read, j.g.size = 0, 0
	j.m.mu.Unlock()
	err = errors.Join(err, same())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("the files could not be copied: %w", err)
	}
	j.is("places")
	users := []string{}
	for _, w := range j.wanted {
		users = append(users, w.user)
	}
	to := oldcopy.Renaming{Names: j.names}
	t, err := j.m.copier.tidy(ctx, j.uid, j.acct, j.q.GetOldHome(), users, func(name string, content []byte) {
		if with := j.settings(name, content); !bytes.Equal(with, content) {
			to.Files = append(to.Files, []byte(name))
		}
	})
	if err != nil {
		return fmt.Errorf("the files could not be looked through: %w", err)
	}
	if len(to.Files) > 0 {
		if err := j.m.copier.rename(ctx, j.uid, j.acct, to); err != nil {
			return fmt.Errorf("the names of databases could not be changed in the settings of the sites: %w", err)
		}
	}
	j.res.Files, j.res.Folders, j.res.Links, j.res.Bytes = t.Files, t.Folders, t.Links, t.Bytes
	j.res.Rewritten = uint32(min(t.Rewritten, 1<<30)) //nolint:gosec // bounded
	j.leftThere(home, res)
	return j.openToWeb(ctx)
}

// homeRights returns what gives the home the rights back that it has now. rsync makes
// them those of the old one, which are for another system.
func (j *moveJob) homeRights() (func() error, error) {
	rights := func(do func(fd int) error) error {
		fd, err := openTop(j.restoreJob.home())
		if err != nil {
			return err
		}
		return errors.Join(do(fd), unix.Close(fd))
	}
	var st unix.Stat_t
	err := rights(func(fd int) error { return unix.Fstat(fd, &st) })
	return func() error { return rights(func(fd int) error { return unix.Fchmod(fd, st.Mode&0o7777) }) }, err
}

// openToWeb gives the web servers what they read. rsync gave folders the rights that they
// have over there.
func (j *moveJob) openToWeb(ctx context.Context) error {
	top, err := openTop(j.restoreJob.home())
	if err != nil {
		return err
	}
	err = j.passwordsFolder(top)
	_ = unix.Close(top)
	if err != nil {
		return fmt.Errorf("let the web server read the passwords of folders: %w", err)
	}
	if j.q.GetAgain() { // otherwise the sites are still to come
		for _, o := range j.objects(site.Kind) {
			s := o.GetSite()
			if o.GetDeleted() || s.GetAccount() != j.acct || s.GetKind() == site.KindApp {
				continue
			}
			if err := j.sites.ensureDocumentRoot(s); err != nil {
				j.log.Warn("give a site's folder its rights back; that is tried again soon", "account", j.acct, "site", o.GetId(), "error", err)
			}
		}
	}
	if err := j.sites.relabel(ctx, j.acct); err != nil {
		j.log.Error("label the files of an account's sites again", "account", j.acct, "error", err)
	}
	return nil
}

// leftThere says what did not come along, and why.
func (j *moveJob) leftThere(home *oldserver.Home, res oldcopy.Result) {
	add := func(reason, name string, n uint64) {
		i := slices.IndexFunc(j.res.GetLeft(), func(l *agentv1.MoveLeft) bool { return l.GetReason() == reason })
		if i < 0 {
			i = len(j.res.GetLeft())
			j.res.Left = append(j.res.Left, &agentv1.MoveLeft{Reason: reason})
		}
		l := j.res.Left[i]
		l.Count += n
		if name = printableName(name); name != "" && len(l.GetExamples()) < 5 {
			l.Examples = append(l.Examples, name)
		}
	}
	for _, n := range append(slices.Clone(home.Top), home.Small...) {
		if reason := landing.Reason(n); reason != "" && (reason == landing.ReasonKeys || !strings.Contains(n, "/")) {
			add(reason, n, 1)
		}
	}
	const closed = "Its own user on the old server cannot read it."
	for _, n := range home.Closed {
		add(closed, n, 1)
	}
	if home.ClosedMore > 0 {
		add(closed, "", uint64(home.ClosedMore)) //nolint:gosec // a count
	}
	for _, n := range home.Odd {
		add(landing.ReasonSocket, n, 1)
	}
	if more := home.Others - int64(len(home.Odd)); more > 0 {
		add(landing.ReasonSocket, "", uint64(more)) //nolint:gosec // a count
	}
	for _, p := range res.Problems {
		add("It could not be copied: "+strings.TrimSuffix(p.Why, ".")+".", p.Name, 1)
	}
	if more := res.Failed - min(res.Failed, uint64(len(res.Problems))); more > 0 {
		add("It could not be copied.", "", more)
	}
}

func printableName(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r >= '\u2028' && r <= '\u202e' {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// copyMail brings the mailboxes up to date. What goes wrong with one is said of it, and
// the rest goes on, unless there is no more room.
func (j *moveJob) copyMail(ctx context.Context, l *oldLine, home *oldserver.Home) error {
	end := time.Now().Add(j.m.waitMailbox)
	for _, w := range j.q.GetMailboxes() {
		r := &agentv1.MovedMailbox{Address: w.GetAddress()}
		j.res.Mailboxes = append(j.res.Mailboxes, r)
		j.is("mail")
		if err := j.copyMailbox(ctx, l, home, w, r, end); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.Problem = "Its messages could not be brought here: " + sentences(oneLine(err))
		}
	}
	return nil
}

func (j *moveJob) copyMailbox(ctx context.Context, l *oldLine, home *oldserver.Home, w *agentv1.MoveMailbox, r *agentv1.MovedMailbox, end time.Time) error {
	back, err := j.openMoved(ctx, w, "", end)
	if err != nil {
		return err
	}
	defer func() { _ = back.Close() }()
	if err := j.fetchMailbox(ctx, l, home, w, r); err != nil {
		return err
	}
	if rules := w.GetRules(); rules != "" {
		return back.PutRules(strings.NewReader(rules))
	}
	return nil
}

func (j *moveJob) fetchMailbox(ctx context.Context, l *oldLine, home *oldserver.Home, w *agentv1.MoveMailbox, r *agentv1.MovedMailbox) error {
	name := ""
	for n := range home.Mail {
		if strings.EqualFold(n, w.GetName()) {
			name = n
		}
	}
	if name == "" {
		return nil // nobody has ever got a message there
	}
	box, size, ok := j.liveMailbox(j.acct, w.GetTo())
	if !ok {
		return errors.New("the mailbox is not on this server any more")
	}
	if j.m.fetching != nil && j.m.fetching(box.ID) {
		return errors.New("its mail is being fetched with its password just now")
	}
	uid, err := post.UserID(box.UID)
	if err != nil {
		return err
	}
	image, err := j.m.image(box)
	if err != nil {
		return err
	}
	defer func() { _ = image.Close() }()
	from := path.Join(home.Path, "mail")
	if name != cpmove.OwnMailbox {
		from = path.Join(from, name)
	}
	if err := image.From(from + " on " + j.q.GetFrom().GetServer().GetId()); err != nil {
		return err
	}
	to := path.Join(j.m.copier.image(image.Folder()), "Maildir")
	if _, err := l.copy(ctx, func() oldcopy.Program { return j.m.copier.mail(ctx, uid, image.Folder()) }, oldcopy.Task{From: from, To: to, Mail: true, Rules: oldcopy.MailRules()}, func(int64) {}); err != nil {
		return err
	}
	b, err := image.Bring(ctx, size)
	r.Messages, r.New, r.Bytes = b.There, b.Messages, b.Bytes
	return err
}

// dumpOf reports of which database an entry of an archive is the dump.
func dumpOf(rel string) (engine, name string, ok bool) {
	top, sub, _ := strings.Cut(rel, "/")
	if name, ok = strings.CutSuffix(sub, ".sql"); ok && top == "mysql" {
		return database.MariaDB, name, true
	}
	if name, ok = strings.CutSuffix(sub, ".tar"); ok && top == "psql" {
		return database.PostgreSQL, name, true
	}
	return "", "", false
}
