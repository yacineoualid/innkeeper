// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/archives"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
	"github.com/yacineoualid/innkeeper/internal/migrate/mysqlpass"
)

// moveJob is a move while it runs. Its files go the way of a restored home: into
// a hidden folder, and from there to their places in one step each.
type moveJob struct {
	*restoreJob
	m   *moves
	g   *moving
	q   *agentv1.StartMoveRequest
	res *agentv1.MoveResult
	as  *syscall.Credential
	// home sorts the files, and is told of settings, of which users' passwords
	// are looked for in wanted.
	home   *landing.Home
	wanted []*wantedPassword
	tries  int
	// names are those that are other ones here, in files with settings.
	names map[string]string
	// filled are the mailboxes that get something, and boxes those that get messages,
	// by their folders in the archive.
	filled []*moveMailbox
	boxes  map[string]*moveMailbox
	// certs are the certificates that were in the archive, by domain.
	certs map[string][]byte
	seen  map[*agentv1.MoveDatabase]bool
}

// wantedPassword is a user of a database whose password is to be found in files. It is
// known by a hash, or, only to find the files with a site's settings, as MariaDB keeps it.
type wantedPassword struct {
	user string
	hash *mysqlpass.Hash
	// verifier is empty with a hash, until it is found.
	verifier string
	found    *agentv1.MovedPassword
	// tried are the texts that were tested against the hash.
	tried map[string]bool
	// is the password, once a file had it.
	is string
}

// A try takes about half a millisecond, as MySQL made it slow on purpose. So there is an end to
// it, however many files name a user: for each of them, and for all together.
const (
	maxTries    = 2000
	maxAllTries = 20000
)

// run does a move. What it says of the parts goes into res; an error is why the
// whole did not go well.
func (m *moves) run(ctx context.Context, g *moving, q *agentv1.StartMoveRequest, res *agentv1.MoveResult) error {
	acct := q.GetAccount()
	facts, ok := m.restores.backups.factsOf(acct)
	if !ok {
		return errRemoved
	}
	j := &moveJob{
		restoreJob: &restoreJob{
			restores: m.restores, acct: acct, uid: facts.UID, web: facts.WebGID,
			st: &restoreState{ID: q.GetId(), InPlace: true, Whole: true},
		},
		m: m, g: g, q: q, res: res, certs: map[string][]byte{}, seen: map[*agentv1.MoveDatabase]bool{},
	}
	var err error
	if j.as, err = j.host.DumpAs(); err != nil {
		return err
	}
	if q.GetFrom() != nil {
		return j.fromServer(ctx)
	}
	if !heldAccounts(m.restores.objects)[acct] {
		return errors.New("the project is no longer held")
	}
	if q.GetNothing() {
		if err := j.empty(); err != nil {
			return fmt.Errorf("empty the project's home: %w", err)
		}
		// The messages are copies of what the old server has. Put aside, as those of a mailbox
		// that somebody removed, they would take the room of whoever tries it again.
		if m.forgetMail != nil {
			if err := m.forgetMail(acct); err != nil {
				return fmt.Errorf("empty the project's mailboxes: %w", err)
			}
		}
		return nil
	}
	p, err := m.at(q.GetName(), q.GetUploaded())
	if err != nil {
		return err
	}
	if err := j.empty(); err != nil {
		return fmt.Errorf("empty the project's home: %w", err)
	}
	if err := j.room(); err != nil {
		return err
	}
	if err := j.readyDatabases(ctx, nil); err != nil {
		return err
	}
	defer j.closeMail()
	if err := j.readyMail(ctx); err != nil {
		return err
	}
	a, err := j.m.archives.Entries(ctx, archives.Place{Path: p}, j.m.lim)
	if err != nil {
		return err
	}
	defer a.Close()
	j.reads(a.Archive)
	j.wantPasswords()
	err = j.bring(ctx, a.Archive)
	j.removeHidden()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	j.applyUsers(ctx)
	if err != nil {
		return err
	}
	j.notSeen()
	j.bringCertificates(ctx)
	return ctx.Err()
}

// reads notes the archive that the move reads; nil for none any more.
func (j *moveJob) reads(a *cpmove.Archive) {
	j.m.mu.Lock()
	defer j.m.mu.Unlock()
	j.g.source = a
}

// wantPasswords has passwords looked for that are known by their hash alone.
func (j *moveJob) wantPasswords() {
	for _, w := range j.q.GetPasswords() {
		h, err := mysqlpass.ParseHash(string(w.GetHash()))
		found := &agentv1.MovedPassword{User: w.GetUser()}
		j.res.Passwords = append(j.res.Passwords, found)
		if err == nil {
			j.wanted = append(j.wanted, &wantedPassword{user: w.GetUser(), hash: h, found: found, tried: map[string]bool{}})
		}
	}
	j.names = map[string]string{}
	for _, n := range j.q.GetNames() {
		if n.GetFrom() != n.GetTo() {
			j.names[n.GetFrom()] = n.GetTo()
		}
		if n.GetUser() && n.GetVerifier() != "" {
			j.wanted = append(j.wanted, &wantedPassword{user: n.GetFrom(), verifier: n.GetVerifier(), found: &agentv1.MovedPassword{Verifier: n.GetVerifier()}})
		}
	}
	if len(j.names) == 0 {
		// Then nobody asks which files have a known password.
		j.names, j.wanted = nil, slices.DeleteFunc(j.wanted, func(w *wantedPassword) bool { return w.hash == nil })
	}
}

// applyUsers gives the databases' users their rights again: emptying a database took
// them along.
func (j *moveJob) applyUsers(ctx context.Context) {
	for _, d := range j.q.GetDatabases() {
		if err := j.databases.applyUsers(ctx, j.acct, d.GetEngine(), d.GetTo()); err != nil {
			j.log.Error("give the users of a database their rights back; that is tried again soon", "account", j.acct, "database", d.GetTo(), "error", err)
		}
	}
}

// notSeen says which databases the archive did not have.
func (j *moveJob) notSeen() {
	for _, d := range j.q.GetDatabases() {
		if !j.seen[d] {
			j.ofDatabase(d).Problem = "The archive has no copy of it, so it is empty"
		}
	}
}

// hidden is the folder in the home that the files go into first.
func (j *moveJob) hidden() string { return j.gather(0) }

func (j *moveJob) removeHidden() {
	for _, name := range []string{j.hidden(), j.hidden() + replaced} {
		if err := j.removeGathered(name, j.inHome("x")); err != nil {
			j.log.Error("remove what a move gathered", "account", j.acct, "error", err)
		}
	}
}

// empty removes what is in the home: what an earlier try brought, and what was
// set up for a new project. Innkeeper's own stays.
func (j *moveJob) empty() error {
	j.removeHidden()
	home, err := openTop(j.restoreJob.home())
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(home) }()
	f := os.NewFile(uintptr(dupFD(home)), "home") //nolint:gosec // a descriptor
	names, err := f.Readdirnames(-1)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	for _, n := range names {
		if n == ".php" || strings.HasPrefix(n, ".innkeeper") && !strings.HasPrefix(n, backup.RestoreFolder) {
			continue
		}
		if err := j.removeGathered(n, j.inHome("x")); err != nil {
			return err
		}
	}
	return nil
}

// room reports whether there is room for the account, as far as its size is
// known.
func (j *moveJob) room() error {
	need := j.q.GetBytes()
	free, err := j.host.FreeSpace(j.restoreJob.home())
	if err != nil {
		return err
	}
	if need > free {
		return fmt.Errorf("the account takes %d MB, and the project has room for %d MB", need>>20, free>>20)
	}
	return nil
}

func (j *moveJob) ofDatabase(d *agentv1.MoveDatabase) *agentv1.MovedDatabase {
	for _, r := range j.res.GetDatabases() {
		if r.GetEngine() == d.GetEngine() && r.GetName() == d.GetTo() {
			return r
		}
	}
	r := &agentv1.MovedDatabase{Engine: d.GetEngine(), Name: d.GetTo()}
	j.res.Databases = append(j.res.Databases, r)
	return r
}

// readyDatabases waits until the databases are there, and empties them, but for those
// that keep says stay as they are. One that is not there does not stop the others.
func (j *moveJob) readyDatabases(ctx context.Context, keep func(*agentv1.MoveDatabase) bool) error {
	for _, d := range j.q.GetDatabases() {
		if keep != nil && keep(d) {
			continue
		}
		j.is(d.GetTo())
		r := j.ofDatabase(d)
		err := func() error {
			e := j.databases.engines[d.GetEngine()]
			if e == nil {
				return errors.New("this agent does not run " + engineName(d.GetEngine()))
			}
			if err := j.waitFor(ctx, &agentv1.RestoreDatabase{Engine: d.GetEngine(), To: d.GetTo()}); err != nil {
				return err
			}
			if err := e.Ensure(ctx); err != nil {
				return err
			}
			return e.Reset(ctx, d.GetTo())
		}()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			j.seen[d], r.Problem = true, sentences(oneLine(err))
		}
	}
	return nil
}

// bring reads the archive once. What is in it comes in any order: files go to
// the program that unpacks them, dumps to the databases.
func (j *moveJob) bring(ctx context.Context, a *cpmove.Archive) error {
	top, err := openTop(j.restoreJob.home())
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(top) }()
	gathered, err := j.makeFolder(top, j.hidden(), 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(gathered) }()
	var files backup.Unpacked
	err = dump.Pipe(func(w io.Writer) error {
		out := tar.NewWriter(w)
		j.home = &landing.Home{Out: out, Old: j.q.GetOldHome(), New: account.Home(j.acct), Settings: j.settings}
		if err := a.Walk(j.m.lim, func(rel string, h *tar.Header, r io.Reader) error { return j.entry(ctx, rel, h, r) }); err != nil {
			return err
		}
		return out.Close()
	}, func(r io.Reader) error {
		var err error
		files, err = j.m.unpack(ctx, j.uid, path.Join(account.Home(j.acct), j.hidden()), r)
		return err
	})
	if err != nil {
		return err
	}
	j.is("places")
	j.res.Files, j.res.Folders, j.res.Links, j.res.Bytes = files.Files, files.Folders, files.Links, files.Bytes
	j.res.Rewritten = uint32(min(j.home.Rewritten, 1<<30)) //nolint:gosec // bounded
	for _, l := range j.home.Left() {
		j.res.Left = append(j.res.Left, &agentv1.MoveLeft{Reason: l.Reason, Count: l.Count, Examples: l.Examples})
	}
	j.leftUnwritten(files)
	if err := j.passwordsFolder(gathered); err != nil {
		return fmt.Errorf("let the web server read the passwords of folders: %w", err)
	}
	if err := j.moveHome(0); err != nil {
		return fmt.Errorf("the files could not be put in their places: %w", err)
	}
	if err := j.placeMail(ctx); err != nil {
		return err
	}
	if err := j.sites.relabel(ctx, j.acct); err != nil {
		j.log.Error("label the files of an account's sites again", "account", j.acct, "error", err)
	}
	return nil
}

// leftUnwritten adds what the unpacking could not write, by its reason.
func (j *moveJob) leftUnwritten(files backup.Unpacked) {
	told := uint64(0)
	for _, e := range files.Errors {
		reason := "It could not be written: " + e.Why + "."
		i := slices.IndexFunc(j.res.GetLeft(), func(l *agentv1.MoveLeft) bool { return l.GetReason() == reason })
		if i < 0 {
			i = len(j.res.GetLeft())
			j.res.Left = append(j.res.Left, &agentv1.MoveLeft{Reason: reason})
		}
		j.res.Left[i].Count++
		if len(j.res.Left[i].GetExamples()) < 5 {
			j.res.Left[i].Examples = append(j.res.Left[i].Examples, e.Name)
		}
		told++
	}
	if files.Failed > told {
		j.res.Left = append(j.res.Left, &agentv1.MoveLeft{Reason: "It could not be written.", Count: files.Failed - told})
	}
}

// entry sends an entry of the archive to where it goes.
func (j *moveJob) entry(ctx context.Context, rel string, h *tar.Header, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	top, sub, _ := strings.Cut(rel, "/")
	switch {
	case sub == "", top == "homedir" && j.home == nil:
		return nil // without a home, it comes in another way
	case top == "homedir":
		if rel, ok := mailOf(sub); ok {
			if taken, err := j.mailEntry(rel, h, r); taken || err != nil {
				return err
			}
		}
		j.is("files")
		return j.home.Entry(sub, h, r)
	case r == nil:
		return nil
	case top == "mysql", top == "psql":
		if engine, name, ok := dumpOf(rel); ok {
			return j.loadDump(ctx, engine, name, r)
		}
		return nil
	case top == "apache_tls" && slices.Contains(j.q.GetCertificates(), strings.ToLower(sub)) && h.Size <= maxCertificate:
		b, err := io.ReadAll(r)
		j.certs[strings.ToLower(sub)] = b
		return err
	}
	return nil
}

// maxCertificate is more than a key with a chain of certificates has.
const maxCertificate = 256 << 10

// loadDump loads a dump into its database, if it comes along. What goes wrong
// with it is said of the database, and the rest goes on.
func (j *moveJob) loadDump(ctx context.Context, engine, name string, r io.Reader) error {
	i := slices.IndexFunc(j.q.GetDatabases(), func(d *agentv1.MoveDatabase) bool { return d.GetEngine() == engine && d.GetName() == name })
	if i < 0 || j.seen[j.q.GetDatabases()[i]] {
		return nil
	}
	d := j.q.GetDatabases()[i]
	j.seen[d] = true
	j.is(d.GetTo())
	got, err := j.databases.engines[engine].LoadForeign(ctx, d.GetTo(), r, j.as)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	res := j.ofDatabase(d)
	res.ExpectedTables, res.Tables = uint32(got.Expected), uint32(got.Tables)             //nolint:gosec // counts of tables
	res.Failed, res.Errors, res.Cut = uint32(min(got.Failed, 1<<30)), got.Errors, got.Cut //nolint:gosec // bounded
	if err != nil {
		res.Problem = sentences(oneLine(err))
	}
	return nil
}

// settings looks for the passwords of database users in a file that may have a
// site's settings. If it has one, the names in it that are other ones here change, and
// what it returns is another content.
func (j *moveJob) settings(name string, content []byte) []byte {
	has := false
	for _, w := range j.wanted {
		if w.found.GetVerifier() != "" && len(j.names) == 0 || !bytes.Contains(content, []byte(w.user)) {
			continue
		}
		known := w.found.GetVerifier() != ""
		switch {
		case j.passwordIn(w, content):
			// A password that is a name itself would change with it.
			if _, is := j.names[w.is]; !is {
				has = true
			}
			if !known {
				w.found.Files = []string{shown(name)}
			}
		case !known && len(w.found.GetFiles()) < examples:
			w.found.Files = append(w.found.Files, shown(name))
		}
	}
	if !has || len(j.names) == 0 {
		return content
	}
	with, found := landing.Rename(content, j.names)
	for _, from := range found {
		i := slices.IndexFunc(j.res.GetNames(), func(n *agentv1.MovedName) bool { return n.GetFrom() == from })
		if i < 0 {
			i = len(j.res.GetNames())
			j.res.Names = append(j.res.Names, &agentv1.MovedName{From: from})
		}
		n := j.res.GetNames()[i]
		if n.Count++; len(n.GetFiles()) < examples {
			n.Files = append(n.Files, shown(name))
		}
	}
	return with
}

// examples is how many files are named.
const examples = 5

func shown(name string) string { return strings.ToValidUTF8(name, "?") }

// passwordIn reports whether a file has the password of a user that it names.
func (j *moveJob) passwordIn(w *wantedPassword, content []byte) bool {
	for _, t := range mysqlpass.Candidates(content, w.user) {
		if w.is != "" {
			if t == w.is {
				return true
			}
			continue
		}
		if w.hash != nil { // which takes long
			if w.tried[t] {
				continue
			}
			if len(w.tried) >= maxTries || j.tries >= maxAllTries {
				return false
			}
			w.tried[t] = true
			j.tries++
			if !w.hash.Is(t) {
				continue
			}
		}
		v, err := database.Verifier(database.MariaDB, t)
		if err != nil || w.hash == nil && v != w.verifier {
			continue
		}
		w.is, w.found.Verifier = t, v
		return true
	}
	return false
}

// passwordsFolder lets the web server read the passwords of folders that cPanel
// keeps in .htpasswds. There, the folder has the web server's group.
func (j *moveJob) passwordsFolder(gathered int) error {
	const name = ".htpasswds"
	if j.web == 0 {
		return nil
	}
	if err := j.toWeb(gathered, name, 0); err != nil {
		return err
	}
	return j.sites.labelPrepared(gathered, name)
}

// toWeb gives a file or folder in an open one to the web server's group, to
// read, with all that is in it. It follows no links.
func (j *moveJob) toWeb(dir int, name string, depth int) error {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENXIO) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name) //nolint:gosec // a descriptor
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	mode := st.Mode & 0o700
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		mode |= 0o050
	case unix.S_IFREG:
		mode |= 0o040
	default:
		return nil
	}
	if err := errors.Join(j.sites.fchown(fd, int(j.uid), int(j.web)), unix.Fchmod(fd, mode)); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFREG || depth > 20 {
		return nil
	}
	names, err := f.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := j.toWeb(fd, n, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// bringCertificates gives the edge the certificates that came along.
func (j *moveJob) bringCertificates(ctx context.Context) {
	j.is("certificates")
	for _, domain := range j.q.GetCertificates() {
		r := &agentv1.MovedCertificate{Domain: domain}
		j.res.Certificates = append(j.res.Certificates, r)
		b := j.certs[domain]
		if b == nil {
			r.Problem = "The archive has none for it."
			continue
		}
		if err := j.sites.edge.Bring(ctx, edgeapi.Brought{Owner: j.acct, PEM: string(b)}); err != nil {
			why := oneLine(err)
			if _, said, ok := strings.Cut(why, "400 Bad Request: "); ok {
				why = said
			}
			r.Problem = sentences(why)
		}
	}
}
