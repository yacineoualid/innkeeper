// SPDX-License-Identifier: AGPL-3.0-only

package said

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Report is a text about how something went, for whoever makes Innkeeper. It takes words of ours, numbers and times, and
// nothing else. Whoever adds a word that is not ours to it has made a mistake: the tests look for that.
type Report struct{ b strings.Builder }

// NewReport begins a report. Its day is all that it says of when it was.
func NewReport(title, version string, now time.Time) *Report {
	r := &Report{}
	fmt.Fprintf(&r.b, "# %s\n\nWritten by Innkeeper %s on %s. It has no names, no domains, no addresses, and nothing that anybody wrote. Read it before you send it, and add what you want to say.\n", title, version, now.UTC().Format(time.DateOnly))
	return r
}

// Part begins a part.
func (r *Report) Part(title string) { fmt.Fprintf(&r.b, "\n## %s\n\n", title) }

// Say adds a line.
func (r *Report) Say(what string) { fmt.Fprintf(&r.b, "- %s\n", what) }

// Count adds how many there are of something.
func (r *Report) Count(what string, n int) { fmt.Fprintf(&r.b, "- %s: %d\n", what, n) }

// Counts adds how many there are of each, the most first.
func (r *Report) Counts(of map[string]int) {
	for _, n := range most(of) {
		if of[n] > 0 {
			r.Count(n, of[n])
		}
	}
}

func most(of map[string]int) []string {
	names := make([]string, 0, len(of))
	for n := range of {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(of[b]-of[a], strings.Compare(a, b)) })
	return names
}

// Times adds how long something took: as a rule, and at most.
func (r *Report) Times(what string, all []time.Duration) {
	if len(all) == 0 {
		return
	}
	slices.Sort(all)
	short := func(d time.Duration) string {
		if d < 10*time.Second {
			return fmt.Sprintf("%.1f s", d.Seconds())
		}
		return strings.TrimSuffix(d.Round(time.Second).String(), "m0s") + map[bool]string{true: "m"}[strings.HasSuffix(d.Round(time.Second).String(), "m0s")]
	}
	fmt.Fprintf(&r.b, "- %s: %s as a rule, %s at most, of %d\n", what, short(all[len(all)/2]), short(all[len(all)-1]), len(all))
}

// sizes are the classes that a size is told in: how large somebody is, is nobody's business.
var sizes = []struct {
	most int64
	name string
}{{100 << 20, "up to 100 MB"}, {1 << 30, "up to 1 GB"}, {10 << 30, "up to 10 GB"}, {100 << 30, "up to 100 GB"}, {1 << 62, "more than 100 GB"}}

// Sizes adds how many are how large.
func (r *Report) Sizes(what string, all []int64) {
	var out []string
	for i, s := range sizes {
		n := 0
		for _, x := range all {
			if x <= s.most && (i == 0 || x > sizes[i-1].most) {
				n++
			}
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%s: %d", s.name, n))
		}
	}
	if len(out) > 0 {
		r.Say(what + ": " + strings.Join(out, ", "))
	}
}

// Said adds what our sentences in some texts are, and how often each was said.
func (r *Report) Said(b *Book, texts []string) {
	count, others := map[string]int{}, 0
	for _, t := range texts {
		ours, not := b.Of(t)
		for _, s := range ours {
			count[s]++
		}
		others += not
	}
	for _, s := range most(count) {
		r.Say(fmt.Sprintf("%d ×: %s", count[s], strings.ReplaceAll(s, Gap+".", Gap)))
	}
	if others > 0 {
		r.Say(fmt.Sprintf("%d ×: something else, which has names in it or is not Innkeeper's", others))
	}
}

func (r *Report) String() string { return r.b.String() }
