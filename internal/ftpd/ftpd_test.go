// SPDX-License-Identifier: AGPL-3.0-only

package ftpd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
)

// bed is ik-ftp with an agent that the test plays, whose sftp-server shows a folder.
type bed struct {
	t                  *testing.T
	home               string
	roots              *x509.CertPool
	explicit, implicit string
	log                *lines
	sessions           tls.ClientSessionCache
	slow               bool // the disk is

	mu    sync.Mutex
	asked []ftp.Task
	news  []ftp.News
	conns []net.Conn
	left  int // sessions that ended
	// answer says what the agent answers, nil for a folder that is all of home.
	answer func(ftp.Task) ftp.Answer
}

type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newBed(t *testing.T, change func(*Config)) *bed {
	t.Helper()
	// Names of sockets are short.
	dir, err := os.MkdirTemp("", "ikftp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	b := &bed{t: t, home: filepath.Join(dir, "home"), roots: x509.NewCertPool(), log: &lines{}}
	if err := os.Mkdir(b.home, 0o750); err != nil {
		t.Fatal(err)
	}
	b.certificate(dir, 1)
	settings, err := json.Marshal(ftp.Settings{Host: "host1.example", IPv4: "198.51.100.7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ftp.SettingsFile), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	agent, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(dir, ftp.Socket))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	go func() {
		for {
			c, err := agent.Accept()
			if err != nil {
				return
			}
			go b.agent(c.(*net.UnixConn)) //nolint:forcetypeassert // a unix socket's
		}
	}()
	listen := func() net.Listener {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	c := Config{
		Dir: dir, Agent: filepath.Join(dir, ftp.Socket), Explicit: listen(), Implicit: listen(),
		Log: slog.New(slog.NewTextHandler(b.log, nil)), firstPort: 31100, lastPort: 31199,
	}
	if change != nil {
		change(&c)
	}
	b.explicit, b.implicit = c.Explicit.Addr().String(), c.Implicit.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("it does not end")
		}
	})
	return b
}

func (b *bed) certificate(dir string, serial int64) {
	b.t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "host1.example"}, DNSNames: []string{"host1.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		b.t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		b.t.Fatal(err)
	}
	for name, p := range map[string]*pem.Block{ftp.KeyFile: {Type: "PRIVATE KEY", Bytes: key}, ftp.CertFile: {Type: "CERTIFICATE", Bytes: der}} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(p), 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		b.t.Fatal(err)
	}
	b.roots.AddCert(cert)
}

// agent answers a sign-in, and stays for as long as it lasts.
func (b *bed) agent(c *net.UnixConn) {
	in := bufio.NewScanner(c)
	if !in.Scan() {
		return
	}
	var task ftp.Task
	if err := json.Unmarshal(in.Bytes(), &task); err != nil {
		b.t.Error(err)
	}
	b.mu.Lock()
	b.asked = append(b.asked, task)
	b.conns = append(b.conns, c)
	answer := b.answer
	b.mu.Unlock()
	a := ftp.Answer{Folder: b.home}
	if answer != nil {
		a = answer(task)
	} else if task.Password != "Winter-Morning-7" {
		a = ftp.Answer{Problem: "the login or the password is wrong"}
	}
	line, _ := json.Marshal(a)
	if a.Problem != "" {
		_, _ = c.Write(append(line, '\n'))
		_ = c.Close()
		return
	}
	theirIn, ourIn, _ := os.Pipe()
	ourOut, theirOut, _ := os.Pipe()
	var from io.Reader = theirIn
	if b.slow {
		from = slowReader{theirIn}
	}
	server, err := sftp.NewServer(struct {
		io.Reader
		io.WriteCloser
	}{from, theirOut})
	if err != nil {
		b.t.Error(err)
		return
	}
	go func() {
		_ = server.Serve()
		_ = theirOut.Close()
	}()
	if _, _, err := c.WriteMsgUnix(append(line, '\n'), unix.UnixRights(int(ourIn.Fd()), int(ourOut.Fd())), nil); err != nil {
		b.t.Error(err)
	}
	_, _ = ourIn.Close(), ourOut.Close()
	for in.Scan() {
		var n ftp.News
		if err := json.Unmarshal(in.Bytes(), &n); err != nil {
			b.t.Error(err)
		}
		b.mu.Lock()
		b.news = append(b.news, n)
		b.mu.Unlock()
	}
	b.mu.Lock()
	b.left++
	b.mu.Unlock()
	_, _ = theirIn.Close(), theirOut.Close()
}

type slowReader struct{ io.Reader }

func (s slowReader) Read(b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return s.Reader.Read(b)
}

// client is an FTP program.
type client struct {
	t    *testing.T
	b    *bed
	conn net.Conn
	*textproto.Conn
}

func (b *bed) dial(implicit bool) *client {
	b.t.Helper()
	at := b.explicit
	if implicit {
		at = b.implicit
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(b.t.Context(), "tcp", at)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	c := &client{t: b.t, b: b, conn: conn}
	if implicit {
		c.conn = tls.Client(conn, c.tls())
	}
	c.Conn = textproto.NewConn(c.conn)
	return c
}

func (c *client) tls() *tls.Config {
	return &tls.Config{RootCAs: c.b.roots, ServerName: "host1.example", MinVersion: tls.VersionTLS12, ClientSessionCache: c.b.sessions}
}

// do sends a command, and returns the answer's code and text.
func (c *client) do(format string, a ...any) (int, string) {
	c.t.Helper()
	if format != "" {
		if err := c.PrintfLine(format, a...); err != nil {
			return 0, err.Error()
		}
	}
	code, text, err := c.ReadResponse(0)
	if code == 0 && err != nil {
		return 0, err.Error()
	}
	return code, text
}

func (c *client) want(code int, format string, a ...any) string {
	c.t.Helper()
	got, text := c.do(format, a...)
	if got != code {
		c.t.Fatalf("%s: %d %s, not %d", fmt.Sprintf(format, a...), got, text, code)
	}
	return text
}

func (c *client) encrypt() {
	c.t.Helper()
	c.want(234, "AUTH TLS")
	c.conn = tls.Client(c.conn, c.tls())
	c.Conn = textproto.NewConn(c.conn)
}

func (b *bed) signedIn(implicit bool) *client {
	b.t.Helper()
	c := b.dial(implicit)
	c.want(220, "")
	if !implicit {
		c.encrypt()
	}
	c.want(331, "USER designer@bakery")
	c.want(230, "PASS Winter-Morning-7")
	c.want(200, "PBSZ 0")
	c.want(200, "PROT P")
	return c
}

var extended = regexp.MustCompile(`\(\|\|\|(\d+)\|\)`)

// data opens a data connection for a command.
func (c *client) data(command string) net.Conn {
	c.t.Helper()
	m := extended.FindStringSubmatch(c.want(229, "EPSV"))
	if m == nil {
		c.t.Fatal("no port")
	}
	if n, _ := strconv.Atoi(m[1]); n < 31100 || n > 31199 {
		c.t.Errorf("port %d", n)
	}
	conn, err := (&net.Dialer{}).DialContext(c.t.Context(), "tcp", "127.0.0.1:"+m[1])
	if err != nil {
		c.t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err := c.PrintfLine("%s", command); err != nil {
		c.t.Fatal(err)
	}
	c.want(150, "")
	return tls.Client(conn, c.tls())
}

func (c *client) get(command string) string {
	c.t.Helper()
	d := c.data(command)
	out, err := io.ReadAll(d)
	if err != nil {
		c.t.Fatal(command, err)
	}
	_ = d.Close()
	c.want(226, "")
	return string(out)
}

func (c *client) put(command, text string) {
	c.t.Helper()
	d := c.data(command)
	if _, err := io.WriteString(d, text); err != nil {
		c.t.Fatal(command, err)
	}
	_ = d.Close()
	c.want(226, "")
}

func (b *bed) read(name string) string {
	got, err := os.ReadFile(filepath.Join(b.home, name))
	if err != nil {
		return err.Error()
	}
	return string(got)
}

func TestFiles(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		b := newBed(t, nil)
		c := b.signedIn(implicit)
		if got := c.want(257, "PWD"); !strings.HasPrefix(got, `"/"`) {
			t.Errorf("it begins in %s", got)
		}
		c.want(257, "MKD sites")
		c.want(250, "CWD sites")
		big := strings.Repeat("0123456789abcdef", 40_000)
		c.put("STOR index.html", big)
		if b.read("sites/index.html") != big || c.get("RETR index.html") != big {
			t.Error("the file is another one")
		}
		if got := c.want(213, "SIZE index.html"); got != "640000" {
			t.Errorf("size %s", got)
		}
		// An upload that broke off goes on, and so does a download.
		c.want(350, "REST 639990")
		c.put("STOR index.html", "ABCDEFGHIJ")
		c.put("APPE index.html", "KLM")
		if got := b.read("sites/index.html"); got != big[:639990]+"ABCDEFGHIJKLM" {
			t.Errorf("it ends with %q", got[max(len(got)-20, 0):])
		}
		c.want(350, "REST 640000")
		if got := c.get("RETR index.html"); got != "KLM" {
			t.Errorf("the rest is %q", got)
		}
		c.want(200, "SITE CHMOD 640 index.html")
		c.want(350, "RNFR index.html")
		c.want(250, "RNTO /home.html")
		if fi, err := os.Stat(filepath.Join(b.home, "home.html")); err != nil || fi.Mode().Perm() != 0o640 {
			t.Errorf("%v, %v", fi, err)
		}
		c.want(250, "CDUP")
		c.want(250, "RMD sites")
		c.want(250, "DELE home.html")
		if left, _ := os.ReadDir(b.home); len(left) != 0 {
			t.Errorf("%v are left", left)
		}
		c.want(221, "QUIT")
		if got := b.log.String(); strings.Count(got, "msg=uploaded") != 3 || !strings.Contains(got, "msg=renamed address=127.0.0.1 login=designer@bakery file=/sites/index.html to=/home.html") || !strings.Contains(got, "login=designer@bakery") || strings.Contains(got, "Winter") {
			t.Errorf("the log has\n%s", got)
		}
	}
}

// TestUploadsAreWhole has a program that sends and closes at once, and a disk that is slower
// than the network.
func TestUploadsAreWhole(t *testing.T) {
	b := newBed(t, nil)
	b.slow = true
	c := b.signedIn(false)
	big := strings.Repeat("0123456789abcdef", 2<<20/16)
	for n := range 3 {
		c.put(fmt.Sprintf("STOR %d", n), big)
		if fi, err := os.Stat(filepath.Join(b.home, strconv.Itoa(n))); err != nil || fi.Size() != int64(len(big)) {
			t.Fatalf("upload %d: %v, %v", n, fi, err)
		}
	}
}

// TestSessionsResume: programs know by that that a data connection leads to the same server.
// And it is TLS 1.2: with 1.3, curl and others lost the ends of files (see newCertificates).
func TestSessionsResume(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		b := newBed(t, nil)
		b.sessions = tls.NewLRUClientSessionCache(8)
		c := b.signedIn(implicit)
		d := c.data("LIST").(*tls.Conn) //nolint:forcetypeassert // it is one
		if _, err := io.ReadAll(d); err != nil {
			t.Fatal(err)
		}
		if s := d.ConnectionState(); !s.DidResume || s.Version != tls.VersionTLS12 {
			t.Errorf("implicit %t: resumed %t, version %x", implicit, s.DidResume, s.Version)
		}
	}
}

func TestLists(t *testing.T) {
	b := newBed(t, nil)
	for name, text := range map[string]string{"page": "a page", "two\r\n226 lines": "x", "tab\there": "x"} {
		if err := os.WriteFile(filepath.Join(b.home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(b.home, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(b.home, "folder"), 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"to-page": "page", "to-folder": "folder", "nowhere": "/nowhere"} {
		if err := os.Symlink(to, filepath.Join(b.home, name)); err != nil {
			t.Fatal(err)
		}
	}
	c := b.signedIn(false)
	list := c.get("LIST")
	for _, want := range []string{
		`(?m)^-rw------- 1 ftp ftp +6 .* page\r$`, `(?m)^drwxr-x--- 1 ftp ftp .* folder\r$`, `(?m)^-rw------- 1 ftp ftp +6 .* to-page\r$`,
		`(?m)^drwxr-x--- 1 ftp ftp .* to-folder\r$`, `(?m)^-rwxrwxrwx 1 ftp ftp +0 .* nowhere\r$`,
	} {
		if !regexp.MustCompile(want).MatchString(list) {
			t.Errorf("no %s in\n%s", want, list)
		}
	}
	if strings.Count(list, "\n") != 5 {
		t.Errorf("%q", list)
	}
	if got := c.get("MLSD"); strings.Count(got, "\n") != 5 || !strings.Contains(got, "Type=dir;") || !strings.Contains(strings.ToLower(got), "type=file;size=6;") {
		t.Errorf("%q", got)
	}
	// The bit that hands a folder's group on stays.
	c.want(200, "SITE CHMOD 755 folder")
	if fi, err := os.Stat(filepath.Join(b.home, "folder")); err != nil || fi.Mode()&os.ModeSetgid == 0 || fi.Mode().Perm() != 0o755 {
		t.Errorf("%v, %v", fi.Mode(), err)
	}
	// A link can be deleted, and not what it leads to.
	c.want(250, "DELE to-page")
	c.want(250, "DELE nowhere")
	if b.read("page") != "a page" {
		t.Error("the page is gone")
	}
	if code, _ := c.do("DELE folder"); code != 550 {
		t.Errorf("a folder is deleted as a file: %d", code)
	}
}

func TestRefused(t *testing.T) {
	b := newBed(t, nil)
	c := b.dial(false)
	c.want(220, "")
	if code, text := c.do("USER designer@bakery"); code != 421 && code != 530 {
		t.Errorf("without encryption: %d %s", code, text)
	}
	c = b.dial(false)
	c.want(220, "")
	c.encrypt()
	c.want(331, "USER designer@bakery")
	if code, text := c.do("PASS wrong"); code != 530 || !strings.Contains(text, "the login or the password is wrong") {
		t.Errorf("%d %s", code, text)
	}
	c = b.signedIn(false)
	for command, want := range map[string]int{
		"PORT 127,0,0,1,4,1": 421, "SITE SYMLINK /etc x": 502, "SITE RMDIR sites": 502, "SITE EXEC id": 502, "RETR nothing": 550, "RMD /": 550, "MKD ../x": 257,
		"SITE CHOWN root x": 502, "RETR /": 550,
	} {
		if strings.HasPrefix(command, "RETR") {
			c.want(229, "EPSV")
		}
		if code, text := c.do("%s", command); code != want && (want != 421 || code < 400) {
			t.Errorf("%s: %d %s", command, code, text)
		}
	}
	if _, err := os.Stat(filepath.Join(b.home, "x")); err != nil {
		t.Error("above the folder is not the folder:", err)
	}
	// Data without encryption.
	c.want(200, "PROT C")
	c.want(229, "EPSV")
	if code, text := c.do("LIST"); code < 400 {
		t.Errorf("a list without encryption: %d %s", code, text)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.asked) != 2 || b.asked[0] != (ftp.Task{Login: "designer@bakery", Password: "wrong", Address: "127.0.0.1"}) {
		t.Errorf("the agent was asked %+v", b.asked)
	}
}

func TestReadOnly(t *testing.T) {
	b := newBed(t, nil)
	b.answer = func(ftp.Task) ftp.Answer { return ftp.Answer{Folder: b.home, ReadOnly: true} }
	if err := os.WriteFile(filepath.Join(b.home, "page"), []byte("a page"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := b.signedIn(false)
	if c.get("RETR page") != "a page" {
		t.Error("it cannot be read")
	}
	for _, command := range []string{"DELE page", "MKD x", "RMD x", "SITE CHMOD 777 page", "MFMT 20200101000000 page", "RNFR page", "STOR page"} {
		code, text := c.do("%s", command)
		if command == "RNFR page" && code == 350 {
			code, text = c.do("RNTO other")
		}
		if code < 400 {
			t.Errorf("%s: %d %s", command, code, text)
		}
	}
	if b.read("page") != "a page" {
		t.Error("the page was changed")
	}
}

// TestEnds has the agent end a session, and sees that it hears of each end.
func TestEnds(t *testing.T) {
	b := newBed(t, nil)
	c := b.signedIn(false)
	d := c.data("STOR slow")
	if _, err := io.WriteString(d, "some"); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 800 {
			b.mu.Lock()
			good := ok()
			b.mu.Unlock()
			if good {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	wait("the agent does not hear what goes on", func() bool {
		return len(b.news) > 0 && b.news[len(b.news)-1] == ftp.News{Doing: "uploads", File: "/slow", Bytes: 4}
	})
	b.mu.Lock()
	_ = b.conns[0].Close()
	b.mu.Unlock()
	if _, err := io.ReadAll(c.conn); err != nil && strings.Contains(err.Error(), "timeout") {
		t.Error("the connection stays")
	}
	_ = d.Close()
	other := b.signedIn(false)
	_ = other.conn.Close()
	wait("the agent does not hear of the end", func() bool { return b.left == 2 })
}

func TestStrangers(t *testing.T) {
	b := newBed(t, func(c *Config) { c.patience = 700 * time.Millisecond })
	in := b.signedIn(false)
	for range maxStrangers {
		b.dial(false).want(220, "")
	}
	if code, text := b.dial(false).do(""); code != 0 {
		t.Errorf("one too many: %d %s", code, text)
	}
	// They have to go after a while. Who signed in stays.
	time.Sleep(1200 * time.Millisecond)
	b.dial(false).want(220, "")
	in.want(200, "NOOP")
}

func TestCertificateIsRenewed(t *testing.T) {
	var dir string
	b := newBed(t, func(c *Config) { dir = c.Dir })
	serial := func() string {
		c := b.dial(true)
		c.want(220, "")
		return c.conn.(*tls.Conn).ConnectionState().PeerCertificates[0].SerialNumber.String() //nolint:forcetypeassert // implicit
	}
	if got := serial(); got != "1" {
		t.Errorf("certificate %s", got)
	}
	time.Sleep(20 * time.Millisecond)
	b.certificate(dir, 2)
	if got := serial(); got != "2" {
		t.Errorf("certificate %s", got)
	}
}

func TestPublicIP(t *testing.T) {
	d := &driver{settings: ftp.Settings{IPv4: "198.51.100.7"}}
	at := func(s string) net.Addr { return net.TCPAddrFromAddrPort(mustPort(s)) }
	for _, c := range []struct{ local, remote, want string }{
		{"10.0.0.5:21", "9.9.9.9:4711", "198.51.100.7"},
		{"10.0.0.5:21", "10.0.0.9:4711", "10.0.0.5"},
		{"8.8.4.4:21", "9.9.9.9:4711", "8.8.4.4"},
		{"[2001:4860::1]:21", "[2001:4860::2]:4711", ""},
	} {
		if got, err := d.publicIP(fakeContext{local: at(c.local), remote: at(c.remote)}); got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s from %s: %q, %v", c.local, c.remote, got, err)
		}
	}
}
