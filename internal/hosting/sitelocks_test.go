// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestSiteLockAccessRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_sites_proto.Services().ByName("SiteService").Methods()
	for _, name := range []string{"SetSiteLock", "OpenLockedSite"} {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != (auth.Rule{Permission: auth.PermHostingManage}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// TestSiteLock closes a site, lets a browser in and opens it again.
func TestSiteLock(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	created, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog", Domain: "example.com", AddWww: true})
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetSite().GetId()
	if created.GetSite().GetLocked() {
		t.Error("a new site is closed")
	}
	h.sync()
	object := func() (int64, []byte) {
		t.Helper()
		row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(id)})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return row.Generation, o.GetSite().GetLockSha256()
	}
	if g, lock := object(); g != 1 || len(lock) != 0 {
		t.Errorf("open: generation %d, lock %x", g, lock)
	}
	set := func(locked bool) *hostingv1.Site {
		t.Helper()
		res, err := sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: id, Locked: locked})
		if err != nil {
			t.Fatal(err)
		}
		h.sync()
		return res.GetSite()
	}
	open := func(domain string) (*hostingv1.OpenLockedSiteResponse, error) {
		return sites.OpenLockedSite(h.owner, &hostingv1.OpenLockedSiteRequest{SiteId: id, Domain: domain})
	}

	if _, err := open(""); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a key to an open site: %v", err)
	}
	if !set(true).GetLocked() {
		t.Error("the site is not closed")
	}
	generation, lock := object()
	if generation != 2 || len(lock) != sha256.Size {
		t.Errorf("closed: generation %d, lock %x", generation, lock)
	}
	if n := h.auditCount(audit.ActionSiteLocked); n != 1 {
		t.Errorf("%d audit events", n)
	}

	// The key fits what the server got, which is not the key itself. The
	// domain is the primary one unless another is asked for.
	res, err := open("")
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte(res.GetKey())); len(res.GetKey()) != 43 || !bytes.Equal(sum[:], lock) {
		t.Errorf("the key %q does not fit the lock", res.GetKey())
	}
	if res.GetUrl() != "https://example.com/.innkeeper/open" || res.GetPath() != "/" {
		t.Errorf("%v", res)
	}
	if d := h.auditDetails(audit.ActionLockedSiteOpened, "site"); d["name"] != "blog" || d["domain"] != "example.com" || len(d) != 2 {
		t.Errorf("audit %v", d)
	}
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	const preview = "blog-alice.203-0-113-10.sslip.io"
	if res, err := open("Blog-" + strings.TrimPrefix(preview, "blog-")); err != nil || res.GetUrl() != "https://"+preview+"/.innkeeper/open" {
		t.Errorf("the preview: %v, %v", res, err)
	}
	// Not the alias, which only redirects, and nobody else's domain: the key
	// must not go there.
	for _, domain := range []string{"www.example.com", "evil.example", "example.com@evil.example", "example.com/x"} {
		if res, err := open(domain); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v, %v", domain, res, err)
		}
	}

	// Closing it twice keeps the key: browsers that are in stay in.
	set(true)
	if g, again := object(); g != 2 || !bytes.Equal(again, lock) {
		t.Errorf("closed twice: generation %d, the same lock %v", g, bytes.Equal(again, lock))
	}
	if set(false).GetLocked() {
		t.Error("the site is still closed")
	}
	if g, lock := object(); g != 3 || len(lock) != 0 {
		t.Errorf("opened: generation %d, lock %x", g, lock)
	}
	if n := h.auditCount(audit.ActionSiteUnlocked); n != 1 {
		t.Errorf("%d audit events", n)
	}
	// Closed again, it has another key.
	set(true)
	if _, again := object(); len(again) != sha256.Size || bytes.Equal(again, lock) {
		t.Error("the old key opens the site again")
	}

	// A key moved to another site in the database does not open there.
	other, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "shop", Domain: "shop.example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, `UPDATE sites SET (lock_key_sealed, lock_sha256) = (SELECT lock_key_sealed, lock_sha256 FROM sites WHERE id = $1) WHERE id = $2`,
		id, other.GetSite().GetId()); err != nil {
		t.Fatal(err)
	}
	if res, err := sites.OpenLockedSite(h.owner, &hostingv1.OpenLockedSiteRequest{SiteId: other.GetSite().GetId()}); err == nil {
		t.Errorf("another site's key: %v", res)
	}

	// Removed, nothing of the key is left.
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := h.st.Pool().QueryRow(bg, `SELECT num_nonnulls(lock_key_sealed, lock_sha256) > 0 FROM sites WHERE id = $1`, id).Scan(&kept); err != nil || kept {
		t.Errorf("a removed site keeps its key: %v, %v", kept, err)
	}
	if _, err := open(""); codeOf(err) != connect.CodeNotFound {
		t.Errorf("a removed site: %v", err)
	}
	if _, err := sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: id, Locked: true}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("closing a removed site: %v", err)
	}
	if _, err := sites.SetSiteLock(h.owner, &hostingv1.SetSiteLockRequest{SiteId: "x"}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a bad ID: %v", err)
	}
}

// TestCatalogAppStartsClosed installs an app, which nobody but its owner can
// reach before it is set up.
func TestCatalogAppStartsClosed(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	for _, a := range h.svc.cfg.Catalog {
		if a.Installer != "" {
			continue // opened once it is installed: TestInstallWordPress
		}
		res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
			ProjectId: alice.GetId(), CatalogAppId: a.ID, Name: a.ID, Domain: a.ID + ".example",
		})
		if err != nil || !res.GetSite().GetLocked() {
			t.Errorf("%s starts open to everyone: %v", a.ID, err)
			continue
		}
		open, err := (siteHandler{h.svc}).OpenLockedSite(h.owner, &hostingv1.OpenLockedSiteRequest{SiteId: res.GetSite().GetId()})
		if err != nil || open.GetPath() != a.Setup.Path || open.GetKey() == "" {
			t.Errorf("%s opens at %q, want %q; %v", a.ID, open.GetPath(), a.Setup.Path, err)
		}
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["locked"] != "yes" {
		t.Errorf("audit %v", d)
	}
}
