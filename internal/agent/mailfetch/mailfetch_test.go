// SPDX-License-Identifier: AGPL-3.0-only

package mailfetch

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
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// old is a mail server that says what a test wants.
type old struct {
	t    *testing.T
	cert tls.Certificate
	root []byte
	// hello is its greeting, and answers are what it says to a command, by its name.
	// "$" stands for the command's tag.
	hello   string
	answers map[string]string

	mu   sync.Mutex
	said []string
}

func newOld(t *testing.T) *old {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "old.example"}, DNSNames: []string{"old.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &old{
		t: t, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, root: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), hello: "* OK [CAPABILITY IMAP4rev1] Welcome",
		answers: map[string]string{
			"CAPABILITY": "* CAPABILITY IMAP4rev1 NAMESPACE\r\n$ OK done", "NAMESPACE": `* NAMESPACE (("INBOX." ".")) (("user." ".")) (("shared." "."))` + "\r\n$ OK done",
			"LOGIN": "$ OK Logged in", "LOGOUT": "* BYE\r\n$ OK bye", "STARTTLS": "$ OK go on", "NOOP": "$ OK still here",
		},
	}
}

// dial connects to it as to its port.
func (o *old) dial(_ context.Context, to netip.AddrPort) (net.Conn, error) {
	ours, theirs := net.Pipe()
	go o.serve(theirs, to.Port() == post.PortTLS)
	return ours, nil
}

func (o *old) serve(c net.Conn, encrypted bool) {
	defer func() { _ = c.Close() }()
	if encrypted {
		c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{o.cert}, MinVersion: tls.VersionTLS12})
	}
	if _, err := io.WriteString(c, o.hello+"\r\n"); err != nil {
		return
	}
	for r := bufio.NewReader(c); ; {
		l, err := r.ReadString('\n')
		if err != nil {
			return
		}
		l = strings.TrimRight(l, "\r\n")
		for strings.HasSuffix(l, "}") {
			var n int
			i := strings.LastIndexByte(l, '{')
			_, _ = fmt.Sscanf(l[i:], "{%d}", &n)
			_, _ = io.WriteString(c, "+ go on\r\n")
			text := make([]byte, n)
			_, _ = io.ReadFull(r, text)
			rest, _ := r.ReadString('\n')
			l = l[:i] + string(text) + strings.TrimRight(rest, "\r\n")
		}
		tag, command, _ := strings.Cut(l, " ")
		word, _, _ := strings.Cut(command, " ")
		o.mu.Lock()
		o.said = append(o.said, command)
		o.mu.Unlock()
		answer, ok := o.answers[word]
		if !ok {
			answer = "$ BAD what?"
		}
		if _, err := io.WriteString(c, strings.ReplaceAll(answer, "$", tag)+"\r\n"); err != nil {
			return
		}
		if word == "STARTTLS" && strings.HasPrefix(answer, "$ OK") {
			s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{o.cert}, MinVersion: tls.VersionTLS12})
			c, r = s, bufio.NewReader(s)
		}
	}
}

// bed is a Fetcher whose sandbox is a goroutine, with a doveadm that is a script.
type bed struct {
	*Fetcher
	image string
	task  Task
	bytes uint64
}

func newBed(t *testing.T, o *old, doveadm string) *bed {
	t.Helper()
	// Names of sockets are short.
	root, err := os.MkdirTemp("", "ikf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	program := filepath.Join(root, "doveadm")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"+doveadm+"\n"), 0o700); err != nil { //nolint:gosec // a script of the test's
		t.Fatal(err)
	}
	b := &bed{image: filepath.Join(root, "image"), task: Task{Host: "old.example", Port: post.PortTLS, User: "50%@example.com", Password: `a "b" %u\`, Roots: o.root}}
	b.Fetcher = &Fetcher{
		Root: root, Dial: o.dial, Own: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("9.9.9.1")}, nil },
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("9.9.9.9")}, nil
		},
		Run: func(ctx context.Context, _ string, task []byte, way, image string, _ uint32) error {
			// Its user is not the agent's.
			for name, mode := range map[string]fs.FileMode{way: 0o711, filepath.Join(way, wayName): 0o666} {
				if fi, err := os.Stat(name); err != nil || fi.Mode().Perm() != mode {
					t.Errorf("%s: %v, %v", name, fi.Mode(), err)
				}
			}
			in := &caged{image: image, way: way, tmp: t.TempDir(), dovecot: program}
			if err := in.read(bytes.NewReader(task)); err != nil {
				return err
			}
			return in.fetch(ctx)
		},
	}
	if err := os.Mkdir(b.image, 0o700); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *bed) fetch(t *testing.T) error {
	t.Helper()
	return b.Fetch(t.Context(), b.task, b.image, 1000, func(n uint64) { b.bytes = n })
}

// talk is what a doveadm does that signs in to 127.0.0.1 and asks for something.
const talk = `cp "$2" "$HOME/../kept.conf" 2>/dev/null; echo "$@" > "$(dirname "$0")/image/args"; cp "$2" "$(dirname "$0")/image/conf"
port=$(sed -n 's/^imapc_port = //p' "$2")
exec python3 -I -c '
import socket, sys
f = socket.create_connection(("127.0.0.1", int(sys.argv[1])), 10).makefile("rw", newline="")
print(f.readline().strip()); f.write("x1 NOOP\r\n"); f.flush(); print(f.readline().strip())' "$port" > "$(dirname "$0")/image/heard"`

func TestFetch(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077)) // as the agent's unit has it
	for _, port := range []uint16{post.PortTLS, post.PortSTARTTLS} {
		o := newOld(t)
		b := newBed(t, o, talk)
		b.task.Port = port
		if err := b.fetch(t); err != nil {
			t.Fatalf("%d: %v", port, err)
		}
		read := func(name string) string {
			got, _ := os.ReadFile(filepath.Join(b.image, name))
			return string(got)
		}
		if got := read("heard"); !strings.HasPrefix(got, "* OK") || !strings.Contains(got, "x1 OK still here") {
			t.Errorf("%d: Dovecot hears %q", port, got)
		}
		if got := read("args"); !strings.Contains(got, "backup -R -x user -x user/* -x shared -x shared/* imapc:") || strings.Contains(got, `"b"`) {
			t.Errorf("%d: doveadm %s", port, got)
		}
		for _, l := range []string{`imapc_password = "a \"b\" %u\\"`, `imapc_user = "50%%@example.com"`, "imapc_list_prefix = \"INBOX\"", "mail_location = maildir:" + b.image + "/Maildir", "imapc_ssl = no"} {
			if !strings.Contains(read("conf"), l+"\n") {
				t.Errorf("%d: the settings lack %s:\n%s", port, l, read("conf"))
			}
		}
		if b.bytes == 0 || !slices.Contains(o.said, "LOGIN "+b.task.User+" "+b.task.Password) {
			t.Errorf("%d: %d bytes, and it was asked %q", port, b.bytes, o.said)
		}
		if left, _ := filepath.Glob(filepath.Join(b.Root, runDir, "*")); len(left) != 0 {
			t.Errorf("%d: %q are left", port, left)
		}
	}
}

func TestFetchFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(*old, *bed)
		says string
	}{
		{"a wrong password", func(o *old, _ *bed) { o.answers["LOGIN"] = "$ NO [AUTHENTICATIONFAILED] Wrong\x1b[31m one" }, "old.example does not take the user name or the password. It says: [AUTHENTICATIONFAILED] Wrong [31m one"},
		{"another's certificate", func(_ *old, b *bed) { b.task.Host = "other.example" }, "the certificate of other.example does not fit"},
		{"one that nobody signed", func(_ *old, b *bed) { b.task.Roots = nil }, "the certificate of old.example does not fit"},
		{"no encryption", func(o *old, b *bed) { b.task.Port = post.PortSTARTTLS; o.answers["STARTTLS"] = "$ BAD no" }, "old.example offers no encryption at port 143: no"},
		{"something else", func(o *old, _ *bed) { o.hello = "HTTP/1.1 400 Bad Request" }, "is no mail server"},
		{"one that is full", func(o *old, _ *bed) { o.hello = "* BYE Too many connections" }, "old.example says: Too many connections"},
		{"one without an end", func(o *old, _ *bed) { o.hello = strings.Repeat("x", maxLine+10) }, "lines without an end"},
		{"one that sends too much", func(o *old, _ *bed) { o.answers["CAPABILITY"] = strings.Repeat("* X\r\n", maxLines+2) + "$ OK" }, "more than was asked for"},
		{"no name", func(_ *old, b *bed) {
			b.Resolve = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
		}, "there is no server old.example"},
		{"nobody there", func(_ *old, b *bed) {
			b.Dial = func(context.Context, netip.AddrPort) (net.Conn, error) { return nil, errors.New("refused") }
		}, "old.example does not answer at port 993"},
		{"hangs up at once", func(_ *old, b *bed) {
			b.Dial = func(context.Context, netip.AddrPort) (net.Conn, error) {
				ours, theirs := net.Pipe()
				_ = theirs.Close()
				return ours, nil
			}
		}, "old.example ended the connection before it was encrypted"},
		{"another port", func(_ *old, b *bed) { b.task.Port = 22 }, "the port has to be 993, or 143"},
		{"a name with an address", func(_ *old, b *bed) { b.task.Host = "[::1]:993" }, "the server's name is not valid"},
		{"a password over two lines", func(_ *old, b *bed) { b.task.Password = "a\r\nx LOGOUT" }, "the password is not valid"},
	} {
		o := newOld(t)
		b := newBed(t, o, "echo ran >> "+`"$(dirname "$0")/image/ran"`)
		tc.do(o, b)
		err := b.fetch(t)
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, not %q", tc.name, err, tc.says)
		}
		if err != nil && strings.Contains(err.Error(), b.task.Password) {
			t.Errorf("%s: the password is in %v", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(b.image, "ran")); err == nil {
			t.Errorf("%s: Dovecot began all the same", tc.name)
		}
	}
}

// TestWhereItLeads connects to nothing in a private network, and not to this server.
func TestWhereItLeads(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "169.254.169.254", "9.9.9.1", "::1", "fd00::1", "::ffff:10.0.0.1", "64:ff9b::a00:5", "64:ff9b::909:901", "192.0.2.7", "0.0.0.0", "224.0.0.1"} {
		o := newOld(t)
		b := newBed(t, o, "true")
		b.Resolve = func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(a)}, nil }
		b.Dial = func(_ context.Context, to netip.AddrPort) (net.Conn, error) {
			t.Errorf("%s: it connects to %s", a, to)
			return nil, errors.New("no")
		}
		if err := b.fetch(t); err == nil || !strings.Contains(err.Error(), "does not lead to a server on the internet") {
			t.Errorf("%s: %v", a, err)
		}
	}
	// It is looked up once: a name that leads elsewhere later changes nothing.
	o := newOld(t)
	b := newBed(t, o, talk)
	asked, to := 0, map[string]bool{}
	b.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		asked++
		return []netip.Addr{netip.MustParseAddr([]string{"9.9.9.9", "127.0.0.1"}[min(asked-1, 1)])}, nil
	}
	b.Dial = func(ctx context.Context, a netip.AddrPort) (net.Conn, error) {
		to[a.String()] = true
		return o.dial(ctx, a)
	}
	if err := b.fetch(t); err != nil || asked != 1 || len(to) != 1 || !to["9.9.9.9:993"] {
		t.Errorf("%v; asked %d times, connected to %v", err, asked, to)
	}
}

func TestDoveadm(t *testing.T) {
	for _, tc := range []struct{ script, says string }{
		{`echo 'doveadm(mail): Error: imapc(127.0.0.1:5): a "b" %u\ is wrong' >&2; exit 75`, "Dovecot could not fetch all of the mail: imapc(old.example:5): … is wrong"},
		{"exit 1", "Dovecot could not fetch the mail: exit status 1"},
		{`n=$(dirname "$0")/image/n; echo x >> "$n"; exit 2`, ""},
	} {
		b := newBed(t, newOld(t), tc.script)
		err := b.fetch(t)
		if tc.says == "" && err != nil || tc.says != "" && (err == nil || err.Error() != tc.says) {
			t.Errorf("%s: %v, not %q", tc.script, err, tc.says)
		}
		if n, _ := os.ReadFile(filepath.Join(b.image, "n")); strings.Contains(tc.script, "exit 2") && string(n) != "x\nx\nx\n" {
			t.Errorf("it was tried %q times", n)
		}
	}
	// Somebody ends it.
	b := newBed(t, newOld(t), "exec sleep 60")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := b.Fetch(ctx, b.task, b.image, 1000, nil); !errors.Is(err, context.DeadlineExceeded) && (err == nil || !strings.Contains(err.Error(), "hours")) {
		t.Errorf("ended: %v", err)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]folders{
		`(("" "/")) NIL NIL`:                                {},
		`(("INBOX." ".")) NIL NIL`:                          {Prefix: "INBOX"},
		`(("Mail/" "/")) (("~" "/")) (("#shared/" "/"))`:    {Prefix: "Mail", Others: []string{"~", "#shared"}},
		`(("" ".")("#mh/" "/")) (("user." ".")) (("" "."))`: {Others: []string{"user"}},
		`((`: {}, ``: {}, `NIL`: {}, `(("a\"b." "."))`: {Prefix: `a"b`},
	} {
		if got := namespaces(in); got.Prefix != want.Prefix || !slices.Equal(got.Others, want.Others) {
			t.Errorf("%s: %+v, not %+v", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"LIST () \".\" INBOX\nLIST () \".\" INBOX.Sent\nLIST () \".\" \"INBOX.Alt 1\"": "INBOX", "LIST () \".\" INBOX\nLIST () \".\" Sent": "", "LIST () \"/\" INBOX": "", "": "", "LIST": "",
		"LIST () NIL INBOX\nLIST () NIL x": "",
	} {
		if got := listed(strings.Split(in, "\n")); got.Prefix != want {
			t.Errorf("%q: %q", in, got.Prefix)
		}
	}
}

func FuzzNames(f *testing.F) {
	f.Add(`(("INBOX." ".")) (("user." ".")) NIL`)
	f.Add("LIST () \".\" INBOX.Sent")
	f.Fuzz(func(_ *testing.T, s string) {
		namespaces(s)
		listed([]string{s, "LIST " + s})
	})
}
