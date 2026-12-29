// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Name is that of a database or of a database user, there and here.
type Name struct {
	From, To string
	// User says that it is a user of MariaDB, and Verifier is its password, if it is known.
	User     bool
	Verifier string
	// ByHand says that nobody looks for it in the settings of the sites: it may stand there
	// for something else.
	ByHand bool
}

// ours reports whether a name can only be one of an account's databases or their users: it
// begins with the account's name, as cPanel has it.
func ours(account, from string) bool {
	rest, ok := strings.CutPrefix(from, account+"_")
	return ok && account != "" && rest != ""
}

// Names returns the names of an account's databases and their users. One that both have is
// there once for each, unless it is another one here for each: then somebody has to look.
func (p *Plan) Names() []Name {
	var out []Name
	to := map[string]string{}
	add := func(n Name) {
		n.ByHand = !ours(p.Account, n.From)
		if had, is := to[n.From]; is && had != n.To {
			n.ByHand = true
			for i := range out {
				if out[i].From == n.From {
					out[i].ByHand = true
				}
			}
		}
		to[n.From] = n.To
		out = append(out, n)
	}
	for _, d := range p.Databases {
		add(Name{From: d.From, To: d.Name})
	}
	for _, u := range p.Users {
		add(Name{From: u.From, To: u.Name, User: true, Verifier: u.Verifier})
	}
	return out
}

// Renamed is what people read of a database or a user with another name here; empty if it
// has the same. settled says that a password is known, or looked for, by which the settings
// of its site are found.
func (p *Plan) Renamed(engine, from, name string, settled bool) string {
	switch {
	case from == name:
		return ""
	case settled && engine == database.MariaDB && ours(p.Account, from):
		return "It is " + name + " here, and the settings of its site are changed to that."
	}
	return "It is " + name + " here: change that in the settings of its site."
}
