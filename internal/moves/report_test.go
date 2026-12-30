// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"embed"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// TestReportWithoutNames: each name of a made-up host is a word that nothing else has, and what went wrong has names in it
// as well. None of them is in the report, and it still says what there is to know.
func TestReportWithoutNames(t *testing.T) {
	for dir, has := range map[string]embed.FS{".": source, "../migrate/oldserver": oldserver.Source, "../migrate/cpmove": cpmove.Said} {
		// compare.go and form.go are of ik, and say nothing here.
		none := []string{"report.go", "said.go", "compare.go", "form.go"}
		for _, f := range must(os.ReadDir(dir)) {
			n := f.Name()
			if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || slices.Contains(none, n) || n == "source.go" && dir != "../migrate/cpmove" {
				continue
			}
			if _, err := has.Open(n); err != nil {
				t.Errorf("%s in %s is not among the sources: %v", n, dir, err)
			}
		}
	}
	r := rand.New(rand.NewSource(7)) //nolint:gosec // made up
	var people []cpmovetest.Account
	var users, names []string
	for range 12 {
		a := cpmovetest.MakeUp(r)
		people, users, names = append(people, a), append(users, a.User), append(names, a.Names()...)
	}
	for i := range people {
		people[i].Suspended = i == 3
	}
	secret := func() string {
		w := cpmovetest.Word(r, 11)
		names = append(names, w)
		return w
	}
	b, s, id := newOldBed(t, people...)
	b.old.list.Notes = []string{"The " + secret() + " could not be read."}
	b.old.list.Packages = append(b.old.list.Packages, oldserver.Package{Name: secret()})
	for i := range b.old.list.Accounts {
		a := &b.old.list.Accounts[i]
		a.Suspended, a.Reason, a.Bytes = people[i].Suspended, secret(), int64(i)<<28
	}
	b.old.list.Accounts[1].PHP = []string{"8.2", secret()}
	b.confirmed(s, id)
	b.exec(`UPDATE old_servers SET at_once = 5`)
	b.both.found = &comparison.Result{Sites: []comparison.Site{{Host: secret() + ".example", Word: comparison.Different, NoCertificate: true, Pages: []comparison.Pair{{
		Path: "/" + secret(), Word: comparison.Different, What: []comparison.Difference{comparison.OtherTitle, comparison.LessText}, Old: comparison.Side{Status: 200, Title: secret(), Only: []string{secret()}}, New: comparison.Side{Status: 200, Title: secret()},
	}}}}}
	for _, a := range people {
		if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: a.Plan}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: users[:10]}); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		b.old.results[u] = &agentv1.MoveResult{
			Files: 3, Left: []*agentv1.MoveLeft{{Reason: "It leads to " + secret(), Count: 4, Examples: []string{secret()}}},
			Databases: []*agentv1.MovedDatabase{{Engine: "mariadb", Name: secret(), Failed: 1, Errors: []string{secret()}}},
			Mailboxes: []*agentv1.MovedMailbox{{Address: secret() + "@x.example", Problem: "no " + secret()}},
		}
	}
	b.old.results[users[5]] = &agentv1.MoveResult{Problem: "The folder " + secret() + " is not there."}
	b.steps(30)
	b.reported()
	b.steps(20)
	moves := b.text(`SELECT string_agg(id::text, ' ' ORDER BY id) FROM moves WHERE state = 'moved'`)
	first := strings.Fields(moves)[0]
	b.exec(`UPDATE moves SET state = 'live', live_at = now() WHERE id = $1`, first)
	b.exec(`INSERT INTO switches (move_id, old_server_id, job, state, wanted_at, here, notes, problem, paused_at, unpaused_at, switched_at)
		VALUES ($1, $2, 'switch', 'done', now(), true, $3, $4, now() - interval '40 s', now(), now())`, first, id,
		[]string{
			oldserver.NoCertificate([]string{secret() + ".example", secret() + ".example"}), secret(),
			oldserver.VisitorsWait(fmt.Sprintf("By cPanel's own way: %v; and by rules for Apache: %v.", oldserver.NotLed(secret()+".example"), oldserver.SilentThere(secret()+".example", errors.New("dial "+secret())))),
		}, "The last copy could not be made. No "+secret()+".")

	got, err := s.SaveOldServerReport(b.owner, &movesv1.SaveOldServerReportRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	text := got.GetText()
	names = append(names, "old.example", "Old.example", b.text(`SELECT name FROM nodes`), first, id)
	common := []string{"info", "mail", "account", "sales"} // mailboxes that anybody has
	for _, n := range names {
		for _, part := range strings.FieldsFunc(n, func(c rune) bool { return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789", c) }) {
			if len(part) < 5 || slices.Contains(common, part) || slices.Contains([]string{"local", "script", "crontab", "innkeeper", "https"}, part) {
				continue
			}
			if strings.Contains(strings.ToLower(text), part) {
				t.Errorf("the report has %q, of %q", part, n)
			}
		}
	}
	for _, want := range []string{
		"cPanel 11.130\n", "AlmaLinux 8.10\n", "- Accounts: 12\n", "- Suspended accounts: 1\n", "- live, by the switch: 1\n", "- not brought here: 2\n", "- did not come: 1\n", "- Pages with another title: ", "- Databases that are not whole: ",
		"- Mailboxes that are not whole: ", "One moment, for visitors: 40s as a rule", "- 1 ×: There is no certificate here yet for …\n", "- 1 ×: Visitors are not led on, and still see that the site is moving: by cPanel's own way: the old server does not lead visitors of … to this one; and by rules for Apache: … does not answer on the old server: …\n", "- 1 ×: The last copy could not be made.\n", "×: something else, which has names in it",
		"up to 1 GB: ", "Accounts with PHP of another kind: 1\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	if t.Failed() || testing.Verbose() {
		t.Log(text)
	}
	if !strings.HasSuffix(got.GetFileName(), ".md") {
		t.Errorf("the file is called %s", got.GetFileName())
	}

	// One that goes on by itself waits for no decision.
	b.exec(`UPDATE moves SET state = 'looked', by_itself = true WHERE id = $1`, first)
	if got, err = s.SaveOldServerReport(b.owner, &movesv1.SaveOldServerReportRequest{Id: id}); err != nil || !strings.Contains(got.GetText(), "- being looked into: 1\n") {
		t.Errorf("while it goes on by itself: %v, %s", err, got.GetText())
	}

	// A server that says something else of itself.
	odd, err := reportOf(&oldserver.List{Panel: secret(), Version: secret(), System: "AlmaLinux 8.10 of " + names[len(names)-1]}, nil, time.Now())
	if err != nil || strings.Contains(odd, names[len(names)-1]) || strings.Contains(odd, names[len(names)-2]) || !strings.Contains(odd, "Another panel") || !strings.Contains(odd, "AlmaLinux 8.10\n") {
		t.Errorf("%v: %s", err, odd)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
