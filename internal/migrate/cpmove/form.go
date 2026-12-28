// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yacineoualid/innkeeper/internal/migrate/form"
)

// Describe reads the archive to the end, as Read does, and says besides in
// which form everything is that an import needs, now or later (ADR-0059).
// The data is there even if the archive cannot be read: then it shows where.
func (a *Archive) Describe(lim Limits) (*Manifest, *form.Data, error) {
	f := &former{d: form.NewData(), held: map[string][]byte{}, lim: lim.withDefaults()}
	m, err := a.read(lim, f)
	f.finish(a, m, err)
	return m, f.d, err
}

// former gathers the form of one archive. What has to be read as a whole is
// held until the end, because only the account's file says whose it is.
type former struct {
	d       *form.Data
	lim     Limits
	held    map[string][]byte
	total   int64
	files   map[string]*tar.Header // what see was told of, by path, outside the home
	home    map[string]bool        // places in the home that are of interest
	mail    map[string]bool        // the folders of mailboxes
	dumps   []dump
	configs []directives
	sites   map[string]bool
}

type dump struct {
	place, value string
	who          bool // value is the name of a user
}

type directives struct{ place, name, value string }

// mailStore are the files that Dovecot keeps beside the messages, and its
// files with messages of the kind mdbox.
var mailStore = regexp.MustCompile(`^(maildirsize|subscriptions|dovecot.*|m\.[0-9]+)$`)

// siteFiles are the files that say which program a site is.
var siteFiles = map[string]bool{
	"wp-config.php": true, "configuration.php": true, "artisan": true, "composer.json": true, "package.json": true,
	"manage.py": true, "passenger_wsgi.py": true, ".env": true, "settings.php": true, "config.php": true,
}

func (f *former) see(rel string, h *tar.Header) {
	if f.files == nil {
		f.files, f.home, f.mail, f.sites = map[string]*tar.Header{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	parts := strings.Split(rel, "/")
	if parts[0] != "homedir" {
		if len(parts) <= 4 && len(f.files) < 100_000 {
			c := *h
			c.Name, c.Linkname = "", ""
			f.files[rel] = &c
		}
		return
	}
	if len(parts) == 1 {
		return
	}
	dir := h.Typeflag == tar.TypeDir
	switch {
	case len(parts) == 2, len(parts) == 3 && (parts[1] == ".cpanel" || parts[1] == "etc" || parts[1] == "mail"):
		// The files and folders at the top of a home are mostly cPanel's.
		f.home[rel+map[bool]string{true: "/"}[dir]] = true
	case parts[1] == "etc" && len(parts) <= 5:
		f.home[rel+map[bool]string{true: "/"}[dir]] = true
	case parts[1] == "mail" && len(parts) >= 5 && len(parts) <= 7:
		if dir || mailStore.MatchString(parts[len(parts)-1]) {
			f.mail[rel+map[bool]string{true: "/"}[dir]] = true
		}
	}
	if !dir && siteFiles[parts[len(parts)-1]] && len(parts) <= 6 {
		f.sites[parts[len(parts)-1]] = true
	}
}

// file reads what the report needs of a file's content, and hands on what the
// scanner needs.
func (f *former) file(rel string, h *tar.Header, r io.Reader) (io.Reader, error) {
	base := path.Base(rel)
	switch {
	case strings.HasPrefix(rel, "mysql/") && strings.HasSuffix(rel, ".sql"):
		return bytes.NewReader(nil), f.dump(r)
	case strings.HasPrefix(rel, "homedir/") && base == ".htaccess":
		b, err := io.ReadAll(io.LimitReader(r, 256<<10))
		f.directives(".htaccess", b)
		return bytes.NewReader(nil), err
	case strings.HasPrefix(rel, "homedir/") && (base == "php.ini" || base == ".user.ini"):
		b, err := io.ReadAll(io.LimitReader(r, 256<<10))
		f.settings(base, b)
		return bytes.NewReader(nil), err
	case !f.wants(rel) || h.Size > f.lim.MaxMetaFile || f.total+h.Size > f.lim.MaxMetaTotal:
		return r, nil
	}
	b, err := io.ReadAll(r)
	f.total += int64(len(b))
	f.held[rel] = b
	return bytes.NewReader(b), err
}

// wants reports whether a file is held as a whole.
func (f *former) wants(rel string) bool {
	parts := strings.Split(rel, "/")
	switch parts[0] {
	case "homedir":
		switch {
		case len(parts) == 4 && parts[1] == "etc", len(parts) == 5 && parts[1] == "etc" && strings.HasPrefix(parts[4], "filter"):
			return true
		case len(parts) == 3 && parts[1] == ".autorespond":
			return true
		}
		return rel == "homedir/.ssh/authorized_keys"
	case "mysql", "psql", "logs", "mm", "mma", "mms", "ccs", "counters", "bandwidth", "sslcerts", "sslkeys", "ssl", "customizations":
		return strings.HasSuffix(rel, ".create") || rel == "psql/psql_users.sql" || rel == "psql/psql_grants.sql"
	}
	return true
}

func (f *former) finish(a *Archive, m *Manifest, err error) {
	d := f.d
	user, home := "", ""
	for rel := range f.held {
		if u, ok := strings.CutPrefix(rel, "cp/"); ok && !strings.Contains(u, "/") {
			user, home = u, "/home/"+u
		}
	}
	if m != nil {
		user, home = m.Account.User, m.Account.HomePath
		f.names(m)
	}
	d.Owner(user, home)
	f.namesIn()

	kind := map[Kind]string{KindGzip: "one file, gzip", KindPlain: "one file, not compressed", KindFolder: "a folder"}[a.Kind]
	if a.Parts > 0 {
		kind = strings.Replace(kind, "one file", "files in parts", 1)
	}
	d.Saw(form.Place("the archive"), kind)
	switch {
	case err == nil:
		d.Saw(form.Place("the archive, read"), "yes")
	case errors.Is(err, ErrUnsafe):
		d.Saw(form.Place("the archive, read"), "refused as not safe")
	case errors.Is(err, ErrLimit):
		d.Saw(form.Place("the archive, read"), "refused as too large")
	default:
		d.Saw(form.Place("the archive, read"), "refused as not cPanel's, or damaged")
	}

	f.archiveNames()
	f.homeNames()
	for _, rel := range slices.Sorted(maps.Keys(f.held)) {
		f.content(rel, f.held[rel])
	}
	for _, x := range f.dumps {
		if x.who {
			x.value = whoMade(x.value, user)
		}
		d.Saw(x.place, x.value)
	}
	for _, x := range f.configs {
		p := form.Place(x.place, d.Key(x.name))
		if x.value == "" {
			d.Saw(p, "")
			continue
		}
		d.Value(p, x.value)
	}
	for s := range f.sites {
		d.Saw(form.Place("files of sites", s), "")
	}
}

// names tells the report of every name in the manifest.
func (f *former) names(m *Manifest) {
	d := f.d
	for _, v := range []string{m.Account.Plan, m.Account.Owner, m.Account.ContactEmail} {
		d.Name(v)
	}
	for _, x := range m.Domains {
		d.Name(x.Name)
		d.Name(x.DocumentRoot)
	}
	for _, x := range m.Mail.Accounts {
		d.Name(x.Address)
	}
	for _, x := range m.Mail.Forwarders {
		d.Name(x.From)
		for _, t := range x.To {
			if t.Kind == DestAddress || t.Kind == DestLocal {
				d.Name(t.Value)
			}
		}
	}
	for _, x := range append(slices.Clone(m.Databases.MySQL), m.Databases.PostgreSQL...) {
		d.Name(x.Name)
	}
	for _, x := range m.Databases.Users {
		d.Name(x.Name)
	}
	for _, x := range m.FTP {
		d.Name(x.Login)
	}
}

// namesIn finds names where the manifest has none, such as in an archive that
// could not be read.
func (f *former) namesIn() {
	for rel, b := range f.held {
		parts := strings.Split(rel, "/")
		switch {
		case parts[0] == "cp":
			kv := keyValues(b)
			for k, v := range kv {
				if strings.HasPrefix(k, "DNS") || k == "USER" || k == "OWNER" || k == "PLAN" || strings.HasPrefix(k, "CONTACT") {
					f.d.Name(v)
				}
			}
		case parts[0] == "homedir" && len(parts) > 3 && parts[1] == "etc":
			f.d.Name(parts[2])
			for l := range fields(b, 1) {
				f.d.Name(l)
			}
		case parts[0] == "userdata" || parts[0] == "dnszones" || parts[0] == "va" || parts[0] == "apache_tls":
			if last := parts[len(parts)-1]; last != "main" {
				f.d.Name(last)
			}
		}
	}
}

// archiveNames describes the names of files outside the home.
func (f *former) archiveNames() {
	d := f.d
	for rel, h := range f.files {
		parts := strings.Split(rel, "/")
		p := []string{"files"}
		for _, x := range parts {
			p = append(p, d.Key(x))
		}
		shape := "file"
		switch h.Typeflag {
		case tar.TypeDir:
			shape = "folder"
		case tar.TypeSymlink, tar.TypeLink:
			shape = "link"
		case tar.TypeReg:
			if h.Size == 0 {
				shape = "empty file"
			}
		}
		d.Saw(form.Place(p...), shape)
	}
}

// homeNames describes the names at the top of the home, and how mail lies.
func (f *former) homeNames() {
	d := f.d
	for rel := range f.home {
		shape := "file"
		if t, ok := strings.CutSuffix(rel, "/"); ok {
			rel, shape = t, "folder"
		}
		p := []string{"home"}
		for _, x := range strings.Split(rel, "/")[1:] {
			p = append(p, d.Key(x))
		}
		d.Saw(form.Place(p...), shape)
	}
	for rel := range f.mail {
		shape := "file"
		if t, ok := strings.CutSuffix(rel, "/"); ok {
			rel, shape = t, "folder"
		}
		parts := strings.Split(rel, "/")
		if d.Key(parts[2]) != "(domain)" {
			continue // a folder of the account's own mailbox
		}
		p := []string{"mailboxes", "(domain)", "(mailbox)"}
		for _, x := range parts[4:] {
			// Folders have the names that people gave them.
			switch {
			case form.Known(x):
				p = append(p, x)
			case strings.HasPrefix(x, ".") && len(p) == 3:
				p = append(p, ".(folder)")
			case mailStore.MatchString(x):
				p = append(p, map[bool]string{true: "dovecot...", false: "m.(number)"}[x[0] == 'd'])
			default:
				p = append(p, "(folder)")
			}
		}
		d.Saw(form.Place(p...), shape)
	}
}

// content describes one file that was held.
func (f *former) content(rel string, b []byte) {
	d := f.d
	parts := strings.Split(rel, "/")
	top := parts[0]
	last := parts[len(parts)-1]
	item := d.Key(top) // an item that we do not know could have anybody's name
	switch {
	case top == "cp" || top == "suspendinfo":
		f.keyValues(top+"/(user)", b)
	case top == "userdata" && last == "main":
		f.yaml("userdata/main", b)
	case top == "userdata" && !strings.HasSuffix(last, ".cache"):
		where := "userdata/(domain)"
		if strings.HasSuffix(last, "_SSL") {
			where += "_SSL"
		} else if !isUserdataDomain(last) {
			where = "userdata/" + map[bool]string{true: last, false: "(another file)"}[form.Known(last)]
		}
		f.yaml(where, b)
	case strings.HasSuffix(last, ".json") || strings.HasSuffix(last, ".yaml"):
		p := item
		if len(parts) > 1 {
			p += "/..." + form.Extension(last)
		}
		f.yaml(p, b)
	case top == "homedir" && len(parts) == 4 && parts[1] == "etc":
		f.colons("mail accounts/"+map[bool]string{true: last, false: "(another file)"}[form.Known(last)], b)
	case top == "homedir" && len(parts) == 5:
		f.keyValues("mailbox/filter", b)
	case rel == "homedir/.ssh/authorized_keys":
		for l := range lines(b) {
			if k, _, _ := strings.Cut(l, " "); strings.HasPrefix(k, "ssh-") || strings.HasPrefix(k, "ecdsa-") || strings.HasPrefix(k, "sk-") {
				d.Saw(form.Place("SSH keys"), "a key")
			} else {
				d.Saw(form.Place("SSH keys"), "options before a key, or something else")
			}
		}
	case top == "homedir": // .autorespond
		f.keyValues("automatic answer"+form.Extension(last), b)
	case top == "va" || top == "vad":
		f.aliases(top+"/(domain)", b)
	case top == "vf":
		f.filterFile(b)
	case top == "cron":
		f.jobs(b)
	case top == "proftpdpasswd" || top == "shadow" || top == "digestshadow":
		f.colons(top, b)
	case top == "dnszones":
		f.zone(b)
	case top == "apache_tls" || top == "domainkeys" || top == "dnssec_keys":
		p := top
		if len(parts) > 2 {
			p += "/" + map[bool]string{true: parts[1], false: "(folder)"}[form.Known(parts[1])]
		}
		f.pems(p, b)
	case top == "mysql.sql" || top == "psql" || strings.HasSuffix(last, ".create"):
		f.statements(map[bool]string{true: item, false: item + "/..." + form.Extension(last)}[len(parts) == 1], b)
	case top == "userconfig" || top == "httpfiles":
		f.directives(top, b)
	case top == "version":
		for l := range lines(b) {
			w := strings.Fields(l)
			if len(w) == 0 {
				continue
			}
			for i, x := range w[:len(w)-1] {
				w[i] = d.Key(strings.TrimRight(x, ":="))
			}
			d.Saw(form.Place("version", strings.Join(w[:len(w)-1], " ")), d.Version(w[len(w)-1]))
		}
	case len(parts) == 1:
		n := 0
		for l := range lines(b) {
			if n++; n > 3 {
				d.Saw(form.Place(item), "more lines")
				break
			}
			if form.Known(top) {
				d.Value(form.Place(item), l)
			} else {
				d.Saw(form.Place(item), "text")
			}
		}
		if n == 0 {
			d.Saw(form.Place(item), "empty")
		}
	}
}

// lines gives the lines of b that are not blank.
func lines(b []byte) func(func(string) bool) {
	return func(yield func(string) bool) {
		for l := range strings.SplitSeq(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" && !yield(l) {
				return
			}
		}
	}
}

func (f *former) keyValues(place string, b []byte) {
	other := false
	for l := range lines(b) {
		if strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			if k, v, ok = strings.Cut(l, ": "); !ok {
				other = true
				continue
			}
		}
		f.d.Value(form.Place(place, f.d.Key(k)), v)
	}
	if other {
		f.d.Saw(form.Place(place), "lines that are no fields")
	}
}

func (f *former) yaml(place string, b []byte) {
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		f.d.Saw(form.Place(place), "neither YAML nor JSON")
		return
	}
	if n.Kind == 0 {
		f.d.Saw(form.Place(place), "empty")
		return
	}
	left := 20_000 // nodes, so that aliases cannot make it endless
	f.node(place, &n, 0, &left)
}

func (f *former) node(place string, n *yaml.Node, depth int, left *int) {
	*left--
	if *left < 0 || depth > 12 {
		f.d.Saw(place, "more than is shown")
		return
	}
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			f.node(place, c, depth+1, left)
		}
	case yaml.MappingNode:
		if len(n.Content) == 0 {
			f.d.Saw(place, "empty")
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			f.node(form.Place(place, f.d.Key(n.Content[i].Value)), n.Content[i+1], depth+1, left)
		}
	case yaml.SequenceNode:
		if len(n.Content) == 0 {
			f.d.Saw(place, "empty")
		}
		for _, c := range n.Content {
			f.node(form.Place(place, "each"), c, depth+1, left)
		}
	case yaml.AliasNode:
		f.d.Saw(place, "an alias")
	default:
		f.d.Value(place, n.Value)
	}
}

// colons describes lines of fields with colons between them. The first field
// is a name.
func (f *former) colons(place string, b []byte) {
	for l := range lines(b) {
		fs := strings.Split(l, ":")
		out := make([]string, len(fs))
		for i, v := range fs {
			switch {
			case i == 0 && len(fs) > 1:
				if out[i] = f.d.Shape(v); out[i] != "address" && out[i] != "(user)" {
					out[i] = "(name)"
				}
			case i == 1 && len(fs) > 2 || len(fs) == 1:
				out[i] = form.Hash(v)
			default:
				out[i] = f.d.Shape(v)
			}
		}
		f.d.Saw(form.Place(place), strings.Join(out, " : "))
	}
}

// aliases describes a file of forwarders.
func (f *former) aliases(place string, b []byte) {
	for l := range lines(b) {
		if strings.HasPrefix(l, "#") {
			f.d.Saw(form.Place(place), "remarks")
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			f.d.Saw(form.Place(place), "lines without a colon")
			continue
		}
		from := "(name)"
		if k = strings.TrimSpace(k); k == "*" {
			from = "*"
		} else if s := f.d.Shape(k); s == "address" || s == "domain" {
			from = s
		}
		var to []string
		for _, t := range destinations(v) {
			s := string(t.Kind)
			if t.Kind == DestAddress {
				s = f.d.Shape(t.Value)
			}
			if t.Kind == DestPipe || t.Kind == DestFile {
				s += ", " + f.d.Shape(t.Value)
			}
			to = append(to, s)
		}
		slices.Sort(to)
		f.d.Saw(form.Place(place, from), strings.Join(slices.Compact(to), " and "))
	}
}

// filterWords are what cPanel's Exim filters are made of.
var filterWords = regexp.MustCompile(`\$[a-z_]+:?|"[^"]*"|[a-z_]+`)

func (f *former) filterFile(b []byte) {
	for l := range lines(b) {
		if strings.HasPrefix(l, "#") {
			f.d.Saw(form.Place("vf/(domain)"), "remarks")
			continue
		}
		first := ""
		for _, w := range filterWords.FindAllString(l, -1) {
			if form.Known(w) {
				first = w
				break
			}
		}
		if first == "" {
			first = "(another line)"
		}
		f.d.Saw(form.Place("vf/(domain)", first), "")
	}
}

var (
	jobTimes = regexp.MustCompile(`^(@[a-z]+|\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+(.*)$`)
	jobName  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)
)

// jobs describes a crontab, without the commands: of those, only which kind
// of program they start.
func (f *former) jobs(b []byte) {
	for l := range lines(b) {
		if strings.HasPrefix(l, "#") {
			continue
		}
		if m := jobName.FindStringSubmatch(l); m != nil {
			f.d.Value(form.Place("jobs", "settings", f.d.Key(m[1])), strings.Trim(m[2], `"'`))
			continue
		}
		m := jobTimes.FindStringSubmatch(l)
		if m == nil {
			f.d.Saw(form.Place("jobs"), "lines that are neither a setting nor a job")
			continue
		}
		when := "five fields"
		if strings.HasPrefix(m[1], "@") {
			when = map[bool]string{true: m[1], false: "(another @)"}[form.Known(m[1])]
		}
		f.d.Saw(form.Place("jobs", "times"), when)
		program := strings.Trim(strings.Fields(m[2] + " ")[0], `"'`)
		if !form.Known(program) {
			program = f.d.Shape(program)
		}
		f.d.Saw(form.Place("jobs", "program"), program)
	}
}

func (f *former) zone(b []byte) {
	for l := range lines(b) {
		l, _, _ = strings.Cut(l, ";")
		w := strings.Fields(strings.ToUpper(l))
		if len(w) == 0 {
			f.d.Saw(form.Place("dnszones/(domain)"), "remarks")
			continue
		}
		kind := ""
		for i, x := range w {
			if i < 4 && form.Known(x) && !digitsOnly(x) && x != "IN" {
				kind = x
				break
			}
		}
		if kind == "" {
			continue // the second line of a record, or a kind that is rare
		}
		how := "with the class IN"
		if !slices.Contains(w[:min(len(w), 4)], "IN") {
			how = "without a class"
		}
		if strings.HasPrefix(kind, "$") {
			how = ""
		}
		f.d.Saw(form.Place("dnszones/(domain)", kind), how)
	}
}

func digitsOnly(s string) bool { return isDigits(s) }

func (f *former) pems(place string, b []byte) {
	var kinds []string
	for rest := b; ; {
		var blk *pem.Block
		if blk, rest = pem.Decode(rest); blk == nil {
			break
		}
		k := map[bool]string{true: blk.Type, false: "something else"}[pemTypes[blk.Type]]
		switch blk.Type {
		case "RSA PRIVATE KEY":
			if key, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
				k += fmt.Sprintf(" of %d bits", key.N.BitLen())
			}
		case "PRIVATE KEY":
			switch key, _ := x509.ParsePKCS8PrivateKey(blk.Bytes); key := key.(type) {
			case *rsa.PrivateKey:
				k += fmt.Sprintf(", RSA of %d bits", key.N.BitLen())
			case *ecdsa.PrivateKey:
				k += ", " + key.Curve.Params().Name
			}
		}
		if n := len(kinds); n > 0 && kinds[n-1] == k {
			continue
		}
		kinds = append(kinds, k)
	}
	if len(kinds) == 0 {
		kinds = []string{"no PEM"}
	}
	f.d.Saw(form.Place(place), strings.Join(kinds, ", then "))
}

var pemTypes = map[string]bool{
	"CERTIFICATE": true, "PRIVATE KEY": true, "RSA PRIVATE KEY": true, "EC PRIVATE KEY": true, "PUBLIC KEY": true, "ENCRYPTED PRIVATE KEY": true,
}

// sqlWords are the words of statements that may be shown. Everything else in
// a statement is a name or a value.
var sqlWords = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`GRANT REVOKE USAGE ON TO IDENTIFIED BY PASSWORD WITH AS CREATE ALTER USER ROLE IF NOT EXISTS DATABASE
		SCHEMA TABLE FUNCTION PROCEDURE ALL PRIVILEGES SELECT INSERT UPDATE DELETE DROP INDEX REFERENCES TEMPORARY TABLES LOCK EXECUTE VIEW
		SHOW ROUTINE EVENT TRIGGER OPTION MAX_USER_CONNECTIONS MAX_QUERIES_PER_HOUR MAX_UPDATES_PER_HOUR MAX_CONNECTIONS_PER_HOUR REQUIRE NONE
		SSL ACCOUNT UNLOCK EXPIRE DEFAULT NEVER HISTORY REUSE INTERVAL CURRENT USE SET NAMES CHARACTER COLLATE CHARSET DELAYED LOGIN SUPERUSER
		NOSUPERUSER INHERIT NOINHERIT CREATEROLE NOCREATEROLE CREATEDB NOCREATEDB NOLOGIN NOREPLICATION NOBYPASSRLS ENCRYPTED CONNECT PUBLIC
		OWNER GRANTED IN SEQUENCES SEQUENCE FROM TYPE LANGUAGE FLUSH USING VIA OR REPLACE`) {
		out[w] = true
	}
	return out
}()

func (f *former) statements(place string, b []byte) {
	stmts, err := sqlStatements(string(b))
	if err != nil {
		f.d.Saw(form.Place(place), "SQL that cannot be read to the end")
		return
	}
	if len(stmts) == 0 {
		f.d.Saw(form.Place(place), "no statements")
	}
	for i, st := range stmts {
		if i == 2_000 {
			f.d.Saw(form.Place(place), "more than is shown")
			break
		}
		var out []string
		for j, t := range st {
			var w string
			switch {
			case t.kind == tokWord && sqlWords[strings.ToUpper(t.text)]:
				w = strings.ToUpper(t.text)
			case t.kind == tokPunct:
				w = t.text
			case j > 0 && (st[j-1].is("PASSWORD") || st[j-1].is("BY") || st[j-1].is("AS")):
				w = "(" + form.Hash(t.text) + ")"
			case j > 1 && st[j-1].is("WITH") && st[j-2].is("IDENTIFIED"), t.kind == tokWord && form.Known(t.text):
				w = map[bool]string{true: t.text, false: "(another plugin)"}[form.Known(t.text)]
			case j > 0 && st[j-1].punct("@"):
				w = "(" + f.d.Shape(t.text) + ")"
				if form.Known(t.text) {
					w = t.text
				}
			case strings.Contains(t.text, `\_`):
				w = `(name with \_)`
			case t.text == f.d.Shape(t.text) && t.text != "":
				w = t.text
			case f.d.Shape(t.text) == "(user)":
				w = "(user)"
			default:
				w = "(name)"
			}
			// Lists, such as the privileges, are of no interest one by one.
			if n := len(out); n > 1 && w == out[n-2] && out[n-1] == "," {
				out = out[:n-1]
				continue
			}
			out = append(out, w)
			if len(out) == 40 {
				out = append(out, "...")
				break
			}
		}
		f.d.Saw(form.Place(place), strings.Join(out, " "))
	}
}

var directive = regexp.MustCompile(`^(<?[A-Za-z][A-Za-z0-9_.]{1,40})(\s+(.*))?$`)

// directives describes a file with Apache's configuration: which directives
// it has, and which handlers for PHP.
func (f *former) directives(place string, b []byte) {
	for l := range lines(b) {
		if strings.HasPrefix(l, "#") || strings.HasPrefix(l, "</") {
			continue
		}
		m := directive.FindStringSubmatch(l)
		if m == nil {
			continue // the rest of a line before
		}
		name, value := m[1], ""
		if strings.HasPrefix(name, "<") {
			name += ">"
		}
		w := strings.Fields(m[3])
		switch name {
		case "AddHandler", "SetHandler", "AddType":
			if len(w) > 0 {
				value = strings.Trim(w[0], `"`)
			}
		case "php_value", "php_flag":
			if len(w) > 0 {
				name = w[0]
				f.configs = append(f.configs, directives{place, m[1], ""})
				f.configs = append(f.configs, directives{place + ", " + m[1], name, ""})
				continue
			}
		}
		f.configs = append(f.configs, directives{place, name, value})
	}
}

func (f *former) settings(place string, b []byte) {
	for l := range lines(b) {
		if k, _, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, ";") && !strings.HasPrefix(l, "#") {
			f.configs = append(f.configs, directives{place, strings.TrimSpace(k), ""})
		}
	}
}

var (
	dumpProgram  = regexp.MustCompile(`^-- (MySQL|MariaDB) dump ([0-9.]+)\s+Distrib ([0-9.]+)(-MariaDB)?`)
	dumpServer   = regexp.MustCompile(`^-- Server version\s+([0-9]+\.[0-9]+)[0-9.]*(-MariaDB)?`)
	tableOptions = regexp.MustCompile(`\b(ENGINE|CHARSET|COLLATE|ROW_FORMAT)=([A-Za-z0-9_]+)`)
	columnSort   = regexp.MustCompile(`\bCOLLATE ([a-z0-9]+)_[a-z0-9_]+`)
	sortOrder    = regexp.MustCompile(`^(utf8|utf8mb3|utf8mb4|latin1|latin2|ascii|cp1250|cp1251|cp1256|koi8r|greek|hebrew|uca1400)(_[a-z0-9_]{1,40})?$`)
	dumpMade     = regexp.MustCompile(`\b(CREATE|DEFINER|TRIGGER|PROCEDURE|FUNCTION|EVENT|VIEW|TABLE|TEMPORARY|DATABASE|SEQUENCE)\b`)
	definer      = regexp.MustCompile("DEFINER\\s*=\\s*`([^`]*)`")
	dumpSet      = regexp.MustCompile(`(?i)\bSET\s+(?:@@?(?:GLOBAL|SESSION)\.)?(?:@OLD_[A-Z_]+\s*=\s*@@)?(@?@?[A-Z_]+)`)
)

// dump reads a dump of a database line by line and describes what an import
// has to know. It looks at no line with data.
func (f *former) dump(r io.Reader) error {
	const place = "mysql/(name).sql"
	br := bufio.NewReaderSize(r, 32<<10)
	saw := map[dump]bool{}
	add := func(x dump) {
		if !saw[x] && len(saw) < 10_000 {
			saw[x] = true
			f.dumps = append(f.dumps, x)
		}
	}
	for {
		b, err := br.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !long && !errors.Is(err, io.EOF) {
			return err
		}
		l := string(b[:min(len(b), 4096)])
		for long { // the rest of a long line is data
			if _, err = br.ReadSlice('\n'); !errors.Is(err, bufio.ErrBufferFull) {
				break
			}
		}
		f.dumpLine(place, l, add)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// whoMade says whose name stands in a DEFINER.
func whoMade(name, account string) string {
	switch {
	case name == account:
		return "(user)"
	case strings.HasPrefix(name, account+"_"):
		return "(user)_(name)"
	case name == "root":
		return "root"
	default:
		return "another user"
	}
}

func (f *former) dumpLine(place, l string, keep func(dump)) {
	add := func(p, v string) { keep(dump{place: p, value: v}) }
	switch {
	case strings.HasPrefix(l, "INSERT "), strings.HasPrefix(l, "("):
	case strings.HasPrefix(l, "-- "):
		if m := dumpProgram.FindStringSubmatch(l); m != nil {
			add(form.Place(place, "made by"), "mysqldump of "+m[1]+", version "+m[2]+", "+m[3]+m[4])
		}
		if m := dumpServer.FindStringSubmatch(l); m != nil {
			add(form.Place(place, "from the server"), "version "+m[1]+m[2])
		}
	case strings.HasPrefix(l, ")"):
		for _, m := range tableOptions.FindAllStringSubmatch(l, -1) {
			v := m[2]
			if !form.Known(v) && !sortOrder.MatchString(v) {
				v = "(another one)"
			}
			add(form.Place(place, "tables", m[1]), v)
		}
	case strings.HasPrefix(l, "  `"):
		if m := columnSort.FindString(l); m != "" {
			if v := strings.TrimPrefix(m, "COLLATE "); sortOrder.MatchString(v) {
				add(form.Place(place, "columns", "COLLATE"), v)
			}
		}
		if strings.Contains(l, " GENERATED ALWAYS ") {
			add(form.Place(place, "columns", "GENERATED"), "")
		}
	default:
		if m := definer.FindStringSubmatch(l); m != nil {
			keep(dump{form.Place(place, "DEFINER"), m[1], true})
		}
		if strings.Contains(l, "CREATE") {
			var w []string
			for _, x := range dumpMade.FindAllString(l, 4) {
				if x != "DEFINER" && x != "TEMPORARY" {
					w = append(w, x)
				}
			}
			if len(w) > 1 {
				add(form.Place(place, "makes"), w[1])
			}
		}
		if m := dumpSet.FindStringSubmatch(l); m != nil {
			v := strings.TrimLeft(m[1], "@")
			if !form.Known(v) {
				v = "(another one)"
			}
			add(form.Place(place, "SET"), v)
		}
		if w, _, _ := strings.Cut(l, " "); w == "USE" || w == "DELIMITER" || w == "LOCK" {
			add(form.Place(place, "has"), w)
		}
	}
}
