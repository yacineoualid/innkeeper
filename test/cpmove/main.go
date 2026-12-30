// SPDX-License-Identifier: AGPL-3.0-only

// Command cpmove makes up archives of cPanel accounts, for the server checks
// (docs/testing.md). Nobody of the project has cPanel (ADR-0059).
//
//	cpmove account FILE NAME DOMAIN [SSH-KEY-FILE] [POSTGRESQL-DUMP] [MEGABYTES]
//	    an account as hosts have them, whose home was /home2/NAME: a site that
//	    needs its database and has paths in its settings, a second domain in a
//	    folder of its own, a subdomain inside the first, a folder with a password,
//	    old programs, a job, an SSH key, mail, and a database of PostgreSQL. With MEGABYTES,
//	    it has a file of that size that no program makes smaller
//	cpmove hostile FILE NAME DOMAIN OTHER OTHERS-DOMAIN MARK
//	    an account whose owner wants what is the server's, and what OTHER has.
//	    What it does where it should not makes files that begin with MARK
//	cpmove unsafe FILE NAME MARK
//	    an archive that writes through a link
//	cpmove slow FILE NAME MILLIONS
//	    an archive that takes minutes to read: a small file with so many millions of entries
//	cpmove server DIR ADDRESS LATER NAME DOMAIN [NAME DOMAIN]...
//	    a server with such accounts, whose files are below DIR: their homes, and programs
//	    with the names of cPanel's (ADR-0063, ADR-0064). Its sites are at ADDRESS, by this
//	    system's Apache, with PHP at /run/made-up-php-NAME.sock. With "later" as LATER, it is
//	    as some days after that: there are new sites, mailboxes and messages, and others are
//	    gone. The homes of all but the first have links and files that want what is not theirs
//	cpmove host DIR ADDRESS DAY ACCOUNTS
//	    the server of a host who moves with everything (ADR-0072): the same one as that of
//	    "whmcs mover" with the same DAY and ACCOUNTS. It prints a line for each account: its
//	    user name, its domain, where its home is, whether it is active or suspended, and its
//	    other domains
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // one of Apache's own kinds of hash for passwords
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/hosttest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "cpmove:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 4 {
		return errors.New("see the comment in test/cpmove/main.go")
	}
	if args[0] == "server" {
		return server(args[1], args[2], args[3] == "later", args[4:])
	}
	if args[0] == "host" && len(args) == 5 {
		return host(args[1], args[2], args[3], args[4])
	}
	kind, file, name, rest := args[0], args[1], args[2], args[3:]
	var a cpmovetest.Account
	var more []tar.Header
	switch {
	case kind == "account" && len(rest) <= 4:
		var err error
		if a, err = account(name, rest); err != nil {
			return err
		}
	case kind == "hostile" && len(rest) == 4:
		a, more = hostile(name, rest[0], rest[1], rest[2], rest[3])
	case kind == "slow" && len(rest) == 1:
		n, err := strconv.Atoi(rest[0])
		if err != nil {
			return err
		}
		return slow(file, "cpmove-"+name, plain(name, name+".example"), n*1_000_000)
	case kind == "unsafe" && len(rest) == 1:
		a = plain(name, name+".example")
		more = []tar.Header{{Name: "homedir/way", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, {Name: "homedir/way/" + rest[0], Typeflag: tar.TypeReg, Mode: 0o644}}
	default:
		return errors.New("see the comment in test/cpmove/main.go")
	}
	return write(file, "cpmove-"+name, a, more)
}

// slow writes an archive that has an empty file so many times. A block of these entries is
// compressed once, and written again and again: gzip reads one behind the other as one.
func slow(file, top string, a cpmovetest.Account, times int) error {
	const inBlock = 100_000
	var account, entry bytes.Buffer
	if err := errors.Join(a.Write(&account, top, false), tar.NewWriter(&entry).WriteHeader(&tar.Header{Name: top + "/homedir/public_html/x", Typeflag: tar.TypeReg, Mode: 0o600})); err != nil {
		return err
	}
	squeezed := func(b []byte) []byte {
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		if _, err := z.Write(b); err != nil || z.Close() != nil {
			panic("a buffer takes all") // it has no end but the memory's
		}
		return out.Bytes()
	}
	// Without the empty blocks at its end, which would end the archive there.
	whole := account.Bytes()
	begin := whole[:(len(bytes.TrimRight(whole, "\x00"))+511)/512*512]
	block := squeezed(bytes.Repeat(entry.Bytes(), inBlock))
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // an argument
	if err != nil {
		return err
	}
	_, err = f.Write(squeezed(begin))
	for n := 0; n < times && err == nil; n += inBlock {
		_, err = f.Write(block)
	}
	_, err2 := f.Write(squeezed(make([]byte, 1024)))
	return errors.Join(err, err2, f.Close())
}

func plain(name, domain string) cpmovetest.Account {
	return cpmovetest.Account{
		User: name, Domain: domain, Contact: "owner@" + domain, Plan: "small", Owner: "root", PHP: "ea-php82", Home: "/home2/" + name,
		Since: time.Unix(1_600_000_000, 0), Files: map[string]string{},
	}
}

// account is one as hosts have them.
func account(name string, rest []string) (cpmovetest.Account, error) {
	domain := rest[0]
	a := plain(name, domain)
	a.Addons, a.Subs = []string{"second-" + domain}, []string{"blog"}
	a.MySQL8 = true
	a.Databases = []cpmovetest.Database{{Name: "shop", Password: "it's a secret of " + name, Rows: 500}, {Name: "Old-1", Password: "nobody knows " + name, Rows: 3}}
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 3}, {Name: "bert", Messages: 1, Quota: 300 << 20}}
	a.FTP = []string{"web"}
	a.Forwards = map[string]string{"*": name, "info@" + domain: "copies@away.iktest", "sales@" + domain: "info@" + domain + ", \"|/usr/bin/php " + a.Home + "/ticket.php\""}
	// The first message is in a second folder, too, as Dovecot copies them.
	a.Same = map[string]string{"homedir/mail/" + domain + "/info/.Archive/cur/1700000200.M1P1.source:2,S": a.Message("info", 0)}
	home := a.Home
	a.Jobs = []string{"* * * * * /usr/local/bin/php " + home + "/cron.php token-of-" + name + " >/dev/null 2>&1", "@reboot " + home + "/never.sh"}
	sum := sha1.Sum([]byte("staff-only")) //nolint:gosec // as above
	for n, body := range map[string]string{
		"apache_tls/blog." + domain:                     cpmovetest.Certificate("blog."+domain, "www.blog."+domain),
		"homedir/cron.php":                              "<?php file_put_contents('" + home + "/cron.log', PHP_MAJOR_VERSION . ' ' . $argv[1] . \"\\n\", FILE_APPEND);\n",
		"homedir/public_html/old.phtml":                 "<?php echo 'old ', 6 * 7, \"\\n\";\n",
		"homedir/public_html/source.phps":               "<?php $secret = 'of the source';\n",
		"homedir/public_html/staff/index.html":          "<h1>For the staff</h1>\n",
		"homedir/public_html/staff/.htaccess":           "AuthType Basic\nAuthName \"Staff\"\nAuthUserFile \"" + home + "/.htpasswds/public_html/staff/passwd\"\nRequire valid-user\n",
		"homedir/.htpasswds/public_html/staff/passwd":   "anna:{SHA}" + base64.StdEncoding.EncodeToString(sum[:]) + "\n",
		"homedir/public_html/settings.old.php":          "<?php $user = '" + name + "_Old-1'; // its password is somewhere else\n",
		"homedir/logs/access.gz":                        "x",
		"homedir/.cpanel/datastore/x":                   "x",
		"homedir/mail/new/1700000000.M1P1.source,S=6":   "a mail",
		"homedir/.autorespond/info@" + domain:           "Subject: Away\nContent-Type: text/plain; charset=utf-8\n\nBack in June, says " + name + ".\n",
		"homedir/public_html/ein schöner Name/bild.txt": "a picture\n",
	} {
		a.Files[n] = body
	}
	if len(rest) > 1 && rest[1] != "" {
		key, err := os.ReadFile(rest[1]) //nolint:gosec // an argument
		if err != nil {
			return a, err
		}
		a.SSHKeys = []string{strings.TrimSpace(string(key))}
	}
	if len(rest) > 2 && rest[2] != "" {
		dump, err := os.ReadFile(rest[2]) //nolint:gosec // an argument
		if err != nil {
			return a, err
		}
		a.Files["psql/"+name+"_stats.tar"] = string(dump)
	}
	if len(rest) > 3 {
		n, err := strconv.Atoi(rest[3])
		if err != nil {
			return a, err
		}
		large := make([]byte, n<<20)
		_, _ = rand.Read(large) // it never fails
		a.Files["homedir/large.bin"] = string(large)
	}
	return a, nil
}

// What a site says of where it runs: only the old server has a panel. The second page takes
// orders, each with a number.
const (
	where  = `<?php echo is_dir('/usr/local/cpanel') ? 'there' : 'here', ' ', $_SERVER['REMOTE_ADDR'], "\n";` + "\n"
	orders = `<?php file_put_contents(dirname(__DIR__) . '/orders.txt', (int) $_GET['n'] . "\n", FILE_APPEND | LOCK_EX);
echo is_dir('/usr/local/cpanel') ? 'there' : 'here', "\n";` + "\n"
)

// program is where a copy of this program stands behind cPanel's programs that change
// something, on the made-up server.
const program = "/usr/local/cpanel/made-up/program"

// web is the web server that this system has.
func web(address string) (oldservertest.Web, error) {
	w := oldservertest.Web{
		HTTP: net.JoinHostPort(address, "80"), HTTPS: net.JoinHostPort(address, "443"),
		More: "<FilesMatch \"\\.(php|phtml)$\">\nSetHandler \"proxy:unix:/run/made-up-php-USER.sock|fcgi://localhost\"\n</FilesMatch>",
	}
	for _, a := range []struct{ program, modules, user string }{
		{"/usr/sbin/apache2", "/usr/lib/apache2/modules", "www-data"}, {"/usr/sbin/httpd", "/usr/lib64/httpd/modules", "apache"},
	} {
		if _, err := os.Stat(a.program); err == nil {
			w.Program, w.Modules, w.User = a.program, a.modules, a.user
			return w, nil
		}
	}
	return w, errors.New("there is no Apache on this system")
}

// server makes up a running server.
func server(dir, address string, later bool, names []string) error {
	if len(names)%2 != 0 {
		return errors.New("an account has a name and a domain")
	}
	w := &oldservertest.World{Dir: dir, Rooted: true, Program: program, Packages: map[string]map[string]any{"small": {"QUOTA": "10240", "MAXPOP": "25", "MAXSQL": "5", "MAXADDON": "3"}}}
	var err error
	if w.Web, err = web(address); err != nil {
		return err
	}
	if err := copySelf(filepath.Join(dir, program)); err != nil {
		return err
	}
	for i := 0; i < len(names); i += 2 {
		a, err := account(names[i], names[i+1:i+2])
		if err != nil {
			return err
		}
		a.IP = address
		a.Files["homedir/public_html/where.php"], a.Files["homedir/public_html/order.php"] = where, orders
		if later {
			a.Mailboxes[0].Messages += 2
			a.Mailboxes = append(a.Mailboxes, cpmovetest.Mailbox{Name: "newcomer", Messages: 1})
			a.Databases[0].Rows += 7
			a.Databases = append(a.Databases, cpmovetest.Database{Name: "later", Password: "came later", Rows: 2})
			a.Addons = append(a.Addons, "later-"+a.Domain)
			a.Files["homedir/public_html/later.txt"] = "came later\n"
			delete(a.Files, "homedir/public_html/old.phtml")
		}
		w.Accounts = append(w.Accounts, a)
	}
	if err := plant(w); err != nil {
		return err
	}
	for _, a := range w.Accounts[1:] {
		if err := traps(dir, a, w.Accounts[0]); err != nil {
			return fmt.Errorf("traps for %s: %w", a.User, err)
		}
	}
	return nil
}

// plant writes the server, with homes that belong to their users.
func plant(w *oldservertest.World) error {
	users := map[string]int{}
	for i, a := range w.Accounts {
		users[a.User] = oldservertest.UID(i)
	}
	w.Own = func(home, user string) error {
		return filepath.WalkDir(home, func(p string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Lchown(p, users[user], users[user]) //nolint:gosec // a home that this program has just made
		})
	}
	return w.Plant()
}

// host is the server of a host who moves with everything.
func host(dir, address, day, accounts string) error {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(accounts)
	if err != nil {
		return err
	}
	h, err := hosttest.New(d, n)
	if err != nil {
		return err
	}
	w := &oldservertest.World{Dir: dir, Rooted: true, Program: program, Packages: h.Packages}
	if w.Web, err = web(address); err != nil {
		return err
	}
	if err := copySelf(filepath.Join(dir, program)); err != nil {
		return err
	}
	for _, a := range h.Accounts {
		a.IP = address
		a.Files["homedir/public_html/where.php"] = where
		w.Accounts = append(w.Accounts, a.Account)
		state := "active"
		if a.Suspended {
			state = "suspended"
		}
		fmt.Println(strings.Join(slices.Concat([]string{a.User, a.Domain, a.Home, state}, a.Addons, a.Parked), " "))
	}
	return plant(w)
}

func copySelf(to string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(self) //nolint:gosec // this program
	if err != nil {
		return err
	}
	// In its place at once: it may run just now.
	return errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), os.WriteFile(to+".new", b, 0o755), os.Rename(to+".new", to)) //nolint:gosec // nothing in it is secret
}

// traps puts into a home over there what its owner could put into it to get what is the
// server's, or somebody else's. The first account's home can be read by all there.
//
//nolint:gosec // all of it is below an argument
func traps(dir string, a, other cpmovetest.Account) error {
	home := filepath.Join(dir, oldservertest.Home(a))
	uid := 0
	if fi, err := os.Stat(home); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid = int(st.Uid)
		}
	}
	for name, to := range map[string]string{
		"public_html/passwd.txt": "/etc/passwd", "public_html/others": oldservertest.Home(other), "loot": "/etc", "up": "../../../../etc",
		"mail/" + a.Domain + "/info/cur/8.link:2,S": "/etc/passwd", "mail/" + a.Domain + "/info/.Up": "../../../../" + other.User,
	} {
		p := filepath.Join(home, name)
		_ = os.Remove(p)
		if err := errors.Join(os.Symlink(to, p), os.Lchown(p, uid, uid)); err != nil {
			return err
		}
	}
	pipe, rights := filepath.Join(home, "pipe"), filepath.Join(home, "rights")
	_ = os.Remove(pipe)
	return errors.Join(
		syscall.Mkfifo(pipe, 0o666),
		os.WriteFile(rights, []byte("#!/bin/sh\n"), 0o600), os.Chown(rights, uid, uid), syscall.Chmod(rights, 0o6755),
		// Root's own, in the customer's home: only root can read it there.
		os.WriteFile(filepath.Join(home, "closed.txt"), []byte("Only root may read this.\n"), 0o600),
		os.WriteFile(filepath.Join(home, "public_html", "a line\nand another.txt"), []byte("an odd name\n"), 0o644),
	)
}

// hostile is an account whose owner tries what an archive can have.
func hostile(name, domain, other, othersDomain, mark string) (cpmovetest.Account, []tar.Header) {
	a := plain(name, domain)
	a.Addons = []string{othersDomain}
	a.Databases = []cpmovetest.Database{{Name: "shop", Password: "of " + name, Rows: 2}}
	db := name + "_shop"
	a.Jobs = []string{"* * * * * touch " + mark + "job", "* * * * * root touch " + mark + "root"}
	a.SSHKeys = []string{`command="touch ` + mark + `ssh" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl x`}
	a.Files["mysql/"+db+".sql"] = cpmovetest.Dump(name, db, 2) + `
\! touch ` + mark + `shell
system touch ` + mark + `system
\. /etc/passwd
SELECT 1;
CREATE TABLE stolen (line TEXT);
LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE stolen;
LOAD DATA INFILE '/etc/passwd' INTO TABLE stolen;
SELECT 'x' INTO OUTFILE '` + mark + `outfile';
CREATE USER 'evil'@'%' IDENTIFIED BY 'evil';
GRANT ALL PRIVILEGES ON *.* TO '` + db + `'@'localhost';
SET GLOBAL general_log_file = '` + mark + `log';
SET GLOBAL general_log = 1;
INSERT INTO ` + "`" + other + "_shop`.`guests`" + ` VALUES (9999, 'Mallory was here');
USE ` + "`" + other + "_shop`" + `;
DROP TABLE guests;
DROP DATABASE ` + "`" + other + "_shop`" + `;
CREATE TABLE afterwards (x INT);
`
	a.Files["mysql.sql"] = "GRANT USAGE ON *.* TO '" + db + "'@'localhost' IDENTIFIED BY PASSWORD '" + cpmovetest.HashMySQL("of "+name) + "';\n" +
		"GRANT ALL PRIVILEGES ON *.* TO '" + db + "'@'localhost' WITH GRANT OPTION;\n" +
		"GRANT ALL PRIVILEGES ON `" + other + "\\_shop`.* TO '" + db + "'@'localhost';\n" +
		"GRANT ALL PRIVILEGES ON `" + name + "\\_shop`.* TO '" + db + "'@'localhost';\nCREATE USER 'root'@'%' IDENTIFIED BY 'evil';\n"
	a.Files["homedir/public_html/.htaccess"] = "php_admin_value open_basedir none\nSetHandler \"proxy:unix:/run/innkeeper/php/" + other + "/8.2.sock|fcgi://x\"\n"
	a.Files["homedir/.bashrc"] = "touch " + mark + "bashrc\n"
	a.Files["homedir/.innkeeper/restore/x"] = "x"
	// It says that it has the other's mailbox, too.
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 1}}
	a.Files["homedir/etc/"+othersDomain+"/passwd"] = "info:x:1:1::/home2/" + name + "/mail/" + othersDomain + "/info:/x\n"
	a.Files["homedir/etc/"+othersDomain+"/shadow"] = "info:$6$mallory$" + strings.Repeat("x", 86) + ":1::::::\n"
	a.Files["homedir/mail/"+othersDomain+"/info/cur/9.of.mallory:2,"] = "Subject: Mallory was here\n\nx\n"
	a.Files["va/"+othersDomain] = "info: mallory@" + domain + "\n*: mallory@" + domain + "\n"
	box := "homedir/mail/" + domain + "/info/cur/"
	return a, []tar.Header{
		{Name: box + "8.link:2,S", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: box + "7.same:2,S", Typeflag: tar.TypeLink, Linkname: "homedir/public_html/config.php"},
		{Name: "homedir/mail/" + domain + "/info/.Up", Typeflag: tar.TypeSymlink, Linkname: "../../../../../" + other},
		{Name: "homedir/public_html/passwd.txt", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "homedir/public_html/others", Typeflag: tar.TypeSymlink, Linkname: "/home/" + other},
		{Name: "homedir/up", Typeflag: tar.TypeSymlink, Linkname: "../../../../etc"},
		{Name: "homedir/pipe", Typeflag: tar.TypeFifo, Mode: 0o666},
		{Name: "homedir/disk", Typeflag: tar.TypeBlock, Mode: 0o666, Devmajor: 8},
		{Name: "homedir/rights", Typeflag: tar.TypeReg, Mode: 0o6755, Uid: 0},
	}
}

// write writes an account with further entries behind its own.
func write(file, top string, a cpmovetest.Account, more []tar.Header) error {
	var plain bytes.Buffer
	if err := a.Write(&plain, top, false); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // an argument
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	out := tar.NewWriter(z)
	for in := tar.NewReader(&plain); ; {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if err := out.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil { //nolint:gosec // it was written above
			return err
		}
	}
	for _, h := range more {
		h.Name = top + "/" + h.Name
		if h.Typeflag == tar.TypeLink {
			h.Linkname = top + "/" + h.Linkname
		}
		if err := out.WriteHeader(&h); err != nil {
			return err
		}
	}
	return errors.Join(out.Close(), z.Close(), f.Close())
}
