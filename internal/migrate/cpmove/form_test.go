// SPDX-License-Identifier: AGPL-3.0-only

package cpmove_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/form"
)

// describe returns the report about the accounts.
func describe(t testing.TB, accounts []cpmovetest.Account, lists *cpmove.Lists, hide ...string) string {
	t.Helper()
	r := form.NewReport(hide...)
	for _, a := range accounts {
		var b bytes.Buffer
		if err := a.Write(&b, "cpmove-"+a.User, false); err != nil {
			t.Fatal(err)
		}
		s, err := cpmove.Stream(&b)
		if err != nil {
			t.Fatal(err)
		}
		m, d, err := s.Describe(cpmove.Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if lists != nil {
			lists.Compare(m, d)
		}
		r.Add(d)
	}
	if lists != nil {
		lists.Note(r)
	}
	var out strings.Builder
	if err := r.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

var nameParts = regexp.MustCompile(`[A-Za-z0-9]{4,}`)

// publicWords are parts of names and secrets that say nothing.
var publicWords = map[string]bool{
	"local": true, "home": true, "daily": true, "wget": true, "https": true, "null": true, "fail": true, "such": true, "user": true,
	"here": true, "blackhole": true, "info": true, "mail": true, "account": true, "sales": true, "winter": false,
}

// TestFormGivesNobodyAway makes reports about accounts whose owners put their
// names wherever they can, one person into seven accounts, and looks for every
// name and secret in the reports.
func TestFormGivesNobodyAway(t *testing.T) {
	runs := 12
	if testing.Short() {
		runs = 2
	}
	for run := range runs {
		r := rand.New(rand.NewSource(int64(run))) //nolint:gosec // made-up names
		family := cpmovetest.Word(r, 8)
		var accounts []cpmovetest.Account
		names := map[string]bool{family: true}
		for i := range 30 {
			a := cpmovetest.MakeUp(r)
			own, secret := cpmovetest.Word(r, 7), cpmovetest.Word(r, 13)
			if i < 7 {
				own = family
				a.Contact = family + "@" + cpmovetest.Word(r, 8) + ".org"
			}
			lone := cpmovetest.Word(r, 9) // stands nowhere where a name is expected
			names[own], names[secret], names[lone] = true, true, true
			up := strings.ToUpper(own)
			a.Files = map[string]string{
				lone + "/x":                         "",
				"suspended/" + lone:                 lone + "=1\n",
				own + "/" + own:                     own,
				own + ".json":                       `{"` + own + `": {"password": "` + secret + `"}}`,
				own + ".yaml":                       own + ":\n  - " + secret + "\n",
				own + ".create":                     "CREATE " + own + " " + secret + ";",
				"userdata/" + own:                   own + "setting: " + secret + "\n",
				"userdata/cache/" + own:             secret,
				"suspendinfo/" + a.User:             "by=" + own + "\nreason=" + secret + "\n",
				"userconfig/" + own + ".conf":       up + " " + secret + "\nRewriteRule " + secret + " " + own + "\n",
				"httpfiles/" + own:                  own + "\n",
				"resellerconfig/" + own:             secret,
				"cron/" + own:                       up + "=" + secret + "\n* * * * * " + own + " " + secret + "\n@" + own + " " + secret + "\n" + secret + "\n",
				"vf/" + own + ".com":                "if $header_subject: contains \"" + secret + "\" then deliver " + own + "@example.org endif\n" + own + "\n",
				"va/" + own + ".com":                own + ": " + own + "@" + secret + ".example, |/home/x/" + own + "\n" + secret + "\n",
				"psql/psql_users.sql":               "CREATE ROLE " + own + "; ALTER ROLE " + own + " WITH LOGIN PASSWORD '" + secret + "';\nCOMMENT ON " + own + " IS '" + secret + "';",
				"homedir/.htaccess":                 up + " " + secret + "\nphp_value " + own + "." + own + " " + secret + "\nAddHandler " + secret + " .php\nSetEnv " + own + " " + secret + "\n",
				"homedir/php.ini":                   own + ".key = " + secret + "\n",
				"homedir/" + own + "/x":             "",
				"homedir/." + own:                   secret,
				"homedir/etc/" + own:                secret,
				"homedir/etc/" + own + "/" + own:    own + ":" + secret + "\n",
				"homedir/etc/" + own + ".com/quota": own + ":" + secret + "\n",
				"homedir/etc/" + a.Domain + "/" + own + "/filter.yaml":                 "---\nfilter:\n  - filtername: " + own + "\n    rules:\n      - val: " + secret + "\n",
				"homedir/mail/" + a.Domain + "/box/." + own + "/cur/":                  "",
				"homedir/mail/" + own + "/" + own + "/" + own + "/":                    "",
				"homedir/.autorespond/" + own + "@" + own + "." + "example":            "From: " + own + "\nSubject: " + secret + "\n" + secret + "\n",
				"homedir/.autorespond/" + own + "." + own:                              own + "=" + secret,
				"homedir/.ssh/authorized_keys":                                         "command=\"" + secret + "\" ssh-ed25519 AAAA " + own + "\n" + secret + "\n",
				"mysql/" + a.User + "_x.sql":                                           "-- MySQL dump 10.13  Distrib 8.0.36, for " + own + "\n-- " + secret + "\nCREATE DATABASE `" + own + "`;\n) ENGINE=" + own + " COLLATE=" + own + " COMMENT='" + secret + "';\nSET @" + own + "='" + secret + "';\n/*!50003 CREATE*/ /*!50020 DEFINER=`" + own + "`@`" + own + "`*/ /*!50003 PROCEDURE `" + own + "`() SELECT '" + secret + "' */;;\nUSE " + own + ";\n  `" + own + "` varchar(9) COLLATE " + own + "_" + own + "_ci,\n" + strings.Repeat(secret, 9000) + "\n",
				"dnszones/" + own + ".com.db":                                          own + " IN " + up + " " + secret + "\n" + own + " TXT \"" + secret + "\"\n",
				"apache_tls/" + own + ".com":                                           "-----BEGIN " + up + "-----\nAAAA\n-----END " + up + "-----\n",
				"mysql_host_notes.json":                                                "{\"" + a.User + "\": {\"" + own + ".example.com\": \"" + secret + "\"}, \"" + own + "\": [\"" + own + "\"]}",
				"digestshadow":                                                         a.User + ":" + own + ":" + secret + "\n",
				"nobodyfiles":                                                          "/home/" + a.User + "/" + own + "\n" + own + "\n",
				"locale":                                                               own + "\n",
				"homedir/" + own + ".com/" + own + "/wp-config.php":                    secret,
				"homedir/public_html/" + own + "/.user.ini":                            up + "=" + secret + "\n",
				"homedir/.cpanel/" + own + "/" + own:                                   "",
				"homedir/mail/" + a.Domain + "/" + own + "/.INBOX." + own + "/" + own:  "",
				"homedir/mail/" + a.Domain + "/" + own + "/storage/dovecot.map." + own: "",
			}
			if i%3 == 0 {
				a.Files["cp/"+a.User] = "USER=" + a.User + "\nDNS=" + a.Domain + "\n" + up + "_ID=77\n" + own + "=" + secret + "\nX_" + up + "=" + own + "\n" + secret + "\nNOTES=" + own + " " + secret + "\nPLAN=" + own + "\nOWNER=" + a.Owner + "\n"
			}
			accounts = append(accounts, a)
			for _, n := range a.Names() {
				for _, p := range nameParts.FindAllString(n, -1) {
					names[p] = true
				}
			}
		}
		report := strings.ToLower(describe(t, accounts, nil))
		for n := range names {
			if n = strings.ToLower(n); !publicWords[n] && !form.Known(n) && strings.Contains(report, n) {
				t.Errorf("run %d: the report has %q", run, n)
			}
		}
		if t.Failed() {
			t.Log(report)
			return
		}
	}
}

// TestFormShows checks that a report says what Innkeeper wants to know, above
// all where the archives are not as it assumes.
func TestFormShows(t *testing.T) {
	r := rand.New(rand.NewSource(1)) //nolint:gosec // made-up names
	var accounts []cpmovetest.Account
	for i := range 20 {
		a := cpmovetest.MakeUp(r)
		a.Forwards["*"] = a.User
		a.Files = map[string]string{
			"newitem/" + a.User: "x", // an item that cPanel added
			"cp/" + a.User:      "USER=" + a.User + "\nDNS=" + a.Domain + "\nMAILBOX_FORMAT=mdbox\nCOMPLETELY_NEW=enabled\nDNS1=x.example.com\n",
			"homedir/mail/" + a.Domain + "/box/storage/m.1": "",
			"quota": "10240\n",
			"homedir/mail/" + a.Domain + "/box/mailboxes/": "",
			"homedir/mail/" + a.Domain + "/box/storage/":   "",
		}
		if i == 0 {
			a.Files["cp/"+a.User] += "ONLY_HERE=1\n"
		}
		accounts = append(accounts, a)
	}
	report := describe(t, accounts, nil)
	for _, want := range []string{
		"the archive [all]: one file, not compressed\n",
		"the archive, read [all]: yes\n",
		"cp/(user) > DNS [all]: domain\n",
		"cp/(user) > DNS(number) [all]: domain\n",
		"cp/(user) > MAILBOX_FORMAT [all]: mdbox\n",
		"cp/(user) > \"COMPLETELY_NEW\" [all]: enabled\n",
		"cp/(user) > (another word of up to 16 letters) [few]: 1\n",
		"files > \"newitem\" > (user) [all]: file\n",
		"quota [all]: number of 5 digits\n",
		"shell [all]: /usr/local/cpanel/bin/jailshell\n",
		"version > archive version [all]: 4\n",
		"userdata/(domain) > documentroot [all]: path in the home\n",
		"userdata/(domain) > phpversion [all]: ea-php",
		"mail accounts/shadow [all]: (name) : hash, sha512-crypt : number of 5 digits : empty : empty",
		"mailboxes > (domain) > (mailbox) > storage [all]: folder\n",
		"mailboxes > (domain) > (mailbox) > mailboxes [all]: folder\n",
		"mailboxes > (domain) > (mailbox) > storage > m.(number) [all]: file\n",
		"userdata/(domain) > serveralias [all]: domains, ",
		"va/(domain) > * [all]: local\n",
		"mysql.sql [all]: GRANT ALL PRIVILEGES ON (name with \\_) . * TO (name) @ localhost (all), GRANT ALL PRIVILEGES ON (name with \\_) . * TO (user) @ localhost (all), GRANT USAGE ON * . * TO (name) @ localhost IDENTIFIED BY PASSWORD (hash, mysql-native) (all)",
		"mysql/(name).sql > made by [all]: mysqldump of MariaDB, version 10.19, 10.6.16-MariaDB\n",
		"mysql/(name).sql > from the server [all]: version 10.6-MariaDB\n",
		"mysql/(name).sql > tables > COLLATE [all]: utf8mb4_unicode_ci\n",
		"mysql/(name).sql > DEFINER [all]: (user)\n",
		"mysql/(name).sql > makes [all]: TABLE (all), TRIGGER (all)",
		"proftpdpasswd [all]: ",
		"apache_tls [all]: PRIVATE KEY, P-256, then CERTIFICATE\n",
		"dnszones/(domain) > SOA [all]: with the class IN\n",
		".htaccess > AddHandler [all]: application/x-httpd-ea-php",
		"jobs > times [all]: five fields",
		"jobs > program [all]: /usr/local/bin/php",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not say %q", want)
		}
	}
	if strings.Contains(report, "ONLY_HERE") {
		t.Error("a word that only one account has is spelled out")
	}
	if hidden := describe(t, accounts, nil, "completely"); strings.Contains(strings.ToLower(hidden), "completely") {
		t.Error("a word that was to be hidden is there")
	}
	if t.Failed() {
		t.Log(report)
	}
}

// list makes WHM's two lists about the accounts, as its documentation shows
// them.
func list(t testing.TB, accounts []cpmovetest.Account, change func(acct map[string]any)) *cpmove.Lists {
	t.Helper()
	var acct, domains []map[string]any
	for _, a := range accounts {
		x := map[string]any{
			"user": a.User, "domain": a.Domain, "plan": a.Plan, "owner": a.Owner, "email": a.Contact, "ip": cpmovetest.IP,
			"shell": "/usr/local/cpanel/bin/jailshell", "disklimit": fmt.Sprintf("%dM", a.Limit>>20), "suspended": 0, "unix_startdate": a.Since.Unix(),
		}
		if a.Suspended {
			x["suspended"] = 1
		}
		if change != nil {
			change(x)
		}
		acct = append(acct, x)
		add := func(d, kind, folder string) {
			domains = append(domains, map[string]any{"user": a.User, "domain": d, "domain_type": kind, "docroot": "/home/" + a.User + "/" + folder, "php_version": a.PHP})
		}
		add(a.Domain, "main", "public_html")
		for _, d := range a.Parked {
			add(d, "parked", "public_html")
		}
		for _, s := range a.Subs {
			add(s+"."+a.Domain, "sub", "public_html/"+s)
		}
		for _, d := range a.Addons {
			add(d, "addon", d)
			add(strings.ReplaceAll(d, ".", "")+"."+a.Domain, "sub", d)
		}
	}
	l := &cpmove.Lists{}
	for _, x := range []struct {
		read func(b *bytes.Buffer) error
		in   any
	}{
		{func(b *bytes.Buffer) error { return l.ReadAccounts(b) }, map[string]any{"metadata": map[string]any{"result": 1}, "data": map[string]any{"acct": acct}}},
		{func(b *bytes.Buffer) error { return l.ReadDomains(b) }, map[string]any{"data": map[string]any{"domains": domains}}},
	} {
		var b bytes.Buffer
		if err := json.NewEncoder(&b).Encode(x.in); err != nil {
			t.Fatal(err)
		}
		if err := x.read(&b); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestCompare(t *testing.T) {
	r := rand.New(rand.NewSource(3)) //nolint:gosec // made-up names
	var accounts []cpmovetest.Account
	for range 25 {
		accounts = append(accounts, cpmovetest.MakeUp(r))
	}
	report := describe(t, accounts, list(t, accounts, nil))
	_, notes, _ := strings.Cut(report, "compared with WHM")
	if n := strings.Count(report, "compared with WHM > "); n < 13 {
		t.Errorf("only %d things were compared", n)
	}
	if strings.Contains(notes, "differs") || strings.Contains(notes, ": most") || strings.Contains(notes, ": none") {
		t.Errorf("lists that agree are said to differ:\n%s", notes)
	}
	// A limit that WHM has in another unit, and another package.
	report = describe(t, accounts, list(t, accounts, func(a map[string]any) {
		a["disklimit"] = "unlimited"
		a["plan"] = "gone"
	}))
	for _, want := range []string{
		"compared with WHM > limit on space > agrees: none\n", "differs, we read one, and WHM has none: all\n",
		"compared with WHM > package > agrees: none\n", "compared with WHM > main domain > agrees: all\n",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("no %q in\n%s", want, report)
		}
	}
}

func TestOpen(t *testing.T) {
	r := rand.New(rand.NewSource(5)) //nolint:gosec // made-up names
	a := cpmovetest.MakeUp(r)
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var gz bytes.Buffer
	if err := a.Write(&gz, "cpmove-"+a.User, true); err != nil {
		t.Fatal(err)
	}
	whole := write("cpmove-x.tar.gz", gz.Bytes())
	third := gz.Len() / 3
	first := write("cpmove-y.tar.gz.part00001", gz.Bytes()[:third])
	write("cpmove-y.tar.gz.part00002", gz.Bytes()[third:2*third])
	write("cpmove-y.tar.gz.part00003", gz.Bytes()[2*third:])
	write("cpmove-other.tar.gz.part00001", []byte("another"))
	folder := filepath.Join(dir, a.User)
	if err := a.Folder(folder); err != nil {
		t.Fatal(err)
	}
	read := func(p string) (*cpmove.Archive, *cpmove.Manifest) {
		t.Helper()
		s, err := cpmove.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		m, err := s.Read(cpmove.Limits{})
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		return s, m
	}
	_, want := read(whole)
	for p, kind := range map[string]cpmove.Kind{first: cpmove.KindGzip, folder: cpmove.KindFolder} {
		s, m := read(p)
		if s.Kind != kind {
			t.Errorf("%s is %s", p, s.Kind)
		}
		if m.Account != want.Account || len(m.Domains) != len(want.Domains) || len(m.Mail.Accounts) != len(want.Mail.Accounts) ||
			m.Home.Files != want.Home.Files || m.Home.Bytes != want.Home.Bytes || len(m.Databases.Users) != len(want.Databases.Users) {
			t.Errorf("%s is read as something else than the whole archive", p)
		}
	}
	if s, _ := read(first); s.Parts != 3 {
		t.Errorf("%d parts, not 3", s.Parts)
	}

	if err := os.Remove(filepath.Join(dir, "cpmove-y.tar.gz.part00002")); err != nil {
		t.Fatal(err)
	}
	if _, err := cpmove.Open(first); err == nil || !strings.Contains(err.Error(), "part 2 of cpmove-y.tar.gz is missing") {
		t.Errorf("a missing part: %v", err)
	}
	if err := os.Rename(first, filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	if _, err := cpmove.Open(filepath.Join(dir, "cpmove-y.tar.gz.part00003")); err == nil || !strings.Contains(err.Error(), "part 1 of") {
		t.Errorf("the first part is missing: %v", err)
	}
	// The last part is missing: that shows at the end.
	write("cpmove-z.tar.gz.part00001", gz.Bytes()[:third])
	s, err := cpmove.Open(filepath.Join(dir, "cpmove-z.tar.gz.part00001"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Read(cpmove.Limits{}); err == nil {
		t.Error("an archive without its end is read")
	}
}

// TestFolderFollowsNoLink puts links to a secret into a folder, as the
// account's owner could.
func TestFolderFollowsNoLink(t *testing.T) {
	r := rand.New(rand.NewSource(6)) //nolint:gosec // made-up names
	a := cpmovetest.MakeUp(r)
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("root:$6$stolen$hash:1:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "backup")
	if err := a.Folder(folder); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"homedir/etc/" + a.Domain + "/shadow", "mysql.sql", "homedir/etc/outside.example.com"} {
		p := filepath.Join(folder, n)
		_ = os.Remove(p)
		target := secret
		if strings.HasSuffix(n, ".com") {
			target = dir
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	s, err := cpmove.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m, err := s.Read(cpmove.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range m.Mail.Accounts {
		if x.PasswordScheme != "none" {
			t.Errorf("%s has a password, from behind a link", x.Address)
		}
	}
	if len(m.Databases.Users) != 0 || m.Home.AbsoluteLinks != 2 {
		t.Errorf("a link was followed: %d database users, %d links", len(m.Databases.Users), m.Home.AbsoluteLinks)
	}
}
