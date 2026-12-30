// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

type fakeSiteEdge struct {
	routes []edgeapi.Route
	puts   int
	err    error
	// emptied are the sites and accounts whose pages were forgotten.
	emptied []string
	// brought are the certificates from other servers, by owner.
	brought map[string][]string
}

func (f *fakeSiteEdge) Bring(_ context.Context, b edgeapi.Brought) error {
	if f.brought == nil {
		f.brought = map[string][]string{}
	}
	f.brought[b.Owner] = append(f.brought[b.Owner], b.PEM)
	return f.err
}

func (f *fakeSiteEdge) ForgetBrought(_ context.Context, owner string) error {
	delete(f.brought, owner)
	return f.err
}

func (f *fakeSiteEdge) EmptyCache(_ context.Context, site string) error {
	f.emptied = append(f.emptied, "site "+site)
	return f.err
}

func (f *fakeSiteEdge) EmptyAccountCache(_ context.Context, account uint32) error {
	f.emptied = append(f.emptied, "account "+itoa(int(account)))
	return f.err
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
			DocumentRoot: site.DocumentRoot(acct, name, ""), Domains: domains,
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
		&agentv1.SiteDomain{Name: "blog-alice.203-0-113-10.sslip.io", Unlisted: true})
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
		{Host: "blog-alice.203-0-113-10.sslip.io", Home: "/home/alice", Root: "sites/blog/public", Unlisted: true},
		{Host: "example.com", Home: "/home/alice", Root: "sites/blog/public"},
		{Host: "www.example.com", Redirect: "example.com"},
	}
	if !slices.EqualFunc(edge.routes, want, edgeapi.Route.Equal) {
		t.Errorf("routes = %+v", edge.routes)
	}

	// The edge reads the page as "others" do: the page is not in its group.
	if fi, err := os.Stat(filepath.Join(pub, "index.html")); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("the placeholder page: %v, %v", fi, err)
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
// TestSiteFolders serves sites from folders of their own, one in the other, as
// cPanel has it (ADR-0060, decision 5).
func TestSiteFolders(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home", "alice")
	shop := filepath.Join(home, "public_html", "shop")
	if err := os.MkdirAll(shop, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "public_html", "index.php"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: uint32(os.Getgid())} //nolint:gosec // our own
	edge := &fakeSiteEdge{}
	s := &sites{edge: edge, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	main, sub, deep := siteObject("alice", "main", 100000, false, &agentv1.SiteDomain{Name: "example.com"}),
		siteObject("alice", "shop", 100000, false, &agentv1.SiteDomain{Name: "shop.example.com"}),
		siteObject("alice", "app", 100000, false, &agentv1.SiteDomain{Name: "app.example.com"})
	main.GetSite().DocumentRoot = "/home/alice/public_html"
	sub.GetSite().DocumentRoot = "/home/alice/public_html/shop"
	deep.GetSite().DocumentRoot = "/home/alice/code/app/web"
	objects := []*agentv1.DesiredObject{main, sub, deep}
	s.useDesired(func(string) []*agentv1.DesiredObject { return objects })
	mode := func(p string) os.FileMode {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode() & (os.ModePerm | os.ModeSetgid)
	}
	for range 2 { // in either order, neither takes the other's rights away
		for _, o := range []*agentv1.DesiredObject{main, sub, deep, sub, main} {
			if r := s.Apply(context.Background(), o); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
				t.Fatalf("%s: %+v", o.GetId(), r)
			}
		}
		for p, want := range map[string]os.FileMode{
			filepath.Join(home, "public_html"): 0o750 | os.ModeSetgid, shop: 0o750 | os.ModeSetgid,
			filepath.Join(home, "code"): 0o710, filepath.Join(home, "code/app"): 0o710, filepath.Join(home, "code/app/web"): 0o750 | os.ModeSetgid,
		} {
			if got := mode(p); got != want {
				t.Errorf("%s has mode %v, not %v", p, got, want)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, "public_html", "index.html")); err == nil {
		t.Error("a folder with files got a placeholder")
	}
	if b, err := os.ReadFile(filepath.Join(home, "code/app/web/index.html")); err != nil || !strings.Contains(string(b), "code/app/web in the project") {
		t.Errorf("the placeholder says %q, %v", b, err)
	}
	roots := map[string]string{}
	for _, r := range edge.routes {
		roots[r.Host] = r.Root
	}
	if roots["example.com"] != "public_html" || roots["shop.example.com"] != "public_html/shop" || roots["app.example.com"] != "code/app/web" {
		t.Errorf("roots are %v", roots)
	}

	// A folder on the way that others could read keeps its files to itself: the
	// web servers pass through, and no more.
	private := filepath.Join(home, "private")
	if err := os.Mkdir(private, 0o770); err != nil { //nolint:gosec // the test's
		t.Fatal(err)
	}
	if err := os.Chown(private, -1, os.Getgid()+1); err == nil { // only as root
		deep.GetSite().DocumentRoot = "/home/alice/private/web"
		if r := s.Apply(context.Background(), deep); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("%+v", r)
		}
		if got := mode(private); got != 0o710 {
			t.Errorf("a private folder has mode %v on the way to a site", got)
		}
	}

	for _, bad := range []string{
		"/home/alice", "/home/alice/", "/home/alicex/public_html", "/home/alice/../bob/x", "/home/alice/.ssh", "/home/alice/a/.git/b",
		"/home/alice/a b", "/home/alice/a\nInclude /etc/x", "/home/alice/a//b", "/etc", "", "/home/alice/a\"b", "/home/alice/-x",
	} {
		deep.GetSite().DocumentRoot = bad
		if r := s.Apply(context.Background(), deep); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "BadSpec" {
			t.Errorf("a site with its files in %q: %+v", bad, r)
		}
	}
}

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
		if got := s.routes(); !slices.EqualFunc(got, want, edgeapi.Route.Equal) {
			t.Errorf("routes = %+v, want %+v", got, want)
		}
	}
}

// An old server leads visitors on to every name of a project, and to no other project's
// (ADR-0064).
func TestSiteRoutesVia(t *testing.T) {
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "www.example.com", RedirectTo: "example.com"})
	blog.GetSite().LedFrom = []string{"203.0.113.7", "2001:db8::7"}
	shop := siteObject("bob", "shop", 100001, false, &agentv1.SiteDomain{Name: "shop.example"})
	s := &sites{}
	s.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == site.Kind {
			return []*agentv1.DesiredObject{blog, shop}
		}
		return nil
	})
	got := map[string]string{}
	for _, r := range s.routes() {
		got[r.Host] = fmt.Sprint(r.Via)
	}
	if want := map[string]string{"example.com": "[203.0.113.7 2001:db8::7]", "www.example.com": "[203.0.113.7 2001:db8::7]", "shop.example": "[]"}; !maps.Equal(got, want) {
		t.Errorf("by way of %v", got)
	}
	for _, bad := range [][]string{{"127.0.0.1"}, {"0.0.0.0"}, {"::ffff:203.0.113.7"}, {"203.0.113.0/24"}, {"old.example"}, {""}, make([]string, edgeapi.MaxVia+1)} {
		blog.GetSite().LedFrom = bad
		if _, r := siteOf(blog); r == nil {
			t.Errorf("an old server at %q", bad)
		}
	}
}

// fakeWeb records what the reconciler asked of Apache and PHP.
type fakeWeb struct {
	versions [][]string
	synced   [][]webstack.Site
	tools    []*webstack.Tools
	err      error
	logDir   string
	// during is what happens while Apache gets its sites.
	during func()
	// relabelled are the homes whose files were labelled again.
	relabelled []string
	// webmail is what it was last given to serve.
	webmail []webstack.Webmail
	// prepared is what was in the folders that were labelled before they took
	// a site's place.
	prepared []string
}

func (f *fakeWeb) Ensure(_ context.Context, versions []string) error {
	f.versions = append(f.versions, versions)
	return f.err
}

func (f *fakeWeb) Sync(_ context.Context, sites []webstack.Site, tools *webstack.Tools, webmail ...webstack.Webmail) error {
	f.tools, f.webmail = append(f.tools, tools), webmail
	f.synced = append(f.synced, sites)
	if f.during != nil {
		f.during()
	}
	return f.err
}

func (f *fakeWeb) Relabel(home string) { f.relabelled = append(f.relabelled, home) }

func (f *fakeWeb) LabelPrepared(dir int, name string) error {
	names, err := namesIn(dir, name, 100)
	f.prepared = append(f.prepared, strings.Join(slices.Sorted(slices.Values(names)), " "))
	return err
}

func (f *fakeWeb) CloseSockets(context.Context, string) error { return nil }

func (f *fakeWeb) StopIdle(context.Context, time.Time, func(string) (bool, string, error)) error {
	return nil
}

func (f *fakeWeb) LogFile(account, siteName string, errorLog bool) (string, error) {
	name := "access.log"
	if errorLog {
		name = "error.log"
	}
	return filepath.Join(f.logDir, account+"-"+siteName, name), nil
}

// Apache gets all sites at once. When these are only looked at again, once in a while is enough.
func TestSitesOnlyAgain(t *testing.T) {
	root := t.TempDir()
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	web := &fakeWeb{}
	s := &sites{edge: &fakeSiteEdge{}, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	var all []*agentv1.DesiredObject
	for _, name := range []string{"blog", "shop", "wiki"} {
		o := siteObject("alice", name, 100000, false, &agentv1.SiteDomain{Name: name + ".example"})
		o.GetSite().Kind = site.KindPHP
		o.GetSite().Php = &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256, UploadMaxMib: 64, MaxExecutionSeconds: 60}
		all = append(all, o)
	}
	s.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == site.Kind {
			return all
		}
		return nil
	})
	again := context.WithValue(t.Context(), onlyAgain{}, true)
	apply := func(ctx context.Context, want int) {
		t.Helper()
		for _, o := range all {
			if r := s.Apply(ctx, o); (r.State == agentv1.ObjectState_OBJECT_STATE_FAILED) != (web.err != nil) {
				t.Errorf("%+v", r)
			}
		}
		if len(web.synced) != want {
			t.Errorf("Apache got its sites %d times, want %d", len(web.synced), want)
		}
	}
	apply(again, 1)
	apply(t.Context(), 4) // something is new about each
	apply(again, 4)
	s.synced = time.Now().Add(-lookedFor)
	apply(again, 5)
	s.synced = time.Now().Add(time.Hour) // somebody has set the clock back
	apply(again, 6)
	// What went wrong is no reason to believe anything.
	s.synced = time.Time{}
	web.err = errors.New("Apache does not start")
	for _, o := range all {
		s.Apply(again, o)
	}
	web.err = nil
	n := len(web.versions)
	apply(again, len(web.synced)+1)
	// Neither is what went well before that.
	web.err = errors.New("Apache does not start")
	s.Apply(t.Context(), all[0])
	web.err = nil
	apply(again, len(web.synced)+1)
	if len(web.versions) != n+3 {
		t.Errorf("installed %d times", len(web.versions)-n)
	}
}

// A PHP site gets Apache, its PHP version, a pool and a virtual host, then
// the edge routes its hosts to Apache (ADR-0021).
func TestPHPSiteServedByApache(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{}
	web := &fakeWeb{}
	s := &sites{edge: edge, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	blog := siteObject("alice", "blog", 100000, false,
		&agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "www.example.com", RedirectTo: "example.com"})
	blog.GetSite().Kind = site.KindPHP
	blog.GetSite().Php = &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256, UploadMaxMib: 64, MaxExecutionSeconds: 60}
	shop := siteObject("alice", "shop", 100000, false, &agentv1.SiteDomain{Name: "shop.example"})
	alice := &agentv1.DesiredObject{Kind: account.Kind, Id: "a", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{
		Name: "alice", Uid: 100000, Limits: &agentv1.AccountLimits{MemoryMaxBytes: 512 << 20},
	}}}
	objects := map[string][]*agentv1.DesiredObject{site.Kind: {blog, shop}, account.Kind: {alice}}
	s.useDesired(func(kind string) []*agentv1.DesiredObject { return objects[kind] })

	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if len(web.versions) != 1 || !slices.Equal(web.versions[0], []string{"8.4"}) {
		t.Errorf("Ensure got %v", web.versions)
	}
	got := web.synced[len(web.synced)-1]
	want := webstack.Site{
		Account: "alice", UID: 100000, Name: "blog", Root: "/home/alice/sites/blog/public",
		Hosts: []string{"example.com"}, PHP: "8.4", MaxChildren: 8,
		Settings: site.PHPSettings{MemoryLimitMiB: 256, UploadMaxMiB: 64, MaxExecutionSeconds: 60},
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("Sync got %+v, want %+v", got, want)
	}
	// Apache serves the PHP site; the www. alias still redirects at the
	// edge, and the static site keeps its root.
	routes := []edgeapi.Route{
		// Eight PHP workers without a limit on memory, and PHP's queue.
		{Host: "example.com", Backend: webstack.ApacheAddr, Places: &edgeapi.Places{Project: "alice", Most: 24}},
		{Host: "shop.example", Home: "/home/alice", Root: "sites/shop/public"},
		{Host: "www.example.com", Redirect: "example.com"},
	}
	if !slices.EqualFunc(edge.routes, routes, edgeapi.Route.Equal) {
		t.Errorf("routes = %+v, want %+v", edge.routes, routes)
	}
	if fi, err := os.Lstat(filepath.Join(root, "home/alice/.php/sessions")); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("sessions directory: %v, %v", fi, err)
	}

	// Installing fails: the PHP site fails, to be tried again; a static
	// site does not fail for it.
	web.err = errors.New("E: Unable to locate package php8.4-fpm")
	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "WebStack" ||
		!strings.Contains(r.Message, "Unable to locate package") {
		t.Errorf("install failed: %+v", r)
	}
	if r := s.Apply(context.Background(), shop); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("a static site, while PHP fails: %+v", r)
	}
	web.err = nil

	// Removed: Apache keeps no site, so Sync gets none.
	blog.Deleted = true
	if r := s.Delete(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete = %+v", r)
	}
	if last := web.synced[len(web.synced)-1]; len(last) != 0 {
		t.Errorf("after removal, Sync got %+v", last)
	}
	if slices.ContainsFunc(edge.routes, func(r edgeapi.Route) bool { return r.Host == "example.com" }) {
		t.Error("the removed site is still routed")
	}

	blog.Deleted = false
	blog.GetSite().Php.Version = "5.6"
	if r := s.Apply(context.Background(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "BadSpec" {
		t.Errorf("unknown version: %+v", r)
	}
}

func TestMaxChildren(t *testing.T) {
	for mem, want := range map[uint64]int{0: 8, 64 << 20: 2, 512 << 20: 8, 1 << 30: 16, 8 << 30: 32} {
		if got := maxChildren(mem); got != want {
			t.Errorf("maxChildren(%d MiB) = %d, want %d", mem>>20, got, want)
		}
	}
}

func TestPHPShare(t *testing.T) {
	s := &sites{}
	s.useDesired(func(string) []*agentv1.DesiredObject {
		return []*agentv1.DesiredObject{
			limited("free", 100000, &agentv1.AccountLimits{MemoryMaxBytes: 1 << 30}),
			limited("few", 100001, &agentv1.AccountLimits{MemoryMaxBytes: 1 << 30, PhpRequests: 5}),
			limited("some", 100002, &agentv1.AccountLimits{MemoryMaxBytes: 1 << 30, PhpRequests: 20}),
			limited("many", 100003, &agentv1.AccountLimits{MemoryMaxBytes: 1 << 30, PhpRequests: 1000}),
		}
	})
	share := s.phpShare()
	for name, want := range map[string][2]int{"free": {16, 32}, "few": {5, 5}, "some": {16, 20}, "many": {16, 32}, "gone": {8, 24}} {
		if workers, places := share(name); workers != want[0] || places.Most != want[1] || places.Project != name {
			t.Errorf("%s: %d workers and %+v, want %v", name, workers, places, want)
		}
	}
}

func TestTailFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// A log not written yet has no lines.
	if lines, size, cut, err := tailFile(filepath.Join(dir, "missing.log"), 10, maxLogRead); err != nil || lines != nil || size != 0 || cut {
		t.Errorf("missing: %v %d %v %v", lines, size, cut, err)
	}
	short := write("short.log", "one\ntwo\nthree\n")
	if lines, size, cut, err := tailFile(short, 10, maxLogRead); err != nil || !slices.Equal(lines, []string{"one", "two", "three"}) || size != 14 || cut {
		t.Errorf("short: %q %d %v %v", lines, size, cut, err)
	}
	if lines, _, cut, _ := tailFile(short, 2, maxLogRead); !slices.Equal(lines, []string{"two", "three"}) || !cut {
		t.Errorf("last 2: %q %v", lines, cut)
	}
	// Only the end is read; the line cut by the window is dropped.
	long := write("long.log", "first line\nsecond\nthird\n")
	if lines, _, cut, _ := tailFile(long, 10, 10); !slices.Equal(lines, []string{"third"}) || !cut {
		t.Errorf("window: %q %v", lines, cut)
	}
	// Whatever a visitor sent becomes valid UTF-8.
	bad := write("bad.log", "GET /\xff\xfe\n")
	if lines, _, _, _ := tailFile(bad, 10, maxLogRead); len(lines) != 1 || lines[0] != "GET /\uFFFD" {
		t.Errorf("invalid UTF-8: %q", lines)
	}
	// No link is followed, and only a regular file is read.
	if err := os.Symlink(short, filepath.Join(dir, "link.log")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := tailFile(filepath.Join(dir, "link.log"), 10, maxLogRead); err == nil {
		t.Error("a link was followed")
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := tailFile(filepath.Join(dir, "fifo.log"), 10, maxLogRead); err == nil {
		t.Error("a FIFO was read")
	}
}

func TestReadSiteLog(t *testing.T) {
	logs := t.TempDir()
	s := &sites{web: &fakeWeb{logDir: logs}}
	blog := siteObject("alice", "blog", 100000, false)
	blog.GetSite().Kind = site.KindPHP
	blog.GetSite().Php = &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256}
	shop := siteObject("alice", "shop", 100000, false)
	s.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{blog, shop} })
	if err := os.MkdirAll(filepath.Join(logs, "alice-blog"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "alice-blog", "error.log"), []byte("PHP Warning: one\nPHP Warning: two\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	ask := func(rl *agentv1.ReadSiteLogRequest) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := s.answer(context.Background(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{ReadSiteLog: rl}})
		if !ok {
			t.Fatal("the site reconciler does not answer ReadSiteLog")
		}
		return resp
	}
	got := ask(&agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ERROR, Lines: 1})
	if l := got.GetReadSiteLog(); !slices.Equal(l.GetLines(), []string{"PHP Warning: two"}) || !l.GetTruncated() || l.GetSize() != 34 {
		t.Errorf("error log: %v", got)
	}
	// No access log written yet: no lines.
	got = ask(&agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 10})
	if got.GetReadSiteLog() == nil || len(got.GetReadSiteLog().GetLines()) != 0 {
		t.Errorf("access log: %v", got)
	}
	for _, tc := range []struct {
		rl   *agentv1.ReadSiteLogRequest
		code agentv1.AgentError_Code
	}{
		{&agentv1.ReadSiteLogRequest{Account: "alice", Site: "shop", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 10}, agentv1.AgentError_CODE_NOT_FOUND},
		{&agentv1.ReadSiteLogRequest{Account: "bob", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 10}, agentv1.AgentError_CODE_NOT_FOUND},
		{&agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 1001}, agentv1.AgentError_CODE_INVALID},
		{&agentv1.ReadSiteLogRequest{Account: "../etc", Site: "blog", Log: agentv1.SiteLog_SITE_LOG_ACCESS, Lines: 10}, agentv1.AgentError_CODE_INVALID},
		{&agentv1.ReadSiteLogRequest{Account: "alice", Site: "blog", Lines: 10}, agentv1.AgentError_CODE_INVALID},
	} {
		if got := ask(tc.rl); got.GetError().GetCode() != tc.code {
			t.Errorf("%v: %v, want %v", tc.rl, got, tc.code)
		}
	}
	// Another kind of request is not the site reconciler's.
	if _, ok := s.answer(context.Background(), &agentv1.AgentRequest{}); ok {
		t.Error("answered a request with no body")
	}
}

type fakeTools struct {
	n   int
	err error
}

func (f *fakeTools) Ensure(context.Context) error {
	f.n++
	return f.err
}

// The database tools: their files, Apache's virtual host and pool, and the
// edge's route to their host (ADR-0023, decision 7).
func TestDatabaseToolsServed(t *testing.T) {
	edge, web, installer := &fakeSiteEdge{}, &fakeWeb{}, &fakeTools{}
	s := &sites{edge: edge, web: web, root: t.TempDir(), tools: installer, fchown: func(int, int, int) error { return nil }}
	obj := &agentv1.DesiredObject{Kind: database.ToolsKind, Id: "n", Spec: &agentv1.DesiredObject_DatabaseTools{
		DatabaseTools: &agentv1.DatabaseToolsSpec{Host: "db.192-0-2-10.sslip.io"},
	}}
	objects := map[string][]*agentv1.DesiredObject{database.ToolsKind: {obj}}
	s.useDesired(func(kind string) []*agentv1.DesiredObject { return objects[kind] })
	r := toolsReconciler{s}

	if res := r.Apply(bg, obj); res.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", res)
	}
	if len(web.versions) != 1 || !slices.Equal(web.versions[0], []string{site.DefaultPHPVersion}) || installer.n != 1 {
		t.Errorf("Ensure: %v, installer %d", web.versions, installer.n)
	}
	if got := web.tools[len(web.tools)-1]; got == nil || got.Host != "db.192-0-2-10.sslip.io" || got.PHP != site.DefaultPHPVersion {
		t.Errorf("Sync's tools: %+v", got)
	}
	if want := []edgeapi.Route{{
		Host: "db.192-0-2-10.sslip.io", Backend: webstack.ApacheAddr, Places: &edgeapi.Places{Project: "innkeeper-dbtools", Most: 20},
	}}; !slices.EqualFunc(edge.routes, want, edgeapi.Route.Equal) {
		t.Errorf("routes = %+v", edge.routes)
	}

	installer.err = errors.New("download: refused")
	if res := r.Apply(bg, obj); res.Reason != "DatabaseTools" || !strings.Contains(res.Message, "refused") {
		t.Errorf("a failed install: %+v", res)
	}
	installer.err = nil
	bad := &agentv1.DesiredObject{Kind: database.ToolsKind, Spec: &agentv1.DesiredObject_DatabaseTools{
		DatabaseTools: &agentv1.DatabaseToolsSpec{Host: "db.example.com/../x"},
	}}
	if res := r.Apply(bg, bad); res.Reason != "InvalidSpec" {
		t.Errorf("a bad host: %+v", res)
	}

	// Taken off: the route goes, then the virtual host and pool.
	obj.Deleted = true
	if res := r.Delete(bg, obj); res.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", res)
	}
	if len(edge.routes) != 0 || web.tools[len(web.tools)-1] != nil {
		t.Errorf("after Delete: routes %+v, tools %+v", edge.routes, web.tools[len(web.tools)-1])
	}
}

// TestAppSitesAndPathRoutes checks the routes of an App site and of path
// routes: each to a web app's port on 127.0.0.1, which only the site's
// account may own (ADR-0025, decisions 3 and 4).
func TestAppSitesAndPathRoutes(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "alice"), 0o710); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge := &fakeSiteEdge{}
	s := &sites{edge: edge, users: users, root: root, fchown: func(int, int, int) error { return nil }}

	app := siteObject("alice", "shop", 100000, false,
		&agentv1.SiteDomain{Name: "shop.example"}, &agentv1.SiteDomain{Name: "www.shop.example", RedirectTo: "shop.example"})
	app.GetSite().Kind, app.GetSite().AppPort = site.KindApp, 21000
	// Closed to visitors: the domain that serves the site, not the alias.
	app.GetSite().LockSha256 = bytes.Repeat([]byte{0xab}, 32)
	app.GetSite().UnlimitedSignIns = true
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "blog.example"})
	blog.GetSite().PathRoutes = []*agentv1.SitePathRoute{{Prefix: "/api", Port: 21000}, {Prefix: "/api/admin", Port: 21001}, {Prefix: "/ws", Port: 21002}}
	objects := []*agentv1.DesiredObject{app, blog}
	s.useDesired(func(string) []*agentv1.DesiredObject { return objects })
	for _, o := range objects {
		if r := s.Apply(bg, o); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
			t.Fatalf("Apply %s = %+v", o.GetId(), r)
		}
	}
	uid := uint32(100000)
	paths := []edgeapi.PathRoute{
		{Prefix: "/api/admin", Backend: "127.0.0.1:21001", Owner: &uid},
		{Prefix: "/api", Backend: "127.0.0.1:21000", Owner: &uid},
		{Prefix: "/ws", Backend: "127.0.0.1:21002", Owner: &uid},
	}
	want := []edgeapi.Route{
		{Host: "blog.example", Home: "/home/alice", Root: "sites/blog/public", Paths: paths},
		{Host: "shop.example", Backend: "127.0.0.1:21000", Owner: &uid, Lock: strings.Repeat("ab", 32), FreeSignIns: true},
		{Host: "www.shop.example", Redirect: "shop.example"},
	}
	if !slices.EqualFunc(edge.routes, want, edgeapi.Route.Equal) {
		t.Errorf("routes = %+v", edge.routes)
	}
	// An App site has no files.
	if _, err := os.Stat(filepath.Join(root, "home/alice/sites/shop")); err == nil {
		t.Error("an App site got a document root")
	}
	// Applied again, the edge's table is left as it is: the paths compare
	// in the edge's order.
	puts := edge.puts
	s.Apply(bg, blog)
	if edge.puts != puts {
		t.Error("the same table was sent again")
	}

	for name, mutate := range map[string]func(*agentv1.SiteSpec){
		"an App site without a port":   func(s *agentv1.SiteSpec) { s.Kind, s.AppPort = site.KindApp, 0 },
		"an App port out of the range": func(s *agentv1.SiteSpec) { s.Kind, s.AppPort = site.KindApp, 8008 },
		"a static site with an app":    func(s *agentv1.SiteSpec) { s.AppPort = 21000 },
		"pages kept for a day":         func(s *agentv1.SiteSpec) { s.PageCacheSeconds = 86400 },
		"a lock that is no hash":       func(s *agentv1.SiteSpec) { s.LockSha256 = []byte("short") },
		"a bad prefix":                 func(s *agentv1.SiteSpec) { s.PathRoutes = []*agentv1.SitePathRoute{{Prefix: "/api/", Port: 21000}} },
		"a prefix twice": func(s *agentv1.SiteSpec) {
			s.PathRoutes = []*agentv1.SitePathRoute{{Prefix: "/a", Port: 21000}, {Prefix: "/a", Port: 21001}}
		},
		"a path port out of the range": func(s *agentv1.SiteSpec) { s.PathRoutes = []*agentv1.SitePathRoute{{Prefix: "/a", Port: 443}} },
		"too many path routes": func(s *agentv1.SiteSpec) {
			for i := range site.MaxPathRoutes + 1 {
				s.PathRoutes = append(s.PathRoutes, &agentv1.SitePathRoute{Prefix: "/p" + itoa(i), Port: 21000})
			}
		},
	} {
		o := siteObject("alice", "bad", 100000, false, &agentv1.SiteDomain{Name: "bad.example"})
		mutate(o.GetSite())
		if r := s.Apply(bg, o); r.Reason != "BadSpec" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}
