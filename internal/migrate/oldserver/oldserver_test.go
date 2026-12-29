// SPDX-License-Identifier: AGPL-3.0-only

package oldserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

func world(t *testing.T) *oldservertest.World {
	t.Helper()
	anna := cpmovetest.Account{
		User: "anna", Domain: "anna.example", Plan: "small", Owner: "root", PHP: "ea-php82", Contact: "anna@else.example", Home: "/home2/anna", Limit: 5 << 30,
		Addons: []string{"second.example"}, Parked: []string{"anna.test"}, Subs: []string{"blog"}, Since: time.Unix(1_600_000_000, 0),
		Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2}},
	}
	bert := cpmovetest.Account{User: "bert", Domain: "bert.example", Plan: "large", Owner: "anna", PHP: "ea-php74", Suspended: true, Since: time.Unix(1_500_000_000, 0)}
	w := &oldservertest.World{
		Dir: t.TempDir(), Accounts: []cpmovetest.Account{bert, anna},
		Packages: map[string]map[string]any{"small": {"QUOTA": "5120", "MAXPOP": 10, "MAXSQL": "3", "HASSHELL": "y"}, "unused": {}},
		Fields:   map[string]map[string]any{"bert": {"mailbox_format": "mdbox", "child_nodes": []any{map[string]any{"workload": "Mail", "alias": "mail-7"}}}},
	}
	if err := w.Plant(); err != nil {
		t.Fatal(err)
	}
	return w
}

// meet meets a server, and gets let in.
func meet(t *testing.T, s *oldservertest.Server) (oldserver.Server, []byte) {
	t.Helper()
	at := oldserver.Server{Host: "old.example", Port: 22}
	met, err := s.Reacher().Meet(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if met.Software != "OpenSSH_8.0" || met.From != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("met %+v", met)
	}
	at.Key = met.Key
	private, public, err := oldserver.NewKey("innkeeper")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(public, "ssh-ed25519 ") || strings.Count(public, " ") != 1 || strings.Contains(string(private), public) {
		t.Errorf("the key is %q", public)
	}
	s.Let(t, `restrict,from="192.0.2.1" `+public+" innkeeper")
	return at, private
}

func TestList(t *testing.T) {
	s := oldservertest.Serve(t, world(t))
	s.Noise("Welcome!\nLast backup: never\n")
	at, private := meet(t, s)
	var said strings.Builder
	r := s.Reacher()
	r.Log = slog.New(slog.NewTextHandler(&said, nil))
	c, err := r.Connect(t.Context(), at, private)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	l, err := oldserver.CPanel{}.List(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Notes) > 0 || l.Version != "11.130.0.12" || l.System != "AlmaLinux 8.10 (Cerulean Leopard)" {
		t.Errorf("listed %+v", l)
	}
	if len(l.Accounts) != 2 {
		t.Fatalf("accounts: %+v", l.Accounts)
	}
	anna, bert := l.Accounts[0], l.Accounts[1]
	if anna.Bytes == 0 || anna.Files < 10 {
		t.Errorf("anna's size: %d bytes, %d files", anna.Bytes, anna.Files)
	}
	anna.Bytes, anna.Files, bert.Bytes, bert.Files = 0, 0, 0, 0
	for _, c := range []struct{ got, want oldserver.Account }{
		{anna, oldserver.Account{
			User: "anna", Domain: "anna.example", Domains: []string{"anna.test", "blog.anna.example", "second.example"}, Package: "small", Owner: "root", Contact: "anna@else.example",
			Limit: 5 << 30, Partition: "/home2", Since: 1_600_000_000, PHP: []string{"8.2"}, Mail: "maildir",
		}},
		{bert, oldserver.Account{
			User: "bert", Domain: "bert.example", Package: "large", Owner: "anna", Contact: "*unknown*", Partition: "/home", Suspended: true, Reason: "Unknown", Since: 1_500_000_000,
			PHP: []string{"7.4"}, Mail: "mdbox", Elsewhere: []string{"mail-7"},
		}},
	} {
		if g, w := asJSON(t, c.got), asJSON(t, c.want); g != w {
			t.Errorf("got  %s\nwant %s", g, w)
		}
	}
	const no = oldserver.Unlimited
	want := []oldserver.Package{
		{Name: "large", DiskMB: no, TrafficMB: no, Addons: no, Aliases: no, Subdomains: no, Mailboxes: no, MailboxMB: no, Databases: no, FTP: no, MailHour: no},
		{Name: "small", DiskMB: 5120, TrafficMB: no, Addons: no, Aliases: no, Subdomains: no, Mailboxes: 10, MailboxMB: no, Databases: 3, FTP: no, MailHour: no, Shell: true},
		{Name: "unused", DiskMB: no, TrafficMB: no, Addons: no, Aliases: no, Subdomains: no, Mailboxes: no, MailboxMB: no, Databases: no, FTP: no, MailHour: no},
	}
	if !slices.Equal(l.Packages, want) {
		t.Errorf("packages: %+v", l.Packages)
	}
	if len(l.Homes) != 2 || l.Homes[0].Folder != "/home" || l.Homes[1].Folder != "/home2" || l.Homes[0].Free == 0 || l.Homes[0].Bytes < l.Homes[0].Free {
		t.Errorf("homes: %+v", l.Homes)
	}

	// What ran there is the short list, and the log has all of it.
	allowed := regexp.MustCompile(`^exec /bin/sh -c 'printf '\\''%s\\n'\\'' innkeeper-[0-9a-f]{24}; exec nice -n 19 ionice -c 3 '\\''(cat|df|/usr/local/cpanel/bin/whmapi1)'\\'' [-a-zP0-9_=/' \\]+'$`)
	for _, line := range s.Commands() {
		if !allowed.MatchString(line) {
			t.Errorf("ran %s", line)
		}
	}
	if n := strings.Count(said.String(), "ran a command on an old server"); n != len(s.Commands()) || n != 7 {
		t.Errorf("%d commands, and the log has %d", len(s.Commands()), n)
	}
	if got := strings.Join(s.Asked(t), "\n"); got != "whmapi1 --output=json listaccts\nwhmapi1 --output=json listpkgs\nwhmapi1 --output=json php_get_vhost_versions\nwhmapi1 --output=json get_domain_info" {
		t.Errorf("asked:\n%s", got)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestConnect(t *testing.T) {
	w := world(t)
	s := oldservertest.Serve(t, w)
	at, private := meet(t, s)
	fails := func(what string, r oldserver.Reacher, at oldserver.Server, private []byte, want error, trouble oldserver.Trouble) {
		t.Helper()
		c, err := r.Connect(t.Context(), at, private)
		if c != nil {
			_ = c.Close()
		}
		if !errors.Is(err, want) || oldserver.TroubleOf(err) != trouble {
			t.Errorf("%s: %v", what, err)
		}
	}
	other, _, err := oldserver.NewKey("x")
	if err != nil {
		t.Fatal(err)
	}
	fails("with a key that is not in its place", s.Reacher(), at, other, oldserver.ErrNotLetIn, oldserver.TroubleNotLetIn)
	gone := s.Reacher()
	gone.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:1")
	}
	fails("with nobody there", gone, at, private, oldserver.ErrAway, oldserver.TroubleAway)
	nameless := s.Reacher()
	nameless.Resolve = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	fails("without a name", nameless, at, private, oldserver.ErrAway, oldserver.TroubleAway)

	// Another key of the same kind, and one of another kind.
	s.NewHostKey(t, ssh.KeyAlgoED25519)
	fails("with another host key", s.Reacher(), at, private, oldserver.ErrOther, oldserver.TroubleOther)
	s.NewHostKey(t, ssh.KeyAlgoECDSA256)
	fails("with a host key of another kind", s.Reacher(), at, private, oldserver.ErrOther, oldserver.TroubleOther)

	// Older servers have others. The best one is asked for, and that one stays.
	for _, kinds := range [][]string{{ssh.KeyAlgoRSA}, {ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256}} {
		s.NewHostKey(t, kinds...)
		at, private := meet(t, s)
		if want := map[int]string{1: "ssh-rsa ", 2: "ecdsa-sha2-nistp256 "}[len(kinds)]; !strings.HasPrefix(at.Key, want) {
			t.Errorf("the host key is %s", at.Key)
		}
		c, err := s.Reacher().Connect(t.Context(), at, private)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
	}

	// Without cPanel.
	at, private = meet(t, s)
	if err := os.Remove(filepath.Join(w.Dir, "usr/local/cpanel/version")); err != nil {
		t.Fatal(err)
	}
	c, err := s.Reacher().Connect(t.Context(), at, private)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := (oldserver.CPanel{}).List(t.Context(), c); oldserver.TroubleOf(err) != oldserver.TroubleNoPanel {
		t.Errorf("without cPanel: %v", err)
	}
}

func TestMeetNobody(t *testing.T) {
	// Something answers there that does not speak SSH, and something that says nothing.
	for _, says := range []string{"HTTP/1.1 400 Bad Request\r\n\r\n", ""} {
		r := oldserver.Reacher{
			Resolve: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("192.0.2.7")}, nil
			},
			Dial: func(context.Context, string, string) (net.Conn, error) {
				here, there := net.Pipe()
				go func() {
					go func() { _, _ = io.Copy(io.Discard, there) }()
					_, _ = io.WriteString(there, says)
					_ = there.Close()
				}()
				return here, nil
			},
		}
		if _, err := r.Meet(t.Context(), oldserver.Server{Host: "old.example", Port: 22}); !errors.Is(err, oldserver.ErrAway) {
			t.Errorf("with %q: %v", says, err)
		}
	}
}

func TestCheck(t *testing.T) {
	for host, ok := range map[string]bool{
		"old.example.com": true, "old": true, "192.0.2.7": true, "10.0.0.7": true, "2001:db8::7": true, "OLD-1.example": true, "a_b.example": true,
		"": false, "127.0.0.1": false, "::1": false, "0.0.0.0": false, "::ffff:127.0.0.1": false, "169.254.169.254": false, "fe80::1%eth0": false, "224.0.0.1": false,
		"-oProxyCommand=x": false, "old..example": false, "old example": false, "root@old.example": false, "old.example:22": false, "old.example/x": false, strings.Repeat("a.", 126) + "a": true, strings.Repeat("a", 64): false,
	} {
		if err := (oldserver.Server{Host: host, Port: 22}).Check(); (err == nil) != ok {
			t.Errorf("%q: %v", host, err)
		}
	}
	if (oldserver.Server{Host: "old.example"}).Check() == nil {
		t.Error("port 0 is accepted")
	}
	// A name that leads back here is as bad as the address.
	r := oldserver.Reacher{
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("::1"), netip.MustParseAddr("::ffff:127.0.0.1")}, nil
		},
		Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("connected")
			return nil, errors.New("no")
		},
	}
	if _, err := r.Meet(t.Context(), oldserver.Server{Host: "old.example", Port: 22}); err == nil {
		t.Error("a name that leads here is accepted")
	}
}

// answers stands for an old server whose commands answer with these texts.
type answers map[string]string

func (a answers) Run(_ context.Context, c oldserver.Command, _ io.Reader, out io.Writer) error {
	name := c.Argv[len(c.Argv)-1]
	if c.Argv[0] == "df" {
		name = "df"
	}
	text, ok := a[name]
	if !ok {
		return &oldserver.FailedError{Program: c.Argv[0], Status: 1, Said: "no such file"}
	}
	_, err := io.WriteString(out, text)
	return err
}

func TestAnswers(t *testing.T) {
	const version = "/usr/local/cpanel/version"
	list := func(function string, data string) string {
		return `{"metadata":{"command":"` + function + `","reason":"OK","result":1,"version":1},"data":` + data + `}`
	}
	t.Run("hostile", func(t *testing.T) {
		l, err := oldserver.CPanel{}.List(t.Context(), answers{
			version: "11.99\x1b[31m\n",
			"listaccts": list("listaccts", `{"acct":[
				{"user":"anna","domain":"Anna.Example","plan":"undefined","diskused":"1.5G","disklimit":"none","partition":"../../etc","suspended":"0","suspendreason":"x","owner":null,"email":["x"],"unix_startdate":-5},
				{"user":"anna","domain":"again.example"},{"user":"../bert","domain":"b.example"},{"user":"-rf","domain":"b.example"},{"user":"$(id)","domain":"b.example"},{"user":"root;","domain":"b.example"},
				{"user":"carla","domain":"c.example/../x"},{"user":"dora","domain":"d.example","partition":"home3","diskused":"999999999999999T","plan":"a \u202eb\u0007 c"}]}`),
			"listpkgs":               list("listpkgs", `{"pkg":[{"name":"p","QUOTA":"unlimited","MAXPOP":"0","MAXSQL":-3,"HASSHELL":0},{"QUOTA":1}]}`),
			"php_get_vhost_versions": list("x", `{"versions":[{"account":"anna","version":"ea-php83"},{"account":"anna","version":"ea-php83"},{"account":"anna","version":"alt-php56"},{"account":"anna","version":"inherit"},{"account":"nobody","version":"ea-php83"}]}`),
			"get_domain_info":        list("x", `{"domains":[{"user":"anna","domain":"anna.example"},{"user":"anna","domain":"x.example"},{"user":"anna","domain":"x.example"},{"user":"anna","domain":"<script>"}]}`),
			"df":                     "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 100 40 60 40% /home\n/dev/disk by name 1000 0 -5 101% /home3\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		want := `{"Panel":"cPanel","Version":"11.99[31m","System":"","Accounts":[` +
			`{"User":"anna","Domain":"anna.example","Domains":["x.example"],"Package":"","Owner":"","Contact":"","Bytes":1610612736,"Files":0,"Limit":0,"Partition":"/home","Since":0,"PHP":["5.6","8.3"],"Mail":""},` +
			`{"User":"dora","Domain":"d.example","Package":"a b c","Owner":"","Contact":"","Bytes":0,"Files":0,"Limit":0,"Partition":"/home3","Since":0,"Mail":""}],` +
			`"Packages":[{"Name":"p","DiskMB":-1,"TrafficMB":-1,"Addons":-1,"Aliases":-1,"Subdomains":-1,"Mailboxes":0,"MailboxMB":-1,"Databases":-1,"FTP":-1,"MailHour":-1,"Shell":false}],` +
			`"Homes":[{"Folder":"/home","Bytes":102400,"Free":61440},{"Folder":"/home3","Bytes":1024000,"Free":0}],` +
			`"Notes":["6 accounts have a name or a domain that is not valid. They are left out."]}`
		if got := asJSON(t, l); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
	t.Run("parts missing", func(t *testing.T) {
		l, err := oldserver.CPanel{}.List(t.Context(), answers{
			version: "11.99", "listaccts": list("listaccts", `{"acct":[{"user":"anna","domain":"anna.example"}]}`), "listpkgs": "sorry", "df": "?",
			"get_domain_info": `{"metadata":{"command":"get_domain_info","reason":"Unknown app requested.","result":0,"version":1}}`,
		})
		if err != nil || len(l.Accounts) != 1 {
			t.Fatalf("%+v, %v", l, err)
		}
		if want := []string{
			"The packages could not be read: cPanel's answer cannot be read.",
			"The versions of PHP could not be read: /usr/local/cpanel/bin/whmapi1 failed on the old server (1): no such file.",
			"The domains could not be read: cPanel says: Unknown app requested.",
			"The free space could not be read: unexpected EOF.",
		}; !slices.Equal(l.Notes, want) {
			t.Errorf("notes: %q", l.Notes)
		}
	})
	t.Run("no accounts", func(t *testing.T) {
		if l, err := (oldserver.CPanel{}).List(t.Context(), answers{version: "11", "listaccts": list("listaccts", `{}`)}); err != nil || len(l.Accounts) != 0 {
			t.Errorf("%+v, %v", l, err)
		}
	})
	t.Run("refused", func(t *testing.T) {
		if _, err := (oldserver.CPanel{}).List(t.Context(), answers{version: "11", "listaccts": `{"error":"The license is not valid","data":{}}`}); err == nil || err.Error() != "cPanel says: The license is not valid" {
			t.Errorf("%v", err)
		}
	})
}

// Commands on a real connection: what they get, what they say when they fail, and that
// they end.
func TestRun(t *testing.T) {
	s := oldservertest.Serve(t, world(t))
	at, private := meet(t, s)
	c, err := s.Reacher().Connect(t.Context(), at, private)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	run := func(ctx context.Context, in string, argv ...string) (string, error) {
		var out strings.Builder
		var from io.Reader
		if in != "" {
			from = strings.NewReader(in)
		}
		err := c.Run(ctx, oldserver.Command{Argv: argv}, from, &out)
		return out.String(), err
	}
	odd := `it's "$(id)" ` + "`id`" + ` \ * ; é` + "\n!"
	if got, err := run(t.Context(), "", "printf", "%s|", odd, "-n", ""); err != nil || got != odd+"|-n||" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := run(t.Context(), "what goes in", "cat"); err != nil || got != "what goes in" {
		t.Errorf("got %q, %v", got, err)
	}
	var failed *oldserver.FailedError
	if _, err := run(t.Context(), "", "sh", "-c", "echo one >&2; echo 'two \x1b[1m' >&2; exit 7"); !errors.As(err, &failed) || failed.Status != 7 || failed.Said != "two [1m" {
		t.Errorf("got %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := run(ctx, "", "sleep", "30"); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 5*time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
	// One that says more than there is room for is ended.
	if err := c.Run(t.Context(), oldserver.Command{Argv: []string{"cat", "/dev/zero"}}, nil, full{}); err == nil {
		t.Error("nothing ended it")
	}
	if got, err := run(t.Context(), "", "echo", "goes on"); err != nil || got != "goes on\n" {
		t.Errorf("got %q, %v", got, err)
	}
	// Settings of root's that never end their own talk.
	s.Noise(strings.Repeat("blah\n", 1<<15))
	if _, err := run(t.Context(), "", "echo", "x"); err == nil {
		t.Error("noise without an end is accepted")
	}
	s.Noise("")
	s.Cut()
	if _, err := run(t.Context(), "", "echo", "x"); err == nil {
		t.Error("it runs over a connection that is gone")
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("full") }
