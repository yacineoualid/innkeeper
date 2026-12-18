// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

type fakeSiteEdge struct {
	routes []edgeapi.Route
	puts   int
	err    error
}

func (f *fakeSiteEdge) Routes(context.Context) ([]edgeapi.Route, error) { return f.routes, f.err }

func (f *fakeSiteEdge) PutRoutes(_ context.Context, r []edgeapi.Route) error {
	if f.err != nil {
		return f.err
	}
	f.puts++
	f.routes = r
	return nil
}

func siteObject(acct, name string, uid uint32, deleted bool, domains ...*agentv1.SiteDomain) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{
		Kind: site.Kind, Id: name, Generation: 1, Deleted: deleted,
		Spec: &agentv1.DesiredObject_Site{Site: &agentv1.SiteSpec{
			Account: acct, Uid: uid, Name: name, Kind: "static",
			DocumentRoot: site.DocumentRoot(acct, name), Domains: domains,
		}},
	}
}

func TestSiteReconciler(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{}
	var owners []string
	s := &sites{edge: edge, users: users, root: root, fchown: func(_ int, uid, gid int) error {
		owners = append(owners, strings.Join([]string{itoa(uid), itoa(gid)}, ":"))
		return nil
	}}
	// The control plane sends the preview with the domains (ADR-0020); a
	// customer may not add such a name, but the agent must take it.
	blog := siteObject("alice", "blog", 100000, false,
		&agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "www.example.com", RedirectTo: "example.com"},
		&agentv1.SiteDomain{Name: "blog-alice.203-0-113-10.sslip.io"})
	objects := []*agentv1.DesiredObject{blog}
	s.useDesired(func(string) []*agentv1.DesiredObject { return objects })

	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	pub := filepath.Join(root, "home/alice/sites/blog/public")
	for dir, mode := range map[string]os.FileMode{
		filepath.Join(root, "home/alice/sites"):      0o710,
		filepath.Join(root, "home/alice/sites/blog"): 0o710,
		pub: 0o750 | os.ModeSetgid,
	} {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || fi.Mode()&(os.ModePerm|os.ModeSetgid) != mode {
			t.Errorf("%s: %v, %v; want mode %v", dir, fi.Mode(), err, mode)
		}
	}
	if b, err := os.ReadFile(filepath.Join(pub, "index.html")); err != nil || !strings.Contains(string(b), "This site is ready") {
		t.Errorf("placeholder = %q, %v", b, err)
	}
	if !slices.Equal(owners, []string{"100000:990", "100000:990", "100000:990", "100000:100000"}) {
		t.Errorf("owners = %v", owners)
	}
	want := []edgeapi.Route{
		{Host: "blog-alice.203-0-113-10.sslip.io", Home: "/home/alice", Root: "sites/blog/public"},
		{Host: "example.com", Home: "/home/alice", Root: "sites/blog/public"},
		{Host: "www.example.com", Redirect: "example.com"},
	}
	if !slices.Equal(edge.routes, want) {
		t.Errorf("routes = %+v", edge.routes)
	}

	// Again: nothing changes, the account's own page is kept.
	if err := os.WriteFile(filepath.Join(pub, "index.html"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.Apply(context.Background(), blog)
	if b, _ := os.ReadFile(filepath.Join(pub, "index.html")); string(b) != "mine" || edge.puts != 1 {
		t.Errorf("second Apply: page %q, puts %d", b, edge.puts)
	}

	// A link the account planted is not followed.
	if err := os.MkdirAll(filepath.Join(root, "home/bob/sites"), 0o710); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "etc"), filepath.Join(root, "home/bob/sites/shop")); err != nil {
		t.Fatal(err)
	}
	shop := siteObject("bob", "shop", 100001, false, &agentv1.SiteDomain{Name: "shop.example"})
	if r := s.Apply(context.Background(), shop); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "DocumentRoot" {
		t.Errorf("through a link: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/public")); err == nil {
		t.Error("the reconciler made a directory through the link")
	}

	// Removed: its routes leave the edge.
	objects = []*agentv1.DesiredObject{siteObject("alice", "blog", 100000, true)}
	if r := s.Delete(context.Background(), objects[0]); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || len(edge.routes) != 0 {
		t.Errorf("Delete = %+v, routes %v", r, edge.routes)
	}

	// Without the edge: failed, so it is tried again.
	edge.err = edgeapi.ErrNotRunning
	objects = []*agentv1.DesiredObject{blog}
	if r := s.Apply(context.Background(), blog); r.Reason != "EdgeNotRunning" {
		t.Errorf("no edge: %+v", r)
	}
	// A bad spec is refused before anything is touched.
	bad := siteObject("alice", "blog", 100000, false)
	bad.GetSite().DocumentRoot = "/etc"
	if r := s.Apply(context.Background(), bad); r.Reason != "BadSpec" {
		t.Errorf("bad document root: %+v", r)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// A domain that moves between sites can be in both objects for a while; the
// table keeps it once, the same route whatever the order.
func TestSiteRoutesHostOnce(t *testing.T) {
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"})
	shop := siteObject("bob", "shop", 100001, false,
		&agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "shop.example"})
	want := []edgeapi.Route{
		{Host: "example.com", Home: "/home/alice", Root: "sites/blog/public"},
		{Host: "shop.example", Home: "/home/bob", Root: "sites/shop/public"},
	}
	for _, objects := range [][]*agentv1.DesiredObject{{blog, shop}, {shop, blog}} {
		s := &sites{}
		s.useDesired(func(string) []*agentv1.DesiredObject { return objects })
		if got := s.routes(); !slices.Equal(got, want) {
			t.Errorf("routes = %+v, want %+v", got, want)
		}
	}
}

// fakeWeb records the PHP versions it was asked for.
type fakeWeb struct {
	versions [][]string
	err      error
}

func (f *fakeWeb) Ensure(_ context.Context, versions []string) error {
	f.versions = append(f.versions, versions)
	return f.err
}

// A PHP site gets its document root, Apache and its PHP version, but no
// route until the agent runs its pool (ADR-0021): served as static files,
// its PHP code would show.
func TestPHPSiteNotRoutedYet(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{routes: []edgeapi.Route{{Host: "example.com", Home: "/home/alice", Root: "sites/blog/public"}}}
	web := &fakeWeb{}
	s := &sites{edge: edge, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"})
	blog.GetSite().Kind = site.KindPHP
	blog.GetSite().Php = &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256}
	old := siteObject("alice", "old", 100000, false)
	old.GetSite().Kind = site.KindPHP
	old.GetSite().Php = &agentv1.PhpSpec{Version: "7.4", MemoryLimitMib: 128}
	shop := siteObject("alice", "shop", 100000, false, &agentv1.SiteDomain{Name: "shop.example"})
	objects := []*agentv1.DesiredObject{blog, old, shop}
	s.useDesired(func(string) []*agentv1.DesiredObject { return objects })

	r := s.Apply(context.Background(), blog)
	if r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "PhpNotServedYet" || !strings.Contains(r.Message, "PHP 8.4 are installed") {
		t.Errorf("Apply = %+v", r)
	}
	// Every version the node's PHP sites use, the site's own included.
	if len(web.versions) != 1 || !slices.Contains(web.versions[0], "8.4") || !slices.Contains(web.versions[0], "7.4") {
		t.Errorf("Ensure got %v", web.versions)
	}
	if _, err := os.Stat(filepath.Join(root, "home/alice/sites/blog/public/index.html")); err != nil {
		t.Errorf("no document root: %v", err)
	}
	// The static site keeps its route; the PHP site's is gone.
	want := []edgeapi.Route{{Host: "shop.example", Home: "/home/alice", Root: "sites/shop/public"}}
	if !slices.Equal(edge.routes, want) {
		t.Errorf("routes = %+v, want %+v", edge.routes, want)
	}

	// Installing fails: the site fails, to be tried again.
	web.err = errors.New("E: Unable to locate package php8.4-fpm")
	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "WebStack" ||
		!strings.Contains(r.Message, "Unable to locate package") {
		t.Errorf("install failed: %+v", r)
	}

	blog.GetSite().Php.Version = "5.6"
	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "BadSpec" {
		t.Errorf("unknown version: %+v", r)
	}
	// A static site never touches Apache.
	n := len(web.versions)
	s.Apply(context.Background(), shop)
	if len(web.versions) != n {
		t.Error("a static site asked for Apache")
	}
}
