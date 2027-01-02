// SPDX-License-Identifier: AGPL-3.0-only

package advice

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	*testing.T
	st   *store.Store
	svc  *Service
	now  time.Time
	ctx  context.Context
	node uuid.UUID

	version  string
	mends    bool
	place    BackupPlace
	emails   bool
	watchdog string
	texts    map[string][]string
	asked    atomic.Int32 // several domains are asked about at once
}

func newHarness(t *testing.T) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC), node: uuid.New(), place: BackupPlace{There: true}, emails: true, watchdog: "https://hc.example/1", texts: map[string][]string{}}
	h.svc = New(h.st, Config{
		Now:      func() time.Time { return h.now },
		Update:   func(context.Context) (string, bool, error) { return h.version, h.mends, nil },
		Backups:  func(context.Context, *db.Queries) (BackupPlace, error) { return h.place, nil },
		Emails:   func(context.Context, *db.Queries) (bool, error) { return h.emails, nil },
		Watchdog: func(context.Context, *db.Queries) (string, error) { return h.watchdog, nil },
		TXT: func(_ context.Context, name string) ([]string, error) {
			h.asked.Add(1)
			t, ok := h.texts[name]
			if !ok {
				return nil, errors.New("no answer")
			}
			return t, nil
		},
	}, slog.New(slog.DiscardHandler))
	if _, err := h.st.Queries().InsertNode(t.Context(), db.InsertNodeParams{ID: h.node, Name: "web-1", Roles: []string{"web"}, Now: h.now, CertSerial: "1", CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	var user uuid.UUID
	h.row(&user, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('ada@example.com', 'Ada', 'x', now()) RETURNING id")
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: user, Role: auth.RoleOwner})
	return h
}

func (h *harness) row(into any, sql string, args ...any) {
	h.Helper()
	if err := h.st.Pool().QueryRow(h.Context(), sql, args...).Scan(into); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(h.Context(), sql, args...); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) report(kind string, id uuid.UUID, m proto.Message) {
	h.Helper()
	b, err := proto.Marshal(m)
	if err != nil {
		h.Fatal(err)
	}
	b = append([]byte{}, b...) // empty, and not nothing
	h.exec(`INSERT INTO node_objects (node_id, kind, object_id, revision, generation, spec, state, report) VALUES ($1, $2, $3, 1, 1, '', 'ready', $4)
		ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = excluded.report`, h.node, kind, id, b)
}

func (h *harness) project(name string) uuid.UUID {
	h.Helper()
	var id uuid.UUID
	h.row(&id, "INSERT INTO hosting_accounts (node_id, name, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ($1, $2, 1, 1, 1, now(), now()) RETURNING id", h.node, name)
	return id
}

// has returns the entries, as their kinds and grades.
func (h *harness) has(project *uuid.UUID) []string {
	h.Helper()
	list, err := h.svc.List(h.Context(), project)
	if err != nil {
		h.Fatal(err)
	}
	out := []string{}
	for _, a := range list {
		if a.GetTitle() == "" || a.GetWhy() == "" || a.GetWhat() == "" || !strings.HasPrefix(a.GetLink(), "/") || strings.HasSuffix(a.GetTitle(), ".") {
			h.Errorf("it says too little: %v", a)
		}
		s := strings.Split(a.GetId(), ":")[0] + " " + strings.ToLower(strings.TrimPrefix(a.GetGrade().String(), "ADVICE_GRADE_"))
		if a.GetPutAway() != nil {
			s += " away"
		}
		out = append(out, s)
	}
	return out
}

func (h *harness) want(what string, project *uuid.UUID, want ...string) {
	h.Helper()
	if got := h.has(project); !slices.Equal(got, want) {
		h.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestInnkeeper(t *testing.T) {
	h := newHarness(t)
	h.want("all is well", nil)
	h.version = "0.2.1"
	h.want("an update", nil, "innkeeper-update better")
	h.mends = true
	h.want("one that closes a hole", nil, "innkeeper-update now")
	h.version, h.mends = "", false

	h.place = BackupPlace{There: true, OnServer: true}
	h.want("a folder", nil, "backups-here better")
	h.place.SameDisk = true
	h.want("a folder on the same disk", nil, "backups-here soon")
	h.exec("INSERT INTO recovery_key (sealed, created_at) VALUES ('x', now())")
	h.want("nobody has the kit", nil, "backups-here soon", "recovery-kit soon")
	h.exec("UPDATE recovery_key SET kit_at = now()")
	h.place = BackupPlace{}
	h.want("no backups", nil, "backups-none now")
	h.place = BackupPlace{There: true}

	h.emails, h.watchdog = false, ""
	h.want("nobody hears of anything", nil, "emails-none soon", "watchdog-none better")
	h.emails, h.watchdog = true, "https://hc.example/1"

	h.exec("INSERT INTO organizations (name, kind) SELECT 'Host', 'host' WHERE NOT EXISTS (SELECT 1 FROM organizations WHERE kind = 'host')")
	h.exec("INSERT INTO memberships (user_id, organization_id, role) SELECT u.id, o.id, 'owner' FROM users u, organizations o WHERE o.kind = 'host'")
	h.exec("INSERT INTO passkeys (id, user_id, credential) SELECT 'a', id, '{}' FROM users")
	h.want("a single passkey", nil, "passkeys-one better")
	h.exec("INSERT INTO passkeys (id, user_id, credential) SELECT 'b', id, '{}' FROM users")
	h.want("two", nil)
}

func TestServers(t *testing.T) {
	h := newHarness(t)
	facts := func(json string) { h.exec("UPDATE nodes SET facts = $1 WHERE id = $2", json, h.node) }
	h.report("firewall", h.node, &agentv1.FirewallReport{On: true})
	facts(`{"osId":"ubuntu","systemUpdates":{"byThemselves":true,"waitingSecurity":3,"waiting":5}}`)
	h.want("all is well", nil)
	h.report("firewall", h.node, &agentv1.FirewallReport{SshPasswords: true})
	h.want("passwords, and no firewall", nil, "firewall-off soon", "ssh-passwords soon")
	h.report("firewall", h.node, &agentv1.FirewallReport{Other: "ufw"})
	h.want("another firewall", nil)

	facts(`{"osId":"ubuntu","systemUpdates":{"waitingSecurity":1,"waiting":5,"restartWaits":true}}`)
	h.want("an update that nobody installs", nil, "system-updates soon", "restart soon")
	list, err := h.svc.List(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := list[0]; a.GetTitle() != "1 update of the system closes a hole, and nobody installs it" || !strings.Contains(a.GetWhat(), "apt upgrade") || a.GetServerName() != "web-1" || a.GetLink() != "/console/servers/"+h.node.String() {
		t.Errorf("%v", a)
	}
	facts(`{"osId":"almalinux","systemUpdates":{}}`)
	h.want("nothing waits, and nobody would", nil, "system-updates better")
	facts(`{"unknown":1}`)
	h.want("an older agent", nil)

	h.report("quotas", h.node, &agentv1.QuotasReport{})
	shop := h.project("shop")
	h.want("no quotas for one's own projects", nil)
	h.exec("INSERT INTO organizations (name, kind) VALUES ('Rose Ltd', 'customer')")
	h.exec("UPDATE hosting_accounts SET customer_id = (SELECT id FROM organizations WHERE kind = 'customer') WHERE id = $1", shop)
	h.want("nor for customers'", nil, "quotas-off soon")
	h.report("quotas", h.node, &agentv1.QuotasReport{Impossible: "the disk cannot"})
	h.want("where there can be none", nil)
}

func TestProjects(t *testing.T) {
	h := newHarness(t)
	shop, blog := h.project("shop"), h.project("blog")
	h.exec("INSERT INTO sites (account_id, name, kind, php_version, created_at, updated_at) VALUES ($1, 'new', 'php', '8.4', now(), now()), ($1, 'soon', 'php', '8.2', now(), now()), ($1, 'old', 'php', '7.4', now(), now())", shop)
	h.want("two versions of PHP", &shop, "php soon", "php better")
	h.want("another project", &blog)
	h.exec("UPDATE hosting_accounts SET nightly_backups = false WHERE id = $1", blog)
	h.want("without a backup", &blog, "nightly-off soon")
	h.want("all of them", nil, "nightly-off soon", "php soon", "php better")
	h.place = BackupPlace{}
	h.want("without a place, that is said once", &blog)
	h.place = BackupPlace{There: true}
	h.exec("UPDATE hosting_accounts SET nightly_backups = true WHERE id = $1", blog)

	const wp, plugin = agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS, agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN
	sum := strings.Repeat("1", 64)
	r := &agentv1.FileCheckReport{
		Items: []*agentv1.PublishedItem{
			{Kind: wp, Root: "sites/news/public", Version: "7.1", Newest: "7.2"},
			{Kind: plugin, Root: "sites/news/public", Title: "Tulip", Version: "1.9", Newest: "1.10"},
			{Kind: plugin, Root: "sites/news/public", Title: "Rose", Version: "2.0", Newest: "2.0"},
			{Kind: plugin, Root: "sites/news/public", Title: "Sold", Version: "3"},
			{Kind: plugin, Root: "sites/news/public", Title: "Captcha", Version: "4", Gone: true},
		},
		Findings: []*agentv1.FileFinding{{Path: "a.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_CHANGED, Sha256: sum}},
	}
	h.report("account", blog, r)
	h.want("WordPress", &blog, "files soon", "plugin-gone soon", "wordpress-updates soon")
	list, err := h.svc.List(t.Context(), &blog)
	if err != nil {
		t.Fatal(err)
	}
	if a := list[2]; a.GetTitle() != "The WordPress of news has updates" || !slices.Equal(a.GetDetails(), []string{"WordPress 7.1 → 7.2", "Tulip 1.9 → 1.10"}) || a.GetLink() != "/panel/projects/"+blog.String()+"/sites/news" || a.GetProjectName() != "blog" {
		t.Errorf("%v", a)
	}
	r.Items[4].Unsafe = true
	r.Findings = append(r.Findings, &agentv1.FileFinding{Path: "b.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_OUT_OF_PLACE, Sha256: sum})
	h.report("account", blog, r)
	h.want("worse", &blog, "files now", "plugin-gone now", "wordpress-updates soon")
	// Known holes in it, the worst first.
	var site uuid.UUID
	h.row(&site, "INSERT INTO sites (account_id, name, kind, php_version, created_at, updated_at) VALUES ($1, 'shop', 'php', '8.4', now(), now()) RETURNING id", blog)
	h.exec("INSERT INTO wordpress_sites (site_id, read_at) VALUES ($1, now())", site)
	h.exec(`INSERT INTO wordpress_parts (site_id, kind, folder, title, version, grade, holes, open_since) VALUES ($1, 'plugin', 'forms', 'Forms', '2.4', 2, '[{"n": "2026-1", "w": "writer", "d": "scripts", "g": 2}]', now()),
		($1, 'core', '', '', '7.1', 3, '[{"n": "2026-2", "w": "anyone", "d": "runs", "p": 81, "g": 3}, {"n": "2026-3", "g": 2}]', now())`, site)
	h.want("known holes", &blog, "files now", "plugin-gone now", "wordpress-holes now", "wordpress-updates soon")
	h.exec("DELETE FROM sites WHERE id = $1", site)

	// What presses, for a list that is asked for often: it asks nobody.
	asked := h.asked.Load()
	pressing := func(projects ...uuid.UUID) (out []string) {
		t.Helper()
		list, err := h.svc.PressingIn(t.Context(), projects)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range list {
			out = append(out, strings.Split(a.GetId(), ":")[0]+" "+a.GetProjectName())
		}
		slices.Sort(out)
		return out
	}
	if got := pressing(shop, blog); !slices.Equal(got, []string{"files blog", "plugin-gone blog"}) || len(pressing(shop)) != 0 || h.asked.Load() != asked {
		t.Errorf("what presses: %v", got)
	}
	h.exec("INSERT INTO advice_put_away (id, account_id, grade, reason, at) VALUES ('files:' || $1::text, $1::uuid, 1, 'mine', $2)", blog.String(), h.now)
	if got := pressing(blog); !slices.Equal(got, []string{"plugin-gone blog"}) {
		t.Errorf("without what is put away: %v", got)
	}
	h.exec("DELETE FROM advice_put_away")
	h.exec("INSERT INTO accepted_files (account_id, path, sha256, at) VALUES ($1, 'a.php', $2, now()), ($1, 'b.php', $2, now())", blog, sum)
	h.report("account", blog, &agentv1.FileCheckReport{Findings: r.GetFindings()})
	h.want("files that belong there", &blog)

	h.exec("INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) SELECT $1, n, 'ik1', 'p', 'x', now(), now() FROM unnest(ARRAY['good.example', 'bad.example', 'silent.example']) n", blog)
	h.texts["_dmarc.good.example"] = []string{"other", " V=DMARC1; p=none"}
	h.texts["_dmarc.bad.example"] = []string{}
	h.want("a domain without a rule", &blog, "dmarc soon")
	n := h.asked.Load()
	if h.has(&blog); h.asked.Load() != n+1 {
		t.Errorf("it asked %d more times: only for what did not answer", h.asked.Load()-n)
	}
	h.texts["_dmarc.bad.example"] = []string{"v=DMARC1; p=none"}
	h.now = h.now.Add(11 * time.Minute)
	h.want("once somebody added it", &blog)
}

func TestPutAway(t *testing.T) {
	h := newHarness(t)
	shop := h.project("shop")
	h.exec("INSERT INTO sites (account_id, name, kind, php_version, created_at, updated_at) VALUES ($1, 'old', 'php', '8.2', now(), now())", shop)
	h.place = BackupPlace{There: true, OnServer: true}
	h.want("before", nil, "backups-here better", "php better")
	ids := func() map[string]string {
		list, err := h.svc.List(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, a := range list {
			out[strings.Split(a.GetId(), ":")[0]] = a.GetId()
		}
		return out
	}()

	// Each has a button of its own: the staff's is not for projects, nor the other way.
	if _, err := h.svc.PutAdviceAway(h.ctx, &advicev1.PutAdviceAwayRequest{Id: ids["php"]}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a project's, by the staff's button: %v", err)
	}
	if _, err := h.svc.PutProjectAdviceAway(h.ctx, &advicev1.PutProjectAdviceAwayRequest{ProjectId: shop.String(), AdviceId: "backups-here"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Innkeeper's, by a project's button: %v", err)
	}
	if _, err := h.svc.PutProjectAdviceAway(h.ctx, &advicev1.PutProjectAdviceAwayRequest{ProjectId: uuid.NewString(), AdviceId: ids["php"]}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("by another project's button: %v", err)
	}
	if _, err := h.svc.PutAdviceAway(h.ctx, &advicev1.PutAdviceAwayRequest{Id: "backups-here", Reason: strings.Repeat("x", 501)}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a long reason: %v", err)
	}
	if _, err := h.svc.PutAdviceAway(h.ctx, &advicev1.PutAdviceAwayRequest{Id: "backups-here", Reason: " It is another machine. "}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.PutProjectAdviceAway(h.ctx, &advicev1.PutProjectAdviceAwayRequest{ProjectId: shop.String(), AdviceId: ids["php"], Reason: "It goes in January."}); err != nil {
		t.Fatal(err)
	}
	h.want("away", nil, "backups-here better away", "php better away")
	h.want("in the project", &shop, "php better away")
	list, err := h.svc.List(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := list[0].GetPutAway(); p.GetBy() != "Ada" || p.GetReason() != "It is another machine." || !p.GetUntil().AsTime().Equal(h.now.Add(AwayFor)) {
		t.Errorf("%v", p)
	}

	// It is back when it gets worse, or after a year, or when somebody wants it.
	h.place.SameDisk = true
	h.want("worse", nil, "backups-here soon", "php better away")
	h.place.SameDisk = false
	was := h.now
	h.now = h.now.Add(10 * 24 * time.Hour) // PHP 8.2 ended meanwhile
	h.want("a version that ended", &shop, "php soon")
	h.now = was.Add(AwayFor)
	if got := h.has(nil); slices.Contains(got, "backups-here better away") {
		t.Errorf("after a year: %q", got)
	}
	h.now = was
	if _, err := h.svc.TakeAdviceBack(h.ctx, &advicev1.TakeAdviceBackRequest{Id: ids["php"]}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a project's back, by the staff's button: %v", err)
	}
	if _, err := h.svc.TakeProjectAdviceBack(h.ctx, &advicev1.TakeProjectAdviceBackRequest{ProjectId: shop.String(), AdviceId: ids["php"]}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.TakeAdviceBack(h.ctx, &advicev1.TakeAdviceBackRequest{Id: "backups-here"}); err != nil {
		t.Fatal(err)
	}
	h.want("back", nil, "backups-here better", "php better")
	var n int
	if h.row(&n, "SELECT count(*) FROM audit_events WHERE action LIKE 'advice.%' AND actor_user_id IS NOT NULL"); n != 4 {
		t.Errorf("%d events in the audit log", n)
	}
}

func TestOlder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.9", "1.10", true},
		{"1.10", "1.9", false},
		{"1.0", "1.0.0", false},
		{"1.0", "1.0.1", true},
		{"2", "10", true},
		{"1.0-beta", "1.0", true},
		{"1.0", "1.0-beta", false},
		{"5.7.3a16", "5.7.3", true},
		{"", "1", false},
		{"1", "", false},
		{"7.1", "7.1", false},
		{"2026.12.1", "2027.1", true},
	} {
		if got := Older(c.a, c.b); got != c.want {
			t.Errorf("%q before %q: %t", c.a, c.b, got)
		}
	}
}

// inOrder wants these sentences, and no others, about what is as it should be.
func (h *harness) inOrder(what string, want ...string) {
	h.Helper()
	res, err := h.svc.ListAdvice(h.ctx, &advicev1.ListAdviceRequest{})
	if err != nil {
		h.Fatal(err)
	}
	if got := res.GetInOrder(); !slices.Equal(got, want) {
		h.Errorf("%s: %q, want %q", what, got, want)
	}
}

// What is as it should be is said only of what somebody looked at, and never beside advice about the same.
func TestInOrder(t *testing.T) {
	h := newHarness(t)
	const (
		elsewhere, writes, hears, passkeys = "Backups go to another place than the projects", "Innkeeper can write to you", "Somebody hears when the whole server is down", "Nobody of the staff depends on a single passkey"
		kit                                = "Somebody has the recovery kit"
	)
	h.inOrder("a server that said nothing yet", elsewhere, writes, hears, passkeys)
	h.place, h.emails, h.watchdog = BackupPlace{There: true, OnServer: true}, false, ""
	h.inOrder("backups here, and nobody hears of anything", passkeys)
	h.exec("INSERT INTO recovery_key (sealed, created_at, kit_at) VALUES ('x', now(), now())")
	h.inOrder("but somebody has the kit", kit, passkeys)
	h.place = BackupPlace{}
	h.inOrder("which opens nothing where there are no backups", passkeys)
	h.place, h.emails, h.watchdog = BackupPlace{There: true}, true, "https://hc.example/1"
	all := []string{elsewhere, kit, writes, hears, passkeys}

	facts := func(node uuid.UUID, json string) { h.exec("UPDATE nodes SET facts = $1 WHERE id = $2", json, node) }
	h.report("firewall", h.node, &agentv1.FirewallReport{On: true})
	facts(h.node, `{"osId":"ubuntu","systemUpdates":{"byThemselves":true}}`)
	h.inOrder("a single server is not named", append(all, "SSH lets nobody in with a password", "A firewall runs", "The system closes its holes by itself", "Nothing waits for a restart")...)

	other := uuid.New()
	if _, err := h.st.Queries().InsertNode(t.Context(), db.InsertNodeParams{ID: other, Name: "web-2", Roles: []string{"web"}, Now: h.now, CertSerial: "2", CertExpiresAt: h.now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	h.inOrder("one of two", append(all, "SSH lets nobody in with a password on web-1", "A firewall runs on web-1", "The system closes its holes by itself on web-1", "Nothing waits for a restart on web-1")...)
	first := h.node
	h.node = other
	h.report("firewall", other, &agentv1.FirewallReport{SshPasswords: true, Other: "ufw"})
	facts(other, `{"osId":"ubuntu","systemUpdates":{"byThemselves":true,"restartWaits":true}}`)
	servers := []string{"SSH lets nobody in with a password on web-1", "A firewall runs on all servers", "The system closes its holes by itself on all servers", "Nothing waits for a restart on web-1"}
	h.inOrder("two", append(all, servers...)...)
	h.node = first

	shop := h.project("shop")
	h.exec("UPDATE hosting_accounts SET nightly_backups = false WHERE id = $1", shop)
	h.inOrder("a project without a backup", append(all, servers...)...)
	h.exec("UPDATE hosting_accounts SET nightly_backups = true WHERE id = $1", shop)
	h.report("account", shop, &agentv1.FileCheckReport{Items: []*agentv1.PublishedItem{{Kind: agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS, Root: "sites/shop/public", Version: "6.9", Newest: "6.9"}}})
	h.exec("INSERT INTO sites (account_id, name, kind, php_version, created_at, updated_at) VALUES ($1, 'shop', 'php', '8.4', now(), now())", shop)
	h.exec("INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES ($1, 'shop.example', 'ik1', 'p', 'x', now(), now())", shop)
	projects := []string{"Every project has a nightly backup", "No files look wrong in 1 project", "WordPress and its plugins are up to date", "Every site runs on a PHP whose holes are closed"}
	h.inOrder("a project that is in order, and a DNS that does not answer", slices.Concat(all, servers, projects)...)
	h.texts["_dmarc.shop.example"] = []string{"v=DMARC1; p=none"}
	h.now = h.now.Add(time.Minute)
	h.inOrder("and one that does", slices.Concat(all, servers, projects, []string{"Every domain with mail says what to do with fakes"})...)
	h.report("account", shop, &agentv1.FileCheckReport{
		Items:    []*agentv1.PublishedItem{{Kind: agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS, Root: "sites/shop/public", Version: "6.8", Newest: "6.9"}},
		Findings: []*agentv1.FileFinding{{Path: "sites/shop/public/x.php", Sha256: "1", Signs: []agentv1.FileSign{agentv1.FileSign_FILE_SIGN_CODE_IN_PICTURE}}},
	})
	h.exec("UPDATE sites SET php_version = '8.2'")
	h.now = time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	h.inOrder("a project with much to do", slices.Concat(all, servers, []string{"Every project has a nightly backup", "Every domain with mail says what to do with fakes"})...)
}
