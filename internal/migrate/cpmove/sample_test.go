// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// entry is one entry of a test archive.
type entry struct {
	name string
	typ  byte // tar.TypeReg when 0
	body string
	link string
	mode int64
}

func file(name, body string) entry { return entry{name: name, body: body} }

func dir(name string) entry { return entry{name: name, typ: tar.TypeDir} }

func symlink(name, target string) entry { return entry{name: name, typ: tar.TypeSymlink, link: target} }

func hardlink(name, target string) entry { return entry{name: name, typ: tar.TypeLink, link: target} }

// archive writes entries as a tar archive, gzipped when gz is true.
func archive(t testing.TB, gz bool, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	var tw *tar.Writer
	var zw *gzip.Writer
	if gz {
		zw = gzip.NewWriter(&buf)
		tw = tar.NewWriter(zw)
	} else {
		tw = tar.NewWriter(&buf)
	}
	for _, e := range entries {
		h := &tar.Header{
			Name:     e.name,
			Typeflag: e.typ,
			Linkname: e.link,
			Mode:     e.mode,
			ModTime:  time.Unix(1700000000, 0),
			Format:   tar.FormatPAX,
		}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatalf("header %s: %v", e.name, err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("write %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if zw != nil {
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

// Secrets in the sample archive. The manifest must hold none of them.
const (
	shadowHash   = "$6$rounds=5000$saltsalt$Rz3cM2fXy9kU1oQ7vL0aB4nW8eT6jH5gD2sP9xC1yZ0"
	mailHash     = "$6$mailsalt$Qw8eR7tY6uI5oP4aS3dF2gH1jK0lZ9xC8vB7nM6qW5e"
	ftpHash      = "$1$ftpsalt$Lk9Jh8Gf7Ds6Aa5Pp4Oo3"
	mysqlHash    = "*0123456789ABCDEF0123456789ABCDEF01234567"
	sha2Hash     = "$A$005$abcdefghijklmnopqrstUVWXYZ0123456789abcdefghijk"
	pipeSecret   = "--token=s3cret-pipe"
	cronSecret   = "--password=s3cret-cron"
	filterSecret = "s3cret-filter"
)

var secrets = []string{shadowHash, mailHash, ftpHash, mysqlHash, sha2Hash, pipeSecret, cronSecret, filterSecret, "PRIVATE KEY", "ssh-ed25519"}

// tlsPEM returns a self-signed certificate for example.com and its key. It is
// always as long, as the manifest has the size: ECDSA's signatures are not.
func tlsPEM(t testing.TB) string {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		DNSNames:     []string{"example.com", "www.example.com"},
		NotBefore:    time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, public, key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})) +
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// sample returns the entries of a realistic archive for the fictional
// account jdoe, with the main domain example.com, the addon domain
// example.net and the parked domain example.org.
func sample(t testing.TB) []entry {
	t.Helper()
	const top = "cpmove-jdoe/"
	es := []entry{
		dir(top),
		file(top+"version", "pkgacct version: 10\narchive version: 4\n"),
		file(top+"shell", "/bin/bash\n"),
		file(top+"quota", "1024\n"),
		file(top+"homedir_paths", "/home/jdoe\n"),
		file(top+"shadow", shadowHash+"\n"),
		dir(top + "cp"),
		file(top+"cp/jdoe", `# cPanel -- If you edit this file directly you must run updateuserdomains
BWLIMIT=0
CONTACTEMAIL=Owner@Example.net
DNS=example.com
DNS1=example.net
DNS2=example.org
FEATURELIST=default
IP=192.0.2.10
LANG=english
LOCALE=en
OWNER=root
PLAN=default
RS=jupiter
STARTDATE=1600000000
SUSPENDED=0
USER=jdoe
`),
		dir(top + "userdata"),
		file(top+"userdata/main", `---
addon_domains:
  example.net: net.example.com
cp_php_magic_include_path.conf: 0
main_domain: example.com
parked_domains:
  - example.org
sub_domains:
  - blog.example.com
  - net.example.com
`),
		file(top+"userdata/example.com", `---
documentroot: /home/jdoe/public_html
homedir: /home/jdoe
ip: 192.0.2.10
phpversion: ea-php82
serveralias: example.org mail.example.com www.example.com www.example.org
servername: example.com
`),
		file(top+"userdata/example.com_SSL", "---\ndocumentroot: /home/jdoe/public_html\n"),
		file(top+"userdata/example.com.cache", "not yaml: [\n"),
		file(top+"userdata/net.example.com", `---
documentroot: /home/jdoe/example.net
phpversion: ea-php81
serveralias: example.net www.example.net www.net.example.com
servername: net.example.com
`),
		file(top+"userdata/blog.example.com", `---
documentroot: /home/jdoe/public_html/blog
serveralias: www.blog.example.com
servername: blog.example.com
`),
		dir(top + "dnszones"),
		file(top+"dnszones/example.com.db", "$TTL 14400\nexample.com. 86400 IN SOA ns1.example.com. hostmaster.example.com. 1 3600 1800 1209600 86400\nexample.com. IN A 192.0.2.10\n"),
		file(top+"dnszones/example.net.db", "; a comment that mentions SOA\n@ IN SOA ns1.example.com. hostmaster.example.com. ( 1 3600 1800 1209600 86400 )\n"),
		file(top+"dnszones/example.org.db", "example.org. IN A 192.0.2.10\n"),
		dir(top + "homedir"),
		dir(top + "homedir/public_html"),
		file(top+"homedir/public_html/index.php", "<?php echo 'hello';\n"),
		hardlink(top+"homedir/public_html/copy.php", top+"homedir/public_html/index.php"),
		symlink(top+"homedir/public_html/net", "../example.net"),
		dir(top + "homedir/public_html/blog"),
		file(top+"homedir/public_html/blog/index.php", "<?php // blog\n"),
		dir(top + "homedir/example.net"),
		file(top+"homedir/example.net/index.html", "<p>net</p>\n"),
		symlink(top+"homedir/passwd", "/etc/passwd"),
		symlink(top+"homedir/up", "../../etc"),
		{name: top + "homedir/bin/tool", body: "#!/bin/sh\n", mode: 0o4755},
		dir(top + "homedir/etc"),
		dir(top + "homedir/etc/example.com"),
		file(top+"homedir/etc/example.com/passwd", "info:x:1001:1001::/home/jdoe/mail/example.com/info:/home/jdoe\nsales:x:1001:1001::/home/jdoe/mail/example.com/sales:/home/jdoe\n"),
		file(top+"homedir/etc/example.com/shadow", "info:"+mailHash+":19000::::::\nsales:!"+mailHash+":19000::::::\n"),
		file(top+"homedir/etc/example.com/quota", "info:1073741824\n"),
		file(top+"homedir/mail/example.com/info/cur/1700000000.M1.host:2,S", "Subject: one\n\nhello\n"),
		file(top+"homedir/mail/example.com/info/new/1700000001.M2.host", "Subject: two\n\nworld\n"),
		file(top+"homedir/mail/example.com/gone/cur/1700000002.M3.host:2,S", "Subject: orphan\n\n"),
		file(top+"homedir/mail/cur/1700000003.M4.host:2,S", "Subject: system\n\n"),
		file(top+"homedir/.ssh/authorized_keys", "# keys\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA jdoe@laptop\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB jdoe@desk\n"),
		file(top+"homedir/.autorespond/sales@example.com.json", `{"subject":"Away"}`),
		dir(top + "va"),
		file(top+"va/example.com", `info@example.com: Owner@Example.net, jdoe
sales@example.com: "|/usr/local/cpanel/bin/autorespond sales@example.com /home/jdoe/.autorespond"
hook@example.com: "|/usr/local/bin/php -q /home/jdoe/hook.php `+pipeSecret+`"
archive@example.com: /home/jdoe/archive.mbox
spam@example.com: :blackhole:
*: :fail: No Such User Here
`),
		file(top+"va/example.net", "*: jdoe\n"),
		file(top+"vad/example.com", "example.org: example.com\n"),
		file(top+"vf/example.com", "# Exim filter\nif $header_subject contains \""+filterSecret+"\" then save /dev/null endif\n"),
		file(top+"vf/example.net", ""),
		dir(top + "mysql"),
		file(top+"mysql/jdoe_wp.sql", "-- dump\nCREATE TABLE wp_posts (id int);\n"),
		file(top+"mysql/jdoe_wp.create", "CREATE DATABASE `jdoe_wp`;\n"),
		file(top+"mysql/jdoe_shop.sql", "-- dump\n"),
		file(top+"mysql.sql", "GRANT USAGE ON *.* TO 'jdoe'@'localhost' IDENTIFIED BY PASSWORD '"+mysqlHash+"';\n"+
			"GRANT ALL PRIVILEGES ON `jdoe\\_wp`.* TO 'jdoe'@'localhost';\n"+
			"GRANT ALL PRIVILEGES ON `jdoe\\_shop`.* TO 'jdoe'@'localhost';\n"+
			"CREATE USER 'jdoe_wp'@'localhost' IDENTIFIED WITH 'caching_sha2_password' AS '"+sha2Hash+"';\n"+
			"GRANT SELECT, INSERT, UPDATE, DELETE ON `jdoe\\_wp`.* TO `jdoe_wp`@`localhost`;\n"+
			"GRANT LOCK TABLES ON `jdoe\\_wp`.* TO `jdoe_wp`@`localhost`;\n"+
			"GRANT USAGE ON *.* TO 'jdoe_wp'@'192.0.2.20' IDENTIFIED BY PASSWORD '"+mysqlHash+"';\n"+
			"GRANT SELECT ON `jdoe\\_wp`.* TO 'jdoe_wp'@'192.0.2.20';\n"),
		file(top+"psql/jdoe_app.tar", "pg dump"),
		file(top+"cron/jdoe", "MAILTO=\"\"\nSHELL=\"/bin/bash\"\n*/5 * * * * php /home/jdoe/cron.php\n@daily /home/jdoe/backup.sh "+cronSecret+"\n# 0 0 * * * disabled\n"),
		file(top+"proftpdpasswd", "jdoe:"+ftpHash+":1001:1001::/home/jdoe:/bin/ftpsh\n"+
			"deploy@example.com:"+ftpHash+":1001:1001:jdoe:/home/jdoe/public_html:/bin/ftpsh\n"+
			"jdoe_logs:"+ftpHash+":1001:1001::/usr/local/apache/domlogs/jdoe:/bin/ftpsh\n"),
		file(top+"apache_tls/example.com", tlsPEM(t)),
		file(top+"domainkeys/private/example.com", "-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----\n"),
		file(top+"domainkeys/public/example.com", "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----\n"),
		file(top+"logs/example.com-ssl_log.gz", "log"),
		dir(top + "httpfiles"),
		file(top+"bandwidth_db.json", "{}"),
		file(top+"newthing/data", "?"),
	}
	return es
}
