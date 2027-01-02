// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestWordPressServiceAccessRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_wordpress_proto.Services().ByName("WordPressService").Methods()
	tests := map[string]auth.Rule{
		"ReadWordPress":           {Permission: auth.PermHostingRead},
		"ReadWordPressJob":        {Permission: auth.PermHostingRead},
		"SignInToWordPress":       {Permission: auth.PermHostingManage},
		"UpdateWordPress":         {Permission: auth.PermHostingManage},
		"UndoWordPressUpdate":     {Permission: auth.PermHostingManage},
		"MoveWordPress":           {Permission: auth.PermHostingManage},
		"CopyWordPress":           {Permission: auth.PermHostingManage},
		"CompareWordPressCopy":    {Permission: auth.PermHostingRead},
		"BringWordPressCopy":      {Permission: auth.PermHostingManage},
		"ListHeldMails":           {Permission: auth.PermHostingManage},
		"ReadHeldMail":            {Permission: auth.PermHostingManage},
		"TryWordPressUpdates":     {Permission: auth.PermHostingManage},
		"ReadWordPressTry":        {Permission: auth.PermHostingRead},
		"StopWordPressTry":        {Permission: auth.PermHostingManage},
		"SetWordPressCare":        {Permission: auth.PermHostingManage},
		"TurnOffWordPressPlugins": {Permission: auth.PermHostingManage},
		"ListWordPresses":         {Permission: auth.PermHostingRead, Own: true},
		"UpdateWordPresses":       {Permission: auth.PermHostingManage},
		"GetKnownHoles":           {Permission: auth.PermNodesRead},
		"SetClosingHoles":         {Permission: auth.PermNodesManage},
	}
	if methods.Len() != len(tests) {
		t.Errorf("WordPressService has %d methods, the test knows %d", methods.Len(), len(tests))
	}
	for name, want := range tests {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWordPressAddresses(t *testing.T) {
	const preview = "blog-alice.203-0-113-10.sslip.io"
	named := siteHosts{domains: []string{"example.com", "shop.example.com"}, preview: preview}
	unnamed := siteHosts{preview: preview}
	for _, tt := range []struct {
		what, home string
		hosts      siteHosts
		move, sign string
	}{
		{"at its domain", "https://example.com", named, "", "example.com"},
		{"at another of its domains, in a folder", "https://Shop.example.com/news", named, "", "shop.example.com"},
		{"at the preview, and the site has a domain since", "https://" + preview, named, "https://example.com", preview},
		{"at the preview, with no domain", "https://" + preview, unnamed, "", preview},
		{"at an address of before", "https://old.example/blog", named, "https://example.com", ""},
		{"without HTTPS", "http://shop.example.com", named, "https://shop.example.com", "shop.example.com"},
		{"the site has no address", "https://example.com", siteHosts{}, "", ""},
		{"nowhere", "", named, "", ""},
		{"a lie", "https://example.com@evil.example", named, "https://example.com", ""},
		{"nonsense", "://", named, "", ""},
	} {
		if got := moveTo(tt.home, tt.hosts); got != tt.move {
			t.Errorf("%s: moves to %q", tt.what, got)
		}
		if got := dashboardHost(tt.home, tt.hosts); got != tt.sign {
			t.Errorf("%s: signs in at %q", tt.what, got)
		}
	}
}

func TestWordPressAnswer(t *testing.T) {
	hosts := siteHosts{domains: []string{"example.com"}}
	if got := wordPressAnswer(&agentv1.ReadWordPressResponse{Absent: true}, hosts); got.GetWordpress() != nil || got.GetPreparing() {
		t.Errorf("absent: %v", got)
	}
	if got := wordPressAnswer(&agentv1.ReadWordPressResponse{Preparing: true}, hosts); got.GetWordpress() != nil || !got.GetPreparing() {
		t.Errorf("preparing: %v", got)
	}
	w := wordPressAnswer(&agentv1.ReadWordPressResponse{
		Version: "7.1", NewVersion: "7.2", Home: "https://old.example", Translations: true, Error: "it broke",
		Plugins:        []*agentv1.WordPressExtension{{Name: "akismet", Title: "Akismet", Version: "1", NewVersion: "2", Active: true}},
		Administrators: []*agentv1.WordPressAdministrator{{Login: "ada", DisplayName: "Ada"}},
	}, hosts).GetWordpress()
	if w.GetVersion() != "7.1" || w.GetNewVersion() != "7.2" || !w.GetTranslations() || w.GetError() != "it broke" || w.GetMoveTo() != "https://example.com" ||
		len(w.GetPlugins()) != 1 || w.GetPlugins()[0].GetNewVersion() != "2" || !w.GetPlugins()[0].GetActive() || w.GetAdministrators()[0].GetLogin() != "ada" {
		t.Errorf("%v", w)
	}
}

func TestWordPressUpdateDetails(t *testing.T) {
	req := &hostingv1.UpdateWordPressRequest{Core: true, Themes: []string{"twentytwenty"}}
	for i := range 23 {
		req.Plugins = append(req.Plugins, fmt.Sprint("p", i))
	}
	d := updateDetails(req)
	if d["core"] != "yes" || d["themes"] != "twentytwenty" || d["translations"] != "" || !strings.HasSuffix(d["plugins"], "p19, and 3 more") || len(req.GetPlugins()) != 23 {
		t.Errorf("%v", d)
	}
}

// TestWordPressRefusals: only live PHP sites are asked about, at their own
// addresses, and what the server did not take is not in the audit log.
func TestWordPressRefusals(t *testing.T) {
	h := newHarness(t)
	wp, sites := wordPressHandler{h.svc}, siteHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	create := func(name, domain string, kind hostingv1.SiteKind) string {
		t.Helper()
		res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: name, Domain: domain, AddWww: true, Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetSite().GetId()
	}
	blog := create("blog", "example.com", hostingv1.SiteKind_SITE_KIND_PHP)
	static := create("docs", "docs.example.com", hostingv1.SiteKind_SITE_KIND_STATIC)
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func(id string) error{
		"read": func(id string) error {
			_, err := wp.ReadWordPress(h.owner, &hostingv1.ReadWordPressRequest{SiteId: id})
			return err
		},
		"read job": func(id string) error {
			_, err := wp.ReadWordPressJob(h.owner, &hostingv1.ReadWordPressJobRequest{SiteId: id})
			return err
		},
		"sign in": func(id string) error {
			_, err := wp.SignInToWordPress(h.owner, &hostingv1.SignInToWordPressRequest{SiteId: id, Login: "ada"})
			return err
		},
		"update": func(id string) error {
			_, err := wp.UpdateWordPress(h.owner, &hostingv1.UpdateWordPressRequest{SiteId: id, Core: true})
			return err
		},
		"undo": func(id string) error {
			_, err := wp.UndoWordPressUpdate(h.owner, &hostingv1.UndoWordPressUpdateRequest{SiteId: id})
			return err
		},
		"move": func(id string) error {
			_, err := wp.MoveWordPress(h.owner, &hostingv1.MoveWordPressRequest{SiteId: id, To: "https://example.com"})
			return err
		},
	}
	for name, call := range calls {
		if err := call("x"); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s, no ID: %v", name, err)
		}
		if err := call(uuid.NewString()); codeOf(err) != connect.CodeNotFound {
			t.Errorf("%s, no site: %v", name, err)
		}
		if err := call(static); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "only PHP sites") {
			t.Errorf("%s, a static site: %v", name, err)
		}
		if err := call(blog); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not connected") {
			t.Errorf("%s, no server: %v", name, err)
		}
	}
	for _, to := range []string{"", "example.com", "http://example.com", "https://example.com/", "https://www.example.com", "https://evil.example"} {
		_, err := wp.MoveWordPress(h.owner, &hostingv1.MoveWordPressRequest{SiteId: blog, To: to})
		if codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not an address of the site") {
			t.Errorf("a move to %q: %v", to, err)
		}
	}
	if _, err := wp.UpdateWordPress(h.owner, &hostingv1.UpdateWordPressRequest{SiteId: blog}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an update of nothing: %v", err)
	}
	for _, a := range []string{audit.ActionWordPressSignedIn, audit.ActionWordPressUpdated, audit.ActionWordPressUndone, audit.ActionWordPressMoved} {
		if n := h.auditCount(a); n != 0 {
			t.Errorf("%d events %s", n, a)
		}
	}
}
