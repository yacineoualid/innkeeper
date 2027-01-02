// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/pagelook"
	"github.com/yacineoualid/innkeeper/internal/cage"
)

// tryTest is a copy of a shop, in which each update does something to its pages.
type tryTest struct {
	*wordPressTest
	// has is what is installed, by kind and name, and offers the newest versions.
	has, offers map[string]string
	kept        map[string]string // what undo puts back
	// bad are updates that break the checkout, and together the two that do so only together.
	bad      []string
	together [2]string
	// stuck are updates that cannot be made.
	stuck []string
	// does are the runs of the service, in short.
	does []string
}

func newTryTest(t *testing.T) *tryTest {
	t.Helper()
	h := &tryTest{
		wordPressTest: newWordPressTest(t),
		has:           map[string]string{"core ": "7.1", "plugin woo": "11.1", "plugin forms": "6.4", "plugin seo": "3.0", "theme meadow": "1.0"},
		offers:        map[string]string{"core ": "7.2", "plugin woo": "11.2", "plugin forms": "6.5", "theme meadow": "1.1", "plugin seo": "3.1"},
	}
	h.spec.Copy = &agentv1.SiteCopySpec{OfSite: "shop", Address: "shop.example", MadeAt: timestamppb.New(time.Now())}
	said := h.run
	h.run = func(ctx context.Context, uid uint32, s cage.Service) ([]byte, error) {
		if s.Command == wordPressPages {
			h.says = `{"pages":[{"path":"/","title":"Home"},{"path":"/checkout/","title":"Check\u0007out","kind":"pay"},{"path":"https://evil.example/","title":"x"}],"add":"/?add-to-cart=7","inside":{"who":"ada"}}`
			if s.Env["IK_PATHS"] != "/offers/" || s.Env["IK_INSIDE"] != "yes" {
				t.Errorf("asked for the pages with %v", s.Env)
			}
		} else {
			h.says = h.reader()
		}
		return said(ctx, uid, s)
	}
	started := h.units.started
	h.units.started = func(unit string) {
		env := h.service().Env
		switch env["WP_JOB"] {
		case jobUndo:
			h.does = append(h.does, "back")
			h.has = maps.Clone(h.kept)
		case jobUpdate:
			h.kept = maps.Clone(h.has)
			var names []string
			for _, k := range slices.Sorted(maps.Keys(h.has)) {
				kind, name, _ := strings.Cut(k, " ")
				in := map[string]string{kindPlugin: env["WP_PLUGINS"], kindTheme: env["WP_THEMES"]}[kind]
				if kind == kindCore && env["WP_CORE"] == "yes" || kind != kindCore && slices.Contains(strings.Fields(in), name) {
					names = append(names, strings.TrimSpace(kind+" "+name))
					if !slices.Contains(h.stuck, k) {
						h.has[k] = h.offers[k]
					}
				}
			}
			h.does = append(h.does, strings.Join(names, "+"))
		}
		started(unit)
	}
	h.lookAt = func(_ context.Context, host string, p pagelook.Pages, _ bool) []pagelook.Seen {
		if host != "blog.example" || p.Add != "/?add-to-cart=7" || p.Inside["who"] != "ada" {
			t.Errorf("looked at %s: %+v", host, p)
		}
		out := make([]pagelook.Seen, len(p.Pages))
		for i, pg := range p.Pages {
			out[i] = pagelook.Seen{Status: 200, Title: pg.Title, Pays: []string{"stripe"}, Ms: 40}
			if pg.Path == "/checkout/" && h.broken() {
				out[i].Pays = nil
			}
		}
		return out
	}
	return h
}

func (h *tryTest) newer(k string) bool { return h.has[k] == h.offers[k] }

func (h *tryTest) broken() bool {
	return slices.ContainsFunc(h.bad, h.newer) || h.together[0] != "" && h.newer(h.together[0]) && h.newer(h.together[1])
}

// reader is what the reader prints of what is installed.
func (h *tryTest) reader() string {
	out := map[string]any{"version": h.has["core "]}
	if !h.newer("core ") {
		out["new_version"] = h.offers["core "]
	}
	lists := map[string][]map[string]string{}
	for k, v := range h.has {
		kind, name, _ := strings.Cut(k, " ")
		x := map[string]string{"name": name, "title": strings.ToUpper(name), "version": v}
		if !h.newer(k) {
			x["new_version"] = h.offers[k]
		}
		lists[kind] = append(lists[kind], x)
	}
	out["plugins"], out["themes"] = lists[kindPlugin], lists[kindTheme]
	b, _ := json.Marshal(out)
	return string(b)
}

func tryAll(names ...string) *agentv1.StartWordPressJobRequest {
	u := &agentv1.WordPressUpdate{}
	for _, n := range names {
		switch kind, name, _ := strings.Cut(n, " "); kind {
		case kindCore:
			u.Core = true
		case kindPlugin:
			u.Plugins = append(u.Plugins, name)
		case kindTheme:
			u.Themes = append(u.Themes, name)
		}
	}
	return &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Try{Try: &agentv1.WordPressTry{Update: u, Paths: []string{"/offers/"}}}}
}

// TestTryUpdates finds out which updates make the shop worse, and keeps the others.
func TestTryUpdates(t *testing.T) {
	all := []string{"core ", "plugin forms", "plugin seo", "plugin woo", "theme meadow"}
	for name, tc := range map[string]struct {
		bad      []string
		together [2]string
		stuck    []string
		want     string // each update with what became of it
		does     []string
	}{
		"all are good": {want: "core good, forms good, seo good, woo good, meadow good", does: []string{"core+plugin forms+plugin seo+plugin woo+theme meadow"}},
		"one is not": {
			bad: []string{"plugin woo"}, want: "core good, forms good, seo good, woo worse, meadow good",
			does: []string{"core+plugin forms+plugin seo+plugin woo+theme meadow", "back", "core+plugin forms+plugin seo", "plugin woo+theme meadow", "back", "plugin woo", "back", "theme meadow"},
		},
		"the last one is not": {
			bad: []string{"theme meadow"}, want: "core good, forms good, seo good, woo good, meadow worse",
			does: []string{"core+plugin forms+plugin seo+plugin woo+theme meadow", "back", "core+plugin forms+plugin seo", "plugin woo+theme meadow", "back", "plugin woo", "theme meadow"},
		},
		"two do not go together": {
			together: [2]string{"core ", "plugin seo"}, want: "core good, forms good, seo worse, woo good, meadow good",
		},
		"none is":              {bad: all, want: "core worse, forms worse, seo worse, woo worse, meadow worse"},
		"one cannot be made":   {stuck: []string{"plugin seo"}, want: "core good, forms good, seo failed, woo good, meadow good"},
		"one of them is stuck": {stuck: []string{"plugin seo"}, bad: []string{"core "}, want: "core worse, forms good, seo failed, woo good, meadow good"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTryTest(t)
			h.bad, h.together, h.stuck = tc.bad, tc.together, tc.stuck
			j := h.begin(t, tryAll(all...)).GetJob()
			if j.GetKind() != "try" || j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED {
				t.Fatalf("%v", j)
			}
			var got []string
			for _, u := range j.GetTried().GetUpdates() {
				k := u.GetKind() + " " + u.GetName()
				got = append(got, strings.TrimSpace(cmpName(u))+" "+u.GetState())
				if good := u.GetState() == triedGood; h.offers[k] != u.GetTo() || good != h.newer(k) && u.GetState() != triedWorse {
					t.Errorf("%s: %v, and there is %s", k, u, h.has[k])
				}
				if w := u.GetWorse(); u.GetState() == triedWorse && (len(w) != 1 || w[0].GetTitle() != "Checkout" || w[0].GetFaults()[0].GetWhat() != pagelook.Pays || w[0].GetFaults()[0].GetNames()[0] != "stripe") {
					t.Errorf("%s is worse for %v", k, w)
				}
			}
			if s := strings.Join(got, ", "); s != tc.want {
				t.Errorf("%s\nwant %s", s, tc.want)
			}
			if tc.does != nil && !slices.Equal(h.does, tc.does) {
				t.Errorf("did %q\nwant %q", h.does, tc.does)
			}
			if p := j.GetTried().GetPages(); len(p) != 2 || p[1].GetPath() != "/checkout/" || p[1].GetMsBefore() != 40 || p[1].GetFailedBefore() {
				t.Errorf("the pages: %v", p)
			}
			if there(h.closed()) {
				t.Error("the copy stays closed")
			}
		})
	}
}

func cmpName(u *agentv1.WordPressTriedUpdate) string {
	if u.GetName() == "" {
		return u.GetKind()
	}
	return u.GetName()
}

// TestTryGoesOn: the agent restarts after each step, and the trying goes on where it was.
func TestTryGoesOn(t *testing.T) {
	h := newTryTest(t)
	h.bad = []string{"plugin woo"}
	if e := h.ask(t, tryAll("plugin forms", "plugin woo")).GetError(); e != nil {
		t.Fatal(e)
	}
	for range 40 {
		h.mu.Lock()
		h.jobs = nil // as after a restart
		st := h.job("alice-blog")
		h.mu.Unlock()
		if !st.running() {
			break
		}
		if err := h.step(t.Context(), h.spec, st); err != nil {
			t.Fatal(err)
		}
	}
	j := h.ask(t, &agentv1.ReadWordPressJobRequest{}).GetReadWordpressJob().GetJob()
	if u := j.GetTried().GetUpdates(); j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || u[0].GetState() != triedGood || u[1].GetState() != triedWorse {
		t.Errorf("%v", j)
	}
}

// TestTryRefusals is what nobody can try.
func TestTryRefusals(t *testing.T) {
	h := newTryTest(t)
	for name, change := range map[string]func(*agentv1.WordPressTry){
		"nothing":           func(r *agentv1.WordPressTry) { r.Update = nil },
		"translations":      func(r *agentv1.WordPressTry) { r.Update = &agentv1.WordPressUpdate{Translations: true} },
		"an option":         func(r *agentv1.WordPressTry) { r.Update.Plugins = []string{"--all"} },
		"another site":      func(r *agentv1.WordPressTry) { r.Paths = []string{"https://evil.example/"} },
		"two lines":         func(r *agentv1.WordPressTry) { r.Paths = []string{"/a\n/b"} },
		"too many pages":    func(r *agentv1.WordPressTry) { r.Paths = slices.Repeat([]string{"/a"}, maxPaths+1) },
		"a site is no copy": func(*agentv1.WordPressTry) { h.spec.Copy = nil },
	} {
		c := h.spec.GetCopy()
		r := tryAll("plugin woo")
		change(r.GetTry())
		if e := h.ask(t, r).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", name, e)
		}
		h.spec.Copy = c
	}
	// Somebody has updated it meanwhile, and the shop does not work at all.
	h.offers["plugin woo"] = h.has["plugin woo"]
	if u := h.begin(t, tryAll("plugin woo")).GetJob().GetTried().GetUpdates(); u[0].GetState() != triedFailed || len(h.does) != 0 {
		t.Errorf("%v, did %v", u, h.does)
	}
	h.lookAt = func(_ context.Context, _ string, p pagelook.Pages, _ bool) []pagelook.Seen {
		return make([]pagelook.Seen, len(p.Pages))
	}
	if j := h.begin(t, tryAll("plugin forms")).GetJob(); j.GetState() != agentv1.WordPressJob_STATE_FAILED || !strings.Contains(j.GetMessage(), "None of the site's pages works") {
		t.Errorf("%v", j)
	}
}

// TestCarefulUpdate: the live site gets what was tried, and its other pages are looked at, too.
func TestCarefulUpdate(t *testing.T) {
	careful := func() *agentv1.StartWordPressJobRequest {
		return &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{
			Core: true, Plugins: []string{"woo"}, Pages: []string{"/shop/", "/checkout/"},
			Tried: []*agentv1.WordPressVersion{{Kind: "core", Version: "7.2"}, {Kind: "plugin", Name: "woo", Version: "11.2.0-rc.1"}},
		}}}
	}
	for name, tc := range map[string]struct {
		before, after int
		state         agentv1.WordPressJob_State
		message       string
	}{
		"all is well":               {200, 200, agentv1.WordPressJob_STATE_SUCCEEDED, ""},
		"the checkout breaks":       {200, 500, agentv1.WordPressJob_STATE_PUT_BACK, "The page /checkout/ answered 500 Internal Server Error."},
		"it did not work before":    {404, 500, agentv1.WordPressJob_STATE_SUCCEEDED, ""},
		"nobody is there any more":  {200, 0, agentv1.WordPressJob_STATE_PUT_BACK, "The page /checkout/: it did not answer."},
		"it leads elsewhere by now": {200, 302, agentv1.WordPressJob_STATE_SUCCEEDED, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newWordPressTest(t)
			h.lookAt = func(_ context.Context, host string, p pagelook.Pages, after bool) []pagelook.Seen {
				if host != "blog.example" || len(p.Pages) != 2 || p.Add != "" || p.Inside != nil {
					t.Errorf("looked at %s: %+v", host, p)
				}
				s := pagelook.Seen{Status: tc.before}
				if after {
					s.Status = tc.after
				}
				if s.Status == 0 {
					s.Problem = "it did not answer"
				}
				return []pagelook.Seen{{Status: 200}, s}
			}
			j := h.begin(t, careful()).GetJob()
			if j.GetState() != tc.state || j.GetMessage() != tc.message {
				t.Errorf("%v: %q", j.GetState(), j.GetMessage())
			}
			if got := h.started[0].Env["WP_TRIED"]; got != "core 7.2\nplugin woo 11.2.0-rc.1" {
				t.Errorf("the script gets %q", got)
			}
		})
	}
	h := newWordPressTest(t)
	for name, change := range map[string]func(*agentv1.WordPressUpdate){
		"a version with a space": func(u *agentv1.WordPressUpdate) { u.Tried[1].Version = "1 2" },
		"another kind":           func(u *agentv1.WordPressUpdate) { u.Tried[1].Kind = "drop-in" },
		"a name with a line":     func(u *agentv1.WordPressUpdate) { u.Tried[1].Name = "a\nplugin b" },
		"another site's page":    func(u *agentv1.WordPressUpdate) { u.Pages[0] = "//evil.example/" + "\x00" },
	} {
		r := careful()
		change(r.GetUpdate())
		if e := h.ask(t, r).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", name, e)
		}
	}
}

// TestCopyLeavesNothing: with a copy of a site goes what undo would put back in it.
func TestCopyLeavesNothing(t *testing.T) {
	for _, isCopy := range []bool{true, false} {
		h := newWordPressTest(t)
		h.copy(t, time.Now())
		if isCopy {
			h.spec.Copy = &agentv1.SiteCopySpec{OfSite: "shop"}
		}
		if err := h.forget(t.Context(), h.spec); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(h.copyFolder("blog")); (err != nil) != isCopy {
			t.Error(fmt.Sprintf("a copy: %v", isCopy), err)
		}
	}
}
