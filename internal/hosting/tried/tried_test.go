// SPDX-License-Identifier: AGPL-3.0-only

package tried

import (
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// TestWorse has each thing that can be worse in words.
func TestWorse(t *testing.T) {
	for want, f := range map[string]*agentv1.WordPressFault{
		"answers with the error 500":                                     {What: "fails", Was: 200, Is: 500},
		"does not work: the page is empty":                               {What: "fails", Names: []string{"the page is empty"}},
		"leads to /login/":                                               {What: "leads", Names: []string{"/login/"}},
		"shows an error of PHP":                                          {What: "says", Names: []string{"Warning: x"}},
		"shows [contact-form-7] in place of what belongs there":          {What: "raw", Names: []string{"contact-form-7"}},
		"lacks something that one can fill in or press: your-name, send": {What: "fields", Names: []string{"your-name", "send"}},
		"no longer offers to pay with stripe":                            {What: "pays", Names: []string{"stripe"}},
		"lacks styles or scripts":                                        {What: "parts", Names: []string{"/a.css"}},
		"has no style any more":                                          {What: "parts", Was: 3},
		"has lost 30 of its 40 lines":                                    {What: "words", Was: 40, Is: 10},
		"has no title any more":                                          {What: "title"},
		"is worse":                                                       {What: "something of a newer agent"},
	} {
		u := &agentv1.WordPressTriedUpdate{Worse: []*agentv1.WordPressWorsePage{{Path: "/x/", Title: "Checkout", Faults: []*agentv1.WordPressFault{f}}}}
		if got := Worse(u); got != "the page Checkout "+want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	one := &agentv1.WordPressWorsePage{Path: "/x/", Faults: []*agentv1.WordPressFault{{What: "title"}}}
	if got := Worse(&agentv1.WordPressTriedUpdate{Worse: []*agentv1.WordPressWorsePage{one, one, one, one}}); got != "the page /x/ has no title any more, and the page /x/ has no title any more, and 2 more pages are worse" {
		t.Errorf("many: %q", got)
	}
}

func TestOf(t *testing.T) {
	all := Of([]byte(`{"updates": [{"name": "woo", "state": "worse"}, {"name": "forms", "state": "good"}], "newer": 1}`))
	if h := Held(all); len(all.GetUpdates()) != 2 || len(h) != 1 || h[0].GetName() != "woo" {
		t.Errorf("%v", all)
	}
	for _, raw := range []string{"", "{", "[]"} {
		if got := Of([]byte(raw)); got == nil || len(got.GetUpdates()) != 0 {
			t.Errorf("%q: %v", raw, got)
		}
	}
}
