// SPDX-License-Identifier: AGPL-3.0-only

// Package oldservertest makes up a server with cPanel (ADR-0063), for tests and for the
// server checks: homes, and programs with the names of cPanel's that answer as its public
// documentation says. Nobody of the project has cPanel (ADR-0059).
package oldservertest

import (
	"archive/tar"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

// World is a made-up server. Its files are in a folder, as if that were its root.
type World struct {
	Dir      string
	Accounts []cpmovetest.Account
	// Packages are cPanel's fields of each, by its name. One that is not named here has no
	// limits.
	Packages map[string]map[string]any
	// Fields are further ones of accounts, by their names.
	Fields map[string]map[string]any
	// Own gives a home to its user; nil if nobody has to.
	Own func(home, user string) error
	// Program is what stands behind cPanel's programs that change something, by its path over
	// there: the one that runs now, if nobody says otherwise. Rooted says that the folder is
	// really the root of what runs there.
	Program string
	Rooted  bool
	// Web is its web server.
	Web Web
}

// seen is a path as the programs over there have it.
func (w *World) seen(p string) string {
	if w.Rooted {
		return p
	}
	return w.at(p)
}

// Where cPanel is.
const (
	panel   = "/usr/local/cpanel"
	answers = panel + "/made-up"
)

// Home is where an account's home is, on the old server.
func Home(a cpmovetest.Account) string { return cmp.Or(a.Home, "/home/"+a.User) }

// whmapi1 answers with what is in a file for each function.
const whmapi1 = `#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
here=$(dirname "$0")/../made-up
for a; do case $a in -*) ;; *) f=$a; break ;; esac; done
echo "whmapi1 $*" >>"$here/asked"
cat "$here/$f.json" 2>/dev/null && exit 0
IK_MADE_UP_SERVER="$here" exec 'PROGRAM' whmapi1 "$@"
`

// another is a script for one of the other programs of whm.go.
const another = `#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
IK_MADE_UP_SERVER='ANSWERS' exec 'PROGRAM' "$(basename "$0")" "$@"
`

// pkgacct packs what is prepared of an account, with its home if nobody says otherwise.
const pkgacct = `#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
here=$(dirname "$0")/../made-up
echo "pkgacct $*" >>"$here/asked"
home=yes z=z end=.gz
while [ $# -gt 2 ]; do
	case $1 in
	--skiphomedir) home=no ;;
	--nocompress) z='' end='' ;;
	--*) ;;
	*) echo "unknown: $1" >&2; exit 1 ;;
	esac
	shift
done
user=$1 to=$2
[ -d "$here/accounts/cpmove-$user" ] || { echo "There is no account $user" >&2; exit 1; }
[ -f "$here/broken-$user" ] && { echo "pkgacct is out of order" >&2; exit 1; }
jobs=$(crontab -u "$user" -l 2>/dev/null) && mkdir -p "$here/accounts/cpmove-$user/cron" && printf '%s\n' "$jobs" >"$here/accounts/cpmove-$user/cron/$user"
set -- -C "$here/accounts" "-c${z}f" "$to/cpmove-$user.tar$end" "cpmove-$user"
if [ $home = yes ]; then
	set -- "$@" --transform "s,^home$,cpmove-$user/homedir," --transform "s,^home/,cpmove-$user/homedir/," -C "$here/homes/$user" home
fi
tar "$@" || exit 1
echo "pkgacctfile is: $to/cpmove-$user.tar$end"
[ -f "$here/no-database-$user" ] && exit 2
exit 0
`

func (w *World) at(p string) string { return filepath.Join(w.Dir, filepath.FromSlash(p)) }

// Plant writes the server's files. It can be done again with other accounts: a file that
// is the same stays as it is, and one that is no longer there goes.
func (w *World) Plant() error {
	for _, a := range w.Accounts {
		if err := w.plant(a); err != nil {
			return fmt.Errorf("%s: %w", a.User, err)
		}
	}
	files := map[string]string{
		panel + "/bin/whmapi1": whmapi1, panel + "/scripts/pkgacct": pkgacct, panel + "/version": "11.130.0.12\n",
		"/etc/os-release": "NAME=\"AlmaLinux\"\nVERSION=\"8.10 (Cerulean Leopard)\"\nPRETTY_NAME=\"AlmaLinux 8.10 (Cerulean Leopard)\"\n",
	}
	files["/etc/passwd"] = w.users()
	if w.Program == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		w.Program = self
	}
	for _, name := range []string{panel + "/scripts/rebuildhttpdconf", panel + "/scripts/restartsrv_httpd", "/usr/sbin/exim"} {
		files[name] = strings.ReplaceAll(another, "ANSWERS", w.seen(answers))
	}
	for name, content := range files {
		files[name] = strings.ReplaceAll(content, "PROGRAM", w.Program)
	}
	if err := w.plantWeb(); err != nil {
		return err
	}
	for f, v := range w.answers() {
		b, err := json.Marshal(map[string]any{"metadata": map[string]any{"command": f, "reason": "OK", "result": 1, "version": 1}, "data": v})
		if err != nil {
			return err
		}
		files[answers+"/"+f+".json"] = string(b) + "\n"
	}
	for name, content := range files {
		if err := errors.Join(os.MkdirAll(filepath.Dir(w.at(name)), 0o755), os.WriteFile(w.at(name), []byte(content), 0o755)); err != nil { //nolint:gosec // nothing here is secret
			return err
		}
	}
	return nil
}

func (w *World) plant(a cpmovetest.Account) error {
	home, kept := w.at(Home(a)), w.at(answers+"/accounts/cpmove-"+a.User)
	link := w.at(answers + "/homes/" + a.User + "/home")
	if err := errors.Join(os.MkdirAll(home, 0o711), os.MkdirAll(kept, 0o700), os.MkdirAll(filepath.Dir(link), 0o700)); err != nil { //nolint:gosec // as cPanel has them
		return err
	}
	var b bytes.Buffer
	if err := a.Write(&b, "x", false); err != nil {
		return err
	}
	there := map[string]bool{home: true, kept: true}
	for t := tar.NewReader(&b); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		to := func(name string) string {
			name = strings.TrimPrefix(strings.TrimSuffix(name, "/"), "x")
			if in, ok := strings.CutPrefix(name+"/", "/homedir/"); ok {
				return filepath.Join(home, filepath.FromSlash(in))
			}
			return filepath.Join(kept, filepath.FromSlash(name))
		}
		name := to(h.Name)
		for p := name; !there[p]; p = filepath.Dir(p) {
			there[p] = true
		}
		if err := write(name, h, to(h.Linkname), t); err != nil {
			return err
		}
	}
	var gone []string
	for _, top := range []string{home, kept} {
		if err := filepath.WalkDir(top, func(p string, d os.DirEntry, err error) error {
			if err != nil || there[p] {
				return err
			}
			gone = append(gone, p)
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}); err != nil {
			return err
		}
	}
	for _, p := range gone {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(link); err != nil {
		// pkgacct packs what the link leads to.
		if err := os.Symlink(home, link); err != nil {
			return err
		}
	}
	if w.Own != nil {
		return w.Own(home, a.User)
	}
	return nil
}

// write writes an entry of an archive, if something else is there.
func write(name string, h *tar.Header, target string, r io.Reader) error {
	if h.Typeflag == tar.TypeDir {
		return os.MkdirAll(name, 0o755) //nolint:gosec // others read it, too
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil { //nolint:gosec // as above
		return err
	}
	if h.Typeflag == tar.TypeLink {
		a, err1 := os.Lstat(name)
		b, err2 := os.Lstat(target)
		if err1 == nil && err2 == nil && os.SameFile(a, b) {
			return nil
		}
		_ = os.Remove(name)
		return os.Link(target, name)
	}
	content, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(name); err == nil && bytes.Equal(old, content) { //nolint:gosec // a test's own
		return nil
	}
	return errors.Join(os.WriteFile(name, content, 0o644), os.Chtimes(name, h.ModTime, h.ModTime)) //nolint:gosec // others read it, too
}

// first is the account whose address is the server's own, too.
func (w *World) first() cpmovetest.Account {
	if len(w.Accounts) == 0 {
		return cpmovetest.Account{}
	}
	return w.Accounts[0]
}

// UID is the number that the account at i has there.
func UID(i int) int { return 5001 + i }

// users is the list of users: those that the system has there already, and the accounts.
func (w *World) users() string {
	out := "root:x:0:0:root:/root:/bin/bash\n"
	if b, err := os.ReadFile(w.at("/etc/passwd")); err == nil {
		out = ""
		for l := range strings.Lines(string(b)) {
			name, _, _ := strings.Cut(l, ":")
			if !slices.ContainsFunc(w.Accounts, func(a cpmovetest.Account) bool { return a.User == name }) {
				out += l
			}
		}
	}
	for i, a := range w.Accounts {
		out += fmt.Sprintf("%s:x:%d:%[2]d::%s:/usr/local/cpanel/bin/noshell\n", a.User, UID(i), Home(a))
	}
	return out
}

// answers are what whmapi1 says, by the function.
func (w *World) answers() map[string]any {
	accounts, versions, domains := []any{}, []any{}, []any{}
	packages := map[string]bool{}
	for _, a := range w.Accounts {
		bytes, files := size(w.at(Home(a)))
		part := path.Dir(Home(a))
		f := map[string]any{
			"user": a.User, "domain": a.Domain, "plan": cmp.Or(a.Plan, "undefined"), "owner": cmp.Or(a.Owner, "root"), "email": cmp.Or(a.Contact, "*unknown*"),
			"diskused": fmt.Sprintf("%dM", bytes>>20+1), "disklimit": "unlimited", "inodesused": files, "inodeslimit": "unlimited", "partition": strings.TrimPrefix(part, "/"),
			"suspended": 0, "suspendreason": "not suspended", "suspendtime": 0, "is_locked": 0, "mailbox_format": "maildir", "ip": w.ip(a), "ipv6": []any{},
			"shell": "/usr/local/cpanel/bin/noshell", "uid": "1001", "startdate": a.Since.Format("06 Jan 02 15:04"), "unix_startdate": a.Since.Unix(), "child_nodes": []any{},
			"theme": "jupiter", "temporary": 0, "outgoing_mail_suspended": 0, "maxsql": "unlimited", "maxaddons": "*unknown*",
		}
		if a.Limit > 0 {
			f["disklimit"] = fmt.Sprintf("%dM", a.Limit>>20)
		}
		if a.Suspended {
			f["suspended"], f["suspendreason"], f["suspendtime"] = 1, "Unknown", 1_700_000_000
		}
		for k, v := range w.Fields[a.User] {
			f[k] = v
		}
		accounts = append(accounts, f)
		if a.Plan != "" {
			packages[a.Plan] = true
		}
		add := func(d, kind string) {
			domains = append(domains, map[string]any{"domain": d, "domain_type": kind, "user": a.User, "user_owner": cmp.Or(a.Owner, "root"), "parent_domain": a.Domain, "docroot": Home(a) + "/public_html", "php_version": a.PHP, "port": "80"})
			if kind == "parked" {
				return
			}
			versions = append(versions, map[string]any{
				"vhost": d, "account": a.User, "account_owner": cmp.Or(a.Owner, "root"), "version": a.PHP, "main_domain": map[bool]int{true: 1}[kind == "main"],
				"documentroot": Home(a) + "/public_html", "homedir": Home(a), "php_fpm": 0, "is_suspended": 0, "phpversion_source": map[string]any{"domain": d},
			})
		}
		add(a.Domain, "main")
		for _, d := range a.Addons {
			add(d, "addon")
		}
		for _, d := range a.Parked {
			add(d, "parked")
		}
		for _, s := range a.Subs {
			add(s+"."+a.Domain, "sub")
		}
	}
	sold := []any{}
	names := []string{}
	for n := range packages {
		names = append(names, n)
	}
	for n := range w.Packages {
		if !packages[n] {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		f := map[string]any{
			"name": n, "QUOTA": "unlimited", "BWLIMIT": "unlimited", "MAXADDON": "unlimited", "MAXPARK": "unlimited", "MAXSUB": "unlimited", "MAXPOP": "unlimited", "MAXSQL": "unlimited", "MAXFTP": "unlimited",
			"MAX_EMAILACCT_QUOTA": "unlimited", "MAX_EMAIL_PER_HOUR": "unlimited", "HASSHELL": "n", "CGI": "y", "IP": "n", "FEATURELIST": "default", "LANG": "en", "CPMOD": "jupiter",
		}
		for k, v := range w.Packages[n] {
			f[k] = v
		}
		sold = append(sold, f)
	}
	return map[string]any{
		"listaccts": map[string]any{"acct": accounts}, "listpkgs": map[string]any{"pkg": sold},
		"php_get_vhost_versions": map[string]any{"versions": versions}, "get_domain_info": map[string]any{"domains": domains},
		"listips": map[string]any{"ip": []any{map[string]any{"ip": "10.0.0.7", "public_ip": w.ip(w.first()), "mainaddr": 1, "active": 1, "dedicated": 0, "used": 1, "if": "eth0", "netmask": "255.255.255.0"}}},
	}
}

func size(dir string) (bytes, files int64) {
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil {
			files++
			if fi, ierr := d.Info(); ierr == nil && fi.Mode().IsRegular() {
				bytes += fi.Size()
			}
		}
		return err
	})
	return bytes, files
}
