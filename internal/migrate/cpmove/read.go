// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Errors that Read wraps.
var (
	// ErrFormat means that the input is not a cPanel account archive, or is
	// damaged.
	ErrFormat = errors.New("not a cPanel account archive")
	// ErrUnsafe means that an entry could land outside its place if the
	// archive were extracted: an absolute path, "..", a second top-level
	// directory, or a path beneath a symbolic link. cPanel never writes
	// such an entry, so the archive has been tampered with.
	ErrUnsafe = errors.New("unsafe archive")
	// ErrLimit means that the archive exceeds one of the Limits.
	ErrLimit = errors.New("archive exceeds a limit")
)

// Limits bound what Read accepts. A zero field takes its default.
type Limits struct {
	// MaxEntries is the most entries (files, directories, links) in the
	// archive. Default 50 million: maildirs hold a file per message.
	MaxEntries int64
	// MaxBytes is the most bytes of file content in the archive, after
	// decompression. Default 0: no limit. An upload sets one.
	MaxBytes int64
	// MaxMetaFile is the largest metadata file that Read parses; a larger
	// one is skipped with a warning. Default 4 MiB.
	MaxMetaFile int64
	// MaxMetaTotal is the most metadata that Read holds in memory. Default
	// 64 MiB. The names of symbolic links may take as much besides.
	MaxMetaTotal int64
	// MaxPath is the longest entry name. Default 4096 bytes, Linux's
	// PATH_MAX.
	MaxPath int
}

func (l Limits) withDefaults() Limits {
	if l.MaxEntries <= 0 {
		l.MaxEntries = 50_000_000
	}
	if l.MaxMetaFile <= 0 {
		l.MaxMetaFile = 4 << 20
	}
	if l.MaxMetaTotal <= 0 {
		l.MaxMetaTotal = 64 << 20
	}
	if l.MaxPath <= 0 {
		l.MaxPath = 4096
	}
	return l
}

// Read reads an archive from r to the end and describes it. It reads
// metadata into memory up to the limits and never writes to disk.
func Read(r io.Reader, lim Limits) (*Manifest, error) {
	a, err := Stream(r)
	if err != nil {
		return nil, err
	}
	return a.Read(lim)
}

// Read reads the archive to the end and describes it, as the function Read.
func (a *Archive) Read(lim Limits) (*Manifest, error) { return a.read(lim, nil) }

func (a *Archive) read(lim Limits, w watcher) (*Manifest, error) {
	s, err := a.scan(lim, w)
	if err != nil {
		return nil, err
	}
	return s.m, nil
}

func (a *Archive) scan(lim Limits, w watcher) (*scanner, error) {
	m := &Manifest{Compressed: a.Kind == KindGzip, Folder: a.Kind == KindFolder, Parts: a.Parts}
	s := newScanner(m, lim.withDefaults())
	s.watch = w
	if err := s.all(a.Source, ""); err != nil {
		return nil, err
	}
	if s.entries == 0 {
		return nil, fmt.Errorf("%w: the archive is empty", ErrFormat)
	}
	if a.apart != nil {
		if err := s.besides(a.apart); err != nil {
			return nil, err
		}
	}
	if _, err := s.finish(); err != nil {
		return nil, err
	}
	return s, nil
}

// watcher is told of all that an archive holds, besides the scanner: the
// report of the form (Describe) looks at more than an import needs.
type watcher interface {
	// see is told of every entry, by its path below the archive's top.
	see(rel string, h *tar.Header)
	// file is given the content of each file. It may read some of it, and
	// returns a reader with all of the content for the scanner, or with none
	// if the scanner does not read that file.
	file(rel string, h *tar.Header, r io.Reader) (io.Reader, error)
}

// all reads every entry of src. The names get the prefix before, which an
// archive within the archive needs.
func (s *scanner) all(src Source, before string) error {
	for {
		h, err := src.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			return fmt.Errorf("%w: entry %q", ErrUnsafe, h.Name)
		}
		if errors.Is(err, ErrUnsafe) {
			return err
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrFormat, err)
		}
		if before != "" {
			inner := *h
			if inner.Name, err = s.clean(h.Name); err != nil {
				return err
			}
			inner.Name = before + inner.Name
			if h.Typeflag == tar.TypeLink {
				if inner.Linkname, err = s.clean(h.Linkname); err != nil {
					return err
				}
				inner.Linkname = before + inner.Linkname
			}
			h = &inner
		}
		if err := s.entry(h, src); err != nil {
			return err
		}
	}
}

// scanner holds the state of one pass over an archive. Metadata can come in
// any order, so it is gathered during the pass and parsed by finish.
type scanner struct {
	m   *Manifest
	lim Limits

	top     string
	topSet  bool
	entries int64
	bytes   int64
	meta    int64

	links map[string]bool  // symbolic links, by path below the top
	named int64            // how long their names are together
	items map[string]*Item // top-level items
	read  map[string]bool  // metadata files read, to spot duplicates

	accountFile string // name of the file in cp/
	account     []byte
	udMain      []byte
	udDomains   map[string][]byte
	zones       map[string][]byte
	grants      []byte
	valiases    map[string][]byte
	vdomains    map[string][]byte
	crontab     []byte
	ftp         []byte
	certs       map[string][]byte
	small       map[string][]byte   // shell, quota, homedir_paths, version, shadow
	mailEtc     map[string]*mailEtc // homedir/etc/DOMAIN files, by domain
	mailboxes   map[string]*mailbox // homedir/mail/DOMAIN/LOCAL, by "domain/local"
	autorespond map[string]bool     // addresses with an autoresponder
	answers     map[string]*Answer  // what they answer, by address
	dkim        map[string][]byte   // private keys, by domain
	pgsql       []Database
	mysql       []Database
	sshKeys     []byte
	secrets     map[string][]byte // of database users, by name and host

	warnings []string
	dropped  int
	watch    watcher
	walk     WalkFunc
}

type mailEtc struct{ passwd, shadow, quota []byte }

type mailbox struct{ bytes, files, messages int64 }

func newScanner(m *Manifest, lim Limits) *scanner {
	return &scanner{
		m:           m,
		lim:         lim,
		links:       map[string]bool{},
		items:       map[string]*Item{},
		read:        map[string]bool{},
		udDomains:   map[string][]byte{},
		zones:       map[string][]byte{},
		valiases:    map[string][]byte{},
		vdomains:    map[string][]byte{},
		certs:       map[string][]byte{},
		small:       map[string][]byte{},
		mailEtc:     map[string]*mailEtc{},
		mailboxes:   map[string]*mailbox{},
		autorespond: map[string]bool{},
		answers:     map[string]*Answer{},
		dkim:        map[string][]byte{},
		secrets:     map[string][]byte{},
	}
}

const maxWarnings = 100

func (s *scanner) warn(format string, args ...any) {
	if len(s.warnings) >= maxWarnings {
		s.dropped++
		return
	}
	// Warnings quote names from the archive: printable keeps terminal
	// escapes and other invisible characters out of them.
	s.warnings = append(s.warnings, printable(fmt.Sprintf(format, args...)))
}

// clean checks an entry name and returns it without a leading "./" or a
// trailing "/". It returns "" for the archive's root entry.
func (s *scanner) clean(name string) (string, error) {
	n := strings.TrimPrefix(name, "./")
	n = strings.TrimSuffix(n, "/")
	if n == "" || n == "." {
		return "", nil
	}
	if len(n) > s.lim.MaxPath {
		return "", fmt.Errorf("%w: an entry name is %d bytes long", ErrUnsafe, len(n))
	}
	if strings.HasPrefix(n, "/") || strings.ContainsRune(n, 0) {
		return "", fmt.Errorf("%w: entry %q", ErrUnsafe, name)
	}
	for c := range strings.SplitSeq(n, "/") {
		if c == "" || c == "." || c == ".." || len(c) > 255 {
			return "", fmt.Errorf("%w: entry %q", ErrUnsafe, name)
		}
	}
	return n, nil
}

// relative returns name below the archive's top-level directory, or "" for
// the top-level directory itself.
func (s *scanner) relative(name string, h *tar.Header) (string, error) {
	first, rest, below := strings.Cut(name, "/")
	if !s.topSet {
		s.topSet = true
		if _, ok := itemUses[first]; !ok {
			s.top = first
			s.m.TopDir = first
		}
	}
	if s.top == "" {
		return name, nil
	}
	if first != s.top {
		return "", fmt.Errorf("%w: entry %q is outside the top-level directory %q", ErrUnsafe, name, s.top)
	}
	if !below {
		if h.Typeflag != tar.TypeDir {
			return "", fmt.Errorf("%w: the top-level entry %q is not a directory", ErrFormat, name)
		}
		return "", nil
	}
	return rest, nil
}

// beneathLink returns the symbolic link that rel lies beneath, if any.
// Extracting such an entry would write through the link.
func (s *scanner) beneathLink(rel string) string {
	if len(s.links) == 0 {
		return ""
	}
	for i := 0; ; {
		j := strings.IndexByte(rel[i:], '/')
		if j < 0 {
			return ""
		}
		if p := rel[:i+j]; s.links[p] {
			return p
		}
		i += j + 1
	}
}

func (s *scanner) item(name string) *Item {
	it := s.items[name]
	if it == nil {
		use, ok := itemUses[name]
		if !ok {
			use = UseUnknown
		}
		it = &Item{Name: printable(name), Use: use}
		s.items[name] = it
	}
	return it
}

func (s *scanner) entry(h *tar.Header, r io.Reader) error {
	s.entries++
	if s.entries > s.lim.MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrLimit, s.lim.MaxEntries)
	}
	name, err := s.clean(h.Name)
	if err != nil || name == "" {
		return err
	}
	rel, err := s.relative(name, h)
	if err != nil || rel == "" {
		return err
	}
	if l := s.beneathLink(rel); l != "" {
		return fmt.Errorf("%w: entry %q is beneath the symbolic link %q", ErrUnsafe, rel, l)
	}
	top, sub, _ := strings.Cut(rel, "/")
	it := s.item(top)
	it.Entries++
	home := top == "homedir" && sub != ""
	if s.watch != nil {
		s.watch.see(rel, h)
	}

	switch h.Typeflag {
	case tar.TypeDir:
		if s.walk != nil {
			return s.walk(rel, h, nil)
		}
		if home {
			s.m.Home.Dirs++
		}
	case tar.TypeSymlink:
		if s.named += int64(len(rel)); s.named > s.lim.MaxMetaTotal {
			return fmt.Errorf("%w: the names of its symbolic links take more than %d bytes", ErrLimit, s.lim.MaxMetaTotal)
		}
		s.links[rel] = true
		if s.walk != nil {
			return s.walk(rel, h, nil)
		}
		if !home {
			s.warn("%s is a symbolic link; it is ignored", rel)
			return nil
		}
		s.m.Home.Symlinks++
		switch t := h.Linkname; {
		case path.IsAbs(t):
			s.m.Home.AbsoluteLinks++
		case escapes(path.Dir(sub), t):
			s.m.Home.EscapingLinks++
		}
	case tar.TypeLink:
		target, err := s.clean(h.Linkname)
		if err != nil {
			return err
		}
		if s.top != "" {
			first, rest, ok := strings.Cut(target, "/")
			if !ok || first != s.top {
				return fmt.Errorf("%w: hard link %q points outside the archive to %q", ErrUnsafe, rel, h.Linkname)
			}
			target = rest
		}
		if l := s.beneathLink(target); l != "" {
			return fmt.Errorf("%w: hard link %q points beneath the symbolic link %q", ErrUnsafe, rel, l)
		}
		if s.walk != nil {
			below := *h
			below.Linkname = target
			return s.walk(rel, &below, nil)
		}
		if !home || !strings.HasPrefix(target, "homedir/") {
			s.warn("%s is a hard link to %s; it is ignored", rel, target)
			return nil
		}
		s.m.Home.HardLinks++
		if in, ok := strings.CutPrefix(rel, "homedir/mail/"); ok {
			// Dovecot copies a message from one folder to another so.
			s.mailFile(in, 0)
		}
	case tar.TypeReg, tar.TypeGNUSparse, 0:
		if h.Size < 0 {
			return fmt.Errorf("%w: entry %q has a negative size", ErrFormat, rel)
		}
		if rel == "homedir.tar" {
			// The home directory as an archive of its own. Its files count,
			// not the archive.
			return s.all(tar.NewReader(r), strings.TrimPrefix(s.top+"/homedir/", "/"))
		}
		if s.walk != nil {
			return s.walk(rel, h, r)
		}
		s.bytes += h.Size
		it.Bytes += h.Size
		if s.lim.MaxBytes > 0 && s.bytes > s.lim.MaxBytes {
			return fmt.Errorf("%w: more than %d bytes of content", ErrLimit, s.lim.MaxBytes)
		}
		if s.watch != nil {
			if r, err = s.watch.file(rel, h, r); err != nil {
				return fmt.Errorf("%w: reading %s: %w", ErrFormat, rel, err)
			}
		}
		if home {
			return s.homeFile(sub, h, r)
		}
		return s.metaFile(rel, top, sub, h, r)
	case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
		if s.walk != nil {
			return s.walk(rel, h, nil)
		}
		if home {
			s.m.Home.Special++
		}
		s.warn("%s is a device file or a named pipe; it is skipped", rel)
	default:
		s.warn("%s has the entry type %q; it is skipped", rel, h.Typeflag)
	}
	return nil
}

// escapes reports whether the relative link target t, in directory dir,
// leaves the directory tree it starts in.
func escapes(dir, t string) bool {
	p := path.Join(dir, t)
	return p == ".." || strings.HasPrefix(p, "../")
}

// slurp reads the content of a metadata file, within the limits. It returns
// nil and a warning when the file is too large.
func (s *scanner) slurp(rel string, h *tar.Header, r io.Reader) ([]byte, error) {
	if h.Size > s.lim.MaxMetaFile {
		s.warn("%s is %d bytes, more than the %d that are read; it is skipped", rel, h.Size, s.lim.MaxMetaFile)
		return nil, nil
	}
	s.meta += h.Size
	if s.meta > s.lim.MaxMetaTotal {
		return nil, fmt.Errorf("%w: more than %d bytes of metadata", ErrLimit, s.lim.MaxMetaTotal)
	}
	if s.read[rel] {
		s.warn("%s appears more than once; the last copy is used", rel)
	}
	s.read[rel] = true
	b, err := io.ReadAll(io.LimitReader(r, h.Size))
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s: %w", ErrFormat, rel, err)
	}
	return b, nil
}

func (s *scanner) metaFile(rel, top, sub string, h *tar.Header, r io.Reader) error {
	flat := sub != "" && !strings.Contains(sub, "/") // a file directly in an item's directory
	var err error
	switch {
	case top == "cp" && flat:
		if s.accountFile != "" && s.accountFile != sub {
			s.warn("cp/ holds more than one account file; %s is used", sub)
		}
		s.accountFile = sub
		s.account, err = s.slurp(rel, h, r)
	case top == "userdata" && sub == "main":
		s.udMain, err = s.slurp(rel, h, r)
	case top == "userdata" && flat && isUserdataDomain(sub):
		s.udDomains[sub], err = s.slurp(rel, h, r)
	case top == "dnszones" && flat && strings.HasSuffix(sub, ".db"):
		s.zones[strings.TrimSuffix(sub, ".db")], err = s.slurp(rel, h, r)
	case top == "mysql" && flat && strings.HasSuffix(sub, ".sql"):
		s.mysql = append(s.mysql, Database{Name: strings.TrimSuffix(sub, ".sql"), DumpBytes: h.Size})
	case top == "psql" && flat && strings.HasSuffix(sub, ".tar"):
		s.pgsql = append(s.pgsql, Database{Name: strings.TrimSuffix(sub, ".tar"), DumpBytes: h.Size})
	case top == "mysql.sql" && sub == "":
		s.grants, err = s.slurp(rel, h, r)
	case top == "va" && flat:
		s.valiases[sub], err = s.slurp(rel, h, r)
	case top == "vad" && flat:
		s.vdomains[sub], err = s.slurp(rel, h, r)
	case top == "vf" && flat:
		if h.Size > 0 {
			s.m.Mail.FilterDomains = append(s.m.Mail.FilterDomains, sub)
		}
	case top == "cron" && flat:
		s.crontab, err = s.slurp(rel, h, r)
		s.crontab = running(s.crontab)
	case top == "proftpdpasswd" && sub == "":
		s.ftp, err = s.slurp(rel, h, r)
	case top == "apache_tls" && flat:
		s.certs[sub], err = s.slurp(rel, h, r)
	case top == "domainkeys" && strings.HasPrefix(sub, "private/") && !strings.Contains(sub[len("private/"):], "/"):
		d := sub[len("private/"):]
		s.m.DKIM = append(s.m.DKIM, d)
		s.dkim[strings.ToLower(d)], err = s.slurp(rel, h, r)
	case sub == "" && (top == "shell" || top == "quota" || top == "homedir_paths" || top == "version" || top == "shadow"):
		s.small[top], err = s.slurp(rel, h, r)
	}
	return err
}

// homeFile handles a file in the home directory; sub is its path below
// homedir/.
func (s *scanner) homeFile(sub string, h *tar.Header, r io.Reader) error {
	hm := &s.m.Home
	hm.Files++
	hm.Bytes += h.Size
	if h.Size > hm.LargestBytes {
		hm.Largest, hm.LargestBytes = printable(sub), h.Size
	}
	if h.Mode&0o6000 != 0 {
		hm.SetIDBits++
	}
	parts := strings.Split(sub, "/")
	rel := "homedir/" + sub
	switch {
	case len(parts) == 3 && parts[0] == "etc" && (parts[2] == "passwd" || parts[2] == "shadow" || parts[2] == "quota"):
		b, err := s.slurp(rel, h, r)
		if err != nil {
			return err
		}
		e := s.mailEtc[parts[1]]
		if e == nil {
			e = &mailEtc{}
			s.mailEtc[parts[1]] = e
		}
		switch parts[2] {
		case "passwd":
			e.passwd = b
		case "shadow":
			e.shadow = b
		default:
			e.quota = b
		}
	case sub == ".ssh/authorized_keys":
		b, err := s.slurp(rel, h, r)
		if err != nil {
			return err
		}
		s.sshKeys = b
		s.m.SSHKeys = countLines(b, func(l string) bool { return !strings.HasPrefix(l, "#") })
	case len(parts) == 2 && parts[0] == ".autorespond":
		name := strings.TrimSuffix(strings.TrimSuffix(parts[1], ".json"), ".conf")
		if !strings.Contains(name, "@") {
			break
		}
		s.autorespond[name] = true
		b, err := s.slurp(rel, h, r)
		if err != nil {
			return err
		}
		a := s.answers[strings.ToLower(name)]
		if a == nil {
			a = &Answer{Address: strings.ToLower(name)}
			s.answers[a.Address] = a
		}
		if name == parts[1] {
			a.Text = string(b)
		} else {
			a.Settings = string(b)
		}
	case parts[0] == "mail" && len(parts) > 1:
		s.mailFile(sub[len("mail/"):], h.Size)
	}
	return nil
}

// OwnMailbox is what InMail calls the mailbox of the account itself.
const OwnMailbox = "."

// InMail says of a file below homedir/mail in whose mailbox it is, as DOMAIN/LOCAL,
// and its path there. What is in no domain's folder (cur, new, tmp and .Folders) is of
// the account's own.
func InMail(rel string) (mailbox, in string) {
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) == 3 && strings.Contains(parts[0], ".") && !strings.HasPrefix(parts[0], ".") {
		return parts[0] + "/" + parts[1], parts[2]
	}
	return OwnMailbox, rel
}

func (s *scanner) mailFile(rel string, size int64) {
	k, in := InMail(rel)
	message := isMessage(strings.Split(in, "/"))
	if k == OwnMailbox {
		s.m.Mail.DefaultMailboxBytes += size
		s.m.Mail.DefaultMessages += message
		return
	}
	mb := s.mailboxes[k]
	if mb == nil {
		mb = &mailbox{}
		s.mailboxes[k] = mb
	}
	mb.bytes += size
	mb.files++
	mb.messages += message
}

// isMessage returns 1 for a file of a message, by its path in a mailbox: cur/NAME,
// or .Sent/cur/NAME.
func isMessage(in []string) int64 {
	if len(in) == 3 && strings.HasPrefix(in[0], ".") {
		in = in[1:]
	}
	if len(in) == 2 && (in[0] == "cur" || in[0] == "new") {
		return 1
	}
	return 0
}

// countLines counts the non-blank lines of b for which keep is true.
func countLines(b []byte, keep func(string) bool) int {
	n := 0
	for l := range strings.SplitSeq(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && keep(l) {
			n++
		}
	}
	return n
}

// itemUses lists the top-level items cPanel documents (docs.cpanel.net,
// "Backup Tarball Contents") and a few older ones, with what an import does
// with each.
var itemUses = map[string]Use{
	// Imported.
	"apache_tls":    UseImport,
	"cp":            UseImport,
	"cron":          UseImport,
	"dnszones":      UseImport,
	"domainkeys":    UseImport,
	"homedir":       UseImport,
	"homedir.tar":   UseImport, // the same, as an archive of its own
	"homedir_paths": UseImport,
	"mysql":         UseImport,
	"mysql.sql":     UseImport,
	"proftpdpasswd": UseImport,
	"psql":          UseImport,
	"quota":         UseImport,
	"shell":         UseImport,
	"userdata":      UseImport,
	"va":            UseImport,
	"vad":           UseImport,
	"version":       UseImport,
	// Shown for review.
	"ccs":              UseReview, // calendars and contacts
	"dnssec_keys":      UseReview,
	"httpfiles":        UseReview, // custom virtual host templates
	"mm":               UseReview, // Mailman lists
	"mma":              UseReview,
	"mms":              UseReview,
	"resellerconfig":   UseReview,
	"resellerfeatures": UseReview,
	"resellerpackages": UseReview,
	"suspended":        UseReview,
	"suspendinfo":      UseReview,
	"userconfig":       UseReview,
	"vf":               UseReview, // Exim filters
	"webcalls.json":    UseReview, // dynamic DNS
	// Not imported.
	"addons":                 UseIgnore, // superseded by userdata
	"authnlinks":             UseIgnore,
	"autossl.json":           UseIgnore,
	"bandwidth":              UseIgnore,
	"bandwidth.json":         UseIgnore,
	"bandwidth_db":           UseIgnore,
	"bandwidth_db.data.json": UseIgnore,
	"bandwidth_db.json":      UseIgnore,
	"counters":               UseIgnore,
	"customizations":         UseIgnore,
	"digestshadow":           UseIgnore, // WebDisk digest passwords
	"has_sslstorage":         UseIgnore,
	"ips":                    UseIgnore,
	"locale":                 UseIgnore,
	"logs":                   UseIgnore,
	"mysql-timestamps":       UseIgnore,
	"mysql_host_notes.json":  UseIgnore,
	"nobodyfiles":            UseIgnore,
	"pds":                    UseIgnore, // superseded by userdata
	"sds":                    UseIgnore, // superseded by userdata
	"sds2":                   UseIgnore, // superseded by userdata
	"shadow":                 UseIgnore, // sign-in uses passkeys (ADR-0009)
	"ssl":                    UseIgnore, // a copy of homedir/ssl
	"sslcerts":               UseIgnore, // a copy of homedir/ssl
	"sslkeys":                UseIgnore, // a copy of homedir/ssl
}
