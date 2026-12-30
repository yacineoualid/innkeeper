// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CPanel is a server with cPanel and WHM. What it is asked is in their public
// documentation (https://api.docs.cpanel.net/, https://docs.cpanel.net/): nobody of the
// project has them (ADR-0059).
//
// These are all commands that run there for a list. See Packing for the rest.
//
//   - whmapi1 listaccts, listpkgs, php_get_vhost_versions and get_domain_info, which
//     read
//   - cat of the files with the version of cPanel and of the system
//   - df of the folders with the homes
type CPanel struct{}

const (
	whmapi1       = "/usr/local/cpanel/bin/whmapi1"
	panelVersion  = "/usr/local/cpanel/version"
	systemRelease = "/etc/os-release"
	maxAnswer     = 64 << 20
	maxListed     = 20000
	maxOfAccount  = 2000
	maxNotes      = 50
)

// List implements Panel.
func (p CPanel) List(ctx context.Context, c Runner) (*List, error) {
	version, err := output(ctx, c, 1<<10, "cat", panelVersion)
	if err != nil {
		var failed *FailedError
		if errors.As(err, &failed) {
			return nil, ErrNoPanel
		}
		return nil, err
	}
	l := &List{Panel: "cPanel", Version: printable(string(version), 50)}
	if system, err := output(ctx, c, 64<<10, "cat", systemRelease); err == nil {
		l.System = systemName(string(system))
	}
	if err := p.accounts(ctx, c, l); err != nil {
		return nil, err
	}
	for _, more := range []struct {
		what string
		read func(context.Context, Runner, *List) error
	}{
		{"packages", p.packages}, {"versions of PHP", p.versions}, {"domains", p.domains}, {"free space", p.space},
	} {
		if err := more.read(ctx, c, l); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			l.note("The %s could not be read: %s.", more.what, strings.TrimSuffix(err.Error(), "."))
		}
	}
	return l, nil
}

func (l *List) note(format string, args ...any) {
	if len(l.Notes) < maxNotes {
		l.Notes = append(l.Notes, printable(fmt.Sprintf(format, args...), 500))
	}
}

// output returns what a command writes.
func output(ctx context.Context, c Runner, most int, argv ...string) ([]byte, error) {
	out := &bounded{left: most}
	if err := c.Run(ctx, Command{Argv: argv}, nil, out); err != nil {
		return nil, err
	}
	return out.b.Bytes(), nil
}

// bounded refuses more than it has room for.
type bounded struct {
	b    bytes.Buffer
	left int
}

func (b *bounded) Write(p []byte) (int, error) {
	if len(p) > b.left {
		return 0, errors.New("the old server says more than anybody would read")
	}
	b.left -= len(p)
	return b.b.Write(p)
}

// systemName is the name of an operating system, from its os-release.
func systemName(s string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "PRETTY_NAME="); ok {
			return printable(strings.Trim(v, `"'`), 100)
		}
	}
	return ""
}

// ask asks a function of WHM's interface, and gives each element of a list in its answer
// to one. Answers are written in different ways: a number may be a text, and a list that is
// empty may be missing.
func (p CPanel) ask(ctx context.Context, c Runner, function, list string, one func(fields) error) error {
	return p.call(ctx, c, []string{function}, list, one)
}

// saidNoError is an answer that says that something cannot be done, or is not there.
type saidNoError struct{ why string }

func (e *saidNoError) Error() string { return "cPanel says: " + e.why }

// call is ask with arguments. Without a list, it is enough that it was done. What
// restarts something runs with the usual priority: it would hand a lower one on.
func (CPanel) call(ctx context.Context, c Runner, function []string, list string, one func(fields) error) error {
	out := &bounded{left: maxAnswer}
	if err := c.Run(ctx, Command{Argv: append([]string{whmapi1, "--output=json"}, function...), Plain: one == nil}, nil, out); err != nil {
		return err
	}
	b := out.b.Bytes()
	var got struct {
		Metadata struct {
			Result text `json:"result"`
			Reason text `json:"reason"`
		} `json:"metadata"`
		Data map[string]json.RawMessage `json:"data"`
		// An older way to say that something is wrong.
		StatusMsg text `json:"statusmsg"`
		Error     text `json:"error"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		return errors.New("cPanel's answer cannot be read")
	}
	if got.Metadata.Result != "1" {
		return &saidNoError{printable(cmp.Or(string(got.Metadata.Reason), string(got.StatusMsg), string(got.Error), "no"), 300)}
	}
	if one == nil {
		return nil
	}
	var all []fields
	if raw := got.Data[list]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &all); err != nil {
			return errors.New("cPanel's answer cannot be read")
		}
	}
	for _, f := range all {
		if err := one(f); err != nil {
			return err
		}
	}
	return nil
}

// text is a value as a text, whatever JSON has it as. Lists and objects are none.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	switch {
	case len(b) == 0 || string(b) == "null" || b[0] == '{' || b[0] == '[' || string(b) == "false":
	case b[0] == '"':
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	case string(b) == "true":
		s = "1"
	default:
		s = string(b)
	}
	*t = text(s)
	return nil
}

// fields are the fields of an element.
type fields map[string]json.RawMessage

func (f fields) text(name string) string {
	var t text
	if raw, ok := f[name]; ok {
		_ = json.Unmarshal(raw, &t)
	}
	return printable(string(t), 255)
}

func (f fields) is(name string) bool {
	v := strings.ToLower(f.text(name))
	return v != "" && v != "0" && v != "n" && v != "no"
}

// texts is a list of texts, or of objects with a field.
func (f fields) texts(name, field string) []string {
	var all []json.RawMessage
	if json.Unmarshal(f[name], &all) != nil {
		return nil
	}
	var out []string
	for _, raw := range all[:min(len(all), 10)] {
		var in fields
		if json.Unmarshal(raw, &in) != nil {
			in = fields{field: raw}
		}
		if s := in.text(field); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// number is a count, or Unlimited. Everything that is no number is Unlimited too: cPanel
// has the words unlimited and none.
func (f fields) number(name string) int64 {
	if n, err := strconv.ParseInt(f.text(name), 10, 64); err == nil && n >= 0 && n < 1<<50 {
		return n
	}
	return Unlimited
}

// size is a size such as 14M, in bytes; 0 for unlimited, and for none.
func (f fields) size(name string) int64 {
	s := strings.ToUpper(f.text(name))
	unit := int64(1 << 20)
	for i, u := range []string{"K", "M", "G", "T"} {
		if n, ok := strings.CutSuffix(s, u); ok {
			s, unit = n, 1<<(10*(i+1))
			break
		}
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 || n*float64(unit) > 1<<60 {
		return 0
	}
	return int64(n * float64(unit))
}

// accountName is what an account may be called over there. It goes into commands, and
// into paths.
var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,31}$`)

// domainName is good enough for a list. What an archive has is looked at more closely.
var domainName = regexp.MustCompile(`^[a-z0-9_*]([a-z0-9_.-]{0,251}[a-z0-9])?$`)

// folder is one with homes, such as /home2 or /usr/home.
var folder = regexp.MustCompile(`^(/[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}){1,4}$`)

// phpVersion reads versions as EasyApache names them, such as ea-php82, and as CloudLinux
// does, such as alt-php74.
var phpVersion = regexp.MustCompile(`^(?:ea|alt)-php([0-9])([0-9]{1,2})$`)

// Suspended implements Panel.
func (p CPanel) Suspended(ctx context.Context, c Runner, name string) (bool, error) {
	if err := CheckAccount(name); err != nil {
		return false, err
	}
	is, found := false, false
	err := p.call(ctx, c, []string{"listaccts", "searchtype=user", "searchmethod=exact", "search=" + name, "want=user,suspended"}, "acct", func(f fields) error {
		if f.text("user") == name {
			is, found = f.is("suspended"), true
		}
		return nil
	})
	if err == nil && !found {
		err = fmt.Errorf("the old server has no account %s any more", name)
	}
	return is, err
}

func (p CPanel) accounts(ctx context.Context, c Runner, l *List) error {
	seen, odd := map[string]bool{}, 0
	err := p.ask(ctx, c, "listaccts", "acct", func(f fields) error {
		a := Account{
			User: f.text("user"), Domain: strings.ToLower(f.text("domain")), Package: f.text("plan"), Owner: f.text("owner"), Contact: f.text("email"),
			Bytes: f.size("diskused"), Files: max(f.number("inodesused"), 0), Limit: f.size("disklimit"), Suspended: f.is("suspended"), Reason: f.text("suspendreason"),
			Since: max(f.number("unix_startdate"), 0), Mail: f.text("mailbox_format"), Elsewhere: f.texts("child_nodes", "alias"),
		}
		if !accountName.MatchString(a.User) || seen[a.User] || !domainName.MatchString(a.Domain) {
			odd++
			return nil
		}
		if len(l.Accounts) == maxListed {
			return fmt.Errorf("there are more than %d accounts", maxListed)
		}
		seen[a.User] = true
		if a.Partition = "/" + strings.Trim(f.text("partition"), "/"); !folder.MatchString(a.Partition) {
			a.Partition = "/home"
		}
		if a.Package == "undefined" {
			a.Package = ""
		}
		if !a.Suspended || strings.EqualFold(a.Reason, "not suspended") {
			a.Reason = ""
		}
		l.Accounts = append(l.Accounts, a)
		return nil
	})
	if err != nil {
		return err
	}
	if odd > 0 {
		l.note("%d accounts have a name or a domain that is not valid. They are left out.", odd)
	}
	slices.SortFunc(l.Accounts, func(a, b Account) int { return strings.Compare(a.User, b.User) })
	return nil
}

func (p CPanel) packages(ctx context.Context, c Runner, l *List) error {
	return p.ask(ctx, c, "listpkgs", "pkg", func(f fields) error {
		k := Package{
			Name: f.text("name"), DiskMB: f.number("QUOTA"), TrafficMB: f.number("BWLIMIT"), Addons: f.number("MAXADDON"), Aliases: f.number("MAXPARK"), Subdomains: f.number("MAXSUB"),
			Mailboxes: f.number("MAXPOP"), MailboxMB: f.number("MAX_EMAILACCT_QUOTA"), Databases: f.number("MAXSQL"), FTP: f.number("MAXFTP"), MailHour: f.number("MAX_EMAIL_PER_HOUR"),
			Shell: f.is("HASSHELL"),
		}
		if k.Name != "" && len(l.Packages) < maxOfAccount {
			l.Packages = append(l.Packages, k)
		}
		return nil
	})
}

func (l *List) account(user string) *Account {
	i, ok := slices.BinarySearchFunc(l.Accounts, user, func(a Account, u string) int { return strings.Compare(a.User, u) })
	if !ok {
		return nil
	}
	return &l.Accounts[i]
}

func (p CPanel) versions(ctx context.Context, c Runner, l *List) error {
	err := p.ask(ctx, c, "php_get_vhost_versions", "versions", func(f fields) error {
		a := l.account(f.text("account"))
		m := phpVersion.FindStringSubmatch(f.text("version"))
		if a == nil || m == nil {
			return nil
		}
		if v := m[1] + "." + m[2]; !slices.Contains(a.PHP, v) && len(a.PHP) < 20 {
			a.PHP = append(a.PHP, v)
		}
		return nil
	})
	for i := range l.Accounts {
		slices.Sort(l.Accounts[i].PHP)
	}
	return err
}

func (p CPanel) domains(ctx context.Context, c Runner, l *List) error {
	err := p.ask(ctx, c, "get_domain_info", "domains", func(f fields) error {
		a, d := l.account(f.text("user")), strings.ToLower(f.text("domain"))
		if a != nil && d != a.Domain && domainName.MatchString(d) && len(a.Domains) < maxOfAccount {
			a.Domains = append(a.Domains, d)
		}
		return nil
	})
	for i := range l.Accounts {
		slices.Sort(l.Accounts[i].Domains)
		l.Accounts[i].Domains = slices.Compact(l.Accounts[i].Domains)
	}
	return err
}

// space reads how much there is where the homes are.
func (CPanel) space(ctx context.Context, c Runner, l *List) error {
	folders := []string{}
	for _, a := range l.Accounts {
		if !slices.Contains(folders, a.Partition) && len(folders) < 50 {
			folders = append(folders, a.Partition)
		}
	}
	if len(folders) == 0 {
		return nil
	}
	slices.Sort(folders)
	b, err := output(ctx, c, 64<<10, append([]string{"df", "-Pk", "--"}, folders...)...)
	if err != nil {
		return err
	}
	l.Homes, err = spaces(string(b), folders)
	return err
}

// spaces reads what df -Pk says of folders.
func spaces(said string, folders []string) ([]Space, error) {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	if len(lines) != len(folders)+1 {
		return nil, io.ErrUnexpectedEOF
	}
	var out []Space
	for i, name := range folders {
		line := lines[i+1]
		// The name of the device may have spaces. The numbers end before the percentage.
		w := strings.Fields(line)
		n := slices.IndexFunc(w, func(s string) bool { return strings.HasSuffix(s, "%") })
		if n < 3 {
			return nil, errors.New("df says something else")
		}
		size, err1 := strconv.ParseInt(w[n-3], 10, 50)
		free, err2 := strconv.ParseInt(w[n-1], 10, 50)
		if err1 != nil || err2 != nil {
			return nil, errors.New("df says something else")
		}
		out = append(out, Space{Folder: name, Bytes: size << 10, Free: max(free, 0) << 10})
	}
	return out, nil
}
