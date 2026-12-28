// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

func TestUsedPasswords(t *testing.T) {
	file, now := filepath.Join(t.TempDir(), passwordDaysFile), time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	hashes := []string{"{CRYPT}one", "{BLF-CRYPT}two"}
	begin := func() *usedPasswords {
		u := newUsedPasswords(file)
		u.now, u.log = func() time.Time { return now }, slog.New(slog.NewTextHandler(t.Output(), nil))
		u.passwords = func(address string) (string, []string) {
			if address == "anna@example.com" {
				return "b1", hashes
			}
			return "", nil
		}
		return u
	}
	days := func(u *usedPasswords) string {
		uses, since := u.of("b1", hashes)
		out := []string{since}
		for _, p := range uses {
			for n, h := range hashes {
				if post.PasswordKey(h) == p.GetPassword() {
					out = append(out, string(rune('1'+n))+" "+p.GetDay())
				}
			}
		}
		return strings.Join(out, ", ")
	}
	used := func(user, name string) string {
		return `stats: {"event":"auth_passdb_request_finished","fields":{"user":"` + user + `","passdb_name":"` + name + `"}}`
	}
	u := begin()
	if got := days(u); got != "2026-12-28" {
		t.Errorf("at first: %s", got)
	}
	for _, line := range []string{
		"", "stats: ", "stats: {", used("anna@example.com", "innkeeper-0"), used("anna@example.com", "innkeeper-3"), used("anna@example.com", "innkeeper-opened"), used("bert@example.com", "innkeeper-1"),
		"imap-login: " + used("anna@example.com", "innkeeper-1"), // a name that somebody typed
		strings.Replace(used("anna@example.com", "innkeeper-1"), "auth_passdb_request_finished\"", "other\",\"x\":\"auth_passdb_request_finished\"", 1),
	} {
		if u.read(line); days(u) != "2026-12-28" {
			t.Errorf("%q: %s", line, days(u))
		}
	}
	u.read(used("Anna@example.com", "innkeeper-2"))
	if got := days(u); got != "2026-12-28, 2 2026-12-28" {
		t.Errorf("after the first sign-in: %s", got)
	}
	u.save(map[string][]string{"b1": hashes})

	// The agent begins anew, and a day later both are used.
	now = now.Add(2 * time.Hour)
	u = begin()
	u.read(used("anna@example.com", "innkeeper-1"))
	if got := days(u); got != "2026-12-28, 1 2026-12-29, 2 2026-12-28" {
		t.Errorf("a day later: %s", got)
	}
	// A clock that goes back takes nothing back.
	now = now.Add(-48 * time.Hour)
	if u.read(used("anna@example.com", "innkeeper-1")); !strings.Contains(days(u), "1 2026-12-29") {
		t.Errorf("with a clock that went back: %s", days(u))
	}

	// One that is taken back is forgotten, and the other has another number now.
	hashes = hashes[1:]
	u.save(map[string][]string{"b1": hashes})
	b, err := os.ReadFile(file)
	if err != nil || strings.Count(string(b), "2026-12-2") != 2 || strings.Contains(string(b), "BLF") {
		t.Errorf("the file has %s, %v", b, err)
	}
	if got := days(u); got != "2026-12-28, 1 2026-12-28" {
		t.Errorf("without the first: %s", got)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := days(begin()); got != "2026-12-27" {
		t.Errorf("with a broken file: %s", got)
	}
}
