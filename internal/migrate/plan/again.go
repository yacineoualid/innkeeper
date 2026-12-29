// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"slices"
	"strings"
)

// An account of a running server is fetched again until its project goes live
// (ADR-0063). Whatever was made there meanwhile comes along, and is known by comparing
// what the account had the last time with what it has now. Something that people removed
// or changed here is not new there, and so stays as they left it.

// Had is what a project has got of an account so far.
type Had struct {
	// Plan has all that ever came, by the names that it has here. What did not come
	// along is not in it, so that it is tried again the next time.
	Plan
	// Away are those that are no longer there, by their Thing. That was said already.
	Away map[string]bool
}

// News says what became of something on the old server since the last time.
type News string

// What can have become of it.
const (
	New     News = "new"
	Changed News = "changed"
	Gone    News = "gone"
	Refused News = "refused" // it is there, and cannot come along
)

// Change is something that is not as it was the last time.
type Change struct {
	Part Part
	Name string
	News News
	// Why is what it is, or why it does not come, or what to do.
	Why string
}

// Thing tells things of an account apart.
func Thing(part Part, name string) string { return string(part) + " " + name }

// First is what a project has once all of a plan is made. It has no keys: they are not
// needed any more.
func First(p *Plan) *Had {
	h := &Had{Plan: *p, Away: map[string]bool{}}
	h.Mail = slices.Clone(p.Mail)
	for i := range h.Mail {
		h.Mail[i].Key = nil
	}
	return h
}

// site returns the site that came for a domain, which is its first one or another.
func (h *Had) site(domain string) (Site, bool) {
	if h == nil {
		return Site{}, false
	}
	i := slices.IndexFunc(h.Sites, func(s Site) bool { return s.Domains[0] == domain })
	if i < 0 {
		return Site{}, false
	}
	return h.Sites[i], true
}

// hasDomain reports whether a domain came for a site.
func (h *Had) hasDomain(domain string) bool {
	return h != nil && slices.ContainsFunc(h.Sites, func(s Site) bool { return slices.Contains(s.Domains, domain) })
}

func (h *Had) hasMail(domain string) bool {
	return h != nil && slices.ContainsFunc(h.Mail, func(d MailDomain) bool { return d.Name == domain })
}

func (h *Had) hasZone(domain string) bool {
	return h != nil && slices.ContainsFunc(h.Zones, func(z Zone) bool { return z.Domain == domain })
}

// databaseNames are the names that databases have here already, and those by what they are
// called over there.
func (h *Had) databaseNames() (taken map[string]bool, here map[string]string) {
	taken, here = map[string]bool{}, map[string]string{}
	if h != nil {
		for _, d := range h.Databases {
			taken[d.Name], here[Thing(Part(d.Engine), d.From)] = true, d.Name
		}
	}
	return taken, here
}

func (h *Had) userNames() (taken map[string]bool, here map[string]string) {
	taken, here = map[string]bool{}, map[string]string{}
	if h != nil {
		for _, u := range h.Users {
			taken[u.Name], here[u.From] = true, u.Name
		}
	}
	return taken, here
}

func (h *Had) siteNames() map[string]bool {
	taken := map[string]bool{}
	if h != nil {
		for _, s := range h.Sites {
			taken[s.Name] = true
		}
	}
	return taken
}

// jobNames are the names that jobs have already, and those of the same jobs, which are
// not used up yet.
func (h *Had) jobNames() (taken map[string]bool, here map[string][]string) {
	taken, here = map[string]bool{}, map[string][]string{}
	if h != nil {
		for _, j := range h.Jobs {
			taken[j.Name] = true
			here[j.Same()] = append(here[j.Same()], j.Name)
		}
	}
	return taken, here
}

// Same tells whether a job is another one: it runs something else, or at another time.
func (j Job) Same() string { return strings.Join([]string{j.Schedule, j.TimeZone, j.Command}, "\x00") }

// StaysBehind are the lines about what does not come along, and was not there or could
// come the last time.
func (p *Plan) StaysBehind(before *Plan) []Change {
	// Jobs and keys have numbers for names, which others get once one is taken out. There,
	// the reason has the line itself.
	key := func(l Line) string {
		if l.Part == Jobs || l.Part == Keys {
			return Thing(l.Part, l.Why)
		}
		return Thing(l.Part, l.Name)
	}
	behind := func(l Line) bool {
		return (l.Word == Stays || l.Word == Decide) && l.Part != Account && l.Part != Files
	}
	had := map[string]int{}
	for _, l := range before.Lines {
		if behind(l) {
			had[key(l)]++
		}
	}
	var out []Change
	for _, l := range p.Lines {
		if !behind(l) {
			continue
		}
		if k := key(l); had[k] > 0 {
			had[k]--
			continue
		}
		out = append(out, Change{Part: l.Part, Name: l.Name, News: Refused, Why: l.Why})
	}
	return out
}
