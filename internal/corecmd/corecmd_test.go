// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := run(t, "--env-file", "", "--version")
	if code != 0 || !strings.HasPrefix(out, "innkeeper-core ") {
		t.Fatalf("--version = %d %q", code, out)
	}
}

func TestBadArguments(t *testing.T) {
	for _, args := range [][]string{
		{"--env-file", "", "serve-everything"},
		{"--env-file", "", "--no-such-flag"},
		{"--env-file", "", "--tls-cert", "c.pem", "--tls-key", "k.pem"}, // TLS without a public URL
		{"--env-file", "", "--listen", "nonsense"},
		{"--env-file", "", "--email", "a@example.com"}, // a recovery-url flag
		{"recovery-url", "--env-file", ""},             // no address
		{"join-token", "--env-file", ""},               // no roles
		{"backup-access", "--env-file", ""},            // no project
		{"guard", "--env-file", ""},                    // nothing to do
		{"guard", "unban", "--env-file", ""},           // no address
		{"guard", "unban", "example.com", "--env-file", ""},
		{"setup-answers", "--env-file", ""},        // no file
		{"--env-file", "", "--file", "setup.yaml"}, // a setup-answers flag
		{"--env-file", "", "--agent-address", "nonsense"},
	} {
		if code, _, _ := run(t, args...); code != 2 {
			t.Errorf("%q exited with %d, want 2", args, code)
		}
	}
}

func TestReadEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.env")
	content := "# settings\n\nINNKEEPER_PUBLIC_URL=https://panel.example.com\n" +
		"INNKEEPER_LISTEN = '0.0.0.0:8443'\nINNKEEPER_LOG_LEVEL=\"debug\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := readEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"INNKEEPER_PUBLIC_URL": "https://panel.example.com",
		"INNKEEPER_LISTEN":     "0.0.0.0:8443",
		"INNKEEPER_LOG_LEVEL":  "debug",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}

	// The environment wins over the file.
	t.Setenv("INNKEEPER_LOG_LEVEL", "warn")
	if got := env.get("INNKEEPER_LOG_LEVEL", "info"); got != "warn" {
		t.Errorf("get = %q, want the environment's value", got)
	}
	if got := env.get("INNKEEPER_NOTHING", "default"); got != "default" {
		t.Errorf("get = %q, want the default", got)
	}

	if env, err := readEnv(filepath.Join(t.TempDir(), "missing.env")); err != nil || len(env) != 0 {
		t.Errorf("missing file: %v, %v", env, err)
	}
	if err := os.WriteFile(path, []byte("not a setting\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnv(path); err == nil {
		t.Error("readEnv accepted a line without =")
	}
}

func TestSetupURL(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	args := []string{"setup-url", "--env-file", "", "--database-url", dbURL, "--public-url", "https://panel.example.com"}

	code, first, stderr := run(t, args...)
	if code != 0 || !strings.HasPrefix(first, "https://panel.example.com/setup#token=") {
		t.Fatalf("setup-url = %d %q %s", code, first, stderr)
	}
	code, second, _ := run(t, args...)
	if code != 0 || second == first {
		t.Fatalf("second setup-url = %d %q, want a new URL", code, second)
	}
}

func TestRecoveryURL(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	args := []string{"recovery-url", "--env-file", "", "--database-url", dbURL, "--public-url", "https://panel.example.com"}

	// The command migrates the database first, so it works on an empty one.
	code, out, stderr := run(t, append(args, "--email", "ada@example.com")...)
	if code != 1 || out != "" || !strings.Contains(stderr, "no account has this email address") {
		t.Fatalf("recovery-url for an unknown account = %d %q %s", code, out, stderr)
	}

	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Queries().InsertUser(ctx, db.InsertUserParams{
		BrandID: brands.First,
		Email:   "ada@example.com", Name: "Ada", WebauthnHandle: []byte("handle"), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = run(t, append(args, "--email", "Ada@Example.com")...)
	if code != 0 || !strings.HasPrefix(out, "https://panel.example.com/recover#token=") {
		t.Fatalf("recovery-url = %d %q %s", code, out, stderr)
	}
}

func TestRecoveryURLArguments(t *testing.T) {
	for _, args := range [][]string{{"recovery-url"}, {"recovery-url", "--owner", "--email", "ada@example.com"}} {
		if code, _, stderr := run(t, append(args, "--env-file", "")...); code != 2 || !strings.Contains(stderr, "--email or --owner") {
			t.Errorf("%v: %d %s", args, code, stderr)
		}
	}
}

func TestPanelHost(t *testing.T) {
	for u, want := range map[string]string{
		"https://panel.example.com": "panel.example.com", "https://panel.example.com:8443": "panel.example.com",
		"https://panel.203-0-113-5.sslip.io": "panel.203-0-113-5.sslip.io",
		"http://localhost:8443":              "", "http://127.0.0.1:8443": "", "https://[2001:db8::1]:8443": "", "": "", "::": "",
	} {
		if got := panelHost(u); got != want {
			t.Errorf("%q: %q, want %q", u, got, want)
		}
	}
}

func TestJoinToken(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	args := []string{"join-token", "--env-file", "", "--database-url", dbURL, "--public-url", "https://panel.example.com"}

	// The CA is made by the first start of the control plane.
	code, out, stderr := run(t, append(args, "--roles", "web")...)
	if code != 1 || out != "" || !strings.Contains(stderr, "start innkeeper-core once") {
		t.Fatalf("join-token before the first start = %d %q %s", code, out, stderr)
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := nodes.New(ctx, st, keyring, nodes.Config{AgentAddress: "panel.example.com:8444"}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		extra []string
		addr  string
	}{
		{[]string{"--roles", "web, database"}, "panel.example.com:8444"},
		{[]string{"--roles", "dns", "--agent-address", "10.0.0.1:9444"}, "10.0.0.1:9444"},
	} {
		code, out, stderr := run(t, append(args, tt.extra...)...)
		if code != 0 {
			t.Fatalf("join-token %q = %d %s", tt.extra, code, stderr)
		}
		tok, err := pki.ParseJoinToken(out)
		if err != nil {
			t.Fatal(err)
		}
		if tok.Address != tt.addr || tok.CAFingerprint != pki.Fingerprint(svc.CA()) {
			t.Errorf("join-token %q = %+v, want address %s and the CA's fingerprint", tt.extra, tok, tt.addr)
		}
	}
	if code, _, stderr := run(t, append(args, "--roles", "mail")...); code != 1 || !strings.Contains(stderr, "unknown role") {
		t.Errorf("join-token with an unknown role = %d %s", code, stderr)
	}

	// "all" gives every role, as the installer asks for the main server.
	if code, _, stderr := run(t, append(args, "--roles", "all")...); code != 0 {
		t.Fatalf("join-token --roles all = %d %s", code, stderr)
	}
	var roles []string
	if err := st.Pool().QueryRow(ctx, `SELECT roles FROM join_tokens ORDER BY created_at DESC, id LIMIT 1`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(roles, nodes.RoleIDs()) {
		t.Errorf("join-token --roles all gave roles %v, want %v", roles, nodes.RoleIDs())
	}
}

func TestSetupAnswers(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	answers := write("setup.yaml", "purpose: own\nhosting_model: single\nai: {provider: anthropic}\n")
	keyFile := filepath.Join(dir, "kek")
	args := []string{
		"setup-answers", "--env-file", "", "--database-url", dbURL, "--public-url", "https://panel.example.com",
		"--key-file", keyFile, "--file", answers,
	}

	code, out, stderr := run(t, args...)
	if code != 0 || !strings.Contains(out, "Profile: Personal server.") || !strings.Contains(out, "  - What it is called: Enter at least one public address.") {
		t.Fatalf("setup-answers = %d %q %s", code, out, stderr)
	}

	// Secrets need the key that the control plane makes at its first start.
	aiKey := write("ai.key", "sk-test\n")
	code, _, stderr = run(t, append(args, "--ai-key-file", aiKey)...)
	if code != 1 || !strings.Contains(stderr, "start innkeeper-core once first") {
		t.Fatalf("setup-answers before the key exists = %d %s", code, stderr)
	}
	if _, err := os.Stat(keyFile); err == nil {
		t.Fatal("setup-answers made a key-encryption key")
	}
	if _, _, err := secrets.LoadOrCreate(keyFile); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = run(t, append(args, "--ai-key-file", aiKey)...)
	if code != 0 {
		t.Fatalf("setup-answers with the AI key = %d %q %s", code, out, stderr)
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Queries().GetSettingsSecret(ctx, "ai_key"); err != nil {
		t.Errorf("the AI key was not stored: %v", err)
	}

	smtp := write("smtp.key", "s3cret\n")
	mail := write("mail.yaml", "email: {host: relay.example.com, port: 465, sender: panel@example.com, user: panel}\n")
	code, _, stderr = run(t, append(args[:len(args)-1:len(args)-1], mail, "--smtp-password-file", smtp)...)
	if _, err := st.Queries().GetSettingsSecret(ctx, "smtp_password"); code != 0 || err != nil {
		t.Errorf("setup-answers with a relay = %d %s, %v", code, stderr, err)
	}

	for _, tt := range []struct{ name, content, want string }{
		{"relay.yaml", "email: {host: relay.example.com, password: x}\n", "--smtp-password-file"},
		{"other.yaml", "email: {host: other.example.com, sender: panel@example.com, user: panel}\n", "is another one: give it with --smtp-password-file"},
		{"unknown.yaml", "purpose: own\nai_key: sk-1\n", "--ai-key-file"},
		{"bad.yaml", "identity: {hostname: localhost}\n", "identity.hostname"},
	} {
		code, _, stderr := run(t, append(args[:len(args)-1], write(tt.name, tt.content))...)
		if code != 1 || !strings.Contains(stderr, tt.want) {
			t.Errorf("setup-answers %s = %d %s", tt.name, code, stderr)
		}
	}
	empty := write("empty.key", "\n")
	if code, _, stderr := run(t, append(args, "--ai-key-file", empty)...); code != 1 || !strings.Contains(stderr, "empty") {
		t.Errorf("setup-answers with an empty key file = %d %s", code, stderr)
	}
}

func TestReadInput(t *testing.T) {
	b, err := readInput("-", strings.NewReader("purpose: own\n"))
	if err != nil || string(b) != "purpose: own\n" {
		t.Errorf("readInput(-) = %q, %v", b, err)
	}
}

func TestGuardUnban(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	unban := func(address string) (int, string, string) {
		t.Helper()
		return run(t, "guard", "unban", address, "--env-file", "", "--database-url", dbURL)
	}
	if code, out, stderr := unban("192.0.2.7"); code != 0 || out != "192.0.2.7 is not banned.\n" {
		t.Fatalf("without a ban: %d %q %s", code, out, stderr)
	}
	st, err := store.Open(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Pool().Exec(t.Context(), "INSERT INTO bans (network, service, failures, began_at, ends_at) VALUES ('192.0.2.7', 'ssh', 5, now(), now() + interval '1 hour')"); err != nil {
		t.Fatal(err)
	}
	if code, out, stderr := unban("192.0.2.7"); code != 0 || !strings.HasPrefix(out, "192.0.2.7 is not banned any longer.") {
		t.Errorf("with a ban: %d %q %s", code, out, stderr)
	}
	var lifted bool
	if err := st.Pool().QueryRow(t.Context(), "SELECT lifted_at IS NOT NULL FROM bans").Scan(&lifted); err != nil || !lifted {
		t.Errorf("lifted: %t, %v", lifted, err)
	}
}

func TestBackupAccess(t *testing.T) {
	dbURL := storetest.NewDatabase(t)
	kek := filepath.Join(t.TempDir(), "kek")
	args := []string{"backup-access", "--env-file", "", "--database-url", dbURL, "--key-file", kek, "--project"}
	if code, _, stderr := run(t, append(args, "alice")...); code != 1 || !strings.Contains(stderr, "key-encryption key") {
		t.Errorf("without the key = %d %s", code, stderr)
	}
	keyring, _, err := secrets.LoadOrCreate(kek)
	if err != nil {
		t.Fatal(err)
	}
	if code, out, stderr := run(t, append(args, "alice")...); code != 1 || out != "" || !strings.Contains(stderr, `no project named \"alice\" was ever backed up`) {
		t.Errorf("an unknown project = %d %q %s", code, out, stderr)
	}
	st, err := store.Open(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const repository = "0f7a1a50-5b32-4b8e-9d5e-0a4c9f6d1b11"
	sealed, err := keyring.Seal([]byte("the-password"), []byte("innkeeper/backups/repository/"+repository))
	if err != nil {
		t.Fatal(err)
	}
	var account string
	if err := st.Pool().QueryRow(t.Context(), `WITH n AS (INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts)
  VALUES (gen_random_uuid(), 'main', '{web}', now(), 's', now(), '{}') RETURNING id),
a AS (INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at) SELECT 'alice', id, 1, 1, 1, now(), now() FROM n RETURNING id),
p AS (INSERT INTO backup_places (kind, directory, created_at, updated_at) VALUES ('directory', '/srv/it''s here', now(), now()) RETURNING id),
r AS (INSERT INTO backup_repositories (id, account_id, place_id, password_sealed, created_at) SELECT $1, a.id, p.id, $2, now() FROM a, p)
SELECT id::text FROM a`, repository, sealed).Scan(&account); err != nil {
		t.Fatal(err)
	}
	want := "# alice, in /srv/it's here\nexport RESTIC_REPOSITORY='/srv/it'\\''s here/projects/" + account + "'\nexport RESTIC_PASSWORD='the-password'\n"
	if code, out, stderr := run(t, append(args, "alice")...); code != 0 || out != want {
		t.Errorf("backup-access = %d %s\n%s", code, out, stderr)
	}
}

// TestRecoveryKit: the command prints the kit, and an update of the database is
// preceded by a copy of it.
func TestRecoveryKit(t *testing.T) {
	dbURL, dir := storetest.NewDatabase(t), t.TempDir()
	kek := filepath.Join(dir, "kek")
	args := []string{"--env-file", "", "--database-url", dbURL, "--key-file", kek, "--public-url", "https://panel.example.com"}
	if _, _, err := secrets.LoadOrCreate(kek); err != nil {
		t.Fatal(err)
	}
	if code, out, stderr := run(t, append([]string{"recovery-kit"}, args...)...); code != 1 || out != "" || !strings.Contains(stderr, "there is no place for backups") {
		t.Errorf("without a place = %d %q %s", code, out, stderr)
	}
	answers := filepath.Join(dir, "setup.yaml")
	if err := os.WriteFile(answers, []byte("backups: {target: local, local_path: /mnt/disk/backups}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, append([]string{"setup-answers", "--file", answers}, args...)...); code != 0 {
		t.Fatalf("setup-answers = %d %s", code, stderr)
	}
	code, first, stderr := run(t, append([]string{"recovery-kit"}, args...)...)
	if code != 0 || !strings.HasPrefix(first, "INNKEEPER RECOVERY KIT\n\nFor       https://panel.example.com\n") || !strings.Contains(first, "\n    /mnt/disk/backups/control-plane/") {
		t.Errorf("recovery-kit = %d %s\n%s", code, first, stderr)
	}
	if copies, _ := filepath.Glob(filepath.Join(dir, "copies", "*")); len(copies) != 0 {
		t.Errorf("copies without an update: %q", copies)
	}

	st, err := store.Open(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// As an earlier version leaves the database: the last migration undone.
	migrations, err := filepath.Glob("../store/migrations/*.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatal(migrations, err)
	}
	last, err := os.ReadFile(slices.Max(migrations))
	if err != nil {
		t.Fatal(err)
	}
	_, down, _ := strings.Cut(string(last), "-- +goose Down")
	if _, err := st.Pool().Exec(t.Context(), down+fmt.Sprintf("; DELETE FROM goose_db_version WHERE version_id = %d", len(migrations))); err != nil {
		t.Fatal(err)
	}
	// Without a copy, nothing is changed.
	t.Setenv("PATH", t.TempDir())
	if code, _, stderr := run(t, append([]string{"setup-url"}, args...)...); code != 1 || !strings.Contains(stderr, "could not be copied before that: pg_dump is missing") || !strings.Contains(stderr, "INNKEEPER_MIGRATE_WITHOUT_COPY=yes") {
		t.Errorf("without pg_dump = %d %s", code, stderr)
	}
	var version int
	if err := st.Pool().QueryRow(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil || version != len(migrations)-1 {
		t.Errorf("the database's version is %d, %v", version, err)
	}
	if code, _, stderr := run(t, append([]string{"setup-url", "--migrate-without-copy"}, args...)...); code != 0 || !strings.Contains(stderr, "without a copy of it") {
		t.Errorf("without pg_dump, on purpose = %d %s", code, stderr)
	}
	// A newer version's database is not for this one, on purpose or not.
	if _, err := st.Pool().Exec(t.Context(), "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)"); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, append([]string{"setup-url", "--migrate-without-copy"}, args...)...); code != 1 || !strings.Contains(stderr, "of a newer version of Innkeeper: its version is 99999") || !strings.Contains(stderr, "recovery.md") {
		t.Errorf("with a newer database = %d %s", code, stderr)
	}
}

func TestReleasesAt(t *testing.T) {
	for base, want := range map[string][3]string{
		"":                               {"", "", ""}, // GitHub
		"https://mirror.example.com/ik/": {"https://mirror.example.com/ik/releases", "https://mirror.example.com/ik/download", "https://mirror.example.com/ik/lists"},
	} {
		if api, downloads, lists := releasesAt(base); api != want[0] || downloads != want[1] || lists != want[2] {
			t.Errorf("releasesAt(%q) = %q, %q, %q", base, api, downloads, lists)
		}
	}
}
