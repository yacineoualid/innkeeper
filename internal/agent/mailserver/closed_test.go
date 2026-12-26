// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/maild"
)

// TestClosed: nobody signs in to the mailboxes of a suspended project or sends from them,
// and mail comes in.
func TestClosed(t *testing.T) {
	s := newServer(t, noble)
	want := someSettings()
	want.Webmail = true
	ensure := func() (ran string) {
		t.Helper()
		if err := s.Ensure(t.Context(), want); err != nil && !errors.As(err, new(NoCertificateError)) {
			t.Fatal(err)
		}
		return s.run.take()
	}
	known := func() (w maild.World) {
		t.Helper()
		if err := json.Unmarshal([]byte(s.read(t, maild.File)), &w); err != nil {
			t.Fatal(err)
		}
		return w
	}
	ensure()
	if _, _, err := s.Open(t.Context(), "anna@example.com", s.clock.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.run.take()
	if s.read(t, passwordFile+"1") == "" || s.read(t, openedPasswords) == "" {
		t.Fatal("there are no passwords to begin with")
	}

	want.Domains[0].Closed = true
	s.run.fail["doveadm kick bert@example.com"] = errors.New("exit status 68")
	if ran := ensure(); strings.Count(ran, "doveadm kick ") != 2 || !strings.Contains(ran, "doveadm kick anna@example.com") {
		t.Errorf("ran\n%s", ran)
	}
	if s.read(t, passwordFile+"1")+s.read(t, passwordFile+"2")+s.read(t, openedPasswords) != "" {
		t.Error("a password fits still")
	}
	if !strings.Contains(s.read(t, usersFile), "anna@example.com:") {
		t.Error("the mailbox is gone, and with it the mail that comes in")
	}
	w := known()
	if slices.Sort(w.Stopped); strings.Join(w.Stopped, " ") != "anna@example.com bert@example.com shop" || !w.Domains[0].Receives {
		t.Errorf("ik-mail knows %+v", w)
	}
	s.clock = s.clock.Add(time.Minute)
	if ran := ensure(); strings.Contains(ran, "doveadm") {
		t.Errorf("signed out again:\n%s", ran)
	}

	want.Domains[0].Closed = false
	if ran := ensure(); strings.Contains(ran, "doveadm") || s.read(t, passwordFile+"1") == "" || len(known().Stopped) != 0 {
		t.Errorf("open again: ran\n%s", ran)
	}
}
