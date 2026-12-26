// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// told collects what the service writes.
type told struct {
	relay  bool
	emails [][2]string
	// theirs are those that went to customers, with the customer first.
	theirs [][3]string
}

func (h *harness) listen() *told {
	o := &told{relay: true}
	h.svc.cfg.PublicURL = "https://panel.example.com"
	h.svc.cfg.Notify = func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
		if o.relay && customer != nil {
			o.theirs = append(o.theirs, [3]string{customer.String(), subject, text})
		} else if o.relay {
			o.emails = append(o.emails, [2]string{subject, text})
		}
		return o.relay, nil
	}
	return o
}

// problems are what the console shows, in short.
func (h *harness) problems() string {
	h.t.Helper()
	r, err := h.svc.ListBackupProblems(h.owner, &backupv1.ListBackupProblemsRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, p := range r.GetProblems() {
		out = append(out, strings.TrimSpace(p.GetProject()+" "+strings.ToLower(strings.TrimPrefix(p.GetKind().String(), "BACKUP_PROBLEM_KIND_"))+" "+p.GetDetail()))
	}
	return strings.Join(out, "; ")
}

func (h *harness) wantProblems(want string) {
	h.t.Helper()
	if got := h.problems(); got != want {
		h.t.Errorf("at %s the problems are %q, want %q", h.now.Format("Mon 15:04"), got, want)
	}
}

// nights has time pass in quarters of an hour. Each backup that a server is
// asked for ends as end says.
func (h *harness) nights(sv *server, d time.Duration, end func(account string) *agentv1.BackupResult) {
	h.t.Helper()
	defer h.seen(sv)
	for until := h.now.Add(d); h.now.Before(until); h.now = h.now.Add(15 * time.Minute) {
		h.seen(sv)
		if h.step() {
			if r := end(sv.last().GetAccount()); r != nil {
				sv.end(r)
				h.step()
			}
		}
	}
}

// seen writes down that the server is connected, unless it is not.
func (h *harness) seen(sv *server) {
	h.t.Helper()
	if sv.offline {
		return
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE nodes SET last_seen_at = $1", h.now); err != nil {
		h.t.Fatal(err)
	}
}

func good(string) *agentv1.BackupResult {
	return &agentv1.BackupResult{Snapshot: uuid.NewString()}
}

// TestTell: one email a day while something is wrong, in the morning, and one
// when all is well again.
func TestTell(t *testing.T) {
	h, sv := newHarness(t) // it is noon
	o := h.listen()
	alice := h.addProject("alice", h.node, 100*time.Hour)
	h.addProject("bob", h.node, 100*time.Hour)
	h.wantProblems("") // without a place, nothing is expected
	h.mustSave(directory("/srv/b"), "")
	h.nights(sv, 24*time.Hour, good)
	h.wantProblems("")
	if len(o.emails) != 0 {
		t.Fatalf("told %q though all is well", o.emails)
	}
	// Two nights fail, for one of them.
	failing := func(account string) *agentv1.BackupResult {
		if account == "alice" {
			return &agentv1.BackupResult{Problem: "the disk of /srv/b is nearly full"}
		}
		return good(account)
	}
	at := func() string { return h.now.Format("02 15:04") }
	var times []string
	for range 48 * 4 {
		n := len(o.emails)
		h.nights(sv, 15*time.Minute, failing)
		if len(o.emails) > n {
			times = append(times, at())
		}
	}
	if got := strings.Join(times, ", "); got != "12 08:15, 13 08:15" {
		t.Errorf("told at %s", got)
	}
	h.wantProblems("alice failed The disk of /srv/b is nearly full.; alice missing")
	if l := h.list(alice).GetProblems(); len(l) != 2 || l[1].GetKind() != backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_MISSING || l[1].GetGoodAt() == nil {
		t.Errorf("the project's own page: %v", l)
	}
	first, second := o.emails[0], o.emails[1]
	if first[0] != "Backups: alice needs attention" || strings.Contains(first[1], "bob") {
		t.Errorf("the first: %q", first)
	}
	for _, want := range []string{
		"\nalice: https://panel.example.com/panel/projects/" + alice + "/backups\n- The backup of 13 June 2026 at ", " CEST failed. The disk of /srv/b is nearly full.\n",
		"\n- It has had no good backup since 11 June 2026 at ", "one email a day",
	} {
		if !strings.Contains(second[1], want) {
			t.Errorf("no %q in\n%s", want, second[1])
		}
	}
	// It is mended by hand: that is told at once, and only once.
	if err := h.manual(alice); err != nil {
		t.Fatal(err)
	}
	h.nights(sv, 40*time.Hour, good)
	if len(o.emails) != 3 || o.emails[2][0] != "Backups: all is well again" {
		t.Errorf("then told %q", o.emails[2:])
	}
	h.wantProblems("")
}

// TestTellCustomers: each hears about their own projects, and the staff about
// those of customers only if they are many (ADR-0034, decision 20).
func TestTellCustomers(t *testing.T) {
	h, sv := newHarness(t)
	o := h.listen()
	add := func(name string, owner bool) string {
		t.Helper()
		var id string
		if err := h.st.Pool().QueryRow(bg, "INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id::text", name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if owner {
			if _, err := h.st.Pool().Exec(bg, `WITH u AS (INSERT INTO users (email, name, webauthn_handle) VALUES ($2, $2, $3) RETURNING id)
				INSERT INTO memberships (user_id, organization_id, role) SELECT id, $1::uuid, 'owner' FROM u`, id, name+"@example.org", []byte(name)); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	give := func(customer string, projects ...string) {
		t.Helper()
		for _, name := range projects {
			if _, err := h.st.Pool().Exec(bg, "UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2", customer, h.addProject(name, h.node, 100*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
	}
	annas, berts, new := add("annas", true), add("berts", true), add("newcomers", false)
	give(annas, "bread", "cakes")
	give(berts, "bikes", "tyres", "pumps", "bells", "seats")
	give(new, "later")
	h.addProject("host", h.node, 100*time.Hour)
	h.mustSave(directory("/srv/b"), "")
	h.nights(sv, 24*time.Hour, good)
	fail := func(names ...string) func(string) *agentv1.BackupResult {
		return func(account string) *agentv1.BackupResult {
			switch {
			case !slices.Contains(names, account):
				return good(account)
			case account == "cakes":
				return &agentv1.BackupResult{Snapshot: uuid.NewString(), Missing: "the database cakes_shop could not be backed up"}
			}
			return &agentv1.BackupResult{Problem: "the disk of /srv/b is nearly full"}
		}
	}
	told := func(what, staff string, theirs ...string) {
		t.Helper()
		got := ""
		for _, e := range o.emails {
			got += e[0]
		}
		if got != staff {
			t.Errorf("%s: the staff heard %q, want %q", what, got, staff)
		}
		var who []string
		for _, e := range o.theirs {
			who = append(who, map[string]string{annas: "annas", berts: "berts"}[e[0]]+" "+e[1])
			if strings.Contains(e[2], "/srv/b") || strings.Contains(e[2], "web1") {
				t.Errorf("%s: a customer reads of the server: %s", what, e[2])
			}
		}
		slices.Sort(who)
		if !slices.Equal(who, theirs) {
			t.Errorf("%s: customers heard %q, want %q", what, who, theirs)
		}
	}
	forget := func() { o.emails, o.theirs = nil, nil }

	h.nights(sv, 24*time.Hour, fail("cakes"))
	told("one of seven", "", "annas Backups: cakes needs attention")
	if text := o.theirs[0][2]; !strings.Contains(text, "is incomplete. The database cakes_shop could not be backed up.") || !strings.Contains(text, "ask your host") {
		t.Errorf("annas: %s", text)
	}
	forget()
	h.nights(sv, 24*time.Hour, fail("host", "later"))
	told("the host's, and of a customer without an owner", "Backups: host and 1 more need attention", "annas Backups: all is well again")
	forget()
	h.nights(sv, 24*time.Hour, fail("bread", "cakes", "bikes"))
	told("three", "Backups: bikes and 2 more need attention", "annas Backups: bread and 1 more need attention", "berts Backups: bikes needs attention")
	if !strings.Contains(o.emails[0][1], "/srv/b is nearly full") {
		t.Errorf("the staff do not hear why: %s", o.emails[0][1])
	}
	forget()
	h.nights(sv, 24*time.Hour, fail("cakes"))
	told("one is left", "Backups: all is well again", "annas Backups: cakes needs attention", "berts Backups: all is well again")
	if !strings.Contains(o.emails[0][1], "but for a few projects of customers, who know of it (1 now)") {
		t.Errorf("the staff: %s", o.emails[0][1])
	}
}

// TestWhatCustomersRead: nothing of the server or of the place.
func TestWhatCustomersRead(t *testing.T) {
	h, sv := newHarness(t)
	alice := h.addProject("alice", h.node, 100*time.Hour)
	h.mustSave(directory("/srv/b"), "")
	h.nights(sv, 24*time.Hour, func(string) *agentv1.BackupResult {
		return &agentv1.BackupResult{Problem: "the disk of /srv/b on web1 is nearly full"}
	})
	customer := auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New(), Name: "Anna"})
	for who, ctx := range map[string]context.Context{"staff": h.owner, "a customer": customer} {
		res, err := h.svc.ListBackups(ctx, &backupv1.ListBackupsRequest{AccountId: alice})
		if err != nil || len(res.GetBackups()) == 0 || len(res.GetProblems()) == 0 {
			t.Fatalf("%s: %v, %v", who, res, err)
		}
		res.Place = nil // the interceptor empties it, and those of the backups
		for _, b := range res.GetBackups() {
			b.Place = ""
		}
		if text := res.String(); strings.Contains(text, "/srv/b") != (who == "staff") || strings.Contains(text, "web1") != (who == "staff") || !strings.Contains(text, "nearly full") {
			t.Errorf("%s reads %s", who, text)
		}
	}
}

// TestTellWithoutRelay: what is wrong is told once there is a way to.
func TestTellWithoutRelay(t *testing.T) {
	h, sv := newHarness(t)
	o := h.listen()
	o.relay = false
	h.addProject("alice", h.node, 100*time.Hour)
	h.mustSave(directory("/srv/b"), "")
	missing := func(string) *agentv1.BackupResult {
		return &agentv1.BackupResult{Snapshot: uuid.NewString(), Missing: "the database alice_shop could not be backed up"}
	}
	h.nights(sv, 6*time.Hour, missing)
	h.wantProblems("alice incomplete The database alice_shop could not be backed up.")
	o.relay = true
	h.step()
	if len(o.emails) != 1 || !strings.Contains(o.emails[0][1], "is incomplete. The database alice_shop") {
		t.Errorf("told %q", o.emails)
	}
	// Backups are turned off: nothing more is said.
	h.mustSave(&setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_NONE}, "")
	h.nights(sv, 30*time.Hour, good)
	h.wantProblems("")
	if len(o.emails) != 1 {
		t.Errorf("then told %q", o.emails[1:])
	}
}

// TestMissingBackups: a server that is off is noticed though nothing fails.
func TestMissingBackups(t *testing.T) {
	h, sv := newHarness(t)
	o := h.listen()
	alice := h.addProject("alice", h.node, 100*time.Hour)
	h.mustSave(directory("/srv/b"), "")
	h.nights(sv, 20*time.Hour, good) // until 8:00
	sv.offline = true
	h.nights(sv, 17*time.Hour, good) // the next night begins
	h.wantProblems("")
	h.nights(sv, 7*time.Hour, good)
	h.wantProblems("alice missing Its server, web1, is not connected.")
	h.step()
	if len(o.emails) != 1 || !strings.Contains(o.emails[0][1], " CEST. Its server, web1, is not connected.\n") {
		t.Errorf("told %q", o.emails)
	}
	// It is back.
	sv.offline = false
	h.nights(sv, 4*time.Hour, good)
	if len(o.emails) != 2 || o.emails[1][0] != "Backups: all is well again" {
		t.Errorf("then told %q", o.emails)
	}

	// Nightly backups that were off for a month are not missing at once when
	// they are on again; nor is anything after the control plane was off.
	nightly := func(on bool) {
		if _, err := h.svc.SetNightlyBackups(h.owner, &backupv1.SetNightlyBackupsRequest{AccountId: alice, Nightly: on}); err != nil {
			t.Fatal(err)
		}
	}
	nightly(false)
	h.nights(sv, 72*time.Hour, good)
	h.wantProblems("")
	nightly(true)
	sv.offline = true
	h.step()
	h.wantProblems("")
	h.nights(sv, 27*time.Hour, good)
	h.wantProblems("alice missing Its server, web1, is not connected.")
	sv.offline = false
	h.nights(sv, time.Hour, good)
	h.now = h.now.Add(100 * time.Hour)
	h.step()
	h.wantProblems("")
	// The same goes for a project that was suspended (ADR-0044): what was wrong with it
	// must not push out the good backups. Somebody can still make one by hand.
	suspended := func(on bool) {
		if _, err := h.st.Pool().Exec(bg, `UPDATE hosting_accounts SET suspended_at = CASE WHEN $2 THEN $3::timestamptz END, suspended_for = CASE WHEN $2 THEN 'why' ELSE '' END WHERE id = $1`, alice, on, h.now); err != nil {
			t.Fatal(err)
		}
	}
	h.nights(sv, 26*time.Hour, good)
	suspended(true)
	before := len(sv.started)
	h.nights(sv, 72*time.Hour, good)
	h.wantProblems("")
	if n := len(sv.started) - before; n != 0 || h.list(alice).GetNextAt() != nil {
		t.Errorf("%d backups of a suspended project, the next at %v", n, h.list(alice).GetNextAt())
	}
	if err := h.manual(alice); err != nil {
		t.Errorf("one by hand: %v", err)
	}
	h.nights(sv, 2*time.Hour, good)
	suspended(false)
	h.step()
	h.wantProblems("")
	h.nights(sv, 26*time.Hour, good)
	if len(sv.started)-before < 2 || h.list(alice).GetNextAt() == nil {
		t.Errorf("%d backups once it goes on", len(sv.started)-before)
	}
	h.wantProblems("")
	// A project that is new waits for its first night.
	h.nights(sv, time.Hour, good)
	h.addProject("carol", h.node, 0)
	h.nights(sv, 25*time.Hour, good)
	h.wantProblems("")
}

func TestDamageIsAProblem(t *testing.T) {
	h, sv := newHarness(t)
	o := h.listen()
	h.addProject("alice", h.node, 100*time.Hour)
	h.mustSave(directory("/srv/b"), "")
	h.nights(sv, 9*24*time.Hour, func(string) *agentv1.BackupResult {
		r := good("")
		if sv.last().GetCheckPart() == 1 {
			r.Checked, r.Damage = true, "2 packs are missing"
		}
		return r
	})
	h.wantProblems("alice damaged 2 packs are missing.")
	if len(o.emails) == 0 || !strings.Contains(o.emails[0][1], "- The backups may be damaged, as a look at them on ") {
		t.Errorf("told %q", o.emails)
	}
	// It does not count against another place.
	h.mustSave(directory("/srv/c"), "")
	h.wantProblems("")
}

// TestBackupsAreGone: a thief with the bucket's key deletes backups. The next one
// goes well, and that must not hide it.
func TestBackupsAreGone(t *testing.T) {
	h, sv := newHarness(t)
	o := h.listen()
	h.mustSave(directory("/srv/b"), "")
	p := h.addProject("alice", h.node, 0)
	made := func(id string, there, removed []string) {
		t.Helper()
		h.now = h.now.Add(time.Hour)
		if err := h.manual(p); err != nil {
			t.Fatal(err)
		}
		h.step()
		sv.end(&agentv1.BackupResult{Snapshot: id, Snapshots: &agentv1.SnapshotList{Ids: there}, Removed: &agentv1.SnapshotList{Ids: removed}})
		h.step()
	}
	gone := func() (out []string) {
		for _, b := range h.list(p).GetBackups() {
			out = append(out, fmt.Sprint(b.GetGoneAt() != nil))
		}
		return out
	}
	made("s1", []string{"s1"}, nil)
	made("s2", []string{"s1", "s2"}, nil)
	// What the server removes itself is no reason to worry.
	made("s3", []string{"s2", "s3"}, []string{"s1"})
	if got := gone(); !slices.Equal(got, []string{"false", "false"}) {
		t.Errorf("gone: %v", got)
	}
	h.wantProblems("")
	h.now = h.now.Add(time.Minute)
	made("s4", []string{"s4"}, nil)
	if got := gone(); !slices.Equal(got, []string{"false", "true", "true"}) {
		t.Errorf("gone: %v", got)
	}
	h.wantProblems("alice gone 2 backups that should be there are not, and Innkeeper did not delete them.")
	h.now = h.now.Add(time.Minute)
	h.step()
	if n := len(o.emails); n != 1 || !strings.Contains(o.emails[0][1], "Earlier backups are gone, as was found on 10 June 2026 at 16:01 CEST. 2 backups that should be there are not, and Innkeeper did not delete them. If nobody did so by hand, somebody else has the key") {
		t.Errorf("%d emails: %q", n, o.emails)
	}
	// They cannot be used, and are listed until they come back.
	lost := h.list(p).GetBackups()[1].GetId()
	if _, err := h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: lost}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("what is gone can be read: %v", err)
	}
	made("s5", []string{"s2", "s3", "s4", "s5"}, nil)
	if got := gone(); !slices.Equal(got, []string{"false", "false", "false", "false"}) {
		t.Errorf("after they came back: %v", got)
	}
	h.wantProblems("")
	// One that does not come back is told for a week, and listed for a month.
	made("s6", []string{"s3", "s4", "s5", "s6"}, nil)
	h.wantProblems("alice gone One backup that should be there is not, and Innkeeper did not delete it.")
	if _, err := h.svc.SetNightlyBackups(h.owner, &backupv1.SetNightlyBackupsRequest{AccountId: p}); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(goneTold + time.Minute)
	h.wantProblems("")
	made("s7", []string{"s3", "s4", "s5", "s6", "s7"}, nil)
	if got := gone(); len(got) != 6 {
		t.Errorf("after a week: %v", got)
	}
	h.now = h.now.Add(goneKept)
	made("s8", []string{"s3", "s4", "s5", "s6", "s7", "s8"}, nil)
	if got := gone(); len(got) != 6 || slices.Contains(got, "true") {
		t.Errorf("after a month: %v", got)
	}
}

func TestManyProblems(t *testing.T) {
	s := &Service{cfg: Config{PublicURL: "https://p", Location: time.UTC}}
	var list []*backupv1.BackupProblem
	for i := range 60 {
		list = append(list, &backupv1.BackupProblem{Project: fmt.Sprintf("p%02d", i), AccountId: "x", Kind: backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_MISSING})
	}
	subject, text := s.describe(list, false)
	if subject != "Backups: p00 and 59 more need attention" || strings.Count(text, "no good backup yet") != maxTold || !strings.Contains(text, "and 10 more, on the console's first page: https://p/console\n") {
		t.Errorf("%s\n%s", subject, text)
	}
}

// TestHostileNames: the name of a project's file makes up no lines of an email.
func TestHostileNames(t *testing.T) {
	s := &Service{cfg: Config{PublicURL: "https://p", Location: time.UTC}}
	_, text := s.describe([]*backupv1.BackupProblem{{
		Project: "alice", AccountId: "x", Kind: backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_INCOMPLETE,
		Detail: "Could not read \"a\r\n\nbob: https://evil\u2028- x\u202egnp\x00\" " + strings.Repeat("é", 1000),
	}}, false)
	if !strings.Contains(text, " is incomplete. Could not read \"a bob: https://evil - x gnp \" éé") || strings.Count(text, "é") > maxDetail || strings.Count(text, "\n") != 6 {
		t.Errorf("%q", text)
	}
}
