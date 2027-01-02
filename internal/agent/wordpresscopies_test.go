// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const copyTestUnit = "innkeeper-install-alice-shop-copy.service"

// copyObjects are a live site of Alice's, the site of its copy, and what fills that.
func copyObjects() (live, here, fills *agentv1.DesiredObject) {
	live = siteObject("alice", "shop", 100000, false, &agentv1.SiteDomain{Name: "shop.example"})
	here = siteObject("alice", "shop-copy", 100000, false, &agentv1.SiteDomain{Name: "brave-otter.example"})
	for _, o := range []*agentv1.DesiredObject{live, here} {
		o.GetSite().Kind, o.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256, UploadMaxMib: 64, MaxExecutionSeconds: 60}
	}
	here.GetSite().Copy = &agentv1.SiteCopySpec{OfSite: "shop", Address: "shop.example"}
	fills = &agentv1.DesiredObject{Kind: installation.Kind, Id: "c1", Generation: 1, Spec: &agentv1.DesiredObject_AppInstallation{
		AppInstallation: &agentv1.AppInstallationSpec{
			Account: "alice", Uid: 100000, Site: "shop-copy", PhpVersion: "8.4", Database: "alice_shop_copy", DatabaseUser: "alice_shop_copy",
			DatabasePassword: &agentv1.SealedValue{Value: "hunter2hunter2"}, Url: "https://brave-otter.example",
			App: &agentv1.AppInstallationSpec_WordpressCopy{WordpressCopy: &agentv1.WordPressCopy{OfSite: "shop"}},
		},
	}}
	return live, here, fills
}

func TestCopyInstallation(t *testing.T) {
	h := newInstallTest(t)
	h.wordpress.copying = h.copying
	live, here, fills := copyObjects()
	objects := []*agentv1.DesiredObject{live, here, fills}
	h.useDesired(func(kind string) []*agentv1.DesiredObject {
		return slices.DeleteFunc(slices.Clone(objects), func(o *agentv1.DesiredObject) bool { return o.GetKind() != kind })
	})
	home := filepath.Join(h.root, "home/alice")
	in := func(parts ...string) string { return filepath.Join(append([]string{home, "sites"}, parts...)...) }
	apply := func(want string) Result {
		t.Helper()
		r := h.Apply(bg, fills)
		if r.Reason != want {
			t.Fatalf("%+v, want %s", r, want)
		}
		return r
	}
	// Nothing to copy.
	apply("NoWordPress")
	h.write(t, in("shop/public/wp-load.php"), "<?php")
	h.write(t, in("shop/public/wp-includes/version.php"), "<?php")
	// Its WordPress is being changed.
	h.wordpress.jobs = map[string]*wordPressState{"alice-shop": {Account: "alice", Site: "shop", Phase: phaseChange}}
	apply("SiteBusy")
	h.wordpress.jobs = nil
	// The project has 3 GiB left.
	h.left = func(uid uint32) (uint64, bool) { return 3 << 30, uid == 100000 }
	h.units.take()
	if r := apply("Installing"); r.State != agentv1.ObjectState_OBJECT_STATE_PROGRESSING {
		t.Errorf("%+v", r)
	}
	if calls := h.units.take(); !slices.Equal(calls, []string{"start --no-block " + copyTestUnit}) {
		t.Errorf("calls %q", calls)
	}
	// The mark is there before the first program runs.
	if b, err := os.ReadFile(in("shop-copy/.innkeeper-copy/about.json")); err != nil || string(b) != `{"of":"shop","address":"shop.example","made":0}` {
		t.Errorf("the mark: %s, %v", b, err)
	}
	if b, err := os.ReadFile(in("shop-copy/.innkeeper-copy/left")); err != nil || string(b) != "3145728" {
		t.Errorf("what is left: %s, %v", b, err)
	}
	s := h.copyService(1, fills.GetAppInstallation())
	for name, want := range map[string]string{
		"WP_FROM": "/home/alice/sites/shop/public", "WP_ROOT": "/home/alice/sites/shop-copy/.innkeeper-new", "WP_TO": "/home/alice/sites/shop-copy/public",
		"WP_SITE": "shop-copy", "WP_URL": "https://brave-otter.example", "DB_NAME": "alice_shop_copy", "DB_USER": "alice_shop_copy", "DB_PASSWORD": "hunter2hunter2",
	} {
		if s.Env[name] != want {
			t.Errorf("%s is %q", name, s.Env[name])
		}
	}
	if s.Folder != s.Env["WP_ROOT"] || !strings.HasPrefix(s.Command, wordPressCommon) || !strings.Contains(s.Command, "copy_files") {
		t.Errorf("it runs %q in %s", s.Command[:60], s.Folder)
	}
	unit, err := os.ReadFile(filepath.Join(h.root, unitDir, copyTestUnit))
	if err != nil || !strings.Contains(string(unit), "TimeoutStartSec=10800\n") || strings.Contains(string(unit), "hunter2") {
		t.Errorf("the unit: %s, %v", unit, err)
	}
	// Meanwhile the live site stays as it is.
	h.units.states[copyTestUnit] = unitState{Active: "activating", Sub: "start"}
	if !h.copying(bg, "alice", "shop") || h.copying(bg, "alice", "shop-copy") || h.copying(bg, "bob", "shop") {
		t.Error("who is being copied?")
	}
	if r := h.wordpress.startJob(bg, live.GetSite(), &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Core: true}}}); !strings.Contains(r.GetError().GetMessage(), "a copy of the site is being made") {
		t.Errorf("an update meanwhile: %v", r)
	}
	// It is done, and takes the place of the page of a new site.
	h.write(t, in("shop-copy", installFolder, "wp-config.php"), "<?php")
	h.units.states[copyTestUnit] = unitState{Active: "active", Sub: "exited", Run: "last"}
	if r := h.Apply(bg, fills); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("%+v", r)
	}
	if !there(in("shop-copy/public/wp-config.php")) || there(in("shop-copy", installFolder)) || there(filepath.Join(h.root, installFile("c1"))) {
		t.Error("it is not in its place, or something is left")
	}
	if h.copying(bg, "alice", "shop") {
		t.Error("it goes on")
	}
	// What cannot be a copy.
	for name, change := range map[string]func(s *agentv1.AppInstallationSpec){
		"of itself": func(s *agentv1.AppInstallationSpec) { s.GetWordpressCopy().OfSite = "shop-copy" },
		"of a path": func(s *agentv1.AppInstallationSpec) { s.GetWordpressCopy().OfSite = "../bob" },
	} {
		_, _, o := copyObjects()
		change(o.GetAppInstallation())
		if r := h.Apply(bg, o); r.Reason != "BadSpec" {
			t.Errorf("a copy %s: %+v", name, r)
		}
	}
	// The live site is gone.
	_, _, o := copyObjects()
	o.Id = "c2"
	objects = []*agentv1.DesiredObject{here, o}
	h.units.states = map[string]unitState{}
	if r := h.Apply(bg, o); r.Reason != "NoSite" {
		t.Errorf("%+v", r)
	}
}

// TestCopySite: the site of a copy has its mark and its plugin, and its files
// go with it.
func TestCopySite(t *testing.T) {
	h := newInstallTest(t)
	live, here, _ := copyObjects()
	s := h.sites
	s.edge = &fakeSiteEdge{}
	s.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{live, here} })
	in := func(parts ...string) string {
		return filepath.Join(append([]string{h.root, "home/alice/sites"}, parts...)...)
	}
	for _, o := range []*agentv1.DesiredObject{live, here} {
		name := o.GetSite().GetName()
		h.write(t, in(name, "public/wp-load.php"), "<?php")
		if err := os.MkdirAll(in(name, "public/wp-content"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := s.ensureCopyMark(o.GetSite()); err != nil {
			t.Fatal(err)
		}
		s.ensurePlugin(o.GetSite())
	}
	plugin := "public/wp-content/mu-plugins/innkeeper-copy.php"
	if b, err := os.ReadFile(in("shop-copy", plugin)); err != nil || string(b) != webstack.CopyPlugin {
		t.Errorf("the plugin: %v", err)
	}
	if there(in("shop", plugin)) || there(in("shop", ".innkeeper-copy")) {
		t.Error("the live site is marked as a copy")
	}
	// Somebody brings the plugin along, or takes it away.
	h.write(t, in("shop", plugin), webstack.CopyPlugin)
	s.ensurePlugin(live.GetSite())
	if there(in("shop", plugin)) {
		t.Error("the live site keeps the plugin")
	}
	for _, name := range []string{plugin, ".innkeeper-copy/about.json"} {
		if err := os.Remove(in("shop-copy", name)); err != nil {
			t.Fatal(err)
		}
	}
	here.GetSite().Copy.MadeAt = timestamppb.New(time.Unix(1798900000, 0))
	s.ensurePlugins()
	if b, err := os.ReadFile(in("shop-copy/.innkeeper-copy/about.json")); err != nil || !strings.Contains(string(b), `"made":1798900000`) || !there(in("shop-copy", plugin)) {
		t.Errorf("the mark: %s, %v", b, err)
	}

	// A link that leads out of the home is removed, and not what it leads to.
	outside := t.TempDir()
	h.write(t, filepath.Join(outside, "keep"), "x")
	if err := os.Symlink(outside, in("shop-copy/public/out")); err != nil {
		t.Fatal(err)
	}
	for _, o := range []*agentv1.DesiredObject{live, here} {
		if err := s.removeCopyFiles(o.GetSite()); err != nil {
			t.Fatal(err)
		}
	}
	if !there(in("shop/public/wp-load.php")) || there(in("shop-copy")) || !there(filepath.Join(outside, "keep")) {
		t.Error("what is gone?")
	}
	if err := s.removeCopyFiles(here.GetSite()); err != nil {
		t.Errorf("once more: %v", err)
	}
	// One in a folder of its own is left alone.
	h.write(t, in("shop-copy/public/x"), "x")
	here.GetSite().DocumentRoot = "/home/alice/sites/shop-copy/public/sub"
	if err := s.removeCopyFiles(here.GetSite()); err != nil || !there(in("shop-copy/public/x")) {
		t.Errorf("another folder: %v", err)
	}
}

// TestBringFromCopy compares a copy with its site, and brings something from it.
func TestBringFromCopy(t *testing.T) {
	h := newWordPressTest(t)
	h.spec.Name = "shop"
	h.spec.DocumentRoot = "/home/alice/sites/shop/public"
	_, here, _ := copyObjects()
	h.useDesired(func(kind string) []*agentv1.DesiredObject {
		switch kind {
		case site.Kind:
			return []*agentv1.DesiredObject{{Kind: kind, Id: "s1", Spec: &agentv1.DesiredObject_Site{Site: h.spec}}, here}
		case account.Kind:
			return []*agentv1.DesiredObject{{Kind: kind, Id: "a1", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "alice", Uid: 100000}}}}
		}
		return nil
	})
	for _, name := range []string{"shop", "shop-copy"} {
		for _, f := range []string{"wp-load.php", "wp-includes/version.php"} {
			h.write(t, filepath.Join(h.root, "home/alice/sites", name, "public", f), "<?php")
		}
	}
	compare := func(name string) *agentv1.AgentResponse {
		t.Helper()
		r, ok := h.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CompareWordpressCopy{CompareWordpressCopy: &agentv1.CompareWordPressCopyRequest{Account: "alice", Site: name}}})
		if !ok {
			t.Fatal("no answer")
		}
		return r
	}
	refused := func(what string, r *agentv1.AgentResponse, words string) {
		t.Helper()
		if !strings.Contains(r.GetError().GetMessage(), words) {
			t.Errorf("%s: %v", what, r)
		}
	}
	refused("the live site", compare("shop"), "is no copy")
	refused("one that is being made", compare("shop-copy"), "not there yet")
	here.GetSite().Copy.MadeAt = timestamppb.New(time.Unix(1798900000, 0))
	var asked cage.Service
	says := `{"units":[{"id":"plugin:acme","kind":"plugin","title":"Acme\u202e","state":"changed","from":"1","to":"2","count":3,"active":"on","names":["a\nb"]},
		{"id":"post:42","kind":"post","type":"page","title":"Home","state":"changed","live_changed":true},{"id":"../x","kind":"files"}],"more":2,"skipped":["acme"],"since":{"orders":3,"comments":12}}`
	h.run = func(_ context.Context, _ uint32, s cage.Service) ([]byte, error) {
		asked = s
		return []byte("noise\n" + s.Env["WP_MARK"] + "\n" + says), nil
	}
	got := compare("shop-copy").GetCompareWordpressCopy()
	if asked.Folder != "/home/alice/sites/shop/public" || asked.Env["WP_COPY"] != "/home/alice/sites/shop-copy/public" || !strings.HasPrefix(asked.Command, wordPressCommon) {
		t.Errorf("it runs in %s, with %v", asked.Folder, asked.Env)
	}
	if got.GetSince().GetOrders() != 3 || got.GetSince().GetComments() != 12 || got.GetMore() != 3 || len(got.GetChanges()) != 2 || got.GetChanges()[0].GetTitle() != "Acme" ||
		got.GetChanges()[0].GetNames()[0] != "a b" || got.GetChanges()[0].GetActive() != "on" || !got.GetChanges()[1].GetLiveChanged() {
		t.Errorf("%v", got)
	}
	says = `{"error":"The copy is not finished."}`
	if got := compare("shop-copy").GetCompareWordpressCopy(); got.GetError() != "The copy is not finished." || got.GetSince() != nil {
		t.Errorf("%v", got)
	}
	says = "Fatal error"
	if got := compare("shop-copy").GetCompareWordpressCopy(); !strings.Contains(got.GetError(), "could not be compared") {
		t.Errorf("%v", got)
	}

	start := func(b *agentv1.WordPressBring) *agentv1.AgentResponse {
		return h.startJob(bg, h.spec, &agentv1.StartWordPressJobRequest{Account: "alice", Site: "shop", Job: &agentv1.StartWordPressJobRequest_Bring{Bring: b}})
	}
	refused("no copy", start(&agentv1.WordPressBring{Copy: "other", Changes: []string{"look"}}), "no such copy")
	refused("the live site itself", start(&agentv1.WordPressBring{Copy: "shop", Changes: []string{"look"}}), "is no copy")
	refused("nothing", start(&agentv1.WordPressBring{Copy: "shop-copy"}), "nothing to bring")
	refused("another name", start(&agentv1.WordPressBring{Copy: "shop-copy", Changes: []string{"plugin:a\nsettings"}}), "cannot be used")
	env, bad := h.checkBring(h.spec, &agentv1.WordPressBring{Copy: "shop-copy", Changes: []string{"look", "post:42", "files:a folder"}, Over: []string{"post:42"}})
	if bad != "" || env["WP_UNITS"] != "look\npost:42\nfiles:a folder" || env["WP_OVER"] != "post:42" || env["WP_COPY"] != "/home/alice/sites/shop-copy/public" {
		t.Errorf("%v, %s", env, bad)
	}
}

func TestReadHeldMail(t *testing.T) {
	h := newInstallTest(t)
	live, here, _ := copyObjects()
	w := h.wordpress
	w.objects = func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{live, here} }
	ask := func(site, id string) *agentv1.AgentResponse {
		t.Helper()
		r, ok := w.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadHeldMail{ReadHeldMail: &agentv1.ReadHeldMailRequest{Account: "alice", Site: site, Id: id}}})
		if !ok {
			t.Fatal("no answer")
		}
		return r
	}
	if r := ask("shop", ""); r.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("the live site: %v", r)
	}
	if r := ask("other", ""); r.GetError().GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("no site: %v", r)
	}
	if r := ask("shop-copy", ""); r.GetError() != nil || len(r.GetReadHeldMail().GetMails()) != 0 {
		t.Errorf("no mail: %v", r)
	}
	folder := filepath.Join(h.root, "home/alice/sites/shop-copy/.innkeeper-copy/mail")
	h.write(t, filepath.Join(folder, "1798900000-0123456789ab.json"), `{"at":1798900000,"from":"Shop <shop@shop.example>","to":["bob@example.net"],"subject":"Your\u202e order\n!","text":"Hello Bob\r\n\r\nline\u0007 two","attachments":["bill.pdf"]}`)
	h.write(t, filepath.Join(folder, "1798900100-0123456789ac.eml"), "X-Innkeeper-Held-For: a@b.c, x@y.z\r\nTo: a@b.c\r\nFrom: Cron <cron@shop.example>\r\nSubject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=\r\n\r\nBody\r\n")
	h.write(t, filepath.Join(folder, "1798900200-0123456789ad.json"), "no JSON")
	h.write(t, filepath.Join(folder, "notes.json"), "{}")
	if err := os.Symlink("/etc/passwd", filepath.Join(folder, "1798900300-0123456789ae.json")); err != nil {
		t.Fatal(err)
	}
	mails := ask("shop-copy", "").GetReadHeldMail().GetMails()
	if len(mails) != 2 {
		t.Fatalf("%v", mails)
	}
	if m := mails[0]; m.GetId() != "1798900100-0123456789ac" || m.GetSubject() != "Grüße" || m.GetFrom() != "Cron <cron@shop.example>" || !slices.Equal(m.GetTo(), []string{"a@b.c", "x@y.z"}) ||
		m.GetText() != "" || m.GetHeldAt().GetSeconds() != 1798900100 {
		t.Errorf("%v", m)
	}
	if m := mails[1]; m.GetSubject() != "Your order !" || m.GetText() != "" || m.GetAttachments()[0] != "bill.pdf" {
		t.Errorf("%v", m)
	}
	if m := ask("shop-copy", "1798900000-0123456789ab").GetReadHeldMail().GetMails(); len(m) != 1 || m[0].GetText() != "Hello Bob\n\nline two" {
		t.Errorf("%v", m)
	}
	if m := ask("shop-copy", "1798900100-0123456789ac").GetReadHeldMail().GetMails(); len(m) != 1 || m[0].GetText() != "Body" {
		t.Errorf("%v", m)
	}
	for _, id := range []string{"../../about", "1798900300-0123456789ae", "1798900999-0123456789ab"} {
		if r := ask("shop-copy", id); len(r.GetReadHeldMail().GetMails()) != 0 {
			t.Errorf("%s: %v", id, r)
		}
	}
	if n := w.countHeldMail(here.GetSite()); n != 4 {
		t.Errorf("%d are counted", n)
	}
}
