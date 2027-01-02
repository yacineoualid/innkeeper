// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// TestSiteCache: which routes have a cache, and what empties it.
func TestSiteCache(t *testing.T) {
	root := t.TempDir()
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{}
	s := &sites{edge: edge, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	uid := uint32(100000)
	app := siteObject("alice", "shop", uid, false,
		&agentv1.SiteDomain{Name: "shop.example"}, &agentv1.SiteDomain{Name: "www.shop.example", RedirectTo: "shop.example"})
	app.GetSite().Kind, app.GetSite().AppPort, app.GetSite().PageCacheSeconds = site.KindApp, 21000, 60
	other := siteObject("bob", "notes", 100001, false, &agentv1.SiteDomain{Name: "notes.example"})
	other.GetSite().Kind, other.GetSite().AppPort = site.KindApp, 21001
	objects := []*agentv1.DesiredObject{app, other}
	s.useDesired(func(string) []*agentv1.DesiredObject { return objects })
	apply := func(o *agentv1.DesiredObject) {
		t.Helper()
		if r := s.Apply(bg, o); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("Apply %s = %+v", o.GetId(), r)
		}
	}
	apply(app)
	want := []edgeapi.Route{
		{Host: "notes.example", Backend: "127.0.0.1:21001", Owner: proto.Uint32(100001)},
		{Host: "shop.example", Backend: "127.0.0.1:21000", Owner: &uid, Cache: &edgeapi.Cache{Seconds: 60, Site: "shop", Account: uid}},
		{Host: "www.shop.example", Redirect: "shop.example"},
	}
	if !slices.EqualFunc(edge.routes, want, edgeapi.Route.Equal) {
		t.Errorf("routes = %+v", edge.routes)
	}
	emptied := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(edge.emptied, want) {
			t.Errorf("%s: emptied %q, want %q", what, edge.emptied, want)
		}
		edge.emptied = nil
	}
	apply(app)
	emptied("applied again")
	app.Generation = 2
	apply(app)
	emptied("changed", "site shop")
	apply(app)
	emptied("applied once more")

	// The agent changed something behind the sites.
	s.emptyPages(bg, "alice")
	emptied("alice's programs changed", "account 100000")
	s.emptyPages(bg, "bob") // no site of theirs has a cache
	s.emptyPages(bg, "nobody")
	emptied("others' did")

	// Somebody presses the button.
	press := func(id string) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := s.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EmptyPageCache{EmptyPageCache: &agentv1.EmptyPageCacheRequest{SiteId: id}}})
		if !ok {
			t.Fatal("not answered")
		}
		return resp
	}
	if press("shop").GetEmptyPageCache() == nil {
		t.Error("the button")
	}
	emptied("the button", "site shop")
	if press("other").GetError().GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Error("a site that is not here")
	}
	edge.err = errors.New("no edge")
	if press("shop").GetError().GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Error("an edge that does not answer")
	}
	edge.err, edge.emptied = nil, nil

	// A PHP site has one too, and a static one has not.
	s.web = webstack.New(webstack.OS{})
	for kind, cached := range map[string]bool{site.KindPHP: true, site.KindStatic: false} {
		o := proto.CloneOf(app)
		o.GetSite().Kind, o.GetSite().AppPort = kind, 0
		if kind == site.KindPHP {
			o.GetSite().Php = &agentv1.PhpSpec{Version: "8.4"}
		}
		objects = []*agentv1.DesiredObject{o}
		if r := s.routes(); (r[0].Cache != nil) != cached {
			t.Errorf("a %s site: %+v", kind, r[0])
		}
	}
}

// TestContainerNews: visitors see what a container app answers once its services
// changed.
func TestContainerNews(t *testing.T) {
	h := newContainerHarness(t)
	h.apply(shopApp(1))
	var changed []string
	h.pages = func(_ context.Context, acct string) { changed = append(changed, acct) }
	h.set("web", unitState{Active: "active", Run: "1"})
	h.look(bg)
	h.look(bg)
	if !slices.Equal(changed, []string{"alpha"}) {
		t.Errorf("after one change: %q", changed)
	}
	h.set("web", unitState{Active: "active", Run: "2"})
	h.look(bg)
	if len(changed) != 2 {
		t.Errorf("after a restart: %q", changed)
	}
	h.checksGoing.Wait()
}

// TestPageCachePlugin: the plugin comes with the cache and goes with it, only
// into a WordPress, and leads nowhere else.
func TestPageCachePlugin(t *testing.T) {
	root := t.TempDir()
	uid := uint32(os.Getuid()) //nolint:gosec // not negative
	public := filepath.Join(root, "home/alice/sites/blog/public")
	content := filepath.Join(public, "wp-content")
	plugin := filepath.Join(content, "mu-plugins", pagePlugin.name)
	s := &sites{root: root, fchown: unix.Fchown, log: slog.New(slog.DiscardHandler)}
	spec := &agentv1.SiteSpec{Account: "alice", Uid: uid, Name: "blog", Kind: site.KindPHP, PageCacheSeconds: 60, DocumentRoot: site.DocumentRoot("alice", "blog", "")}
	there := func() bool {
		b, err := os.ReadFile(plugin) //nolint:gosec // the test's own
		return err == nil && string(b) == webstack.PageCachePlugin
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s.ensurePlugin(spec)              // no home yet
	must(os.MkdirAll(content, 0o755)) //nolint:gosec // as in a WordPress
	s.ensurePlugin(spec)
	if _, err := os.Stat(filepath.Dir(plugin)); err == nil {
		t.Error("something else than a WordPress got the plugin")
	}
	must(os.WriteFile(filepath.Join(public, "wp-load.php"), nil, 0o600))
	s.ensurePlugin(spec)
	if !there() {
		t.Fatal("WordPress did not get the plugin")
	}
	if fi, err := os.Stat(plugin); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("its mode: %v, %v", fi.Mode(), err)
	}
	// Changed or gone, it comes back.
	must(os.WriteFile(plugin, []byte("<?php evil();"), 0o600))
	s.ensurePlugin(spec)
	if !there() {
		t.Error("a changed plugin stays")
	}
	left, _ := os.ReadDir(filepath.Dir(plugin))
	if len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}

	// It goes with the cache, and what is not ours stays.
	off := proto.CloneOf(spec)
	off.PageCacheSeconds = 0
	s.ensurePlugin(off)
	if there() {
		t.Error("the plugin stays without a cache")
	}
	must(os.WriteFile(plugin, []byte("<?php mine();"), 0o600))
	s.ensurePlugin(off)
	if b, _ := os.ReadFile(plugin); string(b) != "<?php mine();" { //nolint:gosec // the test's own
		t.Error("another file of that name went")
	}
	must(os.RemoveAll(filepath.Dir(plugin)))

	// Links of the account's lead nowhere.
	elsewhere := t.TempDir()
	must(os.Symlink(elsewhere, filepath.Dir(plugin)))
	s.ensurePlugin(spec)
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Errorf("written through a link: %v", left)
	}
	must(os.Remove(filepath.Dir(plugin)))
	must(os.Mkdir(filepath.Dir(plugin), 0o755)) //nolint:gosec // as in a WordPress
	victim := filepath.Join(elsewhere, "victim")
	must(os.WriteFile(victim, []byte("mine"), 0o600))
	must(os.Symlink(victim, plugin))
	s.ensurePlugin(spec)
	if b, _ := os.ReadFile(victim); string(b) != "mine" || !there() { //nolint:gosec // the test's own
		t.Errorf("a link in the plugin's place: %q", b)
	}
	must(os.Remove(plugin))
	must(unix.Mkfifo(plugin, 0o600)) // reading one waits for ever
	s.ensurePlugin(spec)
	if !there() {
		t.Error("a pipe in the plugin's place stays")
	}
}
