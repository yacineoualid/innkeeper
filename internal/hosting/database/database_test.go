// SPDX-License-Identifier: AGPL-3.0-only

package database

import (
	"strings"
	"testing"
	"time"
)

func TestCheckName(t *testing.T) {
	for _, tc := range []struct {
		part string
		ok   bool
	}{
		{"shop", true},
		{"s", true},
		{"wp_prod_2", true},
		{strings.Repeat("a", 32), true},
		{strings.Repeat("a", 33), false},
		{"", false},
		{"2shop", false},
		{"_shop", false},
		{"Shop", false},
		{"my-shop", false},
		{"shop%", false},
	} {
		if err := CheckName(tc.part); (err == nil) != tc.ok {
			t.Errorf("CheckName(%q) = %v, want ok %v", tc.part, err, tc.ok)
		}
	}
}

func TestCheckFullName(t *testing.T) {
	for _, tc := range []struct {
		account, name string
		ok            bool
	}{
		{"alice", "alice_shop", true},
		{"alice", "alice_a_b", true},
		{"alice", "alicexa_b", false}, // another account's
		{"alice", "bob_shop", false},
		{"alice", "alice_", false},
		{"alice", "alice", false},
		// As cPanel has them.
		{"alice", "alice_Shop", true},
		{"alice", "alice_123-old", true},
		{"alice", "alice_-old", false},
		{"alice", "alice_a b", false},
		{"alice", "alice_a`b", false},
		{"alice", "alice_a.b", false},
		{"al", "al_shop", false}, // not an account name
		{"alice", "alice_" + strings.Repeat("a", 46), true},
		{"alice", "alice_" + strings.Repeat("a", 47), false},
		// The engines' own databases.
		{"performance", "performance_schema", false},
		{"information", "information_schema", false},
		{"information", "information_Schema", false}, // MariaDB takes it for its own
		{"performance", "performance_schemas", true},
	} {
		if err := CheckFullName(tc.account, tc.name); (err == nil) != tc.ok {
			t.Errorf("CheckFullName(%q, %q) = %v, want ok %v", tc.account, tc.name, err, tc.ok)
		}
	}
	// The longest name fits PostgreSQL's 63 bytes.
	if n := len(FullName(strings.Repeat("a", 16), strings.Repeat("b", MaxPart))); n != maxFull {
		t.Errorf("longest name: %d characters", n)
	}
}

func TestGeneratePassword(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		p := GeneratePassword()
		if len(p) != PasswordLength || strings.Trim(p, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789") != "" {
			t.Fatalf("password %q", p)
		}
		if seen[p] {
			t.Fatalf("password %q twice", p)
		}
		seen[p] = true
	}
}

// The expected values come from MariaDB's PASSWORD('password'), and from a
// separate SCRAM implementation whose verifiers PostgreSQL 16 accepted in
// ADR-0023's lab.
func TestVerifiers(t *testing.T) {
	if got := mariaDBVerifier("password"); got != "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19" {
		t.Errorf("MariaDB: %s", got)
	}
	salt := make([]byte, 16)
	for i := range salt {
		salt[i] = byte(i)
	}
	got, err := postgresVerifier("pencil", salt, 4096)
	want := "SCRAM-SHA-256$4096:AAECAwQFBgcICQoLDA0ODw==$zHCdol2044/ZyWzPLi7oxApCkamKw9Z+E4U/QApd/5Y=:dd5peBOitVnLNFu7VmwP+HiDaaw4OUCv396eVCWhYiE="
	if err != nil || got != want {
		t.Errorf("PostgreSQL: %s, %v", got, err)
	}

	for _, engine := range []string{MariaDB, PostgreSQL} {
		a, err := Verifier(engine, "same")
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckVerifier(engine, a); err != nil {
			t.Errorf("%s: %v", engine, err)
		}
		if strings.Contains(a, "same") {
			t.Errorf("%s: the verifier holds the password", engine)
		}
	}
	if b1, _ := Verifier(PostgreSQL, "same"); b1 == mustVerifier(t, PostgreSQL, "same") {
		t.Error("PostgreSQL verifiers of one password match: the salt is not random")
	}
	if _, err := Verifier("mysql", "x"); err == nil {
		t.Error("an unknown engine got a verifier")
	}
}

func mustVerifier(t *testing.T, engine, password string) string {
	t.Helper()
	v, err := Verifier(engine, password)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCheckVerifier(t *testing.T) {
	for _, tc := range []struct {
		engine, v string
		ok        bool
	}{
		{MariaDB, "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19", true},
		{MariaDB, "*2470c0c06dee42fd1618bb99005adca2ec9d1e19", false},
		{MariaDB, "2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19", false},
		{MariaDB, "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19' OR '1'='1", false},
		{PostgreSQL, "SCRAM-SHA-256$4096:AAECAwQFBgcICQoLDA0ODw==$zHCdol2044/ZyWzPLi7oxApCkamKw9Z+E4U/QApd/5Y=:dd5peBOitVnLNFu7VmwP+HiDaaw4OUCv396eVCWhYiE=", true},
		{PostgreSQL, "md5" + strings.Repeat("a", 32), false},
		{PostgreSQL, "plain password", false},
		{PostgreSQL, "SCRAM-SHA-256$4096:AAEC$zHCd':x", false},
		{"mysql", "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19", false},
	} {
		if err := CheckVerifier(tc.engine, tc.v); (err == nil) != tc.ok {
			t.Errorf("CheckVerifier(%s, %q) = %v, want ok %v", tc.engine, tc.v, err, tc.ok)
		}
	}
}

func TestTemporaryNames(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	n := TemporaryName(at)
	if len(n) != len("ik_tmp_1800000000_0123456789abcdef") || !strings.HasPrefix(n, "ik_tmp_1800000000_") {
		t.Fatalf("name %q", n)
	}
	if got, ok := TemporaryExpiry(n); !ok || !got.Equal(at) {
		t.Errorf("TemporaryExpiry(%s) = %v, %v", n, got, ok)
	}
	if TemporaryName(at) == n {
		t.Error("two temporary names alike")
	}
	// No account's database or user is a temporary user, and the other
	// way round.
	if CheckFullName("ik", n) == nil {
		t.Error("a temporary name passed as an account's")
	}
	for _, bad := range []string{"ik_tmp_1800000000", "ik_tmp_1800000000_0123456789ABCDEF", "alice_tmp_1800000000_0123456789abcdef", "ik_tmp_1800000000_0123456789abcdef'"} {
		if _, ok := TemporaryExpiry(bad); ok {
			t.Errorf("%q passed as a temporary name", bad)
		}
	}
}

func TestToolsHost(t *testing.T) {
	if got := ToolsHost("203.0.113.10"); got != "db.203-0-113-10.sslip.io" {
		t.Errorf("ToolsHost = %s", got)
	}
	for _, ip := range []string{"", "2001:db8::1", "not an address"} {
		if got := ToolsHost(ip); got != "" {
			t.Errorf("ToolsHost(%q) = %s", ip, got)
		}
	}
	// Previews are <site>-<project>, with a hyphen: never db.
	if ToolPath(MariaDB) != "/phpmyadmin/signon.php" || ToolPath(PostgreSQL) != "/adminer/signon.php" {
		t.Error("ToolPath")
	}
}
