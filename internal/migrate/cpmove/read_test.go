// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func TestReadSample(t *testing.T) {
	for _, gz := range []bool{true, false} {
		m, err := Read(bytes.NewReader(archive(t, gz, sample(t)...)), Limits{})
		if err != nil {
			t.Fatalf("gzip %v: %v", gz, err)
		}
		if m.Compressed != gz {
			t.Errorf("Compressed = %v, want %v", m.Compressed, gz)
		}
		m.Compressed = true // the golden file is for the gzipped archive
		got, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		golden := filepath.Join("testdata", "sample.json")
		if *update && gz {
			if err := os.WriteFile(golden, got, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("gzip %v: the manifest differs from %s (run go test -update to rewrite it):\n%s", gz, golden, got)
		}
		for _, s := range secrets {
			if bytes.Contains(got, []byte(s)) {
				t.Errorf("the manifest holds the secret %q", s)
			}
		}
	}
}

// TestReadSampleFields checks the parts of the sample's manifest that matter
// most, so that a wrong golden file cannot hide them.
func TestReadSampleFields(t *testing.T) {
	m, err := Read(bytes.NewReader(archive(t, true, sample(t)...)), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	a := m.Account
	if a.User != "jdoe" || a.HomePath != "/home/jdoe" || a.ContactEmail != "owner@example.net" ||
		a.IP != "192.0.2.10" || a.QuotaBytes != 1<<30 || a.PasswordScheme != "sha512-crypt" || a.Created.Year() != 2020 {
		t.Errorf("account = %+v", a)
	}
	if m.TopDir != "cpmove-jdoe" {
		t.Errorf("TopDir = %q", m.TopDir)
	}

	domains := map[string]Domain{}
	for _, d := range m.Domains {
		domains[d.Name] = d
	}
	for _, want := range []Domain{
		{Name: "example.com", Kind: DomainMain, DocumentRoot: "public_html", PHPVersion: "ea-php82", Aliases: []string{"mail.example.com", "www.example.com"}, TLS: true},
		{Name: "example.net", Kind: DomainAddon, DocumentRoot: "example.net", PHPVersion: "ea-php81", Aliases: []string{"www.example.net"}, Via: "net.example.com"},
		{Name: "example.org", Kind: DomainParked},
		{Name: "blog.example.com", Kind: DomainSub, DocumentRoot: "public_html/blog", Aliases: []string{"www.blog.example.com"}},
	} {
		got := domains[want.Name]
		if got.Kind != want.Kind || got.DocumentRoot != want.DocumentRoot || got.PHPVersion != want.PHPVersion ||
			got.Via != want.Via || got.TLS != want.TLS || !slices.Equal(got.Aliases, want.Aliases) {
			t.Errorf("domain %s = %+v, want %+v", want.Name, got, want)
		}
	}
	if len(m.Domains) != 4 {
		t.Errorf("%d domains, want 4 (the addon's subdomain is not listed): %+v", len(m.Domains), m.Domains)
	}

	h := m.Home
	if h.Symlinks != 3 || h.AbsoluteLinks != 1 || h.EscapingLinks != 1 || h.HardLinks != 1 || h.SetIDBits != 1 {
		t.Errorf("home = %+v", h)
	}
	if m.CronJobs != 2 || m.SSHKeys != 2 || !slices.Equal(m.DKIM, []string{"example.com"}) {
		t.Errorf("cron %d, ssh %d, dkim %v", m.CronJobs, m.SSHKeys, m.DKIM)
	}
	if m.Mail.Autoresponders != 1 || !slices.Equal(m.Mail.FilterDomains, []string{"example.com"}) {
		t.Errorf("autoresponders %d, filters %v", m.Mail.Autoresponders, m.Mail.FilterDomains)
	}
	if len(m.Mail.Accounts) != 2 || m.Mail.Accounts[0].Address != "info@example.com" ||
		m.Mail.Accounts[0].MailboxFiles != 2 || m.Mail.Accounts[1].PasswordScheme != "locked" {
		t.Errorf("mail accounts = %+v", m.Mail.Accounts)
	}
	kinds := map[string][]DestinationKind{}
	for _, f := range m.Mail.Forwarders {
		for _, d := range f.To {
			kinds[f.From] = append(kinds[f.From], d.Kind)
		}
	}
	for from, want := range map[string][]DestinationKind{
		"info@example.com":    {DestAddress, DestLocal},
		"sales@example.com":   {DestAutorespond},
		"hook@example.com":    {DestPipe},
		"archive@example.com": {DestFile},
		"spam@example.com":    {DestBlackhole},
		"*@example.com":       {DestFail},
		"*@example.net":       {DestLocal},
	} {
		if !slices.Equal(kinds[from], want) {
			t.Errorf("forwarder %s = %v, want %v", from, kinds[from], want)
		}
	}

	users := map[string]DatabaseUser{}
	for _, u := range m.Databases.Users {
		users[u.Name+"@"+u.Host] = u
	}
	wp := users["jdoe_wp@localhost"]
	if wp.PasswordScheme != "caching-sha2" || len(wp.Grants) != 1 ||
		!slices.Equal(wp.Grants[0].Privileges, []string{"DELETE", "INSERT", "LOCK TABLES", "SELECT", "UPDATE"}) {
		t.Errorf("jdoe_wp@localhost = %+v", wp)
	}
	if u := users["jdoe@localhost"]; u.PasswordScheme != "mysql-native" || len(u.Grants) != 2 {
		t.Errorf("jdoe@localhost = %+v", u)
	}
	if u := users["jdoe_wp@192.0.2.20"]; len(u.Grants) != 1 {
		t.Errorf("jdoe_wp@192.0.2.20 = %+v", u)
	}
	if len(m.Databases.MySQL) != 2 || len(m.Databases.PostgreSQL) != 1 {
		t.Errorf("databases = %+v", m.Databases)
	}

	if len(m.TLS) != 1 || !m.TLS[0].SelfSigned || !m.TLS[0].Key || m.TLS[0].Certificates != 1 ||
		!slices.Equal(m.TLS[0].Names, []string{"example.com", "www.example.com"}) {
		t.Errorf("tls = %+v", m.TLS)
	}
	if len(m.FTP) != 2 || !m.FTP[1].Main || m.FTP[0].Home != "public_html" || m.FTP[1].Home != "." {
		t.Errorf("ftp = %+v", m.FTP)
	}

	uses := map[string]Use{}
	for _, it := range m.Items {
		uses[it.Name] = it.Use
	}
	for name, want := range map[string]Use{"homedir": UseImport, "httpfiles": UseReview, "logs": UseIgnore, "newthing": UseUnknown, "mysql.sql": UseImport} {
		if uses[name] != want {
			t.Errorf("item %s use = %q, want %q", name, uses[name], want)
		}
	}
	for _, w := range []string{
		"dnszones/example.org.db has no SOA record",
		"1 mailboxes in homedir/mail have no mail account",
		"the archive has items that Innkeeper does not know: newthing",
	} {
		if !hasWarning(m, w) {
			t.Errorf("no warning %q in %q", w, m.Warnings)
		}
	}
}

func hasWarning(m *Manifest, prefix string) bool {
	return slices.ContainsFunc(m.Warnings, func(w string) bool { return strings.HasPrefix(w, prefix) })
}

// account returns the entries of the smallest valid archive.
func account(top string) []entry {
	return []entry{dir(top), file(top+"cp/jdoe", "USER=jdoe\nDNS=example.com\n")}
}

func TestReadRefuses(t *testing.T) {
	const top = "cpmove-jdoe/"
	big := strings.Repeat("x", 100)
	cases := []struct {
		name    string
		entries []entry
		lim     Limits
		want    error
	}{
		{"absolute path", append(account(top), file("/etc/cron.d/evil", "x")), Limits{}, ErrUnsafe},
		{"dot-dot", append(account(top), file(top+"../evil", "x")), Limits{}, ErrUnsafe},
		{"dot-dot inside", append(account(top), file(top+"homedir/a/../../../evil", "x")), Limits{}, ErrUnsafe},
		{"second top dir", append(account(top), file("other/cp/jdoe", "x")), Limits{}, ErrUnsafe},
		{"beneath a symlink", append(account(top),
			symlink(top+"homedir/etc", "/etc"),
			file(top+"homedir/etc/cron.d/evil", "x")), Limits{}, ErrUnsafe},
		{"beneath a relative symlink", append(account(top),
			symlink(top+"homedir/up", "../.."),
			file(top+"homedir/up/evil", "x")), Limits{}, ErrUnsafe},
		{"beneath a metadata symlink", append(account(top),
			symlink(top+"va", "/etc/valiases"),
			file(top+"va/example.com", "x")), Limits{}, ErrUnsafe},
		{"hard link to an absolute path", append(account(top), hardlink(top+"homedir/x", "/etc/shadow")), Limits{}, ErrUnsafe},
		{"hard link outside the top dir", append(account(top), hardlink(top+"homedir/x", "other/x")), Limits{}, ErrUnsafe},
		{"hard link with dot-dot", append(account(top), hardlink(top+"homedir/x", top+"../x")), Limits{}, ErrUnsafe},
		{"hard link beneath a symlink", append(account(top),
			symlink(top+"homedir/l", "/etc"),
			hardlink(top+"homedir/x", top+"homedir/l/shadow")), Limits{}, ErrUnsafe},
		{"long name", append(account(top), file(top+"homedir/"+strings.Repeat("a/", 50)+"x", "x")), Limits{MaxPath: 64}, ErrUnsafe},
		{"long component", append(account(top), file(top+"homedir/"+strings.Repeat("a", 256), "x")), Limits{}, ErrUnsafe},
		{"top-level file", []entry{file("README", "x")}, Limits{}, ErrFormat},
		{"no account file", []entry{dir(top), file(top+"version", "1")}, Limits{}, ErrFormat},
		{"bad account name", []entry{dir(top), file(top+"cp/jdoe", "USER=../root\n")}, Limits{}, ErrFormat},
		{"account file too large", []entry{dir(top), file(top+"cp/jdoe", "USER=jdoe\n"+big)}, Limits{MaxMetaFile: 50}, ErrFormat},
		{"too many entries", append(account(top), file(top+"homedir/a", ""), file(top+"homedir/b", "")), Limits{MaxEntries: 3}, ErrLimit},
		{"too many bytes", append(account(top), file(top+"homedir/a", big)), Limits{MaxBytes: 64}, ErrLimit},
		{"too much metadata", append(account(top), file(top+"va/a.com", big), file(top+"va/b.com", big)), Limits{MaxMetaTotal: 150}, ErrLimit},
		{"empty", nil, Limits{}, ErrFormat},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := Read(bytes.NewReader(archive(t, true, c.entries...)), c.lim)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v (manifest %+v)", err, c.want, m)
			}
			// Whoever walks through it is not led out of it either.
			err = opened(t, archive(t, true, c.entries...)).Walk(c.lim, func(string, *tar.Header, io.Reader) error { return nil })
			if errors.Is(c.want, ErrUnsafe) && !errors.Is(err, ErrUnsafe) {
				t.Errorf("Walk: %v", err)
			}
		})
	}
}

func TestReadFormats(t *testing.T) {
	gz := archive(t, true, sample(t)...)
	cases := []struct {
		name string
		data []byte
	}{
		{"zstd", []byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0, 0, 0}},
		{"xz", []byte{0xfd, '7', 'z', 'X', 'Z', 0, 0, 0}},
		{"bzip2", []byte("BZh91AY&SY")},
		{"garbage gzip", []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 3, 'x', 'y', 'z'}},
		{"truncated gzip", gz[:len(gz)/2]},
		{"text", []byte("this is not an archive\n")},
		{"nothing", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Read(bytes.NewReader(c.data), Limits{}); !errors.Is(err, ErrFormat) {
				t.Fatalf("err = %v, want ErrFormat", err)
			}
		})
	}
}

func TestReadTolerates(t *testing.T) {
	const top = "cpmove-jdoe/"
	bomb := "a: &a [x,x,x,x,x,x,x,x,x]\n"
	for i := 'b'; i <= 'j'; i++ {
		p := string(i - 1)
		bomb += string(i) + ": &" + string(i) + " [*" + p + ",*" + p + ",*" + p + ",*" + p + ",*" + p + ",*" + p + ",*" + p + ",*" + p + ",*" + p + "]\n"
	}
	bomb += "main_domain: *j\n"

	cases := []struct {
		name    string
		entries []entry
		lim     Limits
		warning string
		check   func(*testing.T, *Manifest)
	}{
		{
			name:    "metadata symlink",
			entries: append(account(top), symlink(top+"mysql.sql", "/root/.my.cnf")),
			warning: "mysql.sql is a symbolic link; it is ignored",
		},
		{
			name:    "metadata hard link",
			entries: append(account(top), file(top+"homedir/a", "x"), hardlink(top+"proftpdpasswd", top+"homedir/a")),
			warning: "proftpdpasswd is a hard link to homedir/a; it is ignored",
		},
		{
			name: "device and fifo",
			entries: append(account(top),
				entry{name: top + "homedir/dev", typ: tar.TypeChar},
				entry{name: top + "homedir/fifo", typ: tar.TypeFifo}),
			warning: "homedir/dev is a device file or a named pipe; it is skipped",
			check: func(t *testing.T, m *Manifest) {
				if m.Home.Special != 2 {
					t.Errorf("Special = %d, want 2", m.Home.Special)
				}
			},
		},
		{
			name:    "large metadata file",
			entries: append(account(top), file(top+"mysql.sql", strings.Repeat("-- x\n", 40))),
			lim:     Limits{MaxMetaFile: 100},
			warning: "mysql.sql is 200 bytes, more than the 100 that are read; it is skipped",
		},
		{
			name:    "YAML alias bomb",
			entries: append(account(top), file(top+"userdata/main", bomb)),
			warning: "userdata/main",
			check: func(t *testing.T, m *Manifest) {
				if len(m.Domains) != 1 || m.Domains[0].Name != "example.com" {
					t.Errorf("domains = %+v, want example.com from the account file", m.Domains)
				}
			},
		},
		{
			name:    "broken YAML",
			entries: append(account(top), file(top+"userdata/main", "main_domain: [\n")),
			warning: "userdata/main is missing or unreadable",
		},
		{
			name: "document root outside home",
			entries: append(account(top),
				file(top+"userdata/main", "main_domain: example.com\n"),
				file(top+"userdata/example.com", "documentroot: /var/www/html\n")),
			warning: "the document root of example.com is outside the home directory",
		},
		{
			name: "document root with dot-dot",
			entries: append(account(top),
				file(top+"userdata/main", "main_domain: example.com\n"),
				file(top+"userdata/example.com", "documentroot: /home/jdoe/../root\n")),
			warning: "the document root of example.com is outside the home directory",
		},
		{
			name:    "FTP outside home",
			entries: append(account(top), file(top+"proftpdpasswd", "x@example.com:*:1:1::/etc:/bin/ftpsh\n")),
			warning: "the FTP login x@example.com has a directory outside the home directory",
			check: func(t *testing.T, m *Manifest) {
				if len(m.FTP) != 0 {
					t.Errorf("FTP = %+v, want none", m.FTP)
				}
			},
		},
		{
			name:    "duplicate metadata",
			entries: append(account(top), file(top+"cp/jdoe", "USER=jdoe\nDNS=example.net\n")),
			warning: "cp/jdoe appears more than once; the last copy is used",
		},
		{
			name:    "unclosed SQL string",
			entries: append(account(top), file(top+"mysql.sql", "GRANT ALL ON `a`.* TO 'jdoe'@'localhost' IDENTIFIED BY PASSWORD '*AB")),
			warning: "mysql.sql cannot be read",
		},
		{
			name: "terminal escapes in names",
			entries: append(account(top),
				symlink(top+"va/\x1b]0;owned\x07.com", "/x"),
				file(top+"\u202enew\x1b[2J", "x"),
				file(top+"homedir/big\x1b[31m", strings.Repeat("x", 10))),
			check: func(t *testing.T, m *Manifest) {
				all := strings.Join(m.Warnings, "\n") + m.Home.Largest
				for _, it := range m.Items {
					all += it.Name
				}
				if strings.ContainsAny(all, "\x1b\x07\u202e") {
					t.Errorf("a name keeps an invisible character: %q", all)
				}
				if !hasWarning(m, "va/?]0;owned?.com is a symbolic link") {
					t.Errorf("warnings = %q", m.Warnings)
				}
			},
		},
		{
			name:    "setuid file",
			entries: append(account(top), entry{name: top + "homedir/su", body: "x", mode: 0o6755}),
			check: func(t *testing.T, m *Manifest) {
				if m.Home.SetIDBits != 1 {
					t.Errorf("SetIDBits = %d, want 1", m.Home.SetIDBits)
				}
			},
		},
		{
			name:    "items at the top",
			entries: []entry{file("cp/jdoe", "USER=jdoe\nDNS=example.com\n"), file("version", "10\n"), file("homedir/a", "x")},
			check: func(t *testing.T, m *Manifest) {
				if m.TopDir != "" || m.Home.Files != 1 || m.Version != "10" {
					t.Errorf("TopDir %q, files %d, version %q", m.TopDir, m.Home.Files, m.Version)
				}
			},
		},
		{
			name:    "dot-slash names",
			entries: []entry{dir("./"), dir("./cpmove-jdoe/"), file("./cpmove-jdoe/cp/jdoe", "USER=jdoe\n")},
			check: func(t *testing.T, m *Manifest) {
				if m.TopDir != "cpmove-jdoe" || m.Account.User != "jdoe" {
					t.Errorf("TopDir %q, user %q", m.TopDir, m.Account.User)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := Read(bytes.NewReader(archive(t, true, c.entries...)), c.lim)
			if err != nil {
				t.Fatal(err)
			}
			if c.warning != "" && !hasWarning(m, c.warning) {
				t.Errorf("no warning %q in %q", c.warning, m.Warnings)
			}
			if c.check != nil {
				c.check(t, m)
			}
		})
	}
}

func TestWarningsCapped(t *testing.T) {
	es := account("cpmove-jdoe/")
	for i := range 150 {
		es = append(es, symlink("cpmove-jdoe/va/"+strings.Repeat("a", i+1)+".com", "/x"))
	}
	m, err := Read(bytes.NewReader(archive(t, false, es...)), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Warnings) != maxWarnings+1 || !strings.HasSuffix(m.Warnings[maxWarnings], "more warnings are not shown") {
		t.Errorf("%d warnings, last %q", len(m.Warnings), m.Warnings[len(m.Warnings)-1])
	}
}

func FuzzRead(f *testing.F) {
	f.Add(archive(f, true, sample(f)...))
	f.Add(archive(f, false, sample(f)...))
	f.Add(archive(f, false, account("cpmove-jdoe/")...))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Read(bytes.NewReader(data), Limits{MaxEntries: 10000, MaxMetaTotal: 1 << 20})
		if err == nil && m.Account.User == "" {
			t.Fatal("a manifest without an account")
		}
	})
}

// TestHomeAsArchive reads an archive that has the home directory as an
// archive of its own.
func TestHomeAsArchive(t *testing.T) {
	inner := archive(t, false,
		dir("./"), file("./public_html/index.php", "<?php\n"), file("./etc/example.com/passwd", "info:x:1:1::/x:/y\n"),
		file("./etc/example.com/shadow", "info:$6$a$b:1::::::\n"), symlink("./www", "public_html"), hardlink("./copy.php", "./public_html/index.php"))
	m, err := Read(bytes.NewReader(archive(t, true,
		file("cpmove-jdoe/cp/jdoe", "USER=jdoe\nDNS=example.com\n"), file("cpmove-jdoe/homedir.tar", string(inner)))), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Home.Files != 3 || m.Home.Symlinks != 1 || m.Home.HardLinks != 1 || len(m.Mail.Accounts) != 1 {
		t.Errorf("the home is %+v, with %d mailboxes", m.Home, len(m.Mail.Accounts))
	}
	out := archive(t, false, file("../../etc/cron.d/x", "x"))
	if _, err := Read(bytes.NewReader(archive(t, true,
		file("cpmove-jdoe/cp/jdoe", "USER=jdoe\n"), file("cpmove-jdoe/homedir.tar", string(out)))), Limits{}); !errors.Is(err, ErrUnsafe) {
		t.Errorf("a name that leads out of the inner archive: %v", err)
	}
}

// TestQuotaUnits reads the quota file in both of its units.
func TestQuotaUnits(t *testing.T) {
	for in, want := range map[int64]int64{1: 1 << 20, 1024: 1 << 30, 1 << 20: 1 << 40, 1 << 30: 1 << 30, 5 << 30: 5 << 30} {
		if got := quotaBytes(in); got != want {
			t.Errorf("quotaBytes(%d) = %d, not %d", in, got, want)
		}
	}
}

// FuzzDescribe looks for archives that stop the report.
func FuzzDescribe(f *testing.F) {
	f.Add(archive(f, false, sample(f)...))
	f.Add(archive(f, false, file("cp/x", "USER=x"), file("mysql.sql", "GRANT 'a"), file("cron/x", "@"), file("vf/a.b", "\""), file("version", ":")))
	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := Stream(bytes.NewReader(b))
		if err != nil {
			return
		}
		if _, d, _ := a.Describe(Limits{MaxEntries: 10_000, MaxBytes: 1 << 24}); d == nil {
			t.Error("no data")
		}
	})
}

// TestDamaged damages archives by chance: whatever is in them, reading must
// end soon, and without a panic. INNKEEPER_DAMAGED sets how many are tried.
func TestDamaged(t *testing.T) {
	tries := 1000
	if n, err := strconv.Atoi(os.Getenv("INNKEEPER_DAMAGED")); err == nil {
		tries = n
	}
	r := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // chance, not a secret
	whole := archive(t, false, append(sample(t), file("cpmove-jdoe/homedir.tar", string(archive(t, false, file("./x/y", "z")))))...)
	for range tries {
		b := bytes.Clone(whole)
		for range 1 + r.Intn(12) {
			switch i := r.Intn(len(b)); r.Intn(3) {
			case 0:
				b[i] = byte(r.Intn(256))
			case 1: // a piece from elsewhere
				copy(b[i:min(len(b), i+1+r.Intn(600))], b[r.Intn(len(b)):])
			default:
				b = b[:max(1024, len(b)-r.Intn(1+len(b)/20))]
			}
		}
		start := time.Now()
		a, err := Stream(bytes.NewReader(b))
		if err != nil {
			continue
		}
		if _, d, _ := a.Describe(Limits{MaxEntries: 10_000, MaxBytes: 1 << 24}); d == nil {
			t.Fatal("no data")
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("a damaged archive took %v", d)
		}
	}
}
