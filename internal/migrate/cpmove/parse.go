// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// finish parses the metadata gathered during the pass and completes the
// manifest. Only a missing or unusable account file is an error; a broken
// item becomes a warning.
func (s *scanner) finish() (*Manifest, error) {
	m := s.m
	if s.account == nil {
		return nil, fmt.Errorf("%w: no account file (cp/USER)", ErrFormat)
	}
	kv := keyValues(s.account)
	if err := s.parseAccount(kv); err != nil {
		return nil, err
	}
	s.parseDomains(kv)
	s.parseZones()
	s.parseMail()
	s.parseDatabases()
	s.parseTLS()
	s.parseFTP()
	m.CronJobs = countLines(s.crontab, isCronJob)
	m.DKIM = slices.DeleteFunc(m.DKIM, func(d string) bool { return !validDomain(d) })
	slices.Sort(m.DKIM)
	m.DKIM = slices.Compact(m.DKIM)

	var unknown []string
	for _, name := range slices.Sorted(maps.Keys(s.items)) {
		it := s.items[name]
		m.Items = append(m.Items, *it)
		if it.Use == UseUnknown {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		s.warn("the archive has items that we do not know: %s", strings.Join(clipList(unknown, 10), ", "))
	}
	m.Warnings = s.warnings
	if s.dropped > 0 {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%d more warnings are not shown", s.dropped))
	}
	m.empty()
	return m, nil
}

// empty replaces nil lists with empty ones, so that JSON shows [] for
// "none" in every list.
func (m *Manifest) empty() {
	orEmpty(&m.Domains)
	orEmpty(&m.Zones)
	orEmpty(&m.Mail.Accounts)
	orEmpty(&m.Mail.Forwarders)
	orEmpty(&m.Mail.DomainAliases)
	orEmpty(&m.Mail.FilterDomains)
	orEmpty(&m.Databases.MySQL)
	orEmpty(&m.Databases.PostgreSQL)
	orEmpty(&m.Databases.Users)
	orEmpty(&m.TLS)
	orEmpty(&m.FTP)
	orEmpty(&m.DKIM)
	orEmpty(&m.Items)
	orEmpty(&m.Warnings)
}

func orEmpty[T any](p *[]T) {
	if *p == nil {
		*p = []T{}
	}
}

// keyValues reads KEY=VALUE lines, as in the account file.
func keyValues(b []byte) map[string]string {
	kv := map[string]string{}
	for l := range strings.SplitSeq(string(b), "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.HasPrefix(l, "#") {
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && k != "" {
			kv[k] = v
		}
	}
	return kv
}

// firstLine returns the first line of b, without spaces around it.
func firstLine(b []byte) string {
	l, _, _ := bytes.Cut(b, []byte("\n"))
	return strings.TrimSpace(string(l))
}

func (s *scanner) parseAccount(kv map[string]string) error {
	a := &s.m.Account
	a.User = kv["USER"]
	if a.User == "" {
		a.User = s.accountFile
	}
	if !validUser(a.User) {
		return fmt.Errorf("%w: the account name %q is not valid", ErrFormat, clip(a.User, 64))
	}
	if s.accountFile != a.User {
		s.warn("the account file is cp/%s but names the account %s", clip(s.accountFile, 64), a.User)
	}
	a.Plan = clip(kv["PLAN"], 128)
	a.Owner = clip(kv["OWNER"], 64)
	a.Theme = clip(kv["RS"], 64)
	s.m.Mail.Format = strings.ToLower(clip(cmp(strings.TrimSpace(kv["MAILBOX_FORMAT"]), "maildir"), 32))
	a.Locale = clip(cmp(kv["LOCALE"], kv["LANG"]), 32)
	if e := strings.TrimSpace(kv["CONTACTEMAIL"]); e != "" {
		if validAddress(e) {
			a.ContactEmail = strings.ToLower(e)
		} else {
			s.warn("the contact address in the account file is not valid; it is ignored")
		}
	}
	if ip := strings.TrimSpace(kv["IP"]); ip != "" {
		if addr, err := netip.ParseAddr(ip); err == nil {
			a.IP = addr.String()
		} else {
			s.warn("the IP address in the account file is not valid; it is ignored")
		}
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(kv["STARTDATE"]), 10, 64); err == nil && n > 0 {
		a.Created = time.Unix(n, 0).UTC()
	}
	a.Suspended = strings.TrimSpace(kv["SUSPENDED"]) == "1"

	if b := s.small["version"]; b != nil {
		s.m.Version = clip(firstLine(b), 128)
	}
	if b := s.small["shell"]; b != nil {
		if sh := firstLine(b); path.IsAbs(sh) && path.Clean(sh) == sh {
			a.Shell = clip(sh, 256)
		} else if sh != "" {
			s.warn("the shell file does not name a program; it is ignored")
		}
	}
	if b := s.small["quota"]; b != nil {
		switch q := firstLine(b); q {
		case "", "0", "unlimited":
		default:
			n, err := strconv.ParseInt(q, 10, 64)
			if err != nil || n < 0 || n > 1<<50 {
				s.warn("the quota file does not hold a size; it is ignored")
			} else {
				a.QuotaBytes = quotaBytes(n)
			}
		}
	}
	if b := s.small["shadow"]; b != nil {
		a.PasswordScheme = HashScheme(firstLine(b))
	}
	return nil
}

// quotaBytes reads the number in the quota file. cPanel's documentation says
// that it is in bytes ("Backup Tarball Contents"), and older archives seem to
// have it in MiB. Nobody has a limit below 1 MiB, or of more than 1 TiB
// written in MiB, so the size of the number tells which it is.
func quotaBytes(n int64) int64 {
	if n <= 1<<20 {
		return n << 20
	}
	return n
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

type userdataMain struct {
	MainDomain    string            `yaml:"main_domain"`
	AddonDomains  map[string]string `yaml:"addon_domains"`
	ParkedDomains []string          `yaml:"parked_domains"`
	SubDomains    []string          `yaml:"sub_domains"`
}

type userdataDomain struct {
	DocumentRoot string `yaml:"documentroot"`
	PHPVersion   string `yaml:"phpversion"`
	ServerAlias  string `yaml:"serveralias"`
	HomeDir      string `yaml:"homedir"`
}

// decodeYAML decodes b into v. A value of the wrong type in one field is
// reported but leaves the other fields decoded; any other error leaves v
// unusable.
func decodeYAML(b []byte, v any) (partial, ok bool, err error) {
	err = yaml.Unmarshal(b, v)
	var te *yaml.TypeError
	switch {
	case err == nil:
		return false, true, nil
	case errors.As(err, &te):
		return true, true, err
	default:
		return false, false, err
	}
}

func (s *scanner) userdata(name string) (userdataDomain, bool) {
	var d userdataDomain
	b, found := s.udDomains[name]
	if !found {
		b, found = s.udDomains[strings.Replace(name, "*.", "_wildcard_.", 1)]
	}
	if !found || b == nil {
		return d, false
	}
	if _, ok, err := decodeYAML(b, &d); err != nil {
		s.warn("userdata/%s: %v", name, clipErr(err))
		if !ok {
			return userdataDomain{}, false
		}
	}
	return d, true
}

func (s *scanner) parseDomains(kv map[string]string) {
	m := s.m
	var ud userdataMain
	haveMain := false
	if s.udMain != nil {
		_, ok, err := decodeYAML(s.udMain, &ud)
		if err != nil {
			s.warn("userdata/main: %v", clipErr(err))
		}
		haveMain = ok && ud.MainDomain != ""
	}
	if !haveMain {
		s.warn("userdata/main is missing or unreadable; the domains come from the account file")
		ud = userdataMain{MainDomain: kv["DNS"]}
	}

	// Find the home directory first: document roots are made relative to it.
	mainName := strings.ToLower(strings.TrimSpace(ud.MainDomain))
	mainUD, _ := s.userdata(mainName)
	m.Account.HomePath = s.homePath(mainUD.HomeDir)

	seen := map[string]bool{}
	add := func(name string, kind DomainKind) (*Domain, bool) {
		name = strings.ToLower(strings.TrimSpace(name))
		if !validDomain(name) {
			s.warn("the %s domain %q is not a valid domain name; it is ignored", kind, clip(name, 64))
			return nil, false
		}
		if seen[name] {
			return nil, false
		}
		seen[name] = true
		m.Domains = append(m.Domains, Domain{Name: name, Kind: kind})
		return &m.Domains[len(m.Domains)-1], true
	}

	if d, ok := add(mainName, DomainMain); ok {
		s.site(d, d.Name)
	}
	vias := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(ud.AddonDomains)) {
		via := strings.ToLower(strings.TrimSpace(ud.AddonDomains[name]))
		d, ok := add(name, DomainAddon)
		if !ok {
			continue
		}
		if validDomain(via) {
			d.Via = via
			vias[via] = true
			s.site(d, via)
		} else {
			s.warn("the addon domain %s has no valid subdomain; its settings are unknown", d.Name)
		}
	}
	for _, name := range slices.Sorted(slices.Values(ud.ParkedDomains)) {
		add(name, DomainParked)
	}
	for _, name := range slices.Sorted(slices.Values(ud.SubDomains)) {
		if vias[strings.ToLower(name)] {
			continue // the subdomain that an addon domain is attached to
		}
		if d, ok := add(name, DomainSub); ok {
			s.site(d, d.Name)
		}
	}
	// The account file lists the main, addon and parked domains as DNS,
	// DNS1, DNS2 and so on.
	for _, k := range slices.Sorted(maps.Keys(kv)) {
		if n, ok := strings.CutPrefix(k, "DNS"); ok && (n == "" || isDigits(n)) {
			name := strings.ToLower(strings.TrimSpace(kv[k]))
			if !seen[name] && name != "" {
				if haveMain {
					s.warn("the account file lists %s, which the userdata does not", clip(name, 64))
				}
				add(name, DomainOther)
			}
		}
	}
	if haveMain && mainName != strings.ToLower(strings.TrimSpace(kv["DNS"])) {
		s.warn("the account file and the userdata name different main domains")
	}

	order := map[DomainKind]int{DomainMain: 0, DomainAddon: 1, DomainParked: 2, DomainSub: 3, DomainOther: 4}
	slices.SortStableFunc(m.Domains, func(a, b Domain) int {
		if c := order[a.Kind] - order[b.Kind]; c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	for i := range m.Domains {
		m.Domains[i].Aliases = s.aliases(m.Domains[i], seen)
	}
}

// homePath returns the account's home directory on the source server: the
// first line of homedir_paths, else the main domain's userdata, else
// /home/USER.
func (s *scanner) homePath(fromUserdata string) string {
	for _, p := range []string{firstLine(s.small["homedir_paths"]), strings.TrimSpace(fromUserdata)} {
		if p != "" && path.IsAbs(p) && path.Clean(p) == p && p != "/" && !strings.ContainsFunc(p, unicode.IsControl) {
			return clip(p, 1024)
		}
	}
	return "/home/" + s.m.Account.User
}

// site fills in a domain's web settings from the userdata file of name.
func (s *scanner) site(d *Domain, name string) {
	u, ok := s.userdata(name)
	if !ok {
		s.warn("%s has no userdata; its document root is unknown", d.Name)
		return
	}
	if _, ssl := s.udDomains[name+"_SSL"]; ssl {
		d.TLS = true
	}
	if u.DocumentRoot != "" {
		if rel, ok := relHome(s.m.Account.HomePath, u.DocumentRoot); ok {
			d.DocumentRoot = rel
		} else {
			s.warn("the document root of %s is outside the home directory; it is not imported", d.Name)
		}
	}
	if v := strings.TrimSpace(u.PHPVersion); v != "" {
		if isToken(v, 32) {
			d.PHPVersion = v
		} else {
			s.warn("the PHP version of %s is not valid; it is ignored", d.Name)
		}
	}
	d.Aliases = strings.Fields(u.ServerAlias) // filtered by aliases, once every domain is known
}

// aliases returns the valid host names of a site other than its own name,
// the account's other domains and an addon domain's subdomain, each with
// its www name.
func (s *scanner) aliases(d Domain, domains map[string]bool) []string {
	var out []string
	for _, a := range d.Aliases {
		a = strings.ToLower(a)
		bare := strings.TrimPrefix(a, "www.")
		other := domains[a] || bare != d.Name && domains[bare] || d.Via != "" && bare == d.Via
		if a == d.Name || other || !validDomain(a) {
			continue
		}
		out = append(out, a)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *scanner) parseZones() {
	for _, name := range slices.Sorted(maps.Keys(s.zones)) {
		b := s.zones[name]
		d := strings.ToLower(strings.Replace(name, "_wildcard_.", "*.", 1))
		if !validDomain(d) || strings.HasPrefix(d, "*.") {
			s.warn("dnszones/%s.db is not named after a domain; it is ignored", clip(name, 64))
			continue
		}
		if b == nil {
			continue // too large: already warned
		}
		z := Zone{Domain: d, Bytes: int64(len(b)), SOA: hasSOA(b)}
		if !z.SOA {
			s.warn("dnszones/%s.db has no SOA record", d)
		}
		s.m.Zones = append(s.m.Zones, z)
	}
}

// hasSOA reports whether a zone file has an SOA record. It is a light
// check: the zone is parsed when it is imported.
func hasSOA(b []byte) bool {
	for l := range strings.SplitSeq(string(b), "\n") {
		l, _, _ = strings.Cut(l, ";")
		if slices.Contains(strings.Fields(strings.ToUpper(l)), "SOA") {
			return true
		}
	}
	return false
}

func (s *scanner) parseMail() {
	m := s.m
	known := map[string]bool{}
	for _, d := range m.Domains {
		known[d.Name] = true
	}
	used := map[string]bool{}
	for _, dom := range slices.Sorted(maps.Keys(s.mailEtc)) {
		e := s.mailEtc[dom]
		d := strings.ToLower(dom)
		if !validDomain(d) {
			s.warn("homedir/etc/%s is not named after a domain; it is ignored", clip(dom, 64))
			continue
		}
		if !known[d] {
			s.warn("homedir/etc/%s holds mail accounts for a domain the account does not have", d)
		}
		hashes := fields(e.shadow, 2)
		quotas := fields(e.quota, 2)
		locals := fields(e.passwd, 1)
		if e.passwd == nil {
			locals = hashes
		}
		for _, local := range slices.Sorted(maps.Keys(locals)) {
			if !validLocal(local) {
				s.warn("homedir/etc/%s/passwd has an address that is not valid; it is ignored", d)
				continue
			}
			a := MailAccount{Address: strings.ToLower(local) + "@" + d, PasswordScheme: "none"}
			if h, ok := hashes[local]; ok {
				hash := s.unlocked(h[1])
				a.PasswordScheme = HashScheme(hash)
				s.secrets[a.Address] = []byte(hash)
			}
			if q, ok := quotas[local]; ok {
				if n, err := strconv.ParseInt(strings.TrimSpace(q[1]), 10, 64); err == nil && n > 0 {
					a.QuotaBytes = n
				}
			}
			key := dom + "/" + local
			if mb := s.mailboxes[key]; mb != nil {
				a.MailboxBytes, a.MailboxFiles, a.Messages = mb.bytes, mb.files, mb.messages
				used[key] = true
			}
			m.Mail.Accounts = append(m.Mail.Accounts, a)
		}
	}
	if n := len(s.mailboxes) - len(used); n > 0 {
		s.warn("%d mailboxes in homedir/mail have no mail account; they are not imported", n)
	}
	slices.SortFunc(m.Mail.Accounts, func(a, b MailAccount) int { return strings.Compare(a.Address, b.Address) })

	autoresponders := maps.Clone(s.autorespond)
	for _, dom := range slices.Sorted(maps.Keys(s.valiases)) {
		d := strings.ToLower(dom)
		if !validDomain(d) {
			s.warn("va/%s is not named after a domain; it is ignored", clip(dom, 64))
			continue
		}
		for l := range strings.SplitSeq(string(s.valiases[dom]), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				s.warn("va/%s has a line that is not a forwarder; it is ignored", d)
				continue
			}
			from := strings.ToLower(strings.TrimSpace(k))
			switch {
			case from == "*":
				from = "*@" + d
			case !strings.Contains(from, "@"):
				from += "@" + d
			}
			if !strings.HasPrefix(from, "*@") && !validAddress(from) {
				s.warn("va/%s has a forwarder for an address that is not valid; it is ignored", d)
				continue
			}
			f := Forwarder{From: from, To: destinations(v)}
			for _, t := range f.To {
				if t.Kind == DestAutorespond && t.Value != "" {
					autoresponders[t.Value] = true
				}
			}
			m.Mail.Forwarders = append(m.Mail.Forwarders, f)
		}
	}
	m.Mail.Autoresponders = len(autoresponders)
	slices.SortStableFunc(m.Mail.Forwarders, func(a, b Forwarder) int { return strings.Compare(a.From, b.From) })

	for _, dom := range slices.Sorted(maps.Keys(s.vdomains)) {
		for l := range strings.SplitSeq(string(s.vdomains[dom]), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
			if !ok {
				continue
			}
			from, to := strings.ToLower(strings.TrimSpace(k)), strings.ToLower(strings.TrimSpace(v))
			if !validDomain(from) || !validDomain(to) {
				s.warn("vad/%s has a domain alias that is not valid; it is ignored", clip(dom, 64))
				continue
			}
			m.Mail.DomainAliases = append(m.Mail.DomainAliases, DomainAlias{From: from, To: to})
		}
	}
	slices.SortFunc(m.Mail.DomainAliases, func(a, b DomainAlias) int { return strings.Compare(a.From, b.From) })

	var filters []string
	for _, d := range m.Mail.FilterDomains {
		if d = strings.ToLower(d); validDomain(d) {
			filters = append(filters, d)
		}
	}
	slices.Sort(filters)
	m.Mail.FilterDomains = slices.Compact(filters)
}

// fields reads colon-separated lines, as in passwd, shadow and quota files,
// and returns those with at least n+1 fields by their first field.
func fields(b []byte, n int) map[string][]string {
	out := map[string][]string{}
	for l := range strings.SplitSeq(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) >= n && f[0] != "" {
			out[f[0]] = f
		}
	}
	return out
}

// destinations classifies the destinations of a forwarder line. It keeps
// no program arguments: they can hold secrets.
func destinations(v string) []Destination {
	v = strings.TrimSpace(v)
	for _, p := range []string{":fail:", ":defer:"} {
		if msg, ok := strings.CutPrefix(v, p); ok {
			return []Destination{{Kind: DestFail, Value: clip(strings.Trim(strings.TrimSpace(msg), `"`), 256)}}
		}
	}
	var out []Destination
	for _, d := range splitQuoted(v) {
		d = strings.TrimSpace(strings.Trim(strings.TrimSpace(d), `"`))
		switch {
		case d == "":
		case d == ":blackhole:":
			out = append(out, Destination{Kind: DestBlackhole})
		case strings.HasPrefix(d, ":fail:"), strings.HasPrefix(d, ":defer:"):
			out = append(out, Destination{Kind: DestFail})
		case strings.HasPrefix(d, "|"):
			args := strings.Fields(strings.TrimPrefix(d, "|"))
			switch {
			case len(args) == 0:
			case path.Base(args[0]) == "autorespond":
				dest := Destination{Kind: DestAutorespond}
				if len(args) > 1 && validAddress(args[1]) {
					dest.Value = strings.ToLower(args[1])
				}
				out = append(out, dest)
			default:
				out = append(out, Destination{Kind: DestPipe, Value: clip(args[0], 256)})
			}
		case strings.HasPrefix(d, "/"):
			out = append(out, Destination{Kind: DestFile, Value: clip(d, 256)})
		case validAddress(d):
			out = append(out, Destination{Kind: DestAddress, Value: strings.ToLower(d)})
		case validUser(d):
			out = append(out, Destination{Kind: DestLocal, Value: d})
		default:
			out = append(out, Destination{Kind: DestAddress, Value: clip(d, 256)})
		}
	}
	return out
}

// splitQuoted splits v at commas outside double quotes.
func splitQuoted(v string) []string {
	var out []string
	quoted, start := false, 0
	for i := range len(v) {
		switch v[i] {
		case '"':
			quoted = !quoted
		case ',':
			if !quoted {
				out = append(out, v[start:i])
				start = i + 1
			}
		}
	}
	return append(out, v[start:])
}

func (s *scanner) parseDatabases() {
	m := s.m
	clean := func(dbs []Database, dir string) []Database {
		var out []Database
		for _, d := range dbs {
			if d.Name == "" || strings.ContainsFunc(d.Name, unicode.IsControl) || len(d.Name) > 128 {
				s.warn("%s/ has a dump that is not named after a database; it is ignored", dir)
				continue
			}
			out = append(out, d)
		}
		slices.SortFunc(out, func(a, b Database) int { return strings.Compare(a.Name, b.Name) })
		return out
	}
	m.Databases.MySQL = clean(s.mysql, "mysql")
	m.Databases.PostgreSQL = clean(s.pgsql, "psql")
	if s.grants != nil {
		s.parseGrants()
	}
}

func (s *scanner) parseTLS() {
	for _, name := range slices.Sorted(maps.Keys(s.certs)) {
		b := s.certs[name]
		d := strings.ToLower(strings.Replace(name, "_wildcard_.", "*.", 1))
		if !validDomain(d) {
			s.warn("apache_tls/%s is not named after a domain; it is ignored", clip(name, 64))
			continue
		}
		if b == nil {
			continue
		}
		t := TLS{Domain: d}
		var leaf *x509.Certificate
		for rest := b; ; {
			var blk *pem.Block
			blk, rest = pem.Decode(rest)
			if blk == nil {
				break
			}
			switch {
			case blk.Type == "CERTIFICATE":
				t.Certificates++
				if leaf == nil {
					c, err := x509.ParseCertificate(blk.Bytes)
					if err != nil {
						s.warn("apache_tls/%s: the first certificate cannot be read: %v", d, clipErr(err))
						break
					}
					leaf = c
				}
			case strings.HasSuffix(blk.Type, "PRIVATE KEY"):
				t.Key = true
			}
		}
		if leaf == nil {
			s.warn("apache_tls/%s holds no certificate; it is ignored", d)
			continue
		}
		t.Names = certNames(leaf)
		t.NotAfter = leaf.NotAfter.UTC()
		t.Issuer = clip(cmp(leaf.Issuer.CommonName, strings.Join(leaf.Issuer.Organization, ", ")), 256)
		// CheckSignatureFrom would also require the CA flag, which most
		// self-signed server certificates lack.
		t.SelfSigned = bytes.Equal(leaf.RawIssuer, leaf.RawSubject) &&
			leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
		if err := leaf.VerifyHostname(strings.TrimPrefix(d, "*.")); err != nil && !strings.HasPrefix(d, "*.") {
			s.warn("apache_tls/%s: the certificate does not cover %s", d, d)
		}
		if !t.Key {
			s.warn("apache_tls/%s has no private key", d)
		}
		s.m.TLS = append(s.m.TLS, t)
	}
}

func certNames(c *x509.Certificate) []string {
	var names []string
	for _, n := range c.DNSNames {
		if n = strings.ToLower(n); validDomain(n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		if n := strings.ToLower(c.Subject.CommonName); validDomain(n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return clipList(slices.Compact(names), 100)
}

// ftpSecret comes before the login of an FTP account whose secret is kept: a mailbox may
// have the same name.
const ftpSecret = "ftp\x00"

func (s *scanner) parseFTP() {
	user := s.m.Account.User
	for l := range strings.SplitSeq(string(s.ftp), "\n") {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) < 6 || f[0] == "" {
			continue
		}
		login := f[0]
		if login == user+"_logs" {
			continue // cPanel's login for the access logs, which are not imported
		}
		if !isToken(strings.ReplaceAll(login, "@", ""), 255) {
			s.warn("proftpdpasswd has a login that is not valid; it is ignored")
			continue
		}
		hash := s.unlocked(f[1])
		a := FTPAccount{Login: login, PasswordScheme: HashScheme(hash), Main: login == user}
		if rel, ok := relHome(s.m.Account.HomePath, f[5]); ok {
			a.Home = rel
		} else {
			s.warn("the FTP login %s has a directory outside the home directory; it is not imported", login)
			continue
		}
		if _, twice := s.secrets[ftpSecret+login]; !twice {
			s.secrets[ftpSecret+login] = []byte(hash)
		}
		s.m.FTP = append(s.m.FTP, a)
	}
	slices.SortFunc(s.m.FTP, func(a, b FTPAccount) int { return strings.Compare(a.Login, b.Login) })
	s.m.FTP = slices.CompactFunc(s.m.FTP, func(a, b FTPAccount) bool { return a.Login == b.Login })
}

// JobMark stands before each line of a crontab that Innkeeper stopped on the old server for
// the last copy of the account (ADR-0064). They are its jobs all the same.
const JobMark = "#innkeeper# "

func running(crontab []byte) []byte {
	return bytes.TrimPrefix(bytes.ReplaceAll(append([]byte("\n"), crontab...), []byte("\n"+JobMark), []byte("\n")), []byte("\n"))
}

// unlocked is a password's hash without what cPanel writes before it as long as the whole account is suspended
// ("What Happens When You Suspend an Account"). In others, somebody has locked just this one.
func (s *scanner) unlocked(hash string) string {
	hash = strings.TrimSpace(hash)
	if !s.m.Account.Suspended {
		return hash
	}
	for _, lock := range []string{"*LOCKED*", "!!"} {
		if h, ok := strings.CutPrefix(hash, lock); ok && h != "" {
			return h
		}
	}
	return hash
}

// isCronJob reports whether a crontab line is a job, not a variable.
func isCronJob(l string) bool {
	c := l[0]
	return c == '@' || c == '*' || c >= '0' && c <= '9'
}

// HashScheme names the scheme of a password hash, as found in shadow,
// passwd-style and MySQL files, without keeping the hash:
// sha512-crypt, sha256-crypt, md5-crypt, yescrypt, bcrypt, des-crypt,
// mysql-native, caching-sha2, locked, none or unknown.
func HashScheme(h string) string {
	h = strings.TrimSpace(h)
	switch {
	case h == "":
		return "none"
	case len(h) == 41 && h[0] == '*' && isHex(h[1:]):
		return "mysql-native"
	case h[0] == '!' || h[0] == '*':
		return "locked"
	case strings.HasPrefix(h, "$6$"):
		return "sha512-crypt"
	case strings.HasPrefix(h, "$5$"):
		return "sha256-crypt"
	case strings.HasPrefix(h, "$1$"):
		return "md5-crypt"
	case strings.HasPrefix(h, "$y$"):
		return "yescrypt"
	case strings.HasPrefix(h, "$2a$"), strings.HasPrefix(h, "$2b$"), strings.HasPrefix(h, "$2y$"):
		return "bcrypt"
	case strings.HasPrefix(h, "$A$"):
		return "caching-sha2"
	case len(h) == 13 && strings.Trim(h, "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == "":
		return "des-crypt"
	default:
		return "unknown"
	}
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return s != ""
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// validUser reports whether u is a plausible cPanel account or system user
// name. Innkeeper applies its own rules when it creates the account.
func validUser(u string) bool {
	if u == "" || len(u) > 32 || u[0] < 'a' || u[0] > 'z' {
		return false
	}
	for _, c := range []byte(u) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// validDomain reports whether d is a lower-case host name with at least two
// labels, optionally a wildcard ("*.example.com").
func validDomain(d string) bool {
	d = strings.TrimPrefix(d, "*.")
	if len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	labels := strings.Split(d, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range []byte(l) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return !isDigits(labels[len(labels)-1])
}

// isUserdataDomain reports whether a file in userdata/ describes a domain:
// DOMAIN or DOMAIN_SSL, not a cache.
func isUserdataDomain(n string) bool {
	if strings.HasSuffix(n, ".cache") || strings.HasSuffix(n, ".json") || strings.HasSuffix(n, ".yaml") {
		return false
	}
	n = strings.TrimSuffix(n, "_SSL")
	return validDomain(strings.Replace(n, "_wildcard_.", "*.", 1))
}

// validLocal reports whether l is a plausible local part of an address.
func validLocal(l string) bool {
	if l == "" || len(l) > 64 || l[0] == '.' || l[len(l)-1] == '.' {
		return false
	}
	for _, c := range []byte(l) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"(),:;<>@[\]`, c) >= 0 {
			return false
		}
	}
	return true
}

func validAddress(a string) bool {
	local, dom, ok := strings.Cut(a, "@")
	return ok && len(a) <= 254 && validLocal(local) && validDomain(strings.ToLower(dom))
}

// isToken reports whether v is printable, without spaces, and at most n
// bytes long.
func isToken(v string, n int) bool {
	return v != "" && len(v) <= n && !strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r) || r == '/'
	})
}

// relHome returns p relative to the home directory, or false when p is
// outside it.
func relHome(home, p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsFunc(p, unicode.IsControl) {
		return "", false
	}
	if !path.IsAbs(p) {
		p = home + "/" + p
	}
	p = path.Clean(p)
	if p == home {
		return ".", true
	}
	if rel, ok := strings.CutPrefix(p, home+"/"); ok {
		return rel, true
	}
	return "", false
}

// printable replaces the characters of v that a terminal would not show
// as themselves (control, format and invalid characters, and line breaks)
// with "?".
func printable(v string) string {
	return strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, v)
}

// clip returns v printable, on one line, and at most n bytes long.
func clip(v string, n int) string {
	v = printable(strings.TrimSpace(v))
	if len(v) <= n {
		return v
	}
	for n > 0 && !utf8Start(v[n]) {
		n--
	}
	return v[:n]
}

func utf8Start(b byte) bool { return b&0xc0 != 0x80 }

func clipErr(err error) string { return clip(err.Error(), 200) }

// clipList returns at most n items of l, with a count of the rest.
func clipList(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(slices.Clone(l[:n]), fmt.Sprintf("and %d more", len(l)-n))
}
