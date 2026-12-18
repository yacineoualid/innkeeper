// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"slices"
	"testing"
)

func TestHashScheme(t *testing.T) {
	cases := map[string]string{
		"":                       "none",
		"$6$salt$hash":           "sha512-crypt",
		"$5$salt$hash":           "sha256-crypt",
		"$1$salt$hash":           "md5-crypt",
		"$y$j9T$salt$hash":       "yescrypt",
		"$2y$10$abcdefghijklmno": "bcrypt",
		"$A$005$abcdef":          "caching-sha2",
		"*0123456789ABCDEF0123456789ABCDEF01234567": "mysql-native",
		"!!":                    "locked",
		"!$6$salt$hash":         "locked",
		"*LK*":                  "locked",
		"abJnggxhB/yWI":         "des-crypt",
		"plain-text-password!!": "unknown",
	}
	for in, want := range cases {
		if got := HashScheme(in); got != want {
			t.Errorf("HashScheme(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidDomain(t *testing.T) {
	cases := map[string]bool{
		"example.com":           true,
		"www.example.co.uk":     true,
		"xn--bcher-kva.example": true,
		"*.example.com":         true,
		"a-b.example.com":       true,
		"example":               false,
		"Example.com":           false,
		"-a.example.com":        false,
		"a-.example.com":        false,
		"a..example.com":        false,
		"192.0.2.10":            false,
		"exa_mple.com":          false,
		"*.*.example.com":       false,
		"../example.com":        false,
		"":                      false,
	}
	for in, want := range cases {
		if got := validDomain(in); got != want {
			t.Errorf("validDomain(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRelHome(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"/home/jdoe/public_html", "public_html", true},
		{"/home/jdoe/public_html/", "public_html", true},
		{"/home/jdoe", ".", true},
		{"public_html/blog", "public_html/blog", true},
		{"/home/jdoe2/public_html", "", false},
		{"/home/jdoe/../root", "", false},
		{"../root", "", false},
		{"/var/www", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := relHome("/home/jdoe", c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("relHome(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestDestinations(t *testing.T) {
	cases := []struct {
		in   string
		want []Destination
	}{
		{"a@example.com, B@Example.net", []Destination{{DestAddress, "a@example.com"}, {DestAddress, "b@example.net"}}},
		{"jdoe", []Destination{{DestLocal, "jdoe"}}},
		{":fail: No Such User Here", []Destination{{DestFail, "No Such User Here"}}},
		{`:fail: "Gone, sorry"`, []Destination{{DestFail, "Gone, sorry"}}},
		{":blackhole:", []Destination{{Kind: DestBlackhole}}},
		{`"|/usr/local/cpanel/bin/autorespond x@example.com /home/jdoe/.autorespond"`, []Destination{{DestAutorespond, "x@example.com"}}},
		{`"|/usr/bin/php -q /home/jdoe/x.php --key=secret"`, []Destination{{DestPipe, "/usr/bin/php"}}},
		{"/home/jdoe/mbox, a@example.com", []Destination{{DestFile, "/home/jdoe/mbox"}, {DestAddress, "a@example.com"}}},
		{`"|/bin/x a,b", a@example.com`, []Destination{{DestPipe, "/bin/x"}, {DestAddress, "a@example.com"}}},
	}
	for _, c := range cases {
		if got := destinations(c.in); !slices.Equal(got, c.want) {
			t.Errorf("destinations(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestGrants(t *testing.T) {
	cases := []struct {
		name    string
		sql     string
		want    []DatabaseUser
		warning string
	}{
		{
			name: "MySQL 5 style",
			sql: "GRANT USAGE ON *.* TO 'u'@'localhost' IDENTIFIED BY PASSWORD '*0123456789ABCDEF0123456789ABCDEF01234567';\n" +
				"GRANT SELECT, INSERT ON `jdoe\\_db`.* TO 'u'@'localhost';",
			want: []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "mysql-native", Grants: []Grant{{"jdoe_db", []string{"INSERT", "SELECT"}}}}},
		},
		{
			name: "MySQL 8 style",
			sql: "CREATE USER IF NOT EXISTS `u`@`%` IDENTIFIED WITH caching_sha2_password AS 0x2441;\n" +
				"GRANT ALL PRIVILEGES ON `jdoe\\_db`.* TO `u`@`%` WITH GRANT OPTION;",
			want: []DatabaseUser{{Name: "u", Host: "%", PasswordScheme: "caching-sha2", Grants: []Grant{{"jdoe_db", []string{"ALL"}}}}},
		},
		{
			name: "plain-text password",
			sql:  "GRANT ALL ON `jdoe\\_db`.* TO 'u'@'localhost' IDENTIFIED BY 'secret';",
			want: []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "plaintext", Grants: []Grant{{"jdoe_db", []string{"ALL"}}}}},
		},
		{
			name: "two users",
			sql:  "GRANT SELECT ON jdoe_db.* TO 'a'@'localhost', 'b'@'localhost';",
			want: []DatabaseUser{
				{Name: "a", Host: "localhost", PasswordScheme: "none", Grants: []Grant{{"jdoe_db", []string{"SELECT"}}}},
				{Name: "b", Host: "localhost", PasswordScheme: "none", Grants: []Grant{{"jdoe_db", []string{"SELECT"}}}},
			},
		},
		{
			name:    "global privileges",
			sql:     "GRANT ALL PRIVILEGES ON *.* TO 'u'@'localhost';",
			want:    []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "none", Grants: []Grant{}}},
			warning: "mysql.sql gives u global privileges; they are not imported",
		},
		{
			name:    "pattern",
			sql:     "GRANT ALL ON `jdoe\\_%`.* TO 'u'@'localhost';",
			want:    []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "none", Grants: []Grant{}}},
			warning: `mysql.sql gives u privileges on the pattern "jdoe\\_%"`,
		},
		{
			name:    "table",
			sql:     "GRANT SELECT ON `jdoe\\_db`.`t` TO 'u'@'localhost';",
			want:    []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "none", Grants: []Grant{}}},
			warning: "mysql.sql gives u privileges on a table or column",
		},
		{
			name:    "column",
			sql:     "GRANT SELECT (a, b) ON `jdoe\\_db`.* TO 'u'@'localhost';",
			want:    []DatabaseUser{{Name: "u", Host: "localhost", PasswordScheme: "none", Grants: []Grant{}}},
			warning: "mysql.sql gives u privileges on a table or column",
		},
		{
			name:    "role",
			sql:     "GRANT admin TO 'u'@'localhost';",
			warning: "mysql.sql grants a role or a proxy",
		},
		{
			name:    "other statements",
			sql:     "/* header */ SET NAMES utf8; -- comment\nFLUSH PRIVILEGES; # done",
			warning: "mysql.sql has 2 statements that are not users or grants",
		},
		{
			name: "quotes inside strings",
			sql:  "CREATE USER 'o''brien'@'localhost' IDENTIFIED BY PASSWORD '*0123456789ABCDEF0123456789ABCDEF01234567'; GRANT SELECT ON `a;b`.* TO 'o''brien'@'localhost';",
			want: []DatabaseUser{{Name: "o'brien", Host: "localhost", PasswordScheme: "mysql-native", Grants: []Grant{{"a;b", []string{"SELECT"}}}}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newScanner(&Manifest{}, Limits{}.withDefaults())
			s.grants = []byte(c.sql)
			s.parseGrants()
			got := s.m.Databases.Users
			if !slices.EqualFunc(got, c.want, func(a, b DatabaseUser) bool {
				return a.Name == b.Name && a.Host == b.Host && a.PasswordScheme == b.PasswordScheme &&
					slices.EqualFunc(a.Grants, b.Grants, func(x, y Grant) bool {
						return x.Database == y.Database && slices.Equal(x.Privileges, y.Privileges)
					})
			}) {
				t.Errorf("users = %+v, want %+v", got, c.want)
			}
			if c.warning != "" && !slices.ContainsFunc(s.warnings, func(w string) bool { return len(w) >= len(c.warning) && w[:len(c.warning)] == c.warning }) {
				t.Errorf("no warning %q in %q", c.warning, s.warnings)
			}
		})
	}
}

func FuzzSQLStatements(f *testing.F) {
	f.Add("GRANT ALL ON `a\\_b`.* TO 'u'@'h' IDENTIFIED BY PASSWORD '*AB'; CREATE USER 'x'@'%' IDENTIFIED WITH p AS 'y';")
	f.Add("/* c */ -- d\n# e\nGRANT SELECT (a) ON t.* TO u;")
	f.Fuzz(func(t *testing.T, sql string) {
		s := newScanner(&Manifest{}, Limits{}.withDefaults())
		s.grants = []byte(sql)
		s.parseGrants()
	})
}
