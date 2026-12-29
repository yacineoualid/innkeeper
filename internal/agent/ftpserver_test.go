// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/edgecert"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
)

// ftpBed is an agent with FTP, whose sftp-server says back what it hears.
type ftpBed struct {
	*ftpServer
	t *testing.T

	mu      sync.Mutex
	shop    *agentv1.AccountSpec
	ran     []string
	started []string
	stopped int
	wrong   []netip.Addr
	again   int
	fail    error
}

// cheapHash is one that takes no time.
func cheapHash(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

func newFTPBed(t *testing.T) *ftpBed {
	t.Helper()
	// Names of sockets are short.
	root, err := os.MkdirTemp("", "ikf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	hash := cheapHash(t, "Winter-Morning-7")
	b := &ftpBed{t: t, shop: &agentv1.AccountSpec{Name: "shop", Uid: 100001, FtpAccounts: []*agentv1.FtpAccountSpec{
		{Id: "f1", Login: "Designer@shop", Folder: "sites/blog", PasswordHash: hash}, {Id: "f2", Login: "reader@shop", ReadOnly: true, PasswordHash: hash}, {Id: "f3", Login: "nobody@shop"},
	}}}
	f := newFTPServer(nil, root)
	b.ftpServer = f
	f.root, f.log = root, slog.New(slog.NewTextHandler(t.Output(), nil))
	f.who = func() (int, int, error) { return os.Getuid(), os.Getgid(), nil }
	f.systemctl = func(_ context.Context, args ...string) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.ran = append(b.ran, strings.Join(args, " "))
		return b.fail
	}
	f.failed = func(a netip.Addr) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.wrong = append(b.wrong, a)
	}
	f.useRequeue(func(kind, id string) {
		if kind != ftp.ServerKind || id != "n1" {
			t.Errorf("%s %s is looked at", kind, id)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.again++
	})
	f.useDesired(func(kind string) []*agentv1.DesiredObject {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch kind {
		case ftp.ServerKind:
			return []*agentv1.DesiredObject{b.object("host1.example.com")}
		case account.Kind:
			return []*agentv1.DesiredObject{{Kind: account.Kind, Id: "a1", Spec: &agentv1.DesiredObject_Account{Account: b.shop}}}
		}
		return nil
	})
	f.start = func(uid uint32, unit string, a *agentv1.FtpAccountSpec) (*os.File, *os.File, func(), error) {
		theirs, in, err := os.Pipe()
		if err != nil {
			return nil, nil, nil, err
		}
		out, ours, err := os.Pipe()
		if err != nil {
			return nil, nil, nil, err
		}
		over := make(chan struct{})
		go func() {
			_, _ = io.Copy(ours, theirs)
			_, _ = theirs.Close(), ours.Close()
			close(over)
		}()
		b.mu.Lock()
		defer b.mu.Unlock()
		if uid != 100001 || !strings.HasPrefix(unit, "innkeeper-ftp-") {
			t.Errorf("%s runs as %d", unit, uid)
		}
		b.started = append(b.started, a.GetId())
		return in, out, func() {
			<-over
			b.mu.Lock()
			b.stopped++
			b.mu.Unlock()
		}, nil
	}
	return b
}

func (b *ftpBed) object(host string) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Kind: ftp.ServerKind, Id: "n1", Spec: &agentv1.DesiredObject_FtpServer{FtpServer: &agentv1.FtpServerSpec{Host: host, PublicIpv4: "192.0.2.10"}}}
}

func (b *ftpBed) change(do func(*agentv1.AccountSpec)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// The desired state is another message each time.
	shop := &agentv1.AccountSpec{Name: b.shop.GetName(), Uid: b.shop.GetUid(), Held: b.shop.GetHeld(), Suspended: b.shop.GetSuspended()}
	for _, a := range b.shop.GetFtpAccounts() {
		shop.FtpAccounts = append(shop.FtpAccounts, &agentv1.FtpAccountSpec{Id: a.GetId(), Login: a.GetLogin(), Folder: a.GetFolder(), ReadOnly: a.GetReadOnly(), PasswordHash: a.GetPasswordHash()})
	}
	do(shop)
	b.shop = shop
}

// signIn is ik-ftp's side of a sign-in.
func (b *ftpBed) signIn(login, password string) (ftp.Answer, []*os.File, net.Conn) {
	b.t.Helper()
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: b.path(filepath.Join(ftp.RunDir, ftp.Socket)), Net: "unix"})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	line, err := json.Marshal(ftp.Task{Login: login, Password: password, Address: "192.0.2.7"})
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := c.Write(append(line, '\n')); err != nil {
		b.t.Fatal(err)
	}
	buf, oob := make([]byte, 4096), make([]byte, 256)
	n, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		b.t.Fatalf("%s: %v", login, err)
	}
	var a ftp.Answer
	if err := json.Unmarshal(buf[:n], &a); err != nil {
		b.t.Fatal(err)
	}
	var files []*os.File
	msgs, _ := unix.ParseSocketControlMessage(oob[:oobn])
	for _, m := range msgs {
		fds, _ := unix.ParseUnixRights(&m)
		for _, fd := range fds {
			files = append(files, os.NewFile(uintptr(fd), "end"))
		}
	}
	b.t.Cleanup(func() {
		for _, f := range files {
			_ = f.Close()
		}
	})
	return a, files, c
}

func (b *ftpBed) eventually(what string, ok func() bool) {
	b.t.Helper()
	for range 1000 {
		b.mu.Lock()
		good := ok()
		b.mu.Unlock()
		if good {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.t.Fatal(what)
}

func TestFTPServer(t *testing.T) {
	b := newFTPBed(t)
	for _, host := range []string{"", "a b", "Host.example.com"} {
		if r := b.Apply(t.Context(), b.object(host)); r.Reason != "InvalidSpec" {
			t.Errorf("%q: %+v", host, r)
		}
	}
	r := b.Apply(t.Context(), b.object("host1.example.com"))
	if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "NoCertificate" || r.FtpServer.GetWatchedSince() == "" {
		t.Errorf("%+v", r)
	}
	if want := []string{"enable --now innkeeper-ftp.socket", "try-restart innkeeper-ftp.service"}; !slices.Equal(b.ran, want) {
		t.Errorf("systemctl %q", b.ran)
	}
	dir := b.path(ftp.Dir)
	for name, mode := range map[string]os.FileMode{ftp.KeyFile: 0o640, ftp.CertFile: 0o640, ftp.SettingsFile: 0o640, ".": 0o750, "../../../run/innkeeper-ftp": 0o750, "../../../run/innkeeper-ftp/agent.sock": 0o660} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ftp.SettingsFile)); string(got) != `{"host":"host1.example.com","ipv4":"192.0.2.10"}` { //nolint:gosec // the test's
		t.Errorf("%s", got)
	}
	// Nothing changes a second time, not even its own certificate.
	own, _ := os.ReadFile(filepath.Join(dir, ftp.CertFile)) //nolint:gosec // the test's
	b.ran = nil
	b.Apply(t.Context(), b.object("host1.example.com"))
	if again, _ := os.ReadFile(filepath.Join(dir, ftp.CertFile)); string(again) != string(own) || !slices.Equal(b.ran, []string{"enable --now innkeeper-ftp.socket"}) { //nolint:gosec // the test's
		t.Errorf("systemctl %q", b.ran)
	}
	// The edge gets a certificate.
	p, err := edgecert.Make("host1.example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	at := b.path("var/lib/innkeeper/edge/caddy/certificates/ca/host1.example.com/host1.example.com")
	if err := errors.Join(sysfile.Write(at+".crt", p.Cert, 0o600), sysfile.Write(at+".key", p.Key, 0o600)); err != nil {
		t.Fatal(err)
	}
	if b.renew(); b.again != 1 {
		t.Errorf("it is looked at %d times", b.again)
	}
	if r := b.Apply(t.Context(), b.object("host1.example.com")); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("%+v", r)
	}
	if b.renew(); b.again != 1 {
		t.Error("the certificate is there, and it is looked at again")
	}
	// Another program has the ports.
	b.fail = errors.New("Job failed")
	if r := b.Apply(t.Context(), b.object("host1.example.com")); r.Reason != "FtpPorts" || !strings.Contains(r.Message, "21 and 990") {
		t.Errorf("%+v", r)
	}
	b.fail, b.ran = nil, nil
	if r := b.Delete(t.Context(), b.object("host1.example.com")); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || !slices.Equal(b.ran, []string{"disable --now innkeeper-ftp.socket innkeeper-ftp.service"}) {
		t.Errorf("%+v, %q", r, b.ran)
	}
	for _, d := range []string{ftp.Dir, ftp.RunDir} {
		if _, err := os.Stat(b.path(d)); err == nil {
			t.Errorf("%s is still there", d)
		}
	}
	if b.ran = nil; b.Delete(t.Context(), b.object("host1.example.com")).State != agentv1.ObjectState_OBJECT_STATE_DELETED || len(b.ran) != 0 {
		t.Errorf("systemctl %q", b.ran)
	}
}

func TestFTPSignIn(t *testing.T) {
	b := newFTPBed(t)
	b.Apply(t.Context(), b.object("host1.example.com"))
	defer b.Delete(t.Context(), b.object("host1.example.com"))
	for _, c := range [][2]string{{"designer@shop", "wrong"}, {"other@shop", "Winter-Morning-7"}, {"", "Winter-Morning-7"}, {"nobody@shop", ""}, {"nobody@shop", "nobody"}} {
		if a, files, _ := b.signIn(c[0], c[1]); a.Problem != ftpWrong || len(files) != 0 {
			t.Errorf("%q: %+v", c, a)
		}
	}
	b.mu.Lock()
	if len(b.wrong) != 5 || b.wrong[0] != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("Guard hears %v", b.wrong)
	}
	b.mu.Unlock()
	a, files, c := b.signIn("designer@SHOP", "Winter-Morning-7")
	if a != (ftp.Answer{Folder: "/home/shop/sites/blog"}) || len(files) != 2 {
		t.Fatalf("%+v with %d files", a, len(files))
	}
	if _, err := files[0].WriteString("hello\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := bufio.NewReader(files[1]).ReadString('\n'); got != "hello\n" {
		t.Errorf("%q, %v", got, err)
	}
	if a, _, _ := b.signIn("reader@shop", "Winter-Morning-7"); a != (ftp.Answer{Folder: "/home/shop", ReadOnly: true}) {
		t.Errorf("%+v", a)
	}

	// Who is there, and what they do.
	if _, err := io.WriteString(c, `{"doing":"uploads","file":"/a.jpg","bytes":4711}`+"\n"); err != nil {
		t.Fatal(err)
	}
	list := func(project string) []*agentv1.FtpSession {
		resp, ok := b.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListFtpSessions{ListFtpSessions: &agentv1.ListFtpSessionsRequest{Account: project}}})
		if !ok {
			t.Fatal("no answer")
		}
		return resp.GetListFtpSessions().GetSessions()
	}
	for range 400 {
		if l := list("shop"); len(l) == 2 && l[0].GetBytes() > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	l := list("")
	if len(l) != 2 || l[0].GetFtpAccountId() != "f1" || l[0].GetAddress() != "192.0.2.7" || l[0].GetDoing() != "uploads" || l[0].GetFile() != "/a.jpg" || l[0].GetBytes() != 4711 || l[1].GetFtpAccountId() != "f2" || len(list("blog")) != 0 {
		t.Fatalf("%v", l)
	}
	end := func(project, id string) *agentv1.AgentError {
		resp, _ := b.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFtpSession{EndFtpSession: &agentv1.EndFtpSessionRequest{Account: project, SessionId: id}}})
		return resp.GetError()
	}
	if e := end("blog", l[0].GetId()); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("another project ends it: %v", e)
	}
	if e := end("shop", l[0].GetId()); e != nil {
		t.Error(e)
	}
	if _, err := io.ReadAll(c); err != nil {
		t.Errorf("ik-ftp does not hear of it: %v", err)
	}
	// The sftp-server ends with its input.
	_, _ = files[0].Close(), files[1].Close()
	b.eventually("the sftp-server is not stopped", func() bool { return b.stopped == 1 })

	// Its use is said, and written down.
	if r := b.Apply(t.Context(), b.object("host1.example.com")).FtpServer; len(r.GetUses()) != 2 || r.GetUses()[0].GetId() != "f1" || r.GetUses()[0].GetDay() != b.today() {
		t.Errorf("%v", r)
	}
	b.eventually("it is not said that the accounts are used", func() bool { return b.again > 0 })
	b.change(func(a *agentv1.AccountSpec) { a.FtpAccounts = a.FtpAccounts[1:] })
	b.save()
	if later := newFTPServer(nil, filepath.Dir(b.usedFile)); len(later.used.Days) != 1 || later.used.Days["f2"] != b.today() || later.used.Since != b.today() {
		t.Errorf("%+v", later.used)
	}
}

// TestFTPSessionsEnd has the desired state change while somebody is connected.
func TestFTPSessionsEnd(t *testing.T) {
	other := cheapHash(t, "another one")
	for what, change := range map[string]func(*agentv1.AccountSpec){
		"":                    func(*agentv1.AccountSpec) {},
		"another password":    func(a *agentv1.AccountSpec) { a.FtpAccounts[0].PasswordHash = other },
		"another folder":      func(a *agentv1.AccountSpec) { a.FtpAccounts[0].Folder = "sites" },
		"read-only":           func(a *agentv1.AccountSpec) { a.FtpAccounts[0].ReadOnly = true },
		"no account any more": func(a *agentv1.AccountSpec) { a.FtpAccounts = nil },
		"suspended":           func(a *agentv1.AccountSpec) { a.Suspended = true },
		"held":                func(a *agentv1.AccountSpec) { a.Held = true },
	} {
		b := newFTPBed(t)
		b.Apply(t.Context(), b.object("host1.example.com"))
		_, files, c := b.signIn("designer@shop", "Winter-Morning-7")
		b.change(change)
		b.check()
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := io.ReadAll(c); (err == nil) != (what != "") {
			t.Errorf("%q: %v", what, err)
		}
		if what == "suspended" || what == "held" {
			if a, _, _ := b.signIn("designer@shop", "Winter-Morning-7"); !strings.Contains(a.Problem, "the project is") {
				t.Errorf("%q: %+v", what, a)
			}
			// Whoever does not know the password hears nothing of that.
			if a, _, _ := b.signIn("designer@shop", "wrong"); a.Problem != ftpWrong {
				t.Errorf("%q: %+v", what, a)
			}
		}
		for _, f := range files {
			_ = f.Close()
		}
		b.Delete(t.Context(), b.object("host1.example.com"))
	}
}

func TestFTPSessionsAreLimited(t *testing.T) {
	b := newFTPBed(t)
	b.Apply(t.Context(), b.object("host1.example.com"))
	defer b.Delete(t.Context(), b.object("host1.example.com"))
	for n := range ftp.MaxSessions {
		if a, _, _ := b.signIn("designer@shop", "Winter-Morning-7"); a.Problem != "" {
			t.Fatalf("%d: %s", n, a.Problem)
		}
	}
	if a, _, _ := b.signIn("reader@shop", "Winter-Morning-7"); !strings.Contains(a.Problem, "20 connections") {
		t.Errorf("one too many: %+v", a)
	}
}
