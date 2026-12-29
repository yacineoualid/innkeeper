// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

// TestNamesStay has accounts get more of everything, before and between what they had, and
// expects what is here already to keep its name.
func TestNamesStay(t *testing.T) {
	r := rand.New(rand.NewSource(20270105))
	for n := range 150 {
		a := cpmovetest.MakeUp(r)
		// Some whose names here have to be changed, and so get numbers.
		a.Databases = append(a.Databases, cpmovetest.Database{Name: "a-b", Password: "1", Rows: 1}, cpmovetest.Database{Name: "a+b", Password: "2", Rows: 1})
		a.Addons = append(a.Addons, "a-b.example", "a.b.example")
		a.Jobs = append(a.Jobs, "1 1 * * * /home/x/a.sh", "2 1 * * * /home/x/a.sh", "2 1 * * * /home/x/a.sh")
		m, c := read(t, a)
		first := Make(m, c, Choices{}, facts())

		b := a
		b.Databases = slices.Concat([]cpmovetest.Database{{Name: "a_b", Password: "0", Rows: 1}, {Name: "a=b", Password: "3", Rows: 1}}, a.Databases)
		b.Addons = slices.Concat([]string{"a--b.example"}, a.Addons)
		b.Jobs = slices.Concat([]string{"3 1 * * * /home/x/a.sh"}, a.Jobs)
		m, c = read(t, b)
		f := facts()
		// As it is kept in the database.
		kept, err := json.Marshal(First(first))
		if err != nil {
			t.Fatal(err)
		}
		f.Had = &Had{}
		if err := json.Unmarshal(kept, f.Had); err != nil {
			t.Fatal(err)
		}
		f.ProjectTaken = true
		f.Whose = func(d string) string { // the project itself has them
			if f.Had.hasDomain(d) {
				return "The project has it"
			}
			return ""
		}
		f.WhoseMail, f.ZoneTaken = func(string) string { return "" }, f.Had.hasZone
		again := Make(m, c, Choices{}, f)

		names := func(p *Plan) map[string]string {
			out, seen := map[string]string{}, map[string]bool{}
			add := func(kind, from, name string) {
				if k := kind + " " + name; kind != "job" && seen[k] || out[kind+" "+from] != "" && kind != "job" {
					t.Fatalf("%d: two are %s", n, k)
				} else {
					seen[k] = true
				}
				out[kind+" "+from] += name + " "
			}
			for _, x := range p.Sites {
				add("site", x.Domains[0], x.Name)
			}
			for _, x := range p.Databases {
				add("database", x.Engine+x.From, x.Name)
			}
			for _, x := range p.Users {
				add("user", x.From, x.Name)
			}
			for i, x := range p.Jobs {
				if slices.ContainsFunc(p.Jobs[:i], func(o Job) bool { return o.Name == x.Name }) {
					t.Fatalf("%d: two jobs are %s", n, x.Name)
				}
				add("job", x.Same(), x.Name)
			}
			return out
		}
		was, now := names(first), names(again)
		for k, v := range was {
			if now[k] != v {
				t.Errorf("%d: %q was %s, and is %s", n, k, v, now[k])
			}
		}
		if len(again.Sites) != len(first.Sites)+1 || len(again.Databases) != len(first.Databases)+2 || len(again.Jobs) != len(first.Jobs)+1 || len(again.Zones) != len(first.Zones)+1 {
			t.Errorf("%d: %d sites, %d databases, %d jobs, %d zones", n, len(again.Sites), len(again.Databases), len(again.Jobs), len(again.Zones))
		}
		if t.Failed() {
			return
		}
	}
}

func TestStaysBehind(t *testing.T) {
	line := func(part Part, name string, word Word, why string) Line {
		return Line{Part: part, Name: name, Word: word, Why: why}
	}
	before := &Plan{Lines: []Line{
		line(Jobs, "Job 1", Stays, "It is: x"), line(Jobs, "Job 2", Stays, "It is: y"), line(Sites, "*.a.example", Stays, "Later."), line(Sites, "b.example", Comes, ""), line(Account, "x", Decide, "Taken."),
	}}
	now := &Plan{Lines: []Line{
		line(Jobs, "Job 1", Stays, "It is: y"), line(Jobs, "Job 2", Stays, "It is: z"), line(Sites, "*.a.example", Stays, "In other words."), line(Sites, "b.example", Decide, "Somebody has it."), line(Account, "y", Decide, "Taken."),
	}}
	var got []string
	for _, c := range now.StaysBehind(before) {
		got = append(got, fmt.Sprintf("%s %s %s", c.News, c.Name, c.Why))
	}
	if want := []string{"refused Job 2 It is: z", "refused b.example Somebody has it."}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
