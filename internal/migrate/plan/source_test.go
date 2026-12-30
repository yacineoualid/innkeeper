// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/said"
)

// TestSaid: nearly all that the list says is known by its sentences, and none of these has a name of the account.
func TestSaid(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if n := f.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") && n != "source.go" {
			if _, err := Source.Open(n); err != nil {
				t.Errorf("%s is not among the sources: %v", n, err)
			}
		}
	}
	book, err := said.Read(Source)
	if err != nil {
		t.Fatal(err)
	}
	known, unknown := 0, map[string]bool{}
	for n := range int64(60) {
		a := cpmovetest.MakeUp(rand.New(rand.NewSource(n))) //nolint:gosec // made up
		m, c := read(t, a)
		for _, f := range []Facts{facts(), {NoMail: "This server takes no mail.", ProjectTaken: true}} {
			for _, l := range Make(m, c, Choices{}, f).Lines {
				if l.Word == Comes || l.Part == Jobs {
					continue // when a job runs, and where a site is, is no news
				}
				ours, others := book.Of(l.Why)
				known += len(ours)
				if others > 0 {
					unknown[l.Why] = true
				}
				for _, s := range ours {
					for _, name := range []string{a.User, a.Domain, a.Contact} {
						if name != "" && strings.Contains(s, name) {
							t.Errorf("%q has %s", s, name)
						}
					}
				}
			}
		}
	}
	for s := range unknown {
		t.Logf("unknown: %.200s", s)
	}
	if known < 500 || len(unknown)*50 > known {
		t.Errorf("%d sentences are known, and %d texts have others", known, len(unknown))
	}
}
