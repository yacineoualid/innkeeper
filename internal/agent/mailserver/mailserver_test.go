// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/edgecert"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

type fakeRunner struct {
	root string
	cmds []string
	fail map[string]error // by a part of the command
}

func (f *fakeRunner) Run(_ context.Context, _ []string, name string, args ...string) error {
	cmd := strings.ReplaceAll(strings.Join(append([]string{name}, args...), " "), f.root, "")
	f.cmds = append(f.cmds, cmd)
	if strings.Contains(cmd, " install ") {
		// As the package does, unless its unit is masked.
		if to, err := os.Readlink(filepath.Join(f.root, "etc/systemd/system/dovecot.service")); strings.HasPrefix(cmd, "apt") && (err != nil || to != "/dev/null") {
			f.cmds = append(f.cmds, "it starts by itself")
		}
		for _, p := range []string{postfixBin, dovecotBin} {
			_ = sysfile.Write(filepath.Join(f.root, p), nil, 0o600)
		}
	}
	for part, err := range f.fail {
		if strings.Contains(cmd, part) {
			return err
		}
	}
	return nil
}

func (f *fakeRunner) take() string {
	out := strings.Join(f.cmds, "\n")
	f.cmds = nil
	return out
}

var (
	noble = OS{ID: "ubuntu", VersionID: "24.04"}
	alma  = OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.7"}
	start = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
)

type testServer struct {
	*Server
	run    *fakeRunner
	owners map[string]string
	clock  time.Time
}

func newServer(t *testing.T, o OS) *testServer {
	t.Helper()
	run := &fakeRunner{root: t.TempDir(), fail: map[string]error{}}
	s := &testServer{run: run, owners: map[string]string{}, clock: start}
	s.Server = &Server{
		Pause: func(context.Context, time.Duration) {},
		Root:  run.root, OS: o, Run: run, Now: func() time.Time { return s.clock },
		Free: func(context.Context, uint32) error { return nil },
		Chown: func(_ context.Context, owner, path string) error {
			s.owners[strings.TrimSuffix(path, ".innkeeper-next")] = owner
			return nil
		},
	}
	return s
}

func (s *testServer) read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(s.path(p))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func someSettings() Settings {
	return Settings{
		Host: "host1.example.net", Contact: "olive@example.net", Seal: []byte("0123456789abcdef"), Projects: []maild.Project{{Name: "shop", UID: 100001}},
		Domains: []Domain{{
			Name: "example.com", Account: "shop", UID: 100001, Receives: true, Rest: "anna@example.com",
			Boxes:    []Box{{ID: "b1", Name: "anna", Size: 1 << 30, Passwords: []string{"{BLF-CRYPT}one", "{BLF-CRYPT}two"}, Rule: maild.Rule{Junk: 6, Block: []string{"pest.example"}}}, {ID: "b2", Name: "bert", Size: 5000}},
			Forwards: []maild.Forward{{Name: "info", To: []string{"anna@example.com", "x@far.example"}}},
		}},
	}
}

const (
	started = `systemctl enable innkeeper-mail.service dovecot.service postfix.service
systemctl start innkeeper-mail.service
systemctl restart dovecot.service
systemctl restart postfix.service
systemctl reload dovecot.service postfix.service
/usr/sbin/postkick public qmgr I`
	still = `systemctl start innkeeper-mail.service
systemctl start dovecot.service
systemctl start postfix.service`
)

func TestEnsure(t *testing.T) {
	for _, tc := range []struct {
		os      OS
		install string
		main    []string
		master  string
	}{
		{
			noble, `debconf-set-selections /run/innkeeper/postfix.debconf
apt-get update -q
apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold postfix dovecot-core dovecot-imapd dovecot-pop3d dovecot-lmtpd dovecot-sieve libsasl2-modules
systemctl daemon-reload
`, []string{"compatibility_level = 3.6", "smtp_tls_CAfile = /etc/ssl/certs/ca-certificates.crt"}, "smtp            inet  n       -       y       -       -       smtpd",
		},
		{
			alma, "dnf install -y -q --setopt=install_weak_deps=False postfix dovecot dovecot-pigeonhole cyrus-sasl-plain\n",
			[]string{"compatibility_level = 2", "smtp_tls_CAfile = /etc/pki/tls/certs/ca-bundle.crt"},
			"smtp            inet  n       -       n       -       -       smtpd",
		},
	} {
		t.Run(tc.os.ID, func(t *testing.T) {
			s := newServer(t, tc.os)
			want := someSettings()
			none := NoCertificateError{}
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || none.Host != "host1.example.net" {
				t.Fatalf("without a certificate: %v", err)
			}
			if got := s.run.take(); got != tc.install+started {
				t.Errorf("ran\n%s", got)
			}
			main := strings.Split(s.read(t, mainFile), "\n")
			for _, l := range append(tc.main, "myhostname = host1.example.net", "virtual_mailbox_domains = socketmap:unix:innkeeper/tables:domains", "relayhost =", "smtp_tls_security_level = may", "authorized_submit_users = root") {
				if !strings.Contains("\n"+strings.Join(main, "\n")+"\n", "\n"+l+"\n") {
					t.Errorf("Postfix's settings lack %q", l)
				}
			}
			if m := s.read(t, masterFile); !strings.Contains(m, tc.master+"\n") || !strings.Contains(m, "\n127.0.0.1:10027") {
				t.Errorf("Postfix's programs:\n%s", m)
			}
			if !strings.Contains(s.read(t, dovecotFile), "\nlisten = *\n") {
				t.Error("Dovecot listens over IPv6 where there is none")
			}
			for p, wants := range map[string]string{
				usersFile:          "anna@example.com::900000001:900000001::/home/.innkeeper/mail/shop/b1::userdb_quota_rule=*:bytes=1073741824 userdb_sieve_before=file:/etc/dovecot/innkeeper/rules/b1.sieve;bindir=~/rules\nbert@example.com::900000001:900000001::/home/.innkeeper/mail/shop/b2::userdb_quota_rule=*:bytes=5000 userdb_sieve_before=file:/etc/dovecot/innkeeper/rules/b2.sieve;bindir=~/rules\n",
				passwordFile + "1": "anna@example.com:{BLF-CRYPT}one\n", passwordFile + "2": "anna@example.com:{BLF-CRYPT}two\n", passwordFile + "10": "",
			} {
				if got := s.read(t, p); got != wants || s.owners[p] != "root:dovecot" {
					t.Errorf("%s of %s: %q", p, s.owners[p], got)
				}
			}
			if d := s.read(t, dovecotFile); !strings.Contains(d, "passdb {\n  name = innkeeper-10\n") || !strings.Contains(d, "  filter = event=auth_passdb_request_finished AND result=ok\n") {
				t.Error("Dovecot does not say which password was used")
			}
			if r := s.read(t, ruleFile("b1")); !strings.Contains(r, "pest.example") || !strings.Contains(s.read(t, learnGood), `"learn" ["good", "${box}"]`) || !strings.Contains(s.read(t, learnSpam), `"learn" ["spam", "${box}"]`) {
				t.Errorf("anna's rules are\n%s", r)
			}
			var w maild.World
			if err := json.Unmarshal([]byte(s.read(t, maild.File)), &w); err != nil || w.Host != want.Host || len(w.Domains) != 1 || strings.Join(w.Domains[0].Boxes, " ") != "anna bert" || w.Domains[0].Project != "shop" || w.Domains[0].Rules["anna"].Junk != 6 || w.Projects[0].UID != 100001 {
				t.Errorf("ik-mail gets %+v, %v", w, err)
			}
			for p, mode := range map[string]os.FileMode{
				maild.File: 0o640, keyFile: 0o600, certFile: 0o644, relayFile: 0o600, usersFile: 0o640, tlsDir: 0o700 | os.ModeDir, accountsDir: 0o750 | os.ModeDir,
				StoreDir: 0o711 | os.ModeDir, Folder("shop"): 0o700 | os.ModeDir, maild.Dir: 0o750 | os.ModeDir | os.ModeSetgid,
			} {
				if fi, err := os.Stat(s.path(p)); err != nil || fi.Mode() != mode {
					t.Errorf("%s: %v, %v, want %v", p, fi.Mode(), err, mode)
				}
			}
			if s.owners[Folder("shop")] != "900000001:900000001" || s.owners[maild.Dir] != "innkeeper-mail:postfix" || s.owners[maild.File] != "root:innkeeper-mail" {
				t.Errorf("owners %v", s.owners)
			}
			if left, _ := filepath.Glob(s.path("/etc/systemd/system/*")); len(left) != 0 {
				t.Errorf("units are still masked: %v", left)
			}

			// The same again a moment later is nothing, and later a look.
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || s.run.take() != "" {
				t.Errorf("at once again: %v", err)
			}
			s.clock = s.clock.Add(time.Minute)
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) {
				t.Error(err)
			}
			if got := s.run.take(); got != still {
				t.Errorf("later it ran\n%s", got)
			}

			// Whoever goes takes the rules along.
			if err := os.WriteFile(s.path(ruleFile("b0")), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			// Another mailbox needs no new start.
			want.Domains[0].Boxes = append(want.Domains[0].Boxes, Box{ID: "b3", Name: "carl", Size: 1})
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || s.run.take() != still || !strings.Contains(s.read(t, usersFile), "carl@") {
				t.Errorf("another mailbox: %v", err)
			}
			if list, _ := filepath.Glob(s.path(rulesDir) + "/*"); len(list) != 3 || filepath.Base(list[2]) != "b3.sieve" {
				t.Errorf("rules for %q", list)
			}
			// Another domain, and one whose mail begins to come here, do: Postfix
			// remembers which there are.
			for _, change := range []struct {
				what string
				do   func()
			}{
				{"mail elsewhere", func() { want.Domains[0].Receives = false }},
				{"mail here again", func() { want.Domains[0].Receives = true }},
				{"another domain", func() { want.Domains = append(want.Domains, Domain{Name: "example.org", Account: "shop", UID: 100001}) }},
			} {
				change.do()
				if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || s.run.take() != still+"\nsystemctl reload postfix.service\n/usr/sbin/postkick public qmgr I" {
					t.Errorf("%s: %v", change.what, err)
				}
			}
			// A relay does. Its password is where only root reads it.
			want.Relay = &Relay{Host: "smtp.relay.example", Port: 587, User: "olive", Password: "s3cret"}
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || strings.Count(s.run.take(), "restart postfix.service") != 1 {
				t.Errorf("a relay: %v", err)
			}
			if m := s.read(t, mainFile); !strings.Contains(m, "relayhost = [smtp.relay.example]:587\nsmtp_host_lookup = dns, native\nsmtp_sasl_auth_enable = yes") || !strings.Contains(m, "smtp_tls_security_level = secure") || strings.Contains(m, "s3cret") || !strings.Contains(s.read(t, relayFile), "[smtp.relay.example]:587 olive:s3cret\n") {
				t.Errorf("with a relay:\n%s", m)
			}

			if err := sysfile.Write(s.path("/proc/net/if_inet6"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			s.clock = s.clock.Add(time.Minute)
			if err := s.Ensure(t.Context(), want); !errors.As(err, &none) || !strings.Contains(s.run.take(), "restart dovecot") || !strings.Contains(s.read(t, dovecotFile), "\nlisten = *, ::\n") {
				t.Errorf("with IPv6: %v", err)
			}

			if err := s.Stop(t.Context()); err != nil || s.run.take() != "systemctl disable --now postfix.service dovecot.service innkeeper-mail.service" {
				t.Error(err)
			}
		})
	}
}

// Dovecot sees by the second and the size that a file is another one.
func TestPasswordsAreSeenToChange(t *testing.T) {
	s := newServer(t, noble)
	want := someSettings()
	seen := map[string]bool{}
	for i := range 5 {
		want.Domains[0].Boxes[0].Passwords = []string{"{BLF-CRYPT}" + string(rune('a'+i))}
		_ = s.Ensure(t.Context(), want)
		fi, err := os.Stat(s.path(passwordFile + "1"))
		if err != nil {
			t.Fatal(err)
		}
		at := fi.ModTime().Format(time.DateTime)
		if seen[at] {
			t.Errorf("change %d has the time of an earlier one: %s", i, at)
		}
		seen[at] = true
	}
}

func TestRefuses(t *testing.T) {
	s := newServer(t, OS{ID: "debian", VersionID: "12"})
	if err := s.Ensure(t.Context(), someSettings()); err == nil || !strings.Contains(err.Error(), "not supported on debian 12") {
		t.Errorf("another system: %v", err)
	}
	s = newServer(t, noble)
	s.Free = func(_ context.Context, port uint32) error {
		if port == 25 {
			return syscall.EADDRINUSE
		}
		return nil
	}
	if err := s.Ensure(t.Context(), someSettings()); !errors.Is(err, ErrTaken) || !strings.Contains(err.Error(), "port 25 is taken") {
		t.Errorf("beside another mail server: %v", err)
	}
	if s.run.take() != "" || s.exists("/etc/postfix") {
		t.Error("something was changed beside another mail server")
	}
	if err := s.Stop(t.Context()); err != nil || s.run.take() != "" {
		t.Errorf("stopped another's mail server: %v", err)
	}

	// What fails is tried again, with all that is still to be done.
	s = newServer(t, noble)
	s.run.fail["restart postfix"] = errors.New("it does not start")
	if err := s.Ensure(t.Context(), someSettings()); err == nil || err.Error() != "it does not start" {
		t.Errorf("Postfix does not start: %v", err)
	}
	s.run.take()
	delete(s.run.fail, "restart postfix")
	if err := s.Ensure(t.Context(), someSettings()); !errors.As(err, new(NoCertificateError)) {
		t.Error(err)
	}
	if got := s.run.take(); !strings.Contains(got, "restart postfix.service\n") || strings.Contains(got, "restart dovecot") {
		t.Errorf("the second try ran\n%s", got)
	}
}

func TestCheck(t *testing.T) {
	good := someSettings().Domains[0]
	if err := good.Check(); err != nil {
		t.Error(err)
	}
	for what, change := range map[string]func(d *Domain){
		"a user outside of the range":  func(d *Domain) { d.UID = 0 },
		"a project's name as a path":   func(d *Domain) { d.Account = "../etc" },
		"a mailbox's name with a line": func(d *Domain) { d.Boxes = []Box{{ID: "b", Name: "a\nroot"}} },
		"a mailbox's ID as a path":     func(d *Domain) { d.Boxes = []Box{{ID: "../../x", Name: "a"}} },
		"a mailbox without an ID":      func(d *Domain) { d.Boxes = []Box{{Name: "a"}} },
		"a hash with another field":    func(d *Domain) { d.Boxes = []Box{{ID: "b", Name: "a", Passwords: []string{"x:0:0::/root"}}} },
		"an address with a line":       func(d *Domain) { d.Forwards = []maild.Forward{{Name: "a", To: []string{"b@example.com\nx"}}} },
		"an address that is a program": func(d *Domain) { d.Forwards = []maild.Forward{{Name: "a", To: []string{"|/bin/sh"}}} },
		"the rest to nonsense":         func(d *Domain) { d.Rest = "nobody" },
	} {
		d := someSettings().Domains[0]
		change(&d)
		if d.Check() == nil {
			t.Errorf("%s is let in", what)
		}
	}
}

func TestCertificate(t *testing.T) {
	s := newServer(t, noble)
	want := someSettings()
	if err := s.Ensure(t.Context(), want); !errors.As(err, new(NoCertificateError)) {
		t.Fatal(err)
	}
	if s.Renewed(want.Host) {
		t.Error("a new certificate where there is none")
	}
	// The edge gets one, and later another.
	const edgeCertificates = "/var/lib/innkeeper/edge/caddy/certificates"
	edge := func(ca, host string, at time.Time) string {
		t.Helper()
		p, err := edgecert.Make(host, at)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(edgeCertificates, ca, host)
		if err := errors.Join(sysfile.Write(s.path(filepath.Join(dir, host+".crt")), p.Cert, 0o600), sysfile.Write(s.path(filepath.Join(dir, host+".key")), p.Key, 0o600)); err != nil {
			t.Fatal(err)
		}
		return string(p.Cert)
	}
	edge("acme", "other.example.net", start)
	first := edge("acme", want.Host, start)
	s.run.take()
	if !s.Renewed(want.Host) {
		t.Fatal("no new certificate where there is one")
	}
	if err := s.Ensure(t.Context(), want); err != nil {
		t.Error(err)
	}
	if s.read(t, certFile) != first || s.run.take() != still+"\nsystemctl reload dovecot.service postfix.service\n/usr/sbin/postkick public qmgr I" || s.Renewed(want.Host) {
		t.Error("the edge's certificate is not in place")
	}
	second := edge("another-ca", want.Host, start.AddDate(0, 2, 0))
	s.clock = start.AddDate(0, 2, 1)
	if err := s.Ensure(t.Context(), want); err != nil || s.read(t, certFile) != second {
		t.Errorf("the newest certificate is not in place: %v", err)
	}
	// Nothing changes while the edge's files are away.
	if err := os.Rename(s.path(edgeCertificates), s.path(edgeCertificates+"-gone")); err != nil {
		t.Fatal(err)
	}
	s.clock = s.clock.Add(time.Hour)
	if err := s.Ensure(t.Context(), want); s.read(t, certFile) != second {
		t.Errorf("without the edge's files: %v", err)
	}
	// Over for good, the server makes its own again.
	s.clock = start.AddDate(3, 0, 0)
	if err := s.Ensure(t.Context(), want); !errors.As(err, new(NoCertificateError)) || !edgecert.Made([]byte(s.read(t, certFile))) {
		t.Errorf("an old certificate: %v", err)
	}
}

func TestStore(t *testing.T) {
	s := newServer(t, noble)
	want := someSettings()
	_ = s.Ensure(t.Context(), want)
	write := func(box, name string, size int) {
		t.Helper()
		if err := sysfile.Write(s.path(Folder("shop")+"/"+box+"/Maildir/"+name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if u, err := s.Count("shop", "b1"); err != nil || u != (Use{}) {
		t.Errorf("an empty mailbox: %v, %v", u, err)
	}
	write("b1", "cur/1766620800.M1P2.host1,S=5120,W=5230:2,S", 1)
	write("b1", "new/1766620801.M1P2.host1,S=100", 1)
	write("b1", ".Sent/cur/1766620802.M1P2.host1,S=7,W=9:2,S", 1)
	write("b1", ".Sent/cur/from-elsewhere", 40)
	write("b1", "tmp/1766620803.M1P2.host1,S=999", 1)
	write("b1", "dovecot.index.log", 500)
	write("b2", "cur/x,S=1:2,", 1)
	if u, err := s.Count("shop", "b1"); err != nil || u != (Use{Bytes: 5267, Messages: 4}) {
		t.Errorf("counted %v, %v", u, err)
	}
	if n, err := s.CountSince("shop", "b1", time.Unix(1766620800, 0)); err != nil || n != 2 {
		t.Errorf("%d since then, %v", n, err)
	}

	// A mailbox that is gone is put away, and deleted a week later.
	want.Domains[0].Boxes = want.Domains[0].Boxes[1:]
	_ = s.Ensure(t.Context(), want)
	folders := func() string {
		var out []string
		list, _ := os.ReadDir(s.path(Folder("shop")))
		for _, e := range list {
			out = append(out, e.Name())
		}
		return strings.Join(out, " ")
	}
	if got := folders(); got != ".gone-1798200000-b1 b2" {
		t.Errorf("the project's folder has %s", got)
	}
	if err := s.Empty("shop"); err != nil {
		t.Error(err)
	}
	if err := s.Empty("nobody"); err != nil {
		t.Error(err)
	}
	s.clock = s.clock.Add(6 * 24 * time.Hour)
	if err := s.Purge(); err != nil || folders() != ".gone-1798200000-b1 .gone-1798200000-b2" {
		t.Errorf("after six days: %v, %s", err, folders())
	}
	s.clock = s.clock.Add(25 * time.Hour)
	if err := s.Purge(); err != nil || folders() != "" {
		t.Errorf("after a week: %v, %s", err, folders())
	}
	for _, bad := range []string{"", ".", "..", "../containers", ".x"} {
		if s.Forget(bad) == nil {
			t.Errorf("deleted %q", bad)
		}
	}
	if err := s.Forget("shop"); err != nil || s.exists(Folder("shop")) || !s.exists(StoreDir) {
		t.Errorf("a removed project's mail: %v", err)
	}
}

// These lines keep others out. The threat note for mail names them.
func TestWhatPostfixRefuses(t *testing.T) {
	lay, err := layoutOf(OS{ID: "ubuntu"})
	if err != nil {
		t.Fatal(err)
	}
	conf := mainConf(lay, someSettings(), true)
	for _, want := range []string{
		"milter_default_action = tempfail", "smtpd_forbid_bare_newline = yes", "disable_vrfy_command = yes", "authorized_submit_users = root",
		"authorized_mailq_users = root", "smtpd_tls_auth_only = yes", "smtpd_reject_unlisted_recipient = yes", "smtpd_sasl_auth_enable = no", "mydestination =",
	} {
		if !strings.Contains(conf, "\n"+want+"\n") {
			t.Errorf("without %q", want)
		}
	}
	if !strings.Contains(conf, "reject_unauth_destination\n") {
		t.Error("strangers can send through here")
	}
	for _, open := range []string{"lmtp {\n    mode = 0\n", "indexer {\n    mode = 0600\n", "imap-urlauth {\n    mode = 0\n", "auth-userdb {\n    mode = 0600\n"} {
		if !strings.Contains(dovecotConf(someSettings(), true), "  unix_listener "+open) {
			t.Errorf("Dovecot's socket is open: %q", open)
		}
	}
}

func TestSELinux(t *testing.T) {
	s := newServer(t, alma)
	if err := sysfile.Write(s.path("/sys/fs/selinux/enforce"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = s.Ensure(t.Context(), someSettings())
	if got := s.run.take(); !strings.Contains(got, `semanage fcontext -a -t dovecot_spool_t /home/\.innkeeper/mail(/.*)?
restorecon -R /home/.innkeeper/mail
`) {
		t.Errorf("ran\n%s", got)
	}
	s.clock = s.clock.Add(time.Hour)
	_ = s.Ensure(t.Context(), someSettings())
	if got := s.run.take(); got != still {
		t.Errorf("again\n%s", got)
	}
}
