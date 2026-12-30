// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"bytes"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

func read(t *testing.T, a cpmovetest.Account) (*cpmove.Manifest, *cpmove.Contents) {
	t.Helper()
	var b bytes.Buffer
	if err := a.Write(&b, "cpmove-"+a.User, false); err != nil {
		t.Fatal(err)
	}
	ar, err := cpmove.Stream(&b)
	if err != nil {
		t.Fatal(err)
	}
	m, c, err := ar.ReadAll(cpmove.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return m, c
}

const annaKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZSB6PTUmtQXFJ0Wb4mMyDpNKqxnQ3H3f4Qf7yqXyZL"

func anna() cpmovetest.Account {
	return cpmovetest.Account{
		User: "anna", Domain: "example.com", Addons: []string{"example.net"}, Parked: []string{"example.org"}, Subs: []string{"shop"}, PHP: "ea-php80", Home: "/home2/anna",
		Contact: "anna@example.org", Plan: "small", Owner: "root", Since: time.Unix(1600000000, 0), Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2}},
		Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 3}, {Name: "Old-1", Password: "x", Rows: 1}}, FTP: []string{"anna"},
		SSHKeys: []string{annaKey + " anna@laptop", `command="/bin/backup" ` + annaKey, "# off", "ssh-dss AAAA old", annaKey},
		Jobs: []string{
			"*/5 * * * * /usr/local/bin/php /home2/anna/cron.php secret >/dev/null 2>&1", "@daily wget -q -O - https://example.com/tick?x=1", "@reboot /home2/anna/start.sh",
			"0 3 * * 1 /opt/cpanel/ea-php74/root/usr/bin/php -q artisan report --day=\\%d %ignored", "nonsense", "5 4 * * * /usr/local/cpanel/scripts/x", "1 2 3 4 * php /home2/anna/cron.php",
			"FOO=bar", "CRON_TZ=Europe/Paris", "0 0 * * * /home2/anna/bin/night.sh",
		},
	}
}

func facts() Facts {
	return Facts{NameServers: true, Now: time.Now()}
}

func (p *Plan) lines(part Part) string {
	var b strings.Builder
	for _, l := range p.Lines {
		if l.Part == part {
			fmt.Fprintf(&b, "%s %s: %s\n", l.Word, l.Name, l.Why)
		}
	}
	return b.String()
}

func want(t *testing.T, what, got string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Errorf("%s: no %q in\n%s", what, p, got)
		}
	}
}

func TestMake(t *testing.T) {
	m, c := read(t, anna())
	p := Make(m, c, Choices{}, facts())
	if p.Undecided() || p.Check() != nil {
		t.Errorf("something is to be decided: %+v", p.Lines)
	}
	if p.Project != "anna" || p.OldHome != "/home2/anna" || p.Bytes == 0 || p.Suspended {
		t.Errorf("%+v", p)
	}
	var sites []string
	for _, s := range p.Sites {
		sites = append(sites, fmt.Sprintf("%s %s %s %s", s.Name, s.Folder, s.PHP, strings.Join(s.Domains, ",")))
	}
	if !slices.Equal(sites, []string{
		"example-com public_html 8.1 example.com,www.example.com,example.org,www.example.org",
		"example-net example.net 8.1 example.net,www.example.net",
		"shop-example-com public_html/shop 8.1 shop.example.com,www.shop.example.com",
	}) {
		t.Errorf("sites:\n%s", strings.Join(sites, "\n"))
	}
	want(t, "sites", p.lines(Sites), "changes example.com: In public_html, with PHP 8.1. It had PHP 8.0, which is not here. Also: www.example.com, example.org", "stays examplenet.example.com: cPanel made this name")

	if len(p.Databases) != 2 || p.Databases[0].Name != "anna_Old-1" || p.Databases[1].Name != "anna_shop" || len(p.Users) != 2 {
		t.Errorf("databases %+v, users %+v", p.Databases, p.Users)
	}
	for _, u := range p.Users {
		if u.Verifier == "" || u.Name != u.From || u.Grants[u.Name] != database.PresetAll {
			t.Errorf("user %+v", u)
		}
	}
	want(t, "users", p.lines(Users), "stays anna: It is the account itself", "comes anna_shop: ")

	var jobs []string
	for _, j := range p.Jobs {
		jobs = append(jobs, fmt.Sprintf("%s|%s|%s|%s|%s", j.Name, j.Schedule, j.TimeZone, j.PHP, j.Command))
	}
	if !slices.Equal(jobs, []string{
		"cron|*/5 * * * *|UTC|8.1|php /home2/anna/cron.php secret >/dev/null 2>&1",
		"tick|@daily|UTC||wget -q -O - https://example.com/tick?x=1",
		"artisan|0 3 * * 1|UTC|7.4|php -q artisan report --day=%d",
		"cron-2|1 2 3 4 *|UTC|8.1|php /home2/anna/cron.php",
		"night|0 0 * * *|Europe/Paris||/home2/anna/bin/night.sh",
	}) {
		t.Errorf("jobs:\n%s", strings.Join(jobs, "\n"))
	}
	want(t, "jobs", p.lines(Jobs), "stays Job 3: @reboot is not a schedule", "stays Job 5: Its line cannot be read: nonsense", "stays Job 6: It runs a program of cPanel's", "stays FOO: A variable", "Go live")

	if len(p.Keys) != 1 || p.Keys[0].Name != "anna@laptop" {
		t.Errorf("keys %+v", p.Keys)
	}
	want(t, "keys", p.lines(Keys), "comes anna@laptop: Ed25519", "stays Key 2: It may only do some things", "stays Key 3: It cannot be taken over")
	if !slices.Equal(slices.Sorted(slices.Values(p.Certificates)), []string{"example.com", "example.net", "example.org"}) {
		t.Errorf("certificates %q", p.Certificates)
	}
	want(t, "mail", p.lines(Mail), "comes info@example.com: 3 messages, with its password.")
	// The names of domains that come along stay. Hashes are those that ik-ftp can check.
	if len(p.FTP) != 2 || p.FTP[0].Login != "anna" || p.FTP[0].Folder != "" || p.FTP[1].Login != "anna@example.com" || p.FTP[1].Folder != "public_html/anna" || !strings.HasPrefix(p.FTP[1].Hash, "$6$") {
		t.Errorf("FTP accounts %+v", p.FTP)
	}
	want(t, "ftp", p.lines(FTP), "comes anna: It has its password.", "comes anna@example.com: It has its password.", "changes 2 FTP accounts: FTP is off on this server")
}

func TestFTP(t *testing.T) {
	m, c := read(t, anna())
	hash := c.FTP["anna"]
	m.FTP = []cpmove.FTPAccount{
		{Login: "anna", Home: ".", Main: true},
		{Login: "Web@Example.com", Home: "public_html"},
		{Login: "web@gone.example", Home: "public_html/x"},
		{Login: "web@other.example", Home: "y"},
		{Login: "old@example.com", Home: "z", PasswordScheme: "md5-crypt"},
		{Login: "off@example.com", Home: "z", PasswordScheme: "locked"},
		{Login: "-x-@example.com", Home: "z"},
		{Login: "up@example.com", Home: "../other"},
	}
	for i := range 50 {
		m.FTP = append(m.FTP, cpmove.FTPAccount{Login: fmt.Sprintf("n%d@example.com", i), Home: "z"})
	}
	c.FTP = map[string]string{"old@example.com": "$1$saltsalt$abcdefghijklmnopqrstuv", "off@example.com": "!!"}
	for _, a := range m.FTP {
		if c.FTP[a.Login] == "" {
			c.FTP[a.Login] = hash
		}
	}
	f := facts()
	f.FTPOn = true
	p := Make(m, c, Choices{Project: "bakery"}, f)
	want(t, "ftp", p.lines(FTP), "changes anna: It is bakery here. It has its password.", "comes Web@Example.com: ", "changes web@gone.example: It is web@bakery here. It has its password.",
		"stays web@other.example: It would be web@bakery here", "changes old@example.com: Its password cannot be taken over", "changes off@example.com: Nobody could sign in with it there",
		"stays -x-@example.com: Nobody can have such a login", "stays up@example.com: Its folder cannot be used here", "stays n49@example.com: A project has at most 50")
	if strings.Contains(p.lines(FTP), "FTP is off") || len(p.FTP) != 50 || p.FTP[0].Login != "bakery" || p.FTP[1].Login != "Web@example.com" || p.FTP[2].Login != "web@bakery" || p.FTP[3].Hash != "" || p.FTP[4].Hash != "" {
		t.Errorf("%d accounts: %+v\n%s", len(p.FTP), p.FTP[:min(5, len(p.FTP))], p.lines(FTP))
	}
}

// As long as an account is suspended, cPanel locks its passwords. Those of mailboxes and of FTP are there all the same, and
// those of databases are others.
func TestSuspended(t *testing.T) {
	a := anna()
	plan := func() *Plan {
		m, c := read(t, a)
		return Make(m, c, Choices{}, facts())
	}
	runs := plan()
	a.Suspended = true
	p := plan()
	if !p.Suspended || p.Mail[0].Boxes[0].Hash != runs.Mail[0].Boxes[0].Hash || len(p.FTP) == 0 || p.FTP[0].Hash != runs.FTP[0].Hash || p.FTP[0].Hash == "" {
		t.Errorf("%+v, %+v", p.Mail[0].Boxes, p.FTP)
	}
	if u := p.Users[0]; u.Verifier != "" || u.Hash != nil || runs.Users[0].Verifier == "" {
		t.Errorf("%+v", u)
	}
	want(t, "users", p.lines(Users), "changes anna_shop: As the account is suspended, cPanel has given it another password")

	// Of an account that runs, somebody has locked one alone, and it stays so.
	a.Suspended = false
	a.Files = map[string]string{"homedir/etc/example.com/shadow": "info:*LOCKED*" + strings.TrimPrefix(runs.Mail[0].Boxes[0].Hash, "{CRYPT}") + ":19000::::::\n"}
	p = plan()
	if p.Mail[0].Boxes[0].Hash != "" {
		t.Errorf("a mailbox that is locked by itself: %q", p.Mail[0].Boxes[0].Hash)
	}
	want(t, "mail", p.lines(Mail), "Nobody could sign in to it there")
}

func TestZones(t *testing.T) {
	m, c := read(t, anna())
	p := Make(m, c, Choices{}, facts())
	if len(p.Zones) != 3 {
		t.Fatalf("%d zones: %s", len(p.Zones), p.lines(DNS))
	}
	records := func(p *Plan, domain string) string {
		var b strings.Builder
		for _, z := range p.Zones {
			for _, r := range z.Records {
				if z.Domain == domain {
					fmt.Fprintf(&b, "%s %s %s\n", r.Name, r.Type, r.Data)
				}
			}
		}
		return b.String()
	}
	got := records(p, "example.com")
	// The mail comes along, and has records of its own here.
	for _, bad := range []string{"MX", "mail ", "_domainkey"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is in\n%s", bad, got)
		}
	}
	// Without mail here, its records lead to the old server still.
	f := facts()
	f.NoMail = "the server takes no mail"
	p = Make(m, c, Choices{}, f)
	got = records(p, "example.com")
	want(t, "records", got, "@ MX 0 mail.example.com.\n", "mail A "+cpmovetest.IP+"\n", "default._domainkey TXT v=DKIM1", "shop CNAME shops.example.net.\n", "@ TXT some-verification=abc123\n", "@ TXT v=spf1")
	for _, bad := range []string{"@ A", "www", "cpanel", "webmail", "ftp", "NS", "SOA"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is in\n%s", bad, got)
		}
	}

	// A website that was elsewhere already stays there, and behind a router the
	// account's own address says nothing.
	a := anna()
	a.Files = map[string]string{"dnszones/example.com.db": "example.com. 60 IN A 203.0.113.9\nwww 60 IN CNAME example.com.\nold 60 IN A " + cpmovetest.IP + "\n@ 60 IN MX 10 mx.example.net.\n" +
		"_acme-challenge 60 IN TXT x\n_caldavs._tcp 60 IN SRV 0 0 2080 x.example.com.\nautodiscover 60 IN A " + cpmovetest.IP + "\n"}
	m, c = read(t, a)
	p = Make(m, c, Choices{}, facts())
	got = records(p, "example.com")
	want(t, "records", got, "@ A 203.0.113.9\n", "www CNAME example.com.\n", "@ MX 10 mx.example.net.\n", "autodiscover A "+cpmovetest.IP)
	if strings.Contains(got, "acme") || strings.Contains(got, "caldav") || strings.Contains(got, "old ") {
		t.Errorf("records:\n%s", got)
	}
	want(t, "dns", p.lines(DNS), "changes example.com: ", "No site here has these names, which led to the old server: old.example.com.")
	m.Account.IP = "10.0.0.7"
	p = Make(m, c, Choices{}, facts())
	if got = records(p, "example.com"); strings.Contains(got, "@ A ") || !strings.Contains(got, "old A") {
		t.Errorf("behind a router:\n%s", got)
	}

	f = facts()
	f.ZoneTaken = func(d string) bool { return d == "example.net" }
	p = Make(m, c, Choices{LeaveOut: []string{"example.org"}}, f)
	if len(p.Zones) != 1 || p.Zones[0].Domain != "example.com" {
		t.Errorf("zones %+v", p.Zones)
	}
	want(t, "dns", p.lines(DNS), "stays example.net: Its DNS is here already")
	f.NameServers = false
	if p = Make(m, c, Choices{}, f); len(p.Zones) != 0 || !strings.Contains(p.lines(DNS), "not set up here") {
		t.Errorf("without name servers: %s", p.lines(DNS))
	}
}

// TestDecide asks about names that are taken, and about a plan that is too
// small.
func TestDecide(t *testing.T) {
	m, c := read(t, anna())
	f := facts()
	f.ProjectTaken = true
	f.Whose = func(d string) string {
		if strings.HasSuffix(d, "example.net") {
			return "The project bobby has it"
		}
		return ""
	}
	f.PlanName, f.Limits, f.Disk = "Small", map[Part]uint64{Sites: 1, DNS: 3, Databases: 1, Jobs: 9}, 100
	p := Make(m, c, Choices{}, f)
	if !p.Undecided() || p.Check() == nil {
		t.Error("nothing is to be decided")
	}
	want(t, "account", p.lines(Account), "decide anna: There is a project of this name", "decide Small: The plan has room for 1 site, and the account has 2", "for 1 database, and the account has 2", "disk space")
	want(t, "sites", p.lines(Sites), "decide example.net: The project bobby has it. Leave it out")
	if n := strings.Count(p.lines(Sites), "bobby"); n != 1 {
		t.Errorf("%d lines about one domain:\n%s", n, p.lines(Sites))
	}
	if strings.Contains(p.lines(Account), "domains") || strings.Contains(p.lines(Account), "jobs") {
		t.Errorf("limits that are not reached:\n%s", p.lines(Account))
	}
	f.Limits, f.Disk, f.ProjectTaken = nil, 0, false
	p = Make(m, c, Choices{Project: "anna2", LeaveOut: []string{"example.net"}}, f)
	if p.Undecided() {
		t.Errorf("still to be decided: %+v", p.Lines)
	}
	want(t, "sites", p.lines(Sites), "stays example.net: You left it out. Its files come along, in example.net.")
	if p.Databases[1].Name != "anna2_shop" || p.Users[1].Name != "anna2_shop" || p.Users[1].Grants["anna2_shop"] != database.PresetAll || p.OldHome != "/home2/anna" {
		t.Errorf("%+v", p)
	}
	want(t, "databases", p.lines(Databases), "changes anna_shop: It is anna2_shop here")
	for _, bad := range []string{"root", "A b", "x"} {
		if p := Make(m, c, Choices{Project: bad}, f); !p.Undecided() {
			t.Errorf("a project named %q", bad)
		}
	}
}

// TestNamesOfTwoSites gives a name that two sites answer to, to the first.
func TestNamesOfTwoSites(t *testing.T) {
	m, c := read(t, anna())
	for i := range m.Domains {
		if m.Domains[i].Kind == cpmove.DomainAddon || m.Domains[i].Kind == cpmove.DomainSub {
			m.Domains[i].Aliases = append(m.Domains[i].Aliases, "both.example.net")
		}
	}
	n := 0
	for _, s := range Make(m, c, Choices{}, facts()).Sites {
		for _, d := range s.Domains {
			if d == "both.example.net" {
				n++
			}
		}
	}
	if n != 1 {
		t.Errorf("%d sites have the name", n)
	}
}

func TestUsersOfMySQL8(t *testing.T) {
	a := anna()
	a.MySQL8 = true
	a.Files = map[string]string{"mysql.sql": "CREATE USER 'anna_far'@'192.0.2.9' IDENTIFIED BY PASSWORD '*0123456789ABCDEF0123456789ABCDEF01234567';\n" +
		"CREATE USER 'anna_read'@'%' IDENTIFIED WITH 'auth_socket';\nGRANT SELECT ON `anna\\_shop`.* TO 'anna_read'@'%';\nGRANT ALL ON `anna\\_gone`.* TO 'anna_read'@'%';\n" +
		"CREATE USER 'anna_write'@'localhost' IDENTIFIED BY 'plain';\nGRANT SELECT, INSERT, UPDATE, DELETE ON `anna\\_shop`.* TO 'anna_write'@'localhost';\nCREATE USER 'anna_write'@'10.0.0.1' IDENTIFIED BY 'plain';\n"}
	m, c := read(t, a)
	p := Make(m, c, Choices{}, facts())
	users := map[string]User{}
	for _, u := range p.Users {
		users[u.Name] = u
	}
	plain, _ := database.Verifier(database.MariaDB, "plain")
	if u := users["anna_read"]; u.Verifier != "" || len(u.Grants) != 1 || u.Grants["anna_shop"] != database.PresetReadOnly {
		t.Errorf("%+v", u)
	}
	if u := users["anna_write"]; u.Verifier != plain || u.Grants["anna_shop"] != database.PresetReadWrite {
		t.Errorf("%+v", u)
	}
	want(t, "users", p.lines(Users), "stays anna_far: It signed in from 192.0.2.9 only", "changes anna_read: Its password cannot be taken over", "changes anna_write: It no longer signs in from 10.0.0.1")
	a.Files = nil
	m, c = read(t, a)
	p = Make(m, c, Choices{}, facts())
	if len(p.Users) != 2 || len(p.Users[0].Hash) != 70 || p.Users[0].Verifier != "" {
		t.Errorf("%+v", p.Users)
	}
	want(t, "users", p.lines(Users), "changes anna_shop: Its password is looked for in the settings of the sites")
}

func TestPHPVersion(t *testing.T) {
	for in, want := range map[string]string{
		"ea-php82": "8.2", "alt-php74": "7.4", "ea-php80": "8.1", "ea-php70": "7.4", "ea-php73": "7.4", "ea-php56": "7.4", "ea-php54": "7.4", "ea-php99": "8.6",
		"inherit": site.DefaultPHPVersion, "": site.DefaultPHPVersion, "ea-php8": site.DefaultPHPVersion, "php": site.DefaultPHPVersion,
	} {
		got, word, why := phpVersion(in)
		if got != want || (word == Comes) != (why == "") {
			t.Errorf("%q: %s %s %q", in, got, word, why)
		}
	}
}

func TestSiteName(t *testing.T) {
	taken := map[string]bool{"example-com": true}
	for in, want := range map[string]string{
		"example.com": "example-com-2", "1und1.de": "site-1und1-de", "xn--mnchen-3ya.de": "xn-mnchen-3ya-de", "a.b": "a-b",
		strings.Repeat("a", 60) + ".com": strings.Repeat("a", 32),
	} {
		if got := siteName(in, taken); got != want || site.CheckName(got) != nil {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// TestMadeUp makes plans of many accounts: whatever is in them, what comes out
// can be made here.
func TestMadeUp(t *testing.T) {
	r := rand.New(rand.NewSource(4)) //nolint:gosec // a test's
	for i := range 300 {
		a := cpmovetest.MakeUp(r)
		a.MySQL8 = i%3 == 0
		m, c := read(t, a)
		choices := Choices{}
		if i%2 == 0 {
			choices.Project = "p" + strings.ToLower(cpmovetest.Word(r, 7))
		}
		p := Make(m, c, choices, facts())
		if p.Undecided() {
			t.Fatalf("account %d: %+v", i, p.Lines)
		}
		if len(p.Sites) != 1+len(a.Subs)+len(a.Addons) || len(p.Databases) != len(a.Databases) || len(p.Users) != len(a.Databases) || len(p.Jobs) != len(a.Jobs) {
			t.Errorf("account %d: %d sites, %d databases, %d users, %d jobs", i, len(p.Sites), len(p.Databases), len(p.Users), len(p.Jobs))
		}
		if p.Suspended != a.Suspended || account.CheckName(p.Project) != nil {
			t.Errorf("account %d: %+v", i, p)
		}
		seen := map[string]bool{}
		for _, s := range p.Sites {
			if site.CheckName(s.Name) != nil || site.CheckFolder(s.Folder) != nil || seen[s.Name] {
				t.Errorf("site %+v", s)
			}
			seen[s.Name] = true
		}
		for _, d := range p.Databases {
			if database.CheckFullName(p.Project, d.Name) != nil {
				t.Errorf("database %+v", d)
			}
		}
		for _, j := range p.Jobs {
			if process.CheckName(j.Name) != nil || process.CheckCommand("it", j.Command) != nil {
				t.Errorf("job %+v", j)
			}
		}
		for _, z := range p.Zones {
			if _, bad := zone.Check(z.Domain, z.Records); len(bad) > 0 {
				t.Errorf("zone %s: %+v", z.Domain, bad)
			}
		}
	}
}
