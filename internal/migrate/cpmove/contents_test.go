// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func opened(t *testing.T, b []byte) *Archive {
	t.Helper()
	a, err := Stream(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestReadAll has what an import needs, and keeps it out of the manifest.
func TestReadAll(t *testing.T) {
	m, c, err := opened(t, archive(t, true, sample(t)...)).ReadAll(Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Account.User != "jdoe" || !strings.Contains(c.Cron, cronSecret) || strings.Count(c.SSHKeys, "ssh-ed25519") != 2 {
		t.Errorf("%s, %q, %q", m.Account.User, c.Cron, c.SSHKeys)
	}
	if len(c.Zones) != 3 || !strings.Contains(c.Zones["example.com"], "IN A 192.0.2.10") {
		t.Errorf("zones %v", c.Zones)
	}
	var got []string
	for _, l := range c.Logins {
		got = append(got, l.Name+"@"+l.Host+" "+l.Scheme+" "+string(l.Secret))
	}
	slices.Sort(got)
	want := []string{"jdoe@localhost mysql-native " + mysqlHash, "jdoe_wp@192.0.2.20 mysql-native " + mysqlHash, "jdoe_wp@localhost caching-sha2 " + sha2Hash}
	if !slices.Equal(got, want) {
		t.Errorf("logins %q", got)
	}
}

// TestSecrets reads hashes in the ways that MySQL and MariaDB write them.
func TestSecrets(t *testing.T) {
	for sql, want := range map[string]string{
		`CREATE USER 'u'@'h' IDENTIFIED WITH 'caching_sha2_password' AS '$A$005$\0\n\r\Z\t\'\\\"x';`: "caching-sha2 $A$005$\x00\n\r\x1a\t'\\\"x",
		`CREATE USER u@h IDENTIFIED WITH caching_sha2_password AS 0x24412430303524;`:                 "caching-sha2 $A$005$",
		"CREATE USER `u`@`h` IDENTIFIED VIA mysql_native_password USING '*AB' OR unix_socket;":       "mysql-native *AB",
		`GRANT USAGE ON *.* TO 'u'@'h' IDENTIFIED BY 'plain';`:                                       "plaintext plain",
		`CREATE USER 'u'@'h' IDENTIFIED WITH x AS 0x2;`:                                              "",
		`CREATE USER 'u'@'h';`: "",
	} {
		_, c, err := opened(t, archive(t, false, append(account("a/"), file("a/mysql.sql", sql))...)).ReadAll(Limits{})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(c.Logins) == 1 {
			got = c.Logins[0].Scheme + " " + string(c.Logins[0].Secret)
		}
		if got != want {
			t.Errorf("%s: %q, not %q", sql, got, want)
		}
	}
}

func TestWalk(t *testing.T) {
	seen := map[string]string{}
	err := opened(t, archive(t, true, sample(t)...)).Walk(Limits{}, func(rel string, h *tar.Header, r io.Reader) error {
		switch h.Typeflag {
		case tar.TypeReg:
			b, err := io.ReadAll(r)
			seen[rel] = string(b)
			return err
		case tar.TypeDir:
			seen[rel] = "folder"
		default:
			seen[rel] = "-> " + h.Linkname
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"homedir": "folder", "homedir/public_html/index.php": "<?php echo 'hello';\n", "homedir/public_html/net": "-> ../example.net",
		"homedir/public_html/copy.php": "-> homedir/public_html/index.php", "homedir/passwd": "-> /etc/passwd", "mysql/jdoe_shop.sql": "-- dump\n",
	} {
		if seen[rel] != want {
			t.Errorf("%s is %q", rel, seen[rel])
		}
	}
	// A home in an archive of its own is walked through, too.
	inner := archive(t, false, dir("public_html"), file("public_html/a", "x"), hardlink("b", "public_html/a"))
	names := []string{}
	if err := opened(t, archive(t, false, append(account("a/"), file("a/homedir.tar", string(inner)))...)).Walk(Limits{}, func(rel string, h *tar.Header, _ io.Reader) error {
		names = append(names, rel+h.Linkname)
		return nil
	}); err != nil || !slices.Equal(names, []string{"cp/jdoe", "homedir/public_html", "homedir/public_html/a", "homedir/bhomedir/public_html/a"}) {
		t.Errorf("%q, %v", names, err)
	}
	stop := errors.New("stop")
	if err := opened(t, archive(t, false, sample(t)...)).Walk(Limits{}, func(string, *tar.Header, io.Reader) error { return stop }); !errors.Is(err, stop) || errors.Is(err, ErrFormat) {
		t.Errorf("an error of the caller's became %v", err)
	}
}
