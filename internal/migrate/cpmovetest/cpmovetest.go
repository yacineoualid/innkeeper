// SPDX-License-Identifier: AGPL-3.0-only

// Package cpmovetest makes up accounts as cPanel's archives have them, for
// tests and checks. Nobody of the project has cPanel (ADR-0059), so the
// formats are those that its public documentation names, that Innkeeper
// assumes (ADR-0018), and that reports of hosts will show.
//
// What is in them works: the dumps can be loaded, the mail can be read, the
// site needs its database, and the passwords fit their hashes.
package cpmovetest

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	cryptorand "crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // MySQL's own hash of a password
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/mysqlpass"
)

// Password is the password of everybody in a made-up account, except for the
// databases, and passwordHash its hash as cPanel writes them (sha512-crypt).
const (
	Password     = "Winter-Morning-7"
	passwordHash = "$6$inkpflaume$woMTlE9pnaJpLbTRiKtAAbK.k.ynhTlLVN7WQ..3Hlclrdt/uh.7WjTYKcDTIE4dVI7T.7EFpWqaxgaWJNu/h0" //nolint:gosec // nobody has this password
)

// IP is the address of the made-up source server.
const IP = "192.0.2.7"

// Account is a made-up account. A zero field leaves its part out.
type Account struct {
	User    string
	Plan    string
	Owner   string // root, or a reseller
	Contact string
	Domain  string
	Addons  []string // domains with a folder of their own
	Parked  []string // other names of the main domain
	Subs    []string // the part before the main domain
	PHP     string   // such as ea-php82
	Limit   int64    // on the disk, in bytes; 0 for none
	Since   time.Time

	Mailboxes []Mailbox
	Forwards  map[string]string // from an address or *, to what the alias file has
	Databases []Database
	Jobs      []string
	FTP       []string // the part before the domain; each has the folder public_html/NAME
	SSHKeys   []string
	// Suspended says that nobody signs in to anything of it, as "What Happens When You Suspend an Account" of
	// cPanel's documentation has it.
	Suspended bool
	// Home is where the home was; empty for /home/USER.
	Home string
	// IP is the address of its sites there; empty for the one above.
	IP string
	// MySQL8 has the databases come from MySQL 8 instead of MariaDB.
	MySQL8 bool

	// Files are further files of the archive, by their path in it.
	Files map[string]string
	// Same are hard links behind all files, by their path, with that of the file.
	Same map[string]string
}

// Mailbox is a mailbox at the account's main domain.
type Mailbox struct {
	Name     string
	Quota    int64
	Messages int
}

// Database is a MySQL database with one user, both named after the account.
type Database struct {
	Name     string // the part after the account's name and _
	Password string
	Rows     int
}

// HashMySQL returns the hash that mysql_native_password keeps.
func HashMySQL(password string) string {
	a := sha1.Sum([]byte(password)) //nolint:gosec // as above
	b := sha1.Sum(a[:])             //nolint:gosec // as above
	return "*" + strings.ToUpper(hex.EncodeToString(b[:]))
}

const letters = "abcdefghijklmnoprstuvwz"

// Word returns a made-up word. It is nobody's name, as it has no meaning.
func Word(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

// MakeUp returns an account whose names are all made up by r.
func MakeUp(r *rand.Rand) Account {
	a := Account{
		User: Word(r, 8), Plan: Word(r, 7), Owner: Word(r, 6), Domain: Word(r, 6+r.Intn(8)) + ".com",
		PHP: []string{"ea-php74", "ea-php81", "ea-php82", "ea-php83"}[r.Intn(4)], Limit: int64(1+r.Intn(20)) << 30,
		Since: time.Date(2015+r.Intn(10), 3, 4, 5, 6, 7, 0, time.UTC), Forwards: map[string]string{},
	}
	a.Contact = Word(r, 7) + "@" + Word(r, 9) + ".net"
	for range r.Intn(3) {
		a.Addons = append(a.Addons, Word(r, 9)+".net")
	}
	if r.Intn(3) == 0 {
		a.Parked = append(a.Parked, Word(r, 9)+".org")
	}
	if r.Intn(2) == 0 {
		a.Subs = append(a.Subs, Word(r, 5))
	}
	for range 1 + r.Intn(3) {
		a.Mailboxes = append(a.Mailboxes, Mailbox{Name: Word(r, 6), Quota: int64(r.Intn(2)) << 28, Messages: r.Intn(4)})
	}
	if r.Intn(2) == 0 {
		a.Mailboxes = append(a.Mailboxes, Mailbox{Name: []string{"info", "mail", "account", "sales"}[r.Intn(4)], Messages: 1})
	}
	a.Forwards[Word(r, 6)+"@"+a.Domain] = a.Contact
	a.Forwards["*"] = []string{a.User, `":fail: No Such User Here"`, ":blackhole:"}[r.Intn(3)]
	if r.Intn(4) == 0 {
		a.Forwards[Word(r, 6)+"@"+a.Domain] = `"|/usr/local/bin/php -q /home/` + a.User + "/" + Word(r, 8) + ".php " + Word(r, 12) + `"`
	}
	for range 1 + r.Intn(2) {
		a.Databases = append(a.Databases, Database{Name: Word(r, 5), Password: Word(r, 14), Rows: 1 + r.Intn(5)})
	}
	a.Jobs = []string{"*/5 * * * * /usr/local/bin/php /home/" + a.User + "/" + Word(r, 7) + ".php " + Word(r, 12) + " >/dev/null 2>&1"}
	if r.Intn(2) == 0 {
		a.Jobs = append(a.Jobs, "@daily wget -q -O - https://"+a.Domain+"/"+Word(r, 6))
	}
	a.FTP = []string{Word(r, 6)}
	a.Suspended = r.Intn(10) == 0
	return a
}

// Names returns everything in the account that is somebody's name, and every
// secret. None of it may be in a report of the form.
func (a Account) Names() []string {
	out := []string{a.User, a.Plan, a.Owner, a.Contact, a.Domain}
	out = append(out, a.Addons...)
	out = append(out, a.Parked...)
	out = append(out, a.Subs...)
	out = append(out, a.FTP...)
	for _, m := range a.Mailboxes {
		out = append(out, m.Name)
	}
	for _, d := range a.Databases {
		out = append(out, d.Name, d.Password)
	}
	for k, v := range a.Forwards {
		out = append(out, k, v)
	}
	out = append(out, a.Jobs...)
	return append(out, Password, passwordHash)
}

func (a Account) home() string { return cmp.Or(a.Home, "/home/"+a.User) }

func (a Account) ip() string { return cmp.Or(a.IP, IP) }

// contents returns the archive's files by their path. A name that ends with /
// is a folder.
func (a Account) contents() map[string]string {
	f := map[string]string{
		"version":       "pkgacct version: 10\narchive version: 4\n",
		"shell":         "/usr/local/cpanel/bin/jailshell\n",
		"homedir_paths": a.home() + "\n",
		"quota":         fmt.Sprintf("%d\n", a.Limit),
		"shadow":        passwordHash,
		"homedir/":      "", "logs/": "", "suspended/": "", "locale/": "",
	}
	kv := []string{
		"BWLIMIT=unlimited", "CONTACTEMAIL=" + a.Contact, "CONTACTEMAIL2=", "DEMO=0", "DNS=" + a.Domain, "FEATURELIST=default",
		"HASCGI=0", "HASDKIM=1", "HASSPF=1", "IP=" + a.ip(), "LANG=english", "LOCALE=en", "MAILBOX_FORMAT=maildir", "MAXPOP=unlimited",
		"MAXSQL=10", "MAX_EMAIL_PER_HOUR=0", "MTIME=1700000000", "OWNER=" + a.Owner, "PLAN=" + a.Plan, "RS=jupiter",
		fmt.Sprintf("STARTDATE=%d", a.Since.Unix()), "USER=" + a.User,
	}
	if a.Limit > 0 {
		kv = append(kv, fmt.Sprintf("DISK_BLOCK_LIMIT=%d", a.Limit>>10))
	}
	if a.Suspended {
		kv = append(kv, "SUSPENDED=1", "SUSPENDTIME=1700000000")
	}
	for i, d := range append(slices.Clone(a.Addons), a.Parked...) {
		kv = append(kv, fmt.Sprintf("DNS%d=%s", i+1, d))
	}
	slices.Sort(kv)
	f["cp/"+a.User] = "# cPanel -- If you edit this file directly you must run a program\n" + strings.Join(kv, "\n") + "\n"
	a.web(f)
	a.mail(f)
	a.databases(f)
	if len(a.Jobs) > 0 {
		f["cron/"+a.User] = "MAILTO=\"\"\nSHELL=\"/usr/local/cpanel/bin/jailshell\"\n" + strings.Join(a.Jobs, "\n") + "\n"
	}
	hash := passwordHash
	if a.Suspended {
		hash = "!!" + hash
	}
	ftp := fmt.Sprintf("%s:%s:1001:1001::%s:/bin/ftpsh\n%[1]s_logs:%[2]s:1001:1001::/etc/apache2/logs/domlogs/%[1]s:/bin/ftpsh\n", a.User, hash, a.home())
	for _, n := range a.FTP {
		ftp += fmt.Sprintf("%s@%s:%s:1001:1001:%s:%s/public_html/%[1]s:/bin/ftpsh\n", n, a.Domain, hash, a.User, a.home())
	}
	f["proftpdpasswd"] = ftp
	if len(a.SSHKeys) > 0 {
		f["homedir/.ssh/authorized_keys"] = strings.Join(a.SSHKeys, "\n") + "\n"
	}
	maps.Copy(f, a.Files)
	return f
}

// web adds the domains, their folders, certificates and zones.
func (a Account) web(f map[string]string) {
	main := "---\n"
	list := func(name string, l []string) {
		if len(l) == 0 {
			main += name + ": []\n"
			return
		}
		main += name + ":\n"
		for _, x := range l {
			main += "  - " + x + "\n"
		}
	}
	subs := []string{}
	for _, s := range a.Subs {
		subs = append(subs, s+"."+a.Domain)
	}
	if len(a.Addons) == 0 {
		main += "addon_domains: {}\n"
	} else {
		main += "addon_domains:\n"
		for _, d := range a.Addons {
			via := strings.ReplaceAll(d, ".", "") + "." + a.Domain
			main += "  " + d + ": " + via + "\n"
			subs = append(subs, via)
		}
	}
	main += "main_domain: " + a.Domain + "\n"
	list("parked_domains", a.Parked)
	list("sub_domains", subs)
	f["userdata/main"] = main

	site := func(name, folder string, aliases []string) {
		slices.Sort(aliases)
		f["userdata/"+name] = "---\ndocumentroot: " + a.home() + "/" + folder + "\ngroup: " + a.User + "\nhascgi: 0\nhomedir: " + a.home() +
			"\nip: " + a.ip() + "\nowner: " + a.Owner + "\nphpversion: " + a.PHP + "\nport: 80\nserveradmin: webmaster@" + name +
			"\nserveralias: " + strings.Join(aliases, " ") + "\nservername: " + name + "\nusecanonicalname: Off\nuser: " + a.User + "\n"
		f["userdata/"+name+"_SSL"] = strings.Replace(f["userdata/"+name], "port: 80", "port: 443", 1)
		f["userdata/"+name+".cache"] = "\x04\x11"
		f["homedir/"+folder+"/index.php"] = page(name)
		f["homedir/"+folder+"/style.css"] = "body { color: #123; }\n"
		f["homedir/"+folder+"/.htaccess"] = "# php -- BEGIN cPanel-generated handler, do not edit\n<IfModule mime_module>\n  AddHandler application/x-httpd-" + a.PHP +
			" .php .php8 .phtml\n</IfModule>\n# php -- END cPanel-generated handler, do not edit\nRewriteEngine On\nRewriteRule ^old$ /new [R=301,L]\n"
	}
	names := []string{"www." + a.Domain, "mail." + a.Domain}
	for _, d := range a.Parked {
		names = append(names, d, "www."+d)
	}
	site(a.Domain, "public_html", names)
	for _, s := range a.Subs {
		site(s+"."+a.Domain, "public_html/"+s, []string{"www." + s + "." + a.Domain})
	}
	for _, d := range a.Addons {
		via := strings.ReplaceAll(d, ".", "") + "." + a.Domain
		site(via, d, []string{d, "www." + d, "www." + via})
	}
	for _, d := range slices.Concat([]string{a.Domain}, a.Addons, a.Parked) {
		f["dnszones/"+d+".db"] = zone(d, a.ip())
		key := Certificate(d, "www."+d)
		f["apache_tls/"+d] = key
		f["domainkeys/private/"+d], f["domainkeys/public/"+d] = signingKey()
	}
	if len(a.Databases) > 0 {
		d := a.Databases[0]
		f["homedir/public_html/config.php"] = "<?php\ndefine('DB_NAME', '" + a.User + "_" + d.Name + "');\ndefine('DB_USER', '" + a.User + "_" + d.Name +
			"');\ndefine('DB_PASSWORD', '" + strings.ReplaceAll(d.Password, "'", `\'`) + "');\ndefine('DB_HOST', 'localhost');\ndefine('HOME', '" + a.home() + "/public_html/');\n"
		f["homedir/public_html/guests.php"] = Guests
	}
}

// signingKey is one key for all made-up domains, as making them takes long, as cPanel
// keeps it: PKCS #1, of 2048 bits.
var signingKey = sync.OnceValues(func() (private, public string) {
	k, err := rsa.GenerateKey(cryptorand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})), string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
})

func page(name string) string {
	return "<?php echo '<title>" + name + "</title><h1>" + name + "</h1><p>PHP ', PHP_MAJOR_VERSION, '</p>';\n"
}

// Guests is a page that shows what is in the first database. It reads its settings by an absolute path, as many programs do.
const Guests = `<?php
$home = dirname(__FILE__);
require $home . '/config.php';
require_once HOME . 'config.php';
$db = new mysqli(DB_HOST, DB_USER, DB_PASSWORD, DB_NAME);
foreach ($db->query('SELECT name FROM guests ORDER BY id') as $row) {
    echo '<li>', htmlspecialchars($row['name']), "</li>\n";
}
`

func zone(d, ip string) string {
	return "; cPanel first:110.0.5 latest:110.0.5\n; Zone file for " + d + "\n$TTL 14400\n" +
		d + ".\t86400\tIN\tSOA\tns1.host.example.\troot.host.example.\t(\n\t\t2026122801 ;Serial Number\n\t\t3600 ;refresh\n\t\t1800 ;retry\n\t\t1209600 ;expire\n\t\t86400 ;minimum\n\t)\n" +
		d + ".\t86400\tIN\tNS\tns1.host.example.\n" + d + ".\t86400\tIN\tNS\tns2.host.example.\n" +
		d + ".\t14400\tIN\tA\t" + ip + "\n" + d + ".\t14400\tIN\tMX\t0\t" + d + ".\n" +
		"mail\t14400\tIN\tCNAME\t" + d + ".\nwww\t14400\tIN\tCNAME\t" + d + ".\nftp\t14400\tIN\tA\t" + ip + "\n" +
		"cpanel\t14400\tIN\tA\t" + ip + "\nwebmail\t14400\tIN\tA\t" + ip + "\nshop\t14400\tIN\tCNAME\tshops.example.net.\n" +
		d + ".\t14400\tIN\tTXT\t\"v=spf1 +a +mx +ip4:" + ip + " ~all\"\n" +
		d + ".\t14400\tIN\tTXT\t\"some-verification=abc123\"\n" +
		"default._domainkey\t14400\tIN\tTXT\t\"v=DKIM1; k=rsa; p=MIIB\"\n"
}

// Certificate returns a private key, a certificate for the names, and that of
// the made-up authority that signed it.
func Certificate(names ...string) string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
	if err != nil {
		panic(err)
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
	if err != nil {
		panic(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Made-up Authority"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	caDER, err := x509.CreateCertificate(cryptorand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		panic(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(80 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(cryptorand.Reader, c, ca, &key.PublicKey, caKey)
	if err != nil {
		panic(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})) +
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
}

// Message returns the path of a message in the inbox of a mailbox, the first being 0.
func (a Account) Message(box string, n int) string {
	f := map[string]string{}
	a.mail(f)
	at := fmt.Sprintf("homedir/mail/%s/%s/cur/17000000%02d.", a.Domain, box, n)
	for p := range f {
		if strings.HasPrefix(p, at) {
			return p
		}
	}
	return ""
}

func (a Account) mail(f map[string]string) {
	var passwd, shadow, quota string
	hash := passwordHash
	if a.Suspended {
		hash = "*LOCKED*" + hash
	}
	for _, m := range a.Mailboxes {
		box := "homedir/mail/" + a.Domain + "/" + m.Name
		passwd += fmt.Sprintf("%s:x:1001:1001::%s/mail/%s/%[1]s:%[2]s\n", m.Name, a.home(), a.Domain)
		shadow += m.Name + ":" + hash + ":19000::::::\n"
		if m.Quota > 0 {
			quota += fmt.Sprintf("%s:%d\n", m.Name, m.Quota)
		}
		for _, d := range []string{"", "/.Sent", "/.Trash"} {
			for _, x := range []string{"cur", "new", "tmp"} {
				f[box+d+"/"+x+"/"] = ""
			}
			if d != "" {
				f[box+d+"/maildirfolder"] = ""
			}
		}
		f[box+"/subscriptions"] = "V\t2\n\nSent\nTrash\n"
		uids := fmt.Sprintf("3 V1700000000 N%d G%032x\n", m.Messages+1, len(box))
		for i := range m.Messages {
			body := fmt.Sprintf("From: Somebody <somebody@example.org>\r\nTo: %s@%s\r\nSubject: Message %d\r\nDate: Mon, 01 Dec 2025 10:00:%02d +0000\r\nMessage-ID: <%[3]d.%[1]s@example.org>\r\n\r\nHello %[1]s.\r\n", m.Name, a.Domain, i+1, i%60)
			name := fmt.Sprintf("17000000%02d.M%dP1.source,S=%d,W=%[3]d", i, i+1, len(body))
			f[box+"/cur/"+name+":2,"+[]string{"S", "", "FS"}[i%3]] = body
			uids += fmt.Sprintf("%d :%s\n", i+1, name)
		}
		f[box+"/dovecot-uidlist"] = uids
		sent := fmt.Sprintf("From: %s@%s\r\nTo: somebody@example.org\r\nSubject: An answer\r\nDate: Tue, 02 Dec 2025 10:00:00 +0000\r\nMessage-ID: <sent.%[1]s@example.org>\r\n\r\nThank you.\r\n", m.Name, a.Domain)
		f[box+"/.Sent/cur/"+fmt.Sprintf("1700000100.M1P1.source,S=%d,W=%[1]d:2,S", len(sent))] = sent
	}
	if len(a.Mailboxes) > 0 {
		d := "homedir/etc/" + a.Domain + "/"
		f[d+"passwd"], f[d+"shadow"], f[d+"quota"] = passwd, shadow, quota
	}
	va := ""
	for _, k := range slices.Sorted(maps.Keys(a.Forwards)) {
		va += k + ": " + a.Forwards[k] + "\n"
	}
	f["va/"+a.Domain] = va
	f["vf/"+a.Domain], f["vad/"+a.Domain] = "", ""
}

// databases adds the dumps, as mysqldump of MariaDB 10.6 writes them, and the
// users with their rights.
func (a Account) databases(f map[string]string) {
	sql := ""
	add := func(user, password string, dbs ...string) {
		if a.Suspended {
			password = "nobody knows what it is meanwhile"
		}
		if a.MySQL8 {
			hash := mysqlpass.Make(password, "a'b\\c\n345678901234\x7f6")
			sql += fmt.Sprintf("CREATE USER '%s'@'localhost' IDENTIFIED WITH 'caching_sha2_password' AS '%s';\n", user,
				strings.NewReplacer("\\", "\\\\", "'", "\\'", "\n", "\\n").Replace(hash))
		} else {
			sql += fmt.Sprintf("GRANT USAGE ON *.* TO '%s'@'localhost' IDENTIFIED BY PASSWORD '%s';\n", user, HashMySQL(password))
		}
		for _, d := range dbs {
			sql += fmt.Sprintf("GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'localhost';\n", strings.ReplaceAll(d, "_", `\_`), user)
		}
	}
	var all []string
	for _, d := range a.Databases {
		all = append(all, a.User+"_"+d.Name)
	}
	add(a.User, Password, all...)
	for i, d := range a.Databases {
		add(all[i], d.Password, all[i])
		f["mysql/"+all[i]+".create"] = "CREATE DATABASE /*!32312 IF NOT EXISTS*/ `" + all[i] + "` /*!40100 DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci */;\n"
		f["mysql/"+all[i]+".sql"] = Dump(a.User, all[i], d.Rows)
		if a.MySQL8 {
			f["mysql/"+all[i]+".sql"] = Dump8(a.User, all[i], d.Rows)
		}
	}
	f["mysql.sql"] = sql
}

// Dump returns the dump of a database with guests, a view and a trigger.
func Dump(user, name string, rows int) string {
	values := make([]string, rows)
	for i := range values {
		values[i] = fmt.Sprintf("(%d,'Guest %[1]d of %s')", i+1, name)
	}
	return "-- MariaDB dump 10.19  Distrib 10.6.16-MariaDB, for Linux (x86_64)\n--\n-- Host: localhost    Database: " + name + `
-- ------------------------------------------------------
-- Server version	10.6.16-MariaDB-cll-lve

/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!40101 SET NAMES utf8mb4 */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;

DROP TABLE IF EXISTS ` + "`guests`" + `;
CREATE TABLE ` + "`guests`" + ` (
  ` + "`id` int(11) NOT NULL AUTO_INCREMENT,\n  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL,\n  PRIMARY KEY (`id`)" + `
) ENGINE=InnoDB AUTO_INCREMENT=100 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
LOCK TABLES ` + "`guests`" + ` WRITE;
INSERT INTO ` + "`guests`" + ` VALUES ` + strings.Join(values, ",") + `;
UNLOCK TABLES;
DELIMITER ;;
/*!50003 CREATE*/ /*!50017 DEFINER=` + "`" + user + "`@`localhost`" + `*/ /*!50003 TRIGGER trimmed BEFORE INSERT ON guests FOR EACH ROW SET NEW.name = TRIM(NEW.name) */;;
DELIMITER ;
/*!50001 CREATE ALGORITHM=UNDEFINED */
/*!50013 DEFINER=` + "`" + user + "`@`localhost`" + ` SQL SECURITY DEFINER */
/*!50001 VIEW ` + "`first_guest` AS select `guests`.`name` AS `name` from `guests` order by `guests`.`id` limit 1" + ` */;
/*!40014 SET FOREIGN_KEY_CHECKS=@OLD_FOREIGN_KEY_CHECKS */;
-- Dump completed
`
}

// Dump8 is Dump as MySQL 8 writes it, on a server that has replicas.
func Dump8(user, name string, rows int) string {
	return strings.NewReplacer(
		"-- MariaDB dump 10.19  Distrib 10.6.16-MariaDB, for Linux (x86_64)", "-- MySQL dump 10.13  Distrib 8.0.36, for Linux (x86_64)",
		"10.6.16-MariaDB-cll-lve", "8.0.36", "utf8mb4_unicode_ci", "utf8mb4_0900_ai_ci", "int(11)", "int",
		"\nDROP TABLE", "SET @MYSQLDUMP_TEMP_LOG_BIN = @@SESSION.SQL_LOG_BIN;\nSET @@SESSION.SQL_LOG_BIN= 0;\n"+
			"SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'c1c6c2ee-aaaa-11ee-8f5c-0242ac110002:1-5';\nDROP TABLE",
		"-- Dump completed", "SET @@SESSION.SQL_LOG_BIN = @MYSQLDUMP_TEMP_LOG_BIN;\n-- Dump completed on 2026-12-27  3:15:01",
	).Replace(Dump(user, name, rows))
}

// Write writes the account as an archive with the top folder top, compressed
// with gzip or not.
func (a Account) Write(w io.Writer, top string, compressed bool) error {
	if compressed {
		gz := gzip.NewWriter(w)
		if err := a.Write(gz, top, false); err != nil {
			return err
		}
		return gz.Close()
	}
	t := tar.NewWriter(w)
	f := a.contents()
	names := slices.Sorted(maps.Keys(f))
	if err := t.WriteHeader(&tar.Header{Name: top + "/", Typeflag: tar.TypeDir, Mode: 0o700}); err != nil {
		return err
	}
	for _, n := range names {
		h := &tar.Header{Name: top + "/" + n, Typeflag: tar.TypeReg, Size: int64(len(f[n])), Mode: 0o644, ModTime: time.Unix(1_700_000_000, 0)}
		if strings.HasSuffix(n, "/") {
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o755, 0
		}
		if err := t.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := io.WriteString(t, f[n]); err != nil {
				return err
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(a.Same)) {
		if err := t.WriteHeader(&tar.Header{Name: top + "/" + n, Typeflag: tar.TypeLink, Linkname: top + "/" + a.Same[n], Mode: 0o644, ModTime: time.Unix(1_700_000_000, 0)}); err != nil {
			return err
		}
	}
	return t.Close()
}

// Folder writes the account as files into dir, as an incremental backup of
// WHM's has it.
func (a Account) Folder(dir string) error {
	for n, body := range a.contents() {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if strings.HasSuffix(n, "/") {
			if err := os.MkdirAll(p, 0o700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			return err
		}
	}
	return nil
}
