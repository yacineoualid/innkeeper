// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/backups"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/rebuild"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func TestRestoreArguments(t *testing.T) {
	kit := filepath.Join(t.TempDir(), "kit.txt")
	if err := os.WriteFile(kit, []byte("a recipe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--panel-cert", "x"}, 2, "go together"},
		{[]string{"--kit"}, 2, "needs an argument"},
		{[]string{"--kit", kit}, 1, ""},
	} {
		if code, out, stderr := run(t, append([]string{"restore", "--env-file", ""}, tc.args...)...); code != tc.code || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%q = %d %q %s", tc.args, code, out, stderr)
		}
	}
}

// TestRestoreDatabase: another database takes the state of the one that was
// copied, and is made to fit.
func TestRestoreDatabase(t *testing.T) {
	ctx, log := t.Context(), slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	kek := filepath.Join(dir, "kek")
	keyring, _, err := secrets.LoadOrCreate(kek)
	if err != nil {
		t.Fatal(err)
	}
	oldURL, newURL := storetest.NewDatabase(t), storetest.NewDatabase(t)
	o := options{databaseURL: oldURL, keyFile: kek, publicURL: "https://panel.example.com", agentAddress: "panel.example.com:8444"}
	st, err := openStore(ctx, o, log)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old, err := newServices(ctx, o, st, brands.NewBook(st, o.publicURL, log), keyring, log) // makes the certificate authority
	if err != nil {
		t.Fatal(err)
	}
	repository := uuid.New()
	sealed, err := keyring.Seal([]byte("the-password"), []byte("innkeeper/backups/repository/"+repository.String()))
	if err != nil {
		t.Fatal(err)
	}
	var server uuid.UUID
	if err := st.Pool().QueryRow(ctx, `WITH n AS (INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts)
  VALUES (gen_random_uuid(), 'main', '{control,web}', now(), 's', now(), '{}') RETURNING id),
a AS (INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at) SELECT 'alice', id, 1, 1, 1, now(), now() FROM n),
p AS (INSERT INTO backup_places (kind, directory, created_at, updated_at) VALUES ('directory', '/srv/b', now(), now()) RETURNING id),
r AS (INSERT INTO backup_repositories (id, place_id, password_sealed, created_at) SELECT $1, p.id, $2, now() FROM p)
SELECT id FROM n`, repository, sealed).Scan(&server); err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(dir, "database.dump")
	if err := store.Dump(ctx, oldURL, dump); err != nil {
		t.Fatal(err)
	}

	order := rebuild.Order{Dump: dump, Copies: filepath.Join(dir, "copies"), Rebuild: backups.Rebuild{
		Server: server, New: true, Repository: repository, Place: ownbackup.Place{Directory: "/srv/b"},
	}}
	put := func(order rebuild.Order) (rebuild.Done, int) {
		t.Helper()
		b, err := json.Marshal(order)
		if err != nil {
			t.Fatal(err)
		}
		o := o
		o.databaseURL = newURL
		var out bytes.Buffer
		code := restoreDatabase(ctx, o, log, bytes.NewReader(b), &out)
		var done rebuild.Done
		if err := json.Unmarshal(out.Bytes(), &done); err != nil {
			t.Fatal(err)
		}
		return done, code
	}
	// An installation that was set up on the new server is copied first.
	was, err := store.Open(ctx, newURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := was.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	was.Close()
	done, code := put(order)
	if code != 0 || !strings.HasPrefix(filepath.Base(done.Copy), "before-restore-") || len(done.Projects) != 1 || done.Projects[0].Name != "alice" || done.Identity.NodeID != server.String() {
		t.Fatalf("it is %d, %+v", code, done)
	}
	cert, err := x509.ParseCertificate(done.Identity.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := pki.NodeID(cert); id != server || !bytes.Equal(done.Identity.CA, old.nodes.CA().Raw) || cert.CheckSignatureFrom(old.nodes.CA()) != nil {
		t.Error("the certificate is not the server's")
	}
	now, err := store.Open(ctx, newURL)
	if err != nil {
		t.Fatal(err)
	}
	defer now.Close()
	var held bool
	if err := now.Pool().QueryRow(ctx, "SELECT held FROM hosting_accounts WHERE name = 'alice'").Scan(&held); err != nil || !held {
		t.Errorf("alice is held: %v, %v", held, err)
	}

	// What failed is said with the copy that was made.
	order.Dump, order.Copies = filepath.Join(dir, "none"), filepath.Join(dir, "more")
	if done, code := put(order); code != 1 || done.Copy == "" || !done.Replaced {
		t.Errorf("without a dump it is %d, %+v", code, done)
	}
	// One that cannot be copied is replaced only if somebody says so.
	order.Dump, order.Copies = dump, filepath.Join(kek, "no folder")
	if done, code := put(order); code != 1 || done.Replaced {
		t.Errorf("without a copy it is %d, %+v", code, done)
	}
	order.WithoutCopy = true
	if done, code := put(order); code != 0 || !done.Replaced || done.Copy != "" {
		t.Errorf("without a copy, on purpose, it is %d, %+v", code, done)
	}
}

func TestFollow(t *testing.T) {
	steps := [][]backups.Returning{
		{{Name: "alice"}, {Name: "bob"}, {Name: "carol", Done: true, Problem: "It has no backup."}},
		{{Name: "bob"}, {Name: "carol", Done: true, Problem: "It has no backup."}},
		{{Name: "bob", Done: true, Problem: "The database could not be loaded."}, {Name: "carol", Done: true, Problem: "It has no backup."}},
	}
	see := func(steps [][]backups.Returning) string {
		t.Helper()
		n := 0
		var out bytes.Buffer
		if err := follow(t.Context(), func(context.Context) ([]backups.Returning, error) {
			n++
			return steps[min(n, len(steps))-1], nil
		}, &out, time.Millisecond, time.Hour); err != nil {
			t.Fatal(err)
		}
		return regexp.MustCompile(`(?m)^\d\d:\d\d:\d\d  `).ReplaceAllString(out.String(), "")
	}
	got := strings.Split(strings.TrimSpace(see(steps)), "\n")
	for _, want := range []string{"carol stays closed: It has no backup.", "alice is back", "bob stays closed: The database could not be loaded."} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	if slices.Contains(got, "bob is back") || !strings.Contains(strings.Join(got, "\n"), "2 projects come back now, one after the other. First") || !strings.Contains(got[len(got)-1], "wait for you") {
		t.Errorf("it says\n%s", strings.Join(got, "\n"))
	}
	if got := see([][]backups.Returning{nil}); got != "All projects are there.\n" {
		t.Errorf("with nothing to do it says %q", got)
	}
	// Whoever leaves does not stop it.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := follow(ctx, func(context.Context) ([]backups.Returning, error) { return steps[0], nil }, &bytes.Buffer{}, time.Hour, time.Hour); err != nil {
		t.Error(err)
	}
}

func TestLoadCopy(t *testing.T) {
	if code, _, stderr := run(t, "load-copy", "--env-file", ""); code != 2 || !strings.Contains(stderr, "needs --file") {
		t.Errorf("without a file = %d %s", code, stderr)
	}
	dbURL := storetest.NewDatabase(t)
	ctx, log := t.Context(), slog.New(slog.DiscardHandler)
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `WITH s AS (INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Ada', '{A street}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id)
		INSERT INTO billing_settings (seller_id, due_days, footer, automatic, updated_at) SELECT id, 14, '', true, now() FROM s`); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "before-update-20261225T100000-v39.dump")
	if err := store.Dump(ctx, dbURL, name); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, "CREATE TABLE of_a_newer_version (x int)"); err != nil {
		t.Fatal(err)
	}
	args := []string{"load-copy", "--env-file", "", "--database-url", dbURL, "--file"}
	// This test's own connection is a control plane that runs.
	if code, _, stderr := run(t, append(args, name)...); code != 1 || !strings.Contains(stderr, "stop it first") {
		t.Errorf("while it runs = %d %s", code, stderr)
	}
	st.Close()
	if code, _, stderr := run(t, append(args, name+".not")...); code != 1 || !strings.Contains(stderr, "pg_restore failed") {
		t.Errorf("without the copy = %d %s", code, stderr)
	}
	code, out, stderr := run(t, append(args, name)...)
	if code != 0 || out != "The database is as it was in before-update-20261225T100000-v39.dump.\n" {
		t.Errorf("load-copy = %d %q %s", code, out, stderr)
	}
	if st, err = store.Open(ctx, dbURL); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var left bool
	if err := st.Pool().QueryRow(ctx, "SELECT to_regclass('of_a_newer_version') IS NOT NULL OR to_regclass('installation') IS NULL").Scan(&left); err != nil || left {
		t.Errorf("the database is not as it was: %v, %v", left, err)
	}
	// Bills go on by themselves after an update that did not go well, and not after a copy
	// from yesterday.
	automatic := func(want bool) {
		t.Helper()
		var got bool
		if err := st.Pool().QueryRow(ctx, "SELECT automatic FROM billing_settings").Scan(&got); err != nil || got != want {
			t.Errorf("bills come by themselves: %v, %v; want %v", got, err, want)
		}
	}
	automatic(true)
	yesterday := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(name, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if code, out, stderr := run(t, append(args, name)...); code != 0 || !strings.Contains(out, "no longer come by themselves") {
		t.Errorf("an older copy = %d %q %s", code, out, stderr)
	}
	if st, err = store.Open(ctx, dbURL); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	automatic(false)
	// One from before there were bills.
	if _, err := st.Pool().Exec(ctx, "ALTER TABLE billing_settings DROP COLUMN restored_from"); err != nil {
		t.Fatal(err)
	}
	name = filepath.Join(t.TempDir(), "before-restore-20261225T100000-v39.dump")
	if err := store.Dump(ctx, dbURL, name); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if code, out, stderr := run(t, append(args, name)...); code != 0 || strings.Contains(out, "by themselves") {
		t.Errorf("a copy of an earlier version = %d %q %s", code, out, stderr)
	}
}
