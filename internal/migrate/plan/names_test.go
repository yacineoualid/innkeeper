// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"fmt"
	"slices"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

func TestNames(t *testing.T) {
	m, c := read(t, anna())
	p := Make(m, c, Choices{Project: "bakery"}, facts())
	got := func(p *Plan) []string {
		var out []string
		for _, n := range p.Names() {
			out = append(out, fmt.Sprintf("%s>%s %t %t %t", n.From, n.To, n.User, n.Verifier != "", n.ByHand))
		}
		return out
	}
	if g := got(p); !slices.Equal(g, []string{
		"anna_Old-1>bakery_Old-1 false false false", "anna_shop>bakery_shop false false false", "anna_Old-1>bakery_Old-1 true true false", "anna_shop>bakery_shop true true false",
	}) {
		t.Errorf("%q", g)
	}
	want(t, "databases", p.lines(Databases), "changes anna_shop: It is bakery_shop here, and the settings of its site are changed to that.")
	want(t, "users", p.lines(Users), "changes anna_shop: It is bakery_shop here, and the settings of its site are changed to that.")

	// A name without the account's may be anything in a file, and one with two new names
	// would be a guess.
	p = &Plan{
		Project: "bakery", Account: "anna", Databases: []Database{{Engine: database.MariaDB, From: "shop", Name: "bakery_shop"}, {Engine: database.MariaDB, From: "anna_x", Name: "bakery_x"}},
		Users: []User{{From: "shop", Name: "bakery_shop", Verifier: "*A"}, {From: "anna_x", Name: "bakery_x_2"}},
	}
	if g := got(p); !slices.Equal(g, []string{"shop>bakery_shop false false true", "anna_x>bakery_x false false true", "shop>bakery_shop true true true", "anna_x>bakery_x_2 true false true"}) {
		t.Errorf("%q", g)
	}
	const byHand = "It is bakery_x here: change that in the settings of its site."
	for _, r := range []struct {
		engine, from, name string
		settled            bool
		want               string
	}{
		{database.MariaDB, "bakery_x", "bakery_x", true, ""},
		{database.MariaDB, "anna_x", "bakery_x", true, "It is bakery_x here, and the settings of its site are changed to that."},
		{database.MariaDB, "anna_x", "bakery_x", false, byHand},
		{database.MariaDB, "x", "bakery_x", true, byHand},
		{database.PostgreSQL, "anna_x", "bakery_x", true, byHand}, // its users are not in an archive
	} {
		if got := p.Renamed(r.engine, r.from, r.name, r.settled); got != r.want {
			t.Errorf("%+v: %q", r, got)
		}
	}
}
