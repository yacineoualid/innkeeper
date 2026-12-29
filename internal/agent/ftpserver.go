// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/edgecert"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
)

// FTP (ADR-0062). ik-ftp speaks it, and has no rights. It asks here for each sign-in: the
// agent checks the password, starts OpenSSH's sftp-server in the project's cage, which shows
// the login's folder alone, and hands its two ends over.

const (
	ftpSocketUnit, ftpServiceUnit = "innkeeper-ftp.socket", "innkeeper-ftp.service"

	// ftpCheckEvery is how often the connections are compared with the desired state.
	ftpCheckEvery = 3 * time.Second
	// ftpRenewEvery is how often the edge is asked for another certificate, and what was
	// used is written down.
	ftpRenewEvery = time.Minute
	// ftpAskPatience is how long ik-ftp has to say who signs in.
	ftpAskPatience = 10 * time.Second
	// ftpChecksAtOnce is how many passwords are checked at once: each keeps a processor
	// busy for a moment.
	ftpChecksAtOnce = 4
	// maxFTPLine is more than the longest line of ik-ftp's.
	maxFTPLine = 16 << 10
)

// ftpServer turns FTP on, and lets people in.
type ftpServer struct {
	root      string
	systemctl func(ctx context.Context, args ...string) error
	objects   func(kind string) []*agentv1.DesiredObject
	requeue   func(kind, id string)
	now       func() time.Time
	log       *slog.Logger
	// who are the user and group of ik-ftp; tests have their own.
	who func() (uid, gid int, err error)
	// start runs an account's sftp-server. What it returns are where it reads, where it
	// writes, and what stops it.
	start func(uid uint32, unit string, a *agentv1.FtpAccountSpec) (in, out *os.File, stop func(), err error)
	// failed hears of a password that was wrong.
	failed func(from netip.Addr)
	// usedFile has the days on which the accounts were used.
	usedFile string

	checks chan struct{}

	mu       sync.Mutex
	listener net.Listener
	sessions map[string]*ftpSession
	used     ftpUsed
	dirty    bool
}

// ftpUsed says when each account was last used, and since when that is known.
type ftpUsed struct {
	Since string            `json:"since"`
	Days  map[string]string `json:"days"`
}

// ftpSession is a connection that is signed in.
type ftpSession struct {
	id      string
	project string
	uid     uint32
	account *agentv1.FtpAccountSpec
	from    netip.Addr
	since   time.Time
	conn    net.Conn
	news    ftp.News
}

func newFTPServer(sd Systemd, stateDir string) *ftpServer {
	f := &ftpServer{
		root: "/", systemctl: func(ctx context.Context, args ...string) error { return run(ctx, "systemctl", args...) }, now: time.Now, log: slog.Default(), who: ftpUser, checks: make(chan struct{}, ftpChecksAtOnce),
		sessions: map[string]*ftpSession{}, usedFile: filepath.Join(stateDir, "ftp-used.json"),
	}
	f.start = func(uid uint32, unit string, a *agentv1.FtpAccountSpec) (*os.File, *os.File, func(), error) {
		return startFTPFiles(sd, uid, unit, a)
	}
	f.used.Days = map[string]string{}
	if b, err := os.ReadFile(f.usedFile); err == nil && (json.Unmarshal(b, &f.used) != nil || f.used.Days == nil) {
		f.used = ftpUsed{Days: map[string]string{}}
	}
	return f
}

func ftpUser() (uid, gid int, err error) {
	u, err := user.Lookup(ftp.User)
	if err != nil {
		return 0, 0, err
	}
	uid, err = strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	return uid, gid, errors.Join(err, err2)
}

func (f *ftpServer) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	f.objects = objects
}

func (f *ftpServer) useRequeue(requeue func(kind, id string)) { f.requeue = requeue }

func (f *ftpServer) path(p string) string { return filepath.Join(f.root, p) }

// Apply implements Reconciler.
func (f *ftpServer) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetFtpServer()
	if spec == nil {
		return failed("InvalidSpec", "the object has no FTP server")
	}
	if name, err := zone.CheckDomain(spec.GetHost()); err != nil || name != spec.GetHost() {
		return failed("InvalidSpec", fmt.Sprintf("%q is not the name of a server", spec.GetHost()))
	}
	if ip := spec.GetPublicIpv4(); ip != "" {
		if a, err := netip.ParseAddr(ip); err != nil || !a.Is4() {
			return failed("InvalidSpec", fmt.Sprintf("%q is not an IPv4 address", ip))
		}
	}
	changed, trusted, err := f.write(spec)
	if err == nil {
		err = f.listen()
	}
	if err != nil {
		return failed("FtpServer", err.Error())
	}
	if err := f.systemctl(ctx, "enable", "--now", ftpSocketUnit); err != nil {
		return failed("FtpPorts", fmt.Sprintf("the ports %d and %d cannot be opened, perhaps because another FTP server uses them: %v", ftp.Port, ftp.PortTLS, err))
	}
	if changed {
		// It reads its settings once. The certificate it takes by itself.
		if err := f.systemctl(ctx, "try-restart", ftpServiceUnit); err != nil {
			return failed("FtpServer", err.Error())
		}
	}
	r := ready()
	if !trusted {
		r = degraded("NoCertificate", "there is no certificate for "+spec.GetHost()+" yet, so FTP programs warn of the server. The name has to lead here, and the certificate comes by itself")
	}
	r.FtpServer = f.report()
	return r
}

// write writes what ik-ftp needs. It reports whether its settings changed, and whether its
// certificate is one that others trust.
func (f *ftpServer) write(spec *agentv1.FtpServerSpec) (changed, trusted bool, err error) {
	_, gid, err := f.who()
	if err != nil {
		return false, false, fmt.Errorf("the user %s is not there: %w", ftp.User, err)
	}
	dir := f.path(ftp.Dir)
	if err := errors.Join(sysfile.MkdirAll(filepath.Dir(dir)), os.MkdirAll(dir, 0o750), os.Chown(dir, -1, gid), os.Chmod(dir, 0o750)); err != nil { //nolint:gosec // its group reads it
		return false, false, err
	}
	put := func(name string, body []byte) (bool, error) {
		p := filepath.Join(dir, name)
		if have, err := os.ReadFile(p); err == nil && bytes.Equal(have, body) { //nolint:gosec // the agent's own
			return false, nil
		}
		// Its group is set before it has its name.
		next := p + ".next"
		if err := errors.Join(sysfile.Write(next, body, 0o640), os.Chown(next, -1, gid)); err != nil {
			return false, err
		}
		return true, os.Rename(next, p)
	}
	host, now := spec.GetHost(), f.now()
	cert, trusted := edgecert.Find(f.root, host, now)
	if !trusted {
		have, ok := edgecert.Read(filepath.Join(dir, ftp.CertFile), filepath.Join(dir, ftp.KeyFile), host, now)
		if !ok {
			if have, err = edgecert.Make(host, now); err != nil {
				return false, false, err
			}
		}
		cert, trusted = have, !edgecert.Made(have.Cert)
	}
	// The key first: ik-ftp looks at the certificate for something new.
	if _, err := put(ftp.KeyFile, cert.Key); err != nil {
		return false, trusted, err
	}
	if _, err := put(ftp.CertFile, cert.Cert); err != nil {
		return false, trusted, err
	}
	b, err := json.Marshal(ftp.Settings{Host: host, IPv4: spec.GetPublicIpv4()})
	if err != nil {
		return false, trusted, err
	}
	changed, err = put(ftp.SettingsFile, b)
	return changed, trusted, err
}

// Delete implements Reconciler: FTP is turned off.
func (f *ftpServer) Delete(ctx context.Context, _ *agentv1.DesiredObject) Result {
	if _, err := os.Stat(f.path(ftp.Dir)); err == nil {
		if err := f.systemctl(ctx, "disable", "--now", ftpSocketUnit, ftpServiceUnit); err != nil {
			return failed("FtpServer", err.Error())
		}
	}
	f.mu.Lock()
	if f.listener != nil {
		_ = f.listener.Close()
		f.listener = nil
	}
	f.mu.Unlock()
	f.endThose(func(*ftpSession) bool { return true })
	if err := errors.Join(os.RemoveAll(f.path(ftp.Dir)), os.RemoveAll(f.path(ftp.RunDir))); err != nil {
		return failed("FtpServer", err.Error())
	}
	return deleted()
}

// listen begins to answer ik-ftp, once.
func (f *ftpServer) listen() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listener != nil {
		return nil
	}
	_, gid, err := f.who()
	if err != nil {
		return err
	}
	dir := f.path(ftp.RunDir)
	// The folder stays the same one: ik-ftp's sandbox has it.
	if err := errors.Join(os.MkdirAll(dir, 0o750), os.Chown(dir, -1, gid), os.Chmod(dir, 0o750)); err != nil { //nolint:gosec // its group goes in
		return err
	}
	name := filepath.Join(dir, ftp.Socket)
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chown(name, -1, gid), os.Chmod(name, 0o660)); err != nil { //nolint:gosec // as above
		return errors.Join(err, l.Close())
	}
	f.listener = l
	go f.serve(l)
	return nil
}

func (f *ftpServer) serve(l *net.UnixListener) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				f.log.Error("listen for FTP sign-ins", "error", err)
			}
			return
		}
		go func() {
			defer func() { _ = c.Close() }()
			if err := f.answerSignIn(c); err != nil {
				f.log.Warn("an FTP sign-in did not work", "error", err)
			}
		}()
	}
}

// find returns the account of a login, with its project.
func (f *ftpServer) find(login string) (*agentv1.AccountSpec, *agentv1.FtpAccountSpec) {
	if login == "" || f.objects == nil {
		return nil, nil
	}
	for _, o := range f.objects(account.Kind) {
		if o.GetDeleted() {
			continue
		}
		for _, a := range o.GetAccount().GetFtpAccounts() {
			if strings.EqualFold(a.GetLogin(), login) {
				return o.GetAccount(), a
			}
		}
	}
	return nil, nil
}

const ftpWrong = "the login or the password is wrong"

// nobodysHash takes as long to check as that of somebody, so that nobody hears from the
// time which logins there are.
var nobodysHash = sync.OnceValue(func() string {
	h, _ := ftp.HashPassword("nobody")
	return h
})

// answerSignIn lets somebody in, and stays until they leave.
func (f *ftpServer) answerSignIn(c *net.UnixConn) error {
	uid, _, err := f.who()
	if err != nil {
		return err
	}
	if peer, err := peerOfUnix(c); err != nil || int(peer.Uid) != uid && peer.Uid != 0 {
		return errors.Join(errors.New("somebody else asks for files"), err)
	}
	if err := c.SetDeadline(f.now().Add(ftpAskPatience)); err != nil {
		return err
	}
	in := bufio.NewReaderSize(c, maxFTPLine)
	line, err := in.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("read who signs in: %w", err)
	}
	var task ftp.Task
	if err := json.Unmarshal(line, &task); err != nil {
		return errors.New("what ik-ftp says is not valid")
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		return err
	}
	refuse := func(problem string) error { return sayFTP(c, ftp.Answer{Problem: problem}) }
	from, err := netip.ParseAddr(task.Address)
	if err != nil {
		return errors.New("ik-ftp does not say from where")
	}
	project, a := f.find(task.Login)
	hash := a.GetPasswordHash()
	if hash == "" {
		hash = nobodysHash()
	}
	f.checks <- struct{}{}
	fits := ftp.Fits(hash, task.Password) && a.GetPasswordHash() != ""
	<-f.checks
	if !fits {
		if f.failed != nil {
			f.failed(from)
		}
		return refuse(ftpWrong)
	}
	switch {
	case project.GetSuspended():
		return refuse("the project is suspended")
	case project.GetHeld():
		return refuse("the project is being filled: try again later")
	}
	folder, err := ftp.CheckFolder(a.GetFolder())
	if err != nil || folder != a.GetFolder() || account.CheckName(project.GetName()) != nil || account.CheckUID(project.GetUid()) != nil {
		return errors.Join(fmt.Errorf("the account %s is not valid", a.GetId()), err)
	}
	s := &ftpSession{id: randomHex(8), project: project.GetName(), uid: project.GetUid(), account: a, from: from, since: f.now(), conn: c}
	if !f.enter(s) {
		return refuse(fmt.Sprintf("the project has %d connections, the most there can be: close some of them", ftp.MaxSessions))
	}
	defer f.leave(s)
	theirIn, theirOut, stop, err := f.start(s.uid, "innkeeper-ftp-"+s.id, a)
	if err != nil {
		return errors.Join(fmt.Errorf("start sftp-server for %s: %w", s.project, err), refuse("the files cannot be opened right now: try again in a minute"))
	}
	defer stop()
	answer := ftp.Answer{Folder: path.Join(account.Home(s.project), folder), ReadOnly: a.GetReadOnly()}
	err = sayFTP(c, answer, theirIn, theirOut)
	// ik-ftp has them now. The sftp-server ends when it closes them.
	if err = errors.Join(err, theirIn.Close(), theirOut.Close()); err != nil {
		return err
	}
	f.useOn(a.GetId())
	for {
		line, err := in.ReadSlice('\n')
		if err != nil {
			return nil //nolint:nilerr // they left
		}
		var n ftp.News
		if json.Unmarshal(line, &n) == nil {
			f.mu.Lock()
			s.news = n
			f.mu.Unlock()
		}
	}
}

func sayFTP(c *net.UnixConn, a ftp.Answer, files ...*os.File) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	var rights []byte
	if len(files) > 0 {
		fds := make([]int, len(files))
		for i, file := range files {
			fds[i] = int(file.Fd()) //nolint:gosec // the kernel's number
		}
		rights = unix.UnixRights(fds...)
	}
	_, _, err = c.WriteMsgUnix(append(b, '\n'), rights, nil)
	return err
}

func peerOfUnix(c *net.UnixConn) (cred *unix.Ucred, err error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	err2 := raw.Control(func(fd uintptr) { cred, err = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) //nolint:gosec // the kernel's number
	return cred, errors.Join(err, err2)
}

// startFTPFiles runs OpenSSH's sftp-server as the account, in its cage, which shows the
// login's folder alone.
func startFTPFiles(sd Systemd, uid uint32, unit string, a *agentv1.FtpAccountSpec) (in, out *os.File, stop func(), err error) {
	var args []string
	if a.GetFolder() != "" {
		args = append(args, "-only", a.GetFolder())
	}
	if a.GetReadOnly() {
		args = append(args, "-read-only")
	}
	// Files are for the web servers to read, too, as those that come over SFTP.
	sh := inCage(sd, uid, unit, "TERM=dumb", append(args, "--", cage.SFTPServer(), "-u", "022")...)
	theirs, in, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, ours, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, errors.Join(err, theirs.Close(), in.Close())
	}
	said := &firstWords{}
	sh.cmd.Stdin, sh.cmd.Stdout, sh.cmd.Stderr = theirs, ours, said
	err = sh.cmd.Start()
	_, _ = theirs.Close(), ours.Close()
	if err != nil {
		return nil, nil, nil, errors.Join(err, in.Close(), out.Close())
	}
	exited := make(chan struct{})
	go func() {
		if err := sh.cmd.Wait(); err != nil && said.String() != "" {
			slog.Warn("the sftp-server for FTP ended", "unit", unit, "error", err, "output", said.String())
		}
		close(exited)
	}()
	return in, out, func() {
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			_ = sh.cmd.Process.Kill()
			<-exited
		}
		sh.stop()
	}, nil
}

// firstWords keeps the beginning of what a program says.
type firstWords struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *firstWords) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.b.Write(p[:min(len(p), 1000-min(w.b.Len(), 1000))])
	return len(p), nil
}

func (w *firstWords) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(w.b.String())
}

// enter gives a session its place, if the project has one left.
func (f *ftpServer) enter(s *ftpSession) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, o := range f.sessions {
		if o.project == s.project {
			n++
		}
	}
	if n >= ftp.MaxSessions {
		return false
	}
	f.sessions[s.id] = s
	return true
}

func (f *ftpServer) leave(s *ftpSession) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, s.id)
}

// endThose ends sessions. ik-ftp hears it as the end of its connection.
func (f *ftpServer) endThose(which func(*ftpSession) bool) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if which(s) {
			_ = s.conn.Close()
			n++
		}
	}
	return n
}

// check ends the sessions of accounts that are gone, have another password or folder, or
// whose project rests.
func (f *ftpServer) check() {
	f.endThose(func(s *ftpSession) bool {
		project, a := f.find(s.account.GetLogin())
		return a.GetId() != s.account.GetId() || a.GetPasswordHash() != s.account.GetPasswordHash() || a.GetFolder() != s.account.GetFolder() || a.GetReadOnly() != s.account.GetReadOnly() ||
			project.GetUid() != s.uid || project.GetSuspended() || project.GetHeld()
	})
}

func (f *ftpServer) today() string { return f.now().UTC().Format(time.DateOnly) }

// useOn writes down that an account is used today, and has it said if that is new.
func (f *ftpServer) useOn(id string) {
	f.mu.Lock()
	day := f.today()
	was := f.used.Days[id]
	f.used.Days[id] = day
	f.dirty = f.dirty || was != day
	f.mu.Unlock()
	if was != day {
		f.sayAgain()
	}
}

// sayAgain has the server's object reported, and looked at.
func (f *ftpServer) sayAgain() {
	if f.requeue == nil || f.objects == nil {
		return
	}
	for _, o := range f.objects(ftp.ServerKind) {
		f.requeue(ftp.ServerKind, o.GetId())
	}
}

func (f *ftpServer) report() *agentv1.FtpServerReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.used.Since == "" {
		f.used.Since, f.dirty = f.today(), true
	}
	r := &agentv1.FtpServerReport{WatchedSince: f.used.Since}
	for _, id := range slices.Sorted(maps.Keys(f.used.Days)) {
		r.Uses = append(r.Uses, &agentv1.FtpAccountUse{Id: id, Day: f.used.Days[id]})
	}
	return r
}

// save writes the days down, without those of accounts that are gone.
func (f *ftpServer) save() {
	there := map[string]bool{}
	for _, o := range f.objects(account.Kind) {
		for _, a := range o.GetAccount().GetFtpAccounts() {
			there[a.GetId()] = true
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.used.Days {
		if !there[id] {
			delete(f.used.Days, id)
			f.dirty = true
		}
	}
	if !f.dirty {
		return
	}
	b, err := json.Marshal(f.used)
	if err == nil {
		err = sysfile.Write(f.usedFile, b, 0o600)
	}
	if err != nil {
		f.log.Warn("cannot write down when FTP accounts were used", "error", err)
		return
	}
	f.dirty = false
}

// background ends what must not go on, and takes new certificates over.
func (f *ftpServer) background(ctx context.Context) {
	defer f.endThose(func(*ftpSession) bool { return true })
	var renewed time.Time
	for {
		if sleep(ctx, ftpCheckEvery); ctx.Err() != nil {
			return
		}
		if f.objects == nil {
			continue
		}
		f.check()
		if f.now().Sub(renewed) < ftpRenewEvery {
			continue
		}
		renewed = f.now()
		f.save()
		f.renew()
	}
}

func (f *ftpServer) renew() {
	for _, o := range f.objects(ftp.ServerKind) {
		p, ok := edgecert.Find(f.root, o.GetFtpServer().GetHost(), f.now())
		if o.GetDeleted() || !ok {
			continue
		}
		if have, err := os.ReadFile(f.path(filepath.Join(ftp.Dir, ftp.CertFile))); err != nil || !bytes.Equal(have, p.Cert) {
			f.sayAgain()
		}
	}
}

// answer answers what the control plane asks about who is connected.
func (f *ftpServer) answer(_ context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	switch {
	case req.GetListFtpSessions() != nil:
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListFtpSessions{ListFtpSessions: &agentv1.ListFtpSessionsResponse{
			Sessions: f.list(req.GetListFtpSessions().GetAccount()),
		}}}, true
	case req.GetEndFtpSession() != nil:
		q := req.GetEndFtpSession()
		n := f.endThose(func(s *ftpSession) bool { return s.id == q.GetSessionId() && s.project == q.GetAccount() })
		if n == 0 {
			return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "they are not connected any more"), true
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EndFtpSession{EndFtpSession: &agentv1.EndFtpSessionResponse{}}}, true
	}
	return nil, false
}

func (f *ftpServer) list(project string) []*agentv1.FtpSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*agentv1.FtpSession
	for _, s := range f.sessions {
		if project != "" && s.project != project {
			continue
		}
		out = append(out, &agentv1.FtpSession{
			Id: s.id, Account: s.project, FtpAccountId: s.account.GetId(), Address: s.from.String(), Since: timestamppb.New(s.since),
			Doing: s.news.Doing, File: s.news.File, Bytes: s.news.Bytes,
		})
	}
	slices.SortFunc(out, func(a, b *agentv1.FtpSession) int {
		return cmp.Or(a.GetSince().AsTime().Compare(b.GetSince().AsTime()), cmp.Compare(a.GetId(), b.GetId()))
	})
	return out
}
