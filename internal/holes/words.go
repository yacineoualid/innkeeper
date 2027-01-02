// SPDX-License-Identifier: AGPL-3.0-only

package holes

import "strings"

// Says is what somebody can do with a hole, in words for people, such as "Anybody can read the database".
func (h Hole) Says() string {
	who := map[Who]string{
		Anyone: "Anybody", Account: "Whoever has an account, such as a customer,", Writer: "Whoever may write in the site", Login: "Whoever has an account", Admin: "An administrator",
	}[h.Who]
	if who == "" {
		who = "Somebody"
	}
	what := map[What]string{
		Runs: "run programs of their own in the site", Takes: "get in as somebody else, or get more rights", Database: "read the database", Files: "get at its files",
		Scripts: "put scripts into its pages", Rights: "do what only others may", Sees: "see what is not for them", Tricks: "have somebody who is signed in do something unawares",
		Calls: "have the server ask others for them", Leads: "lead visitors elsewhere",
	}[h.What]
	if what == "" {
		what = "do more than they should"
	}
	s := who + " can " + what
	if h.Click {
		s += ", once that person opens a link or a page"
		if h.What != Tricks {
			s = strings.Replace(s, "once that person opens", "once somebody else opens", 1)
		}
	}
	return s
}

// membership are plugins with which strangers get an account.
var membership = map[string]bool{}

func init() {
	for _, f := range strings.Fields(`woocommerce easy-digital-downloads surecart fluent-cart buddypress bbpress buddyboss-platform ultimate-member memberpress
		paid-memberships-pro paid-member-subscriptions restrict-content restrict-content-pro simple-membership user-registration profile-builder wp-user-frontend
		sfwd-lms learndash tutor lifterlms learnpress masterstudy-lms-learning-management-system wpforo peepso-core dokan-lite wc-multivendor-marketplace`) {
		membership[f] = true
	}
}

// Customers reports whether strangers get an account by a plugin, as in a shop: then a hole that needs one is open to all.
func Customers(folder string) bool { return membership[strings.ToLower(folder)] }
