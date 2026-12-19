// SPDX-License-Identifier: AGPL-3.0-only

package database

import (
	"strings"
	"testing"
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
		{"alice", "alice_Shop", false},
		{"al", "al_shop", false}, // not an account name
		{"alice", "alice_" + strings.Repeat("a", 33), false},
		// The engines' own databases.
		{"performance", "performance_schema", false},
		{"information", "information_schema", false},
		{"performance", "performance_schemas", true},
	} {
		if err := CheckFullName(tc.account, tc.name); (err == nil) != tc.ok {
			t.Errorf("CheckFullName(%q, %q) = %v, want ok %v", tc.account, tc.name, err, tc.ok)
		}
	}
	// The longest name fits PostgreSQL's 63 bytes.
	if n := len(FullName(strings.Repeat("a", 16), strings.Repeat("b", 32))); n != 49 {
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
