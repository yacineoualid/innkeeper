// SPDX-License-Identifier: AGPL-3.0-only

// Package plan makes of what an archive holds the list of what becomes of it
// here, and what has to be made for that (ADR-0060). It asks nobody and changes
// nothing: the same archive, choices and facts give the same plan.
package plan

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/sshkey"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// Word says what becomes of something.
type Word string

// The words of the list.
const (
	Comes   Word = "comes"
	Changes Word = "changes"
	Stays   Word = "stays"  // it does not come along
	Decide  Word = "decide" // somebody has to say what is to become of it
)

// Part is what a line of the list is about.
type Part string

// The parts, in the order of the list.
const (
	Account      Part = "account"
	Files        Part = "files"
	Sites        Part = "sites"
	Databases    Part = "databases"
	Users        Part = "users"
	Jobs         Part = "jobs"
	Keys         Part = "keys"
	Certificates Part = "certificates"
	DNS          Part = "dns"
	Mail         Part = "mail"
	FTP          Part = "ftp"
	Other        Part = "other"
	// MailDomains is no part of the list, but has a limit of its own.
	MailDomains Part = "mail domains"
)

var order = []Part{Account, Files, Sites, Databases, Users, Jobs, Keys, Certificates, DNS, Mail, FTP, Other}

// Line is a line of the list.
type Line struct {
	Part Part
	Name string
	Word Word
	// Why is what changes, or why it does not come along and what to do instead.
	Why string
}

// Choices are what somebody chose.
type Choices struct {
	// Project is its name; empty for the account's.
	Project string
	// LeaveOut are domains that do not come along.
	LeaveOut []string
	// TimeZone is that of the jobs' times; empty for UTC.
	TimeZone string
}

// Facts are what the plan has to know of this installation.
type Facts struct {
	// ProjectTaken says that a project has the name already.
	ProjectTaken bool
	// Whose names the project that has a domain, or says that it cannot come
	// here for another reason; it is empty for one that is free.
	Whose func(domain string) string
	// NameServers says that zones can be here, and ZoneTaken that one is.
	NameServers bool
	ZoneTaken   func(domain string) bool
	// NoMail is why this server can have no mail, and WhoseMail as Whose for the mail
	// of a domain.
	NoMail    string
	WhoseMail func(domain string) string
	// Limits are what the project's plan allows, for those that are limited, and
	// PlanName the plan's name. NoSSH says that it has none.
	Limits   map[Part]uint64
	Disk     uint64 // in bytes; 0 for no limit
	PlanName string
	NoSSH    bool
	// FTPOn says that this server has FTP.
	FTPOn bool
	// Customer says that a customer reads the list, for a project of theirs that is there.
	Customer bool
	// Had is what the project has of the account already; nil the first time. Then names
	// stay as they are, and limits are for whoever makes what is new.
	Had *Had
	Now time.Time
}

// Plan is what becomes of an account.
type Plan struct {
	Project string
	// Account is the account's name.
	Account   string
	Lines     []Line
	Sites     []Site
	Databases []Database
	Users     []User
	Jobs      []Job
	Keys      []Key
	Zones     []Zone
	Mail      []MailDomain
	FTP       []FTPLogin
	// Certificates are the names of those in the archive that come along.
	Certificates []string
	// OldHome is where the home was, if that is another place than here.
	OldHome string
	// Bytes is what the files and the dumps take.
	Bytes     uint64
	Suspended bool
}

// Site is a site to make.
type Site struct {
	Name string
	// Domains are the names that it answers to, the main one first.
	Domains []string
	Folder  string
	PHP     string
}

// Database is a database to make and to fill.
type Database struct {
	Engine string
	// From is its name in the archive.
	From, Name string
}

// User is a database user to make.
type User struct {
	From, Name string
	// Verifier is the password as MariaDB has it; empty if it is not known.
	Verifier string
	// Hash is one of MySQL 8, whose password may be in the site's settings.
	Hash []byte
	// Grants are the presets of rights, by the database's name here.
	Grants map[string]string
}

// Key is an SSH key to add.
type Key struct {
	Name string
	sshkey.Key
}

// Zone is a zone to make.
type Zone struct {
	Domain  string
	Records []zone.Record
}

// Undecided reports whether something is still to be decided.
func (p *Plan) Undecided() bool {
	return slices.ContainsFunc(p.Lines, func(l Line) bool { return l.Word == Decide })
}

type maker struct {
	m *cpmove.Manifest
	c *cpmove.Contents
	f Facts
	*Plan
	choices Choices
	out     map[string]bool // domains that are left out
}

func (p *maker) line(part Part, word Word, name, why string, args ...any) {
	if len(args) > 0 {
		why = fmt.Sprintf(why, args...)
	}
	p.Lines = append(p.Lines, Line{Part: part, Name: name, Word: word, Why: why})
}

// Make makes a plan.
func Make(m *cpmove.Manifest, c *cpmove.Contents, choices Choices, f Facts) *Plan {
	p := &maker{m: m, c: c, f: f, choices: choices, Plan: &Plan{}, out: map[string]bool{}}
	for _, d := range choices.LeaveOut {
		p.out[strings.ToLower(d)] = true
	}
	p.account()
	p.files()
	p.sites()
	p.databases()
	p.users()
	p.jobs()
	p.keys()
	p.certificates()
	p.mail()
	p.ftp()
	p.zones()
	p.rest()
	if f.Had == nil {
		p.limits()
	}
	slices.SortStableFunc(p.Lines, func(a, b Line) int { return cmp.Compare(slices.Index(order, a.Part), slices.Index(order, b.Part)) })
	return p.Plan
}

func (p *maker) account() {
	user := p.m.Account.User
	p.Project, p.Account = cmp.Or(p.choices.Project, user), user
	switch err := account.CheckName(p.Project); {
	case err != nil:
		p.line(Account, Decide, p.Project, "A project cannot have this name: %v. Choose another.", err)
	case p.f.ProjectTaken && p.f.Had == nil:
		p.line(Account, Decide, p.Project, "There is a project of this name already. Choose another.")
	case p.Project == user:
		p.line(Account, Comes, p.Project, "The project has the account's name.")
	default:
		p.line(Account, Changes, p.Project, "The account was %s. Names of databases and of their users change with it: see below.", user)
	}
	if home := p.m.Account.HomePath; home != account.Home(p.Project) && account.CheckOldHome("", home) == nil {
		p.OldHome = home
		p.line(Account, Changes, home, "The home is %s here. Programs of the project find it at the old place, too.", account.Home(p.Project))
	} else if home != account.Home(p.Project) {
		p.line(Account, Changes, home, "The home is %s here. The old place cannot be shown: change it where a program names it.", account.Home(p.Project))
	}
	if p.m.Account.Suspended {
		p.Suspended = true
		p.line(Account, Comes, "suspended", "The account is suspended, and so will be the project.")
	}
}

func (p *maker) files() {
	h := p.m.Home
	p.Bytes = uint64(max(h.Bytes, 0)) //nolint:gosec // never negative
	for _, d := range slices.Concat(p.m.Databases.MySQL, p.m.Databases.PostgreSQL) {
		p.Bytes += uint64(max(d.DumpBytes, 0)) //nolint:gosec // as above
	}
	p.line(Files, Comes, "home", "%s in %s: all keep their places. What is cPanel's own is left out.", counted(int(h.Files), "file", "files"), counted(int(h.Dirs), "folder", "folders"))
	if h.SetIDBits > 0 {
		p.line(Files, Changes, "programs", "%d files run with the rights of their owner whoever starts them. They lose that.", h.SetIDBits)
	}
	if h.Special > 0 {
		p.line(Files, Stays, "devices", "%d devices or pipes, which no website needs.", h.Special)
	}
}

// services are names that cPanel makes for its own services.
var services = []string{"cpanel", "whm", "webmail", "webdisk", "cpcontacts", "cpcalendars", "autodiscover", "autoconfig", "mail", "ftp", "localhost"}

// isService reports whether a name below a domain is one of cPanel's.
func isService(name, domain string) bool {
	sub, ok := strings.CutSuffix(strings.TrimPrefix(name, "www."), "."+domain)
	return ok && slices.Contains(services, sub)
}

func (p *maker) sites() {
	// Names that people entered, and those of cPanel's that lead to them.
	own := map[string]bool{}
	vias := map[string]string{}
	for _, d := range p.m.Domains {
		own[d.Name] = true
		if d.Via != "" {
			vias[d.Via] = d.Name
		}
	}
	names := p.f.Had.siteNames()
	asked := map[string]string{} // why a name does not come along; empty for one that does
	var parked []cpmove.Domain
	for _, d := range p.m.Domains {
		switch d.Kind {
		case cpmove.DomainParked:
			parked = append(parked, d)
		case cpmove.DomainOther:
			p.line(Sites, Stays, d.Name, "The archive names it, and does not say which folder it has. Add it to a site yourself.")
		case cpmove.DomainMain, cpmove.DomainAddon, cpmove.DomainSub:
		}
	}
	for _, d := range p.m.Domains {
		if d.Kind != cpmove.DomainMain && d.Kind != cpmove.DomainAddon && d.Kind != cpmove.DomainSub {
			continue
		}
		if strings.HasPrefix(d.Name, "*.") {
			p.line(Sites, Stays, d.Name, "All names below a domain need its DNS to be here. Add it to the site once it is.")
			continue
		}
		if d.DocumentRoot == "" || site.CheckFolder(d.DocumentRoot) != nil {
			p.line(Sites, Stays, d.Name, "Its folder is not known, or a site here cannot have it. Make a site for it yourself.")
			continue
		}
		wanted := withWWW(d)
		if d.Kind == cpmove.DomainMain {
			for _, x := range parked {
				wanted = append(wanted, withWWW(x)...)
			}
		}
		for _, a := range d.Aliases {
			if !own[a] && vias[a] == "" && vias[strings.TrimPrefix(a, "www.")] == "" && !isService(a, d.Name) && !p.isServiceOfAny(a) {
				wanted = append(wanted, a)
			}
		}
		s, before := p.f.Had.site(d.Name)
		s = Site{Folder: d.DocumentRoot, Name: s.Name}
		if !before {
			s.Name = siteName(d.Name, names)
		}
		var refused []Line
		for _, n := range wanted {
			if _, before := asked[n]; before {
				continue
			}
			word, why := p.mayHave(n)
			asked[n] = why
			switch bare := strings.TrimPrefix(n, "www."); {
			case why == "":
				s.Domains = append(s.Domains, n)
			case bare != n && asked[bare] == why: // it goes the way of its domain
			default:
				refused = append(refused, Line{Part: Sites, Name: n, Word: word, Why: why})
			}
		}
		if len(s.Domains) == 0 && len(refused) > 0 {
			refused[0].Why += " Its files come along, in " + d.DocumentRoot + "."
		}
		p.Lines = append(p.Lines, refused...)
		if len(s.Domains) == 0 {
			continue
		}
		names[s.Name] = true
		version, word, why := phpVersion(d.PHPVersion)
		s.PHP = version
		p.Sites = append(p.Sites, s)
		text := strings.TrimSpace(fmt.Sprintf("In %s, with PHP %s. %s", s.Folder, s.PHP, why))
		if len(s.Domains) > 1 {
			text += " Also: " + strings.Join(s.Domains[1:], ", ") + "."
		}
		p.line(Sites, word, s.Domains[0], "%s", text)
	}
	for _, v := range slices.Sorted(maps.Keys(vias)) {
		if !own[v] {
			p.line(Sites, Stays, v, "cPanel made this name for %s, and nobody needs it here.", vias[v])
		}
	}
}

func (p *maker) isServiceOfAny(name string) bool {
	return slices.ContainsFunc(p.m.Domains, func(d cpmove.Domain) bool { return isService(name, d.Name) })
}

// withWWW is a domain with its www name. cPanel gives one to each; of a subdomain
// only if the archive says so.
func withWWW(d cpmove.Domain) []string {
	out := []string{d.Name}
	if w := site.WWW(d.Name); w != "" && (d.Kind != cpmove.DomainSub || slices.Contains(d.Aliases, w)) {
		out = append(out, w)
	}
	return out
}

// mayHave says why a domain does not come along; it is empty for one that does.
func (p *maker) mayHave(name string) (Word, string) {
	if p.out[name] || p.out[strings.TrimPrefix(name, "www.")] {
		return Stays, "You left it out."
	}
	if _, err := site.CleanDomain(name); err != nil {
		return Stays, fmt.Sprintf("A site here cannot have it: %v.", err)
	}
	if p.f.Whose != nil && !p.f.Had.hasDomain(name) {
		if whose := p.f.Whose(name); whose != "" {
			return Decide, whose + p.elsewhere("it")
		}
	}
	return Comes, ""
}

// elsewhere says what to do about a domain that somebody has.
func (p *maker) elsewhere(what string) string {
	if p.f.Had != nil {
		return ". It comes along once it is free there."
	}
	if p.f.Customer {
		return ". Or leave " + what + " out."
	}
	return ". Leave " + what + " out, or take it from there first."
}

// siteName makes a site's name of its domain, such as example-com.
func siteName(domain string, taken map[string]bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(domain) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" || name[0] < 'a' {
		name = "site-" + name
	}
	const most = 32
	for n := 1; ; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf("-%d", n)
		}
		try := strings.TrimRight(name[:min(len(name), most-len(end))], "-") + end
		if site.CheckName(try) == nil && !taken[try] {
			return try
		}
		if n > 10000 {
			return try // the caller hears of it when it makes the site
		}
	}
}

// phpVersion is the version that a site gets for one of cPanel's, such as
// ea-php82, or of CloudLinux', such as alt-php74.
func phpVersion(theirs string) (version string, word Word, why string) {
	i := strings.LastIndex(theirs, "php")
	digits := ""
	if i >= 0 {
		digits = theirs[i+3:]
	}
	if len(digits) < 2 || strings.Trim(digits, "0123456789") != "" {
		return site.DefaultPHPVersion, Changes, "The archive does not say which PHP it had."
	}
	had := digits[:1] + "." + digits[1:]
	if _, ok := site.FindPHPVersion(had); ok {
		return had, Comes, ""
	}
	if had < "7" {
		return oldest(), Changes, fmt.Sprintf("It had PHP %s, which is not here. It will probably not work before somebody changes its programs.", had)
	}
	// The next one that there is, or the newest.
	next := site.PHPVersions[0].Version
	for _, v := range site.PHPVersions { // newest first
		if v.Version > had {
			next = v.Version
		}
	}
	return next, Changes, fmt.Sprintf("It had PHP %s, which is not here.", had)
}

func oldest() string { return site.PHPVersions[len(site.PHPVersions)-1].Version }

// ofProject is the name that something of a database engine has here: with the
// project's name before it, as cPanel has the account's.
func (p *maker) ofProject(from string, taken map[string]bool) string {
	part, ok := strings.CutPrefix(from, p.m.Account.User+"_")
	if !ok {
		part = from
	}
	full := database.FullName(p.Project, part)
	if database.CheckFullName(p.Project, full) == nil && !taken[full] {
		return full
	}
	var b strings.Builder
	for _, r := range part {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	part = cmp.Or(strings.TrimLeft(b.String(), "_"), "data")
	for n := 1; ; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf("_%d", n)
		}
		full = database.FullName(p.Project, part[:min(len(part), database.MaxPart-len(end))]+end)
		if database.CheckFullName(p.Project, full) == nil && !taken[full] || n > 10000 {
			return full
		}
	}
}

func (p *maker) databases() {
	taken, before := p.f.Had.databaseNames()
	add := func(engine string, d cpmove.Database) {
		name := before[Thing(Part(engine), d.Name)]
		if name == "" {
			name = p.ofProject(d.Name, taken)
		}
		taken[name] = true
		p.Databases = append(p.Databases, Database{Engine: engine, From: d.Name, Name: name})
		if name == d.Name {
			p.line(Databases, Comes, d.Name, "")
			return
		}
		settled := slices.ContainsFunc(p.m.Databases.Users, func(u cpmove.DatabaseUser) bool {
			verifier, hash := p.password(u)
			return (verifier != "" || hash != nil) && u.Name != p.m.Account.User && slices.ContainsFunc(u.Grants, func(g cpmove.Grant) bool { return g.Database == d.Name })
		})
		p.line(Databases, Changes, d.Name, "%s", p.Renamed(engine, d.Name, name, settled))
	}
	for _, d := range p.m.Databases.MySQL {
		add(database.MariaDB, d)
	}
	for _, d := range p.m.Databases.PostgreSQL {
		add(database.PostgreSQL, d)
	}
	if len(p.m.Databases.PostgreSQL) > 0 {
		p.line(Users, Stays, "PostgreSQL", "Its users are not in the archive. Make new ones on the project's page, and enter them in the settings of the site.")
	}
}

// localHosts are where a user signs in from on the server itself.
var localHosts = []string{"localhost", "%", "127.0.0.1", "::1"}

func (p *maker) users() {
	here := map[string]string{} // the databases' names here, by theirs
	for _, d := range p.Databases {
		if d.Engine == database.MariaDB {
			here[d.From] = d.Name
		}
	}
	byName := map[string][]cpmove.DatabaseUser{}
	var names []string
	for _, u := range p.m.Databases.Users {
		if byName[u.Name] == nil {
			names = append(names, u.Name)
		}
		byName[u.Name] = append(byName[u.Name], u)
	}
	taken, before := p.f.Had.userNames()
	for _, n := range names {
		if n == p.m.Account.User {
			p.line(Users, Stays, n, "It is the account itself, with its password for cPanel. If a site signs in with it, make a user for that site, and enter it in the settings.")
			continue
		}
		var u *cpmove.DatabaseUser
		var away []string
		for _, h := range localHosts {
			for i, x := range byName[n] {
				if u == nil && x.Host == h {
					u = &byName[n][i]
				}
			}
		}
		for _, x := range byName[n] {
			if !slices.Contains(localHosts, x.Host) {
				away = append(away, x.Host)
			}
		}
		if u == nil {
			p.line(Users, Stays, n, "It signed in from %s only. Databases here take no connections from other computers: use a tunnel.", strings.Join(away, ", "))
			continue
		}
		out := User{From: n, Name: before[n], Grants: map[string]string{}}
		if out.Name == "" {
			out.Name = p.ofProject(n, taken)
		}
		taken[out.Name] = true
		for _, g := range u.Grants {
			if name := here[g.Database]; name != "" {
				out.Grants[name] = preset(g.Privileges)
			}
		}
		word, why := Comes, ""
		note := func(s string) { word, why = Changes, strings.TrimSpace(why+" "+s) }
		if !p.m.Account.Suspended {
			out.Verifier, out.Hash = p.password(*u)
		}
		if out.Name != n {
			note(p.Renamed(database.MariaDB, n, out.Name, out.Verifier != "" || out.Hash != nil))
		}
		switch {
		case out.Verifier != "":
		case p.m.Account.Suspended:
			// "The system changes all of the MySQL users' passwords", says cPanel's documentation.
			note("As the account is suspended, cPanel has given it another password, so the one that the site knows is not there. It comes along once the account goes on there and what has changed is fetched. Otherwise give it a new one before the site is to run, and enter that in the settings.")
		case out.Hash != nil:
			note("Its password is looked for in the settings of the sites, as MariaDB cannot take it over. If it is not found, it gets a new one, and the report says which files name the user.")
		default:
			note("Its password cannot be taken over, so it gets a new one.")
		}
		if len(away) > 0 {
			note("It no longer signs in from " + strings.Join(away, ", ") + ": databases here take no connections from other computers.")
		}
		p.Users = append(p.Users, out)
		p.line(Users, word, n, "%s", why)
	}
}

// password is what is known of a user's: as MariaDB keeps it, or a hash of MySQL 8.
func (p *maker) password(u cpmove.DatabaseUser) (verifier string, hash []byte) {
	i := slices.IndexFunc(p.c.Logins, func(l cpmove.Login) bool { return l.Name == u.Name && l.Host == u.Host })
	if i < 0 || len(p.c.Logins[i].Secret) == 0 {
		return "", nil
	}
	secret := p.c.Logins[i].Secret
	switch v := strings.ToUpper(string(secret)); u.PasswordScheme {
	case "mysql-native":
		if database.CheckVerifier(database.MariaDB, v) == nil {
			return v, nil
		}
	case "plaintext":
		verifier, _ = database.Verifier(database.MariaDB, string(secret))
	case "caching-sha2", "sha256-password":
		return "", secret
	}
	return verifier, nil
}

// preset is the choice of rights here that is nearest to some, and gives none
// away.
func preset(privileges []string) string {
	readOnly, readWrite := true, true
	for _, x := range privileges {
		switch strings.ToUpper(x) {
		case "SELECT", "SHOW VIEW", "USAGE":
		case "INSERT", "UPDATE", "DELETE", "EXECUTE", "LOCK TABLES", "CREATE TEMPORARY TABLES":
			readOnly = false
		default:
			readOnly, readWrite = false, false
		}
	}
	switch {
	case readOnly:
		return database.PresetReadOnly
	case readWrite:
		return database.PresetReadWrite
	}
	return database.PresetAll
}

func (p *maker) keys() {
	n := 0
	seen := map[string]bool{}
	for l := range strings.SplitSeq(p.c.SSHKeys, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n++
		name := fmt.Sprintf("Key %d", n)
		k, err := sshkey.Parse(l)
		fields := strings.Fields(l)
		switch {
		case p.f.NoSSH:
			p.line(Keys, Stays, name, "%s has no SSH.", cmp.Or(p.f.PlanName, "The project"))
			continue
		case err != nil:
			p.line(Keys, Stays, name, "It cannot be taken over: %v.", err)
			continue
		case fields[0] != k.Type:
			// Without what it is restricted to, it could do more than before.
			p.line(Keys, Stays, name, "It may only do some things or come from some places, which keys here cannot say. Add it yourself if it may do everything.")
			continue
		case seen[k.Fingerprint]:
			continue
		case len(p.Keys) >= sshkey.MaxPerProject:
			p.line(Keys, Stays, name, "A project can have %d keys.", sshkey.MaxPerProject)
			continue
		}
		seen[k.Fingerprint] = true
		if c := strings.Join(fields[min(2, len(fields)):], " "); sshkey.CheckName(c) == nil {
			name = c
		}
		p.Keys = append(p.Keys, Key{Name: name, Key: k})
		p.line(Keys, Comes, name, "%s", sshkey.TypeLabel(k.Type))
	}
}

// certificateLeft is how long a certificate must still be good to come along.
// The edge uses it until a week before its end.
const certificateLeft = 8 * 24 * time.Hour

func (p *maker) certificates() {
	domains := map[string]bool{}
	for _, s := range p.Sites {
		for _, d := range s.Domains {
			domains[d] = true
		}
	}
	for _, t := range p.m.TLS {
		covers := slices.ContainsFunc(t.Names, func(n string) bool {
			if below, ok := strings.CutPrefix(n, "*."); ok {
				for d := range domains {
					if _, parent, _ := strings.Cut(d, "."); parent == below {
						return true
					}
				}
			}
			return domains[strings.ToLower(n)]
		})
		switch {
		case !covers:
			p.line(Certificates, Stays, t.Domain, "It is for no domain that comes along.")
		case t.SelfSigned:
			p.line(Certificates, Stays, t.Domain, "Its server signed it itself, so browsers do not trust it. The site gets one here.")
		case !t.Key:
			p.line(Certificates, Stays, t.Domain, "Its key is not in the archive. The site gets one here.")
		case t.NotAfter.Before(p.f.Now.Add(certificateLeft)):
			p.line(Certificates, Stays, t.Domain, "It ends on %s. The site gets one here.", t.NotAfter.Format("2 January 2006"))
		default:
			p.Certificates = append(p.Certificates, t.Domain)
			p.line(Certificates, Comes, t.Domain, "It is used until a week before %s. Then the site gets one here.", t.NotAfter.Format("2 January 2006"))
		}
	}
}

// oldAddresses are those of the old server. Behind a router, the account's own
// is one that nobody else can use; then that of its main domain is.
func (p *maker) oldAddresses(records []zone.Record) map[string]bool {
	out := map[string]bool{}
	ip, err := netip.ParseAddr(p.m.Account.IP)
	if err == nil {
		out[ip.String()] = true
	}
	inside := err != nil || !zone.Public(ip)
	top := false
	for _, r := range records {
		if r.Name == zone.Top && r.Type == "A" {
			top = top || out[r.Data]
			if inside {
				out[r.Data], top = true, true
			}
		}
	}
	for _, r := range records {
		if top && r.Name == zone.Top && r.Type == "AAAA" {
			out[r.Data] = true
		}
	}
	return out
}

func (p *maker) rest() {
	texts := map[string]string{
		"mm": "Mailing lists. There are none here: use a service for them.", "ccs": "Calendars and contacts. There are none here: save them from cPanel as files.",
		"httpfiles":      "Settings of the web server that somebody made for this account. Look at them, and make rules for the site instead.",
		"dnssec_keys":    "Keys of DNSSEC. The name servers here make their own: change the DS record at the registrar when the domain comes here.",
		"resellerconfig": "Settings of a reseller. There are no resellers here yet: the account comes as one project.",
	}
	for _, it := range p.m.Items {
		if why := texts[it.Name]; why != "" && it.Bytes > 0 {
			p.line(Other, Stays, it.Name, "%s", why)
		}
	}
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// limits says what the project's plan is too small for.
func (p *maker) limits() {
	domains, boxes := 0, 0
	for _, d := range p.Mail {
		boxes += len(d.Boxes)
	}
	for _, s := range p.Sites {
		for _, d := range s.Domains {
			if !slices.Contains(s.Domains, strings.TrimPrefix(d, "www.")) || !strings.HasPrefix(d, "www.") {
				domains++
			}
		}
	}
	for _, x := range []struct {
		part Part
		has  int
		one  string
		many string
	}{
		{Sites, len(p.Sites), "site", "sites"},
		{DNS, domains, "domain", "domains"},
		{Databases, len(p.Databases), "database", "databases"},
		{Jobs, len(p.Jobs), "scheduled job", "scheduled jobs"},
		{MailDomains, len(p.Mail), "domain with mail", "domains with mail"},
		{Mail, boxes, "mailbox", "mailboxes"},
	} {
		if most, limited := p.f.Limits[x.part]; limited && uint64(x.has) > most { //nolint:gosec // a count
			larger := "Choose a larger plan."
			switch {
			case p.f.Customer && (x.part == Sites || x.part == DNS):
				larger = "Leave out what you no longer need, or ask your host for a larger one."
			case p.f.Customer:
				larger = "Ask your host for a larger one."
			}
			p.line(Account, Decide, p.f.PlanName, "The plan has room for %s, and the account has %d. %s", counted(int(min(most, 1<<30)), x.one, x.many), x.has, larger)
		}
	}
	if p.f.Disk > 0 && p.Bytes > p.f.Disk {
		larger := "Choose a larger plan."
		if p.f.Customer {
			larger = "Ask your host for a larger one."
		}
		p.line(Account, Decide, p.f.PlanName, "The plan has %d MB of disk space, and the account takes %d MB. %s", p.f.Disk>>20, p.Bytes>>20, larger)
	}
}

// Check reports why a move cannot begin with a plan.
func (p *Plan) Check() error {
	if p.Undecided() {
		return errors.New("something is still to be decided")
	}
	return nil
}
