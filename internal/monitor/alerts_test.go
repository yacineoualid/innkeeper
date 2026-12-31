// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

type email struct{ to, subject, text string }

// watched is a harness with a server that works, and a project with a site on
// it.
type watched struct {
	*harness
	node, account, blog uuid.UUID
	emails              []email
	relay               bool
	// people are those who can be written to: the staff, and by customer.
	staff   []notices.Person
	people  map[uuid.UUID][]notices.Person
	changed []uuid.UUID
	// The server as it says it is each minute.
	disk     float64
	services map[nodev1.ServerService]bool
	quiet    bool
	// space is what the project has on the disk; nil for not measured.
	space *agentv1.DiskUse
	// harm is what the project reached of its limits in the next minute.
	harm *agentv1.ProjectSample
}

func newWatched(t *testing.T) *watched {
	w := &watched{harness: newHarness(t), relay: true, disk: 0.5, services: map[nodev1.ServerService]bool{edge: true, mariadb: true}}
	w.node = w.harness.node("web-1")
	w.account = w.project("shop", w.node)
	w.blog = w.site("blog", w.account)
	w.domain("blog.test", w.blog)
	w.svc.cfg.Location, w.svc.cfg.PublicURL = time.UTC, "https://panel.test"
	w.svc.cfg.StatusURL = func(context.Context, *db.Queries) (string, error) { return "https://status.test/", nil }
	w.staff, w.people = []notices.Person{{Email: "olive"}}, map[uuid.UUID][]notices.Person{}
	w.svc.cfg.Post = w
	w.svc.cfg.SiteChanged = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
		w.changed = append(w.changed, id)
		return nil
	}
	w.svc.started = w.now.Add(-time.Hour)
	return w
}

// People and Write are the notices' service.
func (w *watched) People(_ context.Context, _ *db.Queries, customer *uuid.UUID) ([]notices.Person, error) {
	switch {
	case !w.relay:
		return nil, nil
	case customer == nil:
		return w.staff, nil
	}
	return w.people[*customer], nil
}

func (w *watched) Write(_ context.Context, _ pgx.Tx, to notices.Person, n notices.Notice) error {
	w.emails = append(w.emails, email{to.Email, n.Subject, n.Text})
	return nil
}

const (
	edge    = nodev1.ServerService_SERVER_SERVICE_EDGE
	mariadb = nodev1.ServerService_SERVER_SERVICE_MARIADB
)

func (w *watched) domain(name string, site uuid.UUID) {
	w.Helper()
	if _, err := w.st.Pool().Exec(bg, "INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ($1, $2, true, $3)", name, site, w.now); err != nil {
		w.Fatal(err)
	}
}

// minutes lets time pass, in which the server says how it is, and the rules are
// looked at.
func (w *watched) minutes(n int) {
	w.Helper()
	for range n {
		w.now = w.now.Add(time.Minute)
		if !w.quiet {
			if _, err := w.st.Queries().NodeSeen(bg, db.NodeSeenParams{ID: w.node, Now: w.now}); err != nil {
				w.Fatal(err)
			}
			s := sample(w.now.Add(-time.Minute), 0.1)
			s.Server.Disks = []*agentv1.DiskSpace{{Path: "/", SizeBytes: 1000, UsedBytes: uint64(w.disk * 1000)}, {Path: "/srv", SizeBytes: 1000}}
			s.Server.Services = nil
			for _, v := range []nodev1.ServerService{edge, mariadb} {
				if running, ok := w.services[v]; ok {
					s.Server.Services = append(s.Server.Services, &agentv1.ServiceSample{Service: v, Running: running})
				}
			}
			if w.space != nil {
				s.Projects = append(s.Projects, &agentv1.ProjectSample{AccountId: w.account.String(), Disk: proto.CloneOf(w.space)})
			}
			if w.harm != nil {
				w.harm.AccountId = w.account.String()
				s.Projects = append(s.Projects, w.harm)
			}
			w.record(w.node, s)
		}
		w.look()
	}
}

func (w *watched) look() {
	w.Helper()
	if err := w.svc.judge(bg); err != nil {
		w.Fatal(err)
	}
	if err := w.svc.tell(bg); err != nil {
		w.Fatal(err)
	}
}

// check has the server ask the site.
func (w *watched) check(problem string) {
	w.Helper()
	if err := w.svc.Record(bg, w.node, &agentv1.MetricsReport{SiteChecks: []*agentv1.SiteCheck{
		{SiteId: w.blog.String(), At: timestamppb.New(w.now), Took: durationpb.New(35 * time.Millisecond), Problem: problem},
	}}); err != nil {
		w.Fatal(err)
	}
}

func (w *watched) certificate(host string, left time.Duration) {
	w.Helper()
	b, err := proto.Marshal(&agentv1.EdgeReport{Certificates: []*nodev1.EdgeCertificate{{Host: host, NotAfter: timestamppb.New(w.now.Add(left))}, {Host: "gone.test", NotAfter: timestamppb.New(w.now)}}})
	if err != nil {
		w.Fatal(err)
	}
	if _, err := w.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, report) VALUES ($1, 'edge', $1, 1, '', 1, $2)
		ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = $2`, w.node, b); err != nil {
		w.Fatal(err)
	}
}

// alerts returns what is wrong, and then what was, as summaries.
func (w *watched) alerts() (open, ended []string) {
	w.Helper()
	res, err := w.svc.ListAlerts(owner(), &monitorv1.ListAlertsRequest{})
	if err != nil {
		w.Fatal(err)
	}
	for _, a := range res.GetAlerts() {
		if a.GetEndedAt() == nil {
			open = append(open, a.GetSummary())
		} else {
			ended = append(ended, a.GetSummary())
		}
	}
	return open, ended
}

func (w *watched) want(what string, want ...string) {
	w.Helper()
	if open, _ := w.alerts(); !slices.Equal(open, want) {
		w.Errorf("%s: %q, want %q", what, open, want)
	}
}

// lastEmail returns the only email since the last call.
func (w *watched) lastEmail(what, subject string, has ...string) {
	w.Helper()
	list := w.emails
	w.emails = nil
	if len(list) != 1 || list[0].subject != subject {
		w.Errorf("%s: emails %+v, want one about %q", what, list, subject)
		return
	}
	for _, h := range has {
		if !strings.Contains(list[0].text, h) {
			w.Errorf("%s: the email lacks %q:\n%s", what, h, list[0].text)
		}
	}
}

func (w *watched) noEmail(what string) {
	w.Helper()
	if len(w.emails) != 0 {
		w.Errorf("%s: emails %+v", what, w.emails)
	}
}

func as(role string) context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New(), Role: role})
}

func owner() context.Context { return as(auth.RoleOwner) }

func TestDiskAlert(t *testing.T) {
	w := newWatched(t)
	w.minutes(2)
	w.want("a server that is well")
	w.disk = 0.88
	w.minutes(1)
	w.want("not full enough")
	w.disk = 0.91
	w.minutes(1)
	w.want("filling up", "The disk / of web-1 is full to 91%.")
	w.minutes(1)
	w.lastEmail("filling up", "The disk / of web-1 is full to 91%", "Something is wrong:", "Since 24 December 2026 at 10:34 UTC.", "https://panel.test/console/servers/"+w.node.String(), "#alerts")
	w.disk = 0.86
	w.minutes(8)
	w.want("a little better is not well", "The disk / of web-1 is full to 91%.")
	w.noEmail("nothing new")
	w.disk = 0.98
	w.minutes(1)
	w.lastEmail("nearly full", "The disk / of web-1 is full to 98%")
	w.disk = 0.5
	w.minutes(3)
	w.want("room again")
	w.noEmail("not within five minutes of the last")
	w.minutes(3)
	w.lastEmail("room again", "All is well again: the disk / of web-1", "Over:", "This was so from 24 December 2026 at 10:34 UTC to 24 December 2026 at 10:45 UTC.")
	if _, ended := w.alerts(); len(ended) != 1 {
		t.Errorf("ended %q", ended)
	}
	w.now = w.now.Add(8 * 24 * time.Hour)
	if _, ended := w.alerts(); len(ended) != 0 {
		t.Errorf("a week later: %q", ended)
	}
}

// A project's own alert begins at 90% of its limit, is grave once it is full, and
// ends under 85%. One without a limit has none.
func TestProjectAlert(t *testing.T) {
	const gib = 1 << 30
	w := newWatched(t)
	used := func(gibs float64, files uint64) {
		t.Helper()
		w.space = &agentv1.DiskUse{UsedBytes: uint64(gibs * gib), Files: files}
		w.minutes(1)
	}
	used(100, 10)
	w.want("without a limit")
	if _, err := w.st.Pool().Exec(bg, "UPDATE hosting_accounts SET disk_bytes = $1 WHERE id = $2", int64(10*gib), w.account); err != nil {
		t.Fatal(err)
	}
	used(8.9, 10)
	w.want("nearly there")
	used(9.25, 10)
	const nearly = "The project shop has used 92% of its disk space of 10 GiB."
	w.want("nearly full", nearly)
	w.minutes(1)
	if len(w.emails) != 1 || !strings.Contains(w.emails[0].text, "https://panel.test/panel/projects/"+w.account.String()+"\n") {
		t.Errorf("emails %+v", w.emails)
	}
	used(8.6, 10)
	w.want("a little less", nearly)
	used(9.96, 10)
	w.want("full", "The project shop is full: it has used all of its disk space of 10 GiB, and cannot write any more.")
	res, err := w.svc.ListAlerts(owner(), &monitorv1.ListAlertsRequest{AccountId: w.account.String()})
	if err != nil || len(res.GetAlerts()) != 1 {
		t.Fatalf("the project's: %v, %v", res, err)
	}
	if a := res.GetAlerts()[0]; a.GetKind() != monitorv1.AlertKind_ALERT_KIND_PROJECT || !a.GetGrave() || a.GetAccountId() != w.account.String() || a.GetProject() != "shop" || a.GetSiteId() != "" {
		t.Errorf("the alert %v", a)
	}
	// Its server is gone for a while: nothing is known.
	w.quiet = true
	w.minutes(4)
	if open, _ := w.alerts(); len(open) != 1 {
		t.Errorf("while the server is silent: %q", open)
	}
	w.quiet = false
	used(8.4, 10)
	w.want("over")
	// It runs out of files first: 65,536 for each GiB.
	used(1, 655_000)
	w.want("files", "The project shop is full: it has used all of the 655360 files that it may have, and cannot write any more.")
	// Its server no longer holds it to anything.
	w.space = nil
	w.minutes(16)
	w.want("no quotas")
}

// TestLimitAlert: a limit that did harm is told of once a day at most, and that
// it is over is no news (ADR-0035, decision 17).
func TestLimitAlert(t *testing.T) {
	w := newWatched(t)
	harm := func(p *agentv1.ProjectSample) {
		t.Helper()
		w.harm = p
		w.minutes(1)
		w.harm = nil
	}
	harm(&agentv1.ProjectSample{Slowed: durationpb.New(time.Minute), ConnectionsFull: durationpb.New(time.Minute), ProgramsRefused: 3})
	w.want("being slowed down is what a limit is for")
	harm(&agentv1.ProjectSample{VisitorsRefused: 1})
	w.want("one visitor", "The project shop reached its limits: within a day, a visitor read that its site is busy.")
	harm(&agentv1.ProjectSample{VisitorsRefused: 30, ProgramsEnded: 2, ConnectionsRefused: 5})
	const all = "The project shop reached its limits: within a day, 31 visitors read that its site is busy, and 2 programs were ended because its memory was used up, " +
		"and 5 connections to its databases were refused."
	w.want("more", all)
	w.minutes(1)
	if len(w.emails) != 1 || !strings.Contains(w.emails[0].text, "What helps against a limit: the page cache") ||
		!strings.Contains(w.emails[0].text, "https://panel.test/panel/projects/"+w.account.String()+"\n") {
		t.Errorf("emails %+v", w.emails)
	}
	w.emails = nil
	res, err := w.svc.ListAlerts(owner(), &monitorv1.ListAlertsRequest{AccountId: w.account.String()})
	if err != nil || len(res.GetAlerts()) != 1 || res.GetAlerts()[0].GetKind() != monitorv1.AlertKind_ALERT_KIND_LIMIT || res.GetAlerts()[0].GetGrave() {
		t.Fatalf("the alert: %v, %v", res, err)
	}
	hours := func(n int) {
		t.Helper()
		for range n {
			w.now = w.now.Add(59 * time.Minute)
			w.minutes(1)
		}
	}
	hours(21)
	w.want("it was within a day", all)
	hours(2)
	w.want("a day without")
	hours(2)
	w.noEmail("it happened once, and that it is over is no news")
	// Again and again: an email a day.
	harm(&agentv1.ProjectSample{ProgramsEnded: 1})
	w.minutes(1)
	const ended = "The project shop reached its limits: within a day, a program was ended because its memory was used up"
	w.lastEmail("the next day", ended)
	for range 3 {
		hours(6)
		harm(&agentv1.ProjectSample{ProgramsEnded: 1})
	}
	w.noEmail("within a day of the last one")
	hours(6)
	if len(w.emails) != 1 || !strings.HasPrefix(w.emails[0].subject, "Still: The project shop reached its limits") {
		t.Errorf("a day later: %+v", w.emails)
	}
}

func TestDailyReminder(t *testing.T) {
	w := newWatched(t)
	w.disk = 0.95
	w.minutes(3)
	w.lastEmail("at first", "The disk / of web-1 is full to 95%")
	for range 22 * 60 / 30 {
		w.now = w.now.Add(29 * time.Minute)
		w.minutes(1)
	}
	w.noEmail("within a day")
	w.now = w.now.Add(2 * time.Hour)
	w.minutes(1)
	w.lastEmail("a day later", "Still: The disk / of web-1 is full to 95%", "Still wrong:")
}

func TestServiceAlert(t *testing.T) {
	w := newWatched(t)
	w.minutes(5)
	w.services[mariadb] = false
	w.minutes(4)
	w.want("four minutes")
	w.services[mariadb] = true
	w.minutes(1)
	w.services[mariadb] = false
	w.minutes(4)
	w.want("four minutes again")
	w.minutes(1)
	w.want("five minutes", "MariaDB does not run on web-1.")
	delete(w.services, mariadb) // it was removed, or turned off by hand
	w.minutes(1)
	w.want("no longer there")
}

func TestServerAlert(t *testing.T) {
	w := newWatched(t)
	w.disk = 0.95
	w.minutes(2)
	w.lastEmail("the disk", "The disk / of web-1 is full to 95%")
	w.quiet = true
	w.minutes(4)
	w.want("four minutes", "The disk / of web-1 is full to 95%.")
	w.minutes(2)
	// What was wrong on it is still what is known of it.
	w.want("silent", "The server web-1 has not been heard from since 24 December 2026 at 10:32 UTC.", "The disk / of web-1 is full to 95%.")
	w.lastEmail("silent", "The server web-1 has not been heard from since 24 December 2026 at 10:32 UTC", "Still wrong:")
	w.quiet, w.disk = false, 0.2
	w.minutes(6)
	w.want("back")
	w.lastEmail("back", "All is well again: web-1 and 1 more")

	// After a start of the control plane, servers get time to come back.
	w.quiet = true
	w.now = w.now.Add(time.Hour)
	w.svc.started = w.now
	w.minutes(4)
	w.want("just after a start")
	w.minutes(1)
	if open, _ := w.alerts(); len(open) != 1 {
		t.Errorf("five minutes after a start: %q", open)
	}
	if _, err := w.st.Queries().RemoveNode(bg, db.RemoveNodeParams{ID: w.node, Now: w.now}); err != nil {
		t.Fatal(err)
	}
	w.look()
	w.want("a server that was removed")
}

func TestSiteAlert(t *testing.T) {
	w := newWatched(t)
	w.minutes(1)
	for range 2 {
		w.check("it answered 500 (Internal Server Error)")
		w.minutes(1)
	}
	w.want("two checks")
	w.check("it answered 500\n (Internal\u202e Server Error)")
	w.minutes(1)
	w.want("three checks", "The site blog.test does not work: it answered 500 (Internal Server Error).")
	w.minutes(1)
	w.lastEmail("down", "The site blog.test does not work: it answered 500 (Internal Server Error)", "https://panel.test/panel/projects/"+w.account.String())
	res, err := w.svc.ListAlerts(owner(), &monitorv1.ListAlertsRequest{AccountId: w.account.String()})
	if a := res.GetAlerts(); err != nil || len(a) != 1 || a[0].GetSite() != "blog" || a[0].GetProject() != "shop" || !a[0].GetGrave() ||
		a[0].GetKind() != monitorv1.AlertKind_ALERT_KIND_SITE || a[0].GetSubject() != "blog.test" {
		t.Errorf("the project's alerts: %v, %v", res, err)
	}
	w.check("")
	w.minutes(1)
	if open, _ := w.alerts(); len(open) != 1 {
		t.Error("one check that went well ended it")
	}
	w.check("")
	w.minutes(1)
	w.want("up again")
	list, err := w.svc.ListSiteTraffic(bg, &monitorv1.ListSiteTrafficRequest{AccountId: w.account.String()})
	if h := list.GetSites()[0]; err != nil || !h.GetWatched() || h.GetHealth().GetProblem() != "" || h.GetHealth().GetTook().AsDuration() != 35*time.Millisecond {
		t.Errorf("its health: %v, %v", list, err)
	}

	// Without the edge no site answers: that is one alert, not one for each.
	w.services[edge] = false
	w.minutes(1)
	for range 5 {
		w.check("the connection broke off")
		w.minutes(1)
	}
	w.want("without the edge", "The edge does not run on web-1.")
	w.services[edge] = true
	w.minutes(1)
	w.want("still down with the edge back", "The site blog.test does not work: the connection broke off.")

	// Somebody who does not want to hear of it turns the check off.
	if _, err := w.svc.SetSiteWatched(owner(), &monitorv1.SetSiteWatchedRequest{SiteId: w.blog.String()}); err != nil {
		t.Fatal(err)
	}
	w.minutes(1)
	w.want("not watched")
	if !slices.Equal(w.changed, []uuid.UUID{w.blog}) {
		t.Errorf("the server was told of %v", w.changed)
	}
	if _, err := w.svc.SetSiteWatched(owner(), &monitorv1.SetSiteWatchedRequest{SiteId: w.blog.String()}); err != nil || len(w.changed) != 1 {
		t.Errorf("again: %v, %v", err, w.changed)
	}
	for site, want := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := w.svc.SetSiteWatched(owner(), &monitorv1.SetSiteWatchedRequest{SiteId: site}); connect.CodeOf(err) != want {
			t.Errorf("site %s: %v", site, err)
		}
	}
}

// TestCheckOfAnother shows that a server cannot say how another one's sites do.
func TestCheckOfAnother(t *testing.T) {
	w := newWatched(t)
	other := w.harness.node("web-2")
	bad := &agentv1.SiteCheck{SiteId: w.blog.String(), At: timestamppb.New(w.now), Problem: "it answered 500"}
	early := &agentv1.SiteCheck{SiteId: w.blog.String(), At: timestamppb.New(w.now.Add(time.Hour)), Problem: "it answered 500"}
	if err := w.svc.Record(bg, other, &agentv1.MetricsReport{SiteChecks: []*agentv1.SiteCheck{bad, bad, bad, {SiteId: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.Record(bg, w.node, &agentv1.MetricsReport{SiteChecks: []*agentv1.SiteCheck{early}}); err != nil {
		t.Fatal(err)
	}
	list, err := w.svc.ListSiteTraffic(bg, &monitorv1.ListSiteTrafficRequest{AccountId: w.account.String()})
	if err != nil || list.GetSites()[0].GetHealth() != nil {
		t.Errorf("%v, %v", list, err)
	}
}

func TestCertificateAlert(t *testing.T) {
	w := newWatched(t)
	w.certificate("blog.test", 11*24*time.Hour)
	w.minutes(1)
	w.want("eleven days left")
	w.certificate("blog.test", 9*24*time.Hour)
	w.minutes(1)
	w.want("nine days left", "The certificate of blog.test runs out on 2 January 2027 at 10:31 UTC, and could not be renewed.")
	w.certificate("blog.test", -time.Hour)
	w.minutes(1)
	w.want("ran out", "The certificate of blog.test ran out on 24 December 2026 at 09:32 UTC, so browsers warn of the site.")
	w.certificate("blog.test", 90*24*time.Hour)
	w.minutes(1)
	w.want("renewed")
}

func TestTellTogether(t *testing.T) {
	w := newWatched(t)
	w.relay = false
	w.disk, w.services[mariadb] = 0.95, false
	w.minutes(6)
	w.noEmail("without a relay")
	w.relay = true
	w.minutes(1)
	w.lastEmail("the relay is there", "MariaDB does not run on web-1, and 1 more problems", "- MariaDB does not run on web-1.", "- The disk / of web-1 is full to 95%.")
	// An email could not be sent, and then the relay was changed: what is still
	// wrong is told again.
	if err := w.st.Queries().SetEmailFailed(bg, db.SetEmailFailedParams{Problem: "no", Now: w.now}); err != nil {
		t.Fatal(err)
	}
	if err := w.st.Queries().ForgetEmailProblem(bg); err != nil {
		t.Fatal(err)
	}
	w.minutes(1)
	w.lastEmail("another relay", "MariaDB does not run on web-1, and 1 more problems")
	// What came and went before anybody was told needs no email.
	w.disk, w.services[mariadb] = 0.1, true
	w.minutes(6)
	w.lastEmail("over", "All is well again: web-1 and 1 more")
	w.minutes(5)
	w.disk = 0.95
	w.minutes(1)
	w.disk = 0.1
	w.now = w.now.Add(-50 * time.Second)
	w.minutes(1)
	w.minutes(10)
	w.noEmail("a moment")
}

// TestRestlessSite shows that a site that breaks again and again does not fill
// anybody's mailbox.
func TestRestlessSite(t *testing.T) {
	w := newWatched(t)
	breaks := func(minutes int) {
		t.Helper()
		for range minutes {
			w.check("it answered 500")
			w.minutes(1)
		}
	}
	mends := func() {
		t.Helper()
		for range 7 {
			w.check("")
			w.minutes(1)
		}
	}
	for range 3 {
		breaks(7)
		w.lastEmail("broken", "The site blog.test does not work: it answered 500")
		mends()
		w.lastEmail("mended", "All is well again: blog.test")
	}
	for range 5 {
		breaks(7)
		mends()
		w.noEmail("broken once more")
	}
	// But if it stays broken, somebody should know.
	breaks(59)
	w.noEmail("broken for less than an hour")
	breaks(5)
	w.lastEmail("broken for an hour", "The site blog.test does not work: it answered 500")
	mends()
	w.lastEmail("mended", "All is well again: blog.test")
	w.now = w.now.Add(24 * time.Hour)
	breaks(7)
	w.lastEmail("a day later", "The site blog.test does not work: it answered 500")
}

// TestWhoIsTold: customers hear about their projects, and the staff about
// servers and the host's own (ADR-0034, decision 20).
func TestWhoIsTold(t *testing.T) {
	w := newWatched(t)
	sent := func(what string, want ...string) {
		t.Helper()
		var got []string
		for _, e := range w.emails {
			got = append(got, e.to+": "+e.subject)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
		w.emails = nil
	}
	breaks := func() {
		t.Helper()
		for range 5 {
			w.check("it answered 500")
			w.minutes(1)
		}
	}
	mends := func() {
		t.Helper()
		for range 7 {
			w.check("")
			w.minutes(1)
		}
	}
	var annas uuid.UUID
	if err := w.st.Pool().QueryRow(bg, "INSERT INTO organizations (name, kind) VALUES ('Annas', 'customer') RETURNING id").Scan(&annas); err != nil {
		t.Fatal(err)
	}
	if _, err := w.st.Pool().Exec(bg, "UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2", annas, w.account); err != nil {
		t.Fatal(err)
	}
	w.people[annas] = []notices.Person{
		{Email: "anna", Customer: &annas, Role: auth.CustomerOwner},
		{Email: "mia", Customer: &annas, Role: auth.CustomerMember, Chosen: map[notices.Kind]bool{notices.Space: true}},
		{Email: "otto", Customer: &annas, Role: auth.CustomerOwner, Chosen: map[notices.Kind]bool{notices.Sites: false}},
	}

	// Nobody owns it yet: the staff look after it.
	breaks()
	sent("without an owner", "olive: The site blog.test does not work: it answered 500")
	mends()
	sent("without an owner, over", "olive: All is well again: blog.test")
	if _, err := w.st.Pool().Exec(bg, `WITH u AS (INSERT INTO users (email, name, webauthn_handle) VALUES ('anna', 'Anna', 'a') RETURNING id)
		INSERT INTO memberships (user_id, organization_id, role) SELECT id, $1, 'owner' FROM u`, annas); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(25 * time.Hour)

	// The site is Anna's to know of, the server the staff's, and what each gets
	// says nothing of the other's.
	w.disk = 0.95
	breaks()
	for _, e := range w.emails {
		if link := strings.Contains(e.text, "https://panel.test/panel/projects/"+w.account.String()); link != (e.to == "anna") {
			t.Errorf("%s got a link to the project: %v", e.to, link)
		}
		if e.to == "anna" && (strings.Contains(e.text, "web-1") || strings.Contains(e.text, "docs/admin") || !strings.Contains(e.text, "ask your host")) {
			t.Errorf("anna got %q", e.text)
		}
		// Whether it is the server, she sees on the status page.
		if has := strings.Contains(e.text, "Whether something is wrong with the server: https://status.test/\n"); has != (e.to == "anna") {
			t.Errorf("%s hears of the status page: %v", e.to, has)
		}
	}
	sent("a site and a disk", "anna: The site blog.test does not work: it answered 500", "olive: The disk / of web-1 is full to 95%")
	// A project that is full: to each of the three, but the site only to Anna.
	w.space = &agentv1.DiskUse{UsedBytes: 1 << 30, Files: 1}
	if _, err := w.st.Pool().Exec(bg, "UPDATE hosting_accounts SET disk_bytes = 1073741824 WHERE id = $1", w.account); err != nil {
		t.Fatal(err)
	}
	breaks()
	for _, e := range w.emails {
		if has := strings.Contains(e.text, "blog.test"); has != (e.to == "anna") {
			t.Errorf("%s hears of the site: %v", e.to, has)
		}
	}
	full := "The project shop is full: it has used all of its disk space of 1 GiB, and cannot write any more"
	sent("a full project", "anna: "+full, "mia: "+full, "otto: "+full)

	// Nobody is left who wants to hear of sites. Whoever does later is told
	// what is wrong by then, and not what is over.
	w.disk, w.space = 0.1, &agentv1.DiskUse{UsedBytes: 1, Files: 1}
	mends()
	w.emails = nil
	w.people[annas] = w.people[annas][1:]
	w.now = w.now.Add(25 * time.Hour)
	breaks()
	sent("nobody wants it")
	w.people[annas][0].Chosen[notices.Sites] = true
	w.minutes(1)
	sent("mia does now", "mia: The site blog.test does not work: it answered 500")
	mends()
	sent("over", "mia: All is well again: blog.test")
}

func TestWhoSeesAlerts(t *testing.T) {
	w := newWatched(t)
	w.disk = 0.95
	for range 3 {
		w.check("it answered 502")
		w.minutes(1)
	}
	for role, want := range map[string]int{auth.RoleOwner: 2, auth.RoleSupport: 2, auth.RoleBilling: 1} {
		res, err := w.svc.ListAlerts(as(role), &monitorv1.ListAlertsRequest{})
		if err != nil || len(res.GetAlerts()) != want {
			t.Errorf("%s sees %v, %v", role, res, err)
		}
	}
	if _, err := w.svc.ListAlerts(owner(), &monitorv1.ListAlertsRequest{AccountId: "x"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a bad project: %v", err)
	}
}

func TestWatchdog(t *testing.T) {
	w := newWatched(t)
	calls, status := 0, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ping/secret" || r.Method != http.MethodGet || r.ContentLength > 0 {
			t.Errorf("called %s %s", r.Method, r.URL)
		}
		calls++
		rw.Header().Set("Location", "https://elsewhere.test/")
		rw.WriteHeader(status)
	}))
	defer srv.Close()
	set := func(address string) {
		t.Helper()
		if _, err := w.st.Pool().Exec(bg, "UPDATE installation SET answers = $1", fmt.Sprintf(`{"watchdog_url": %q}`, address)); err != nil {
			t.Fatal(err)
		}
	}
	call := func(want string) {
		t.Helper()
		if err := w.svc.callWatchdog(bg); err != nil {
			t.Fatal(err)
		}
		st, err := w.st.Queries().GetWatchdogStatus(bg)
		if err != nil || !strings.HasPrefix(st.Problem, want) || (want == "") != (st.Problem == "") || strings.Contains(st.Problem, "secret") {
			t.Errorf("status %+v, %v, want %q", st, err, want)
		}
	}
	if err := w.svc.callWatchdog(bg); err != nil || calls != 0 {
		t.Errorf("without one: %d calls, %v", calls, err)
	}
	set(srv.URL + "/ping/secret")
	call("")
	if st, _ := w.st.Queries().GetWatchdogStatus(bg); calls != 1 || st.CalledAt == nil || !st.CalledAt.Equal(w.now) {
		t.Errorf("%d calls, %+v", calls, st)
	}
	status = http.StatusNotFound
	call("it answered 404")
	status = http.StatusFound
	call("it sends its callers to another address (302)")
	srv.Close()
	call("it could not be reached")
	set("http://no-such-name.invalid/ping/secret")
	call("its name could not be looked up")
}

// TestSignatureAlert: the registry has another key for a domain than it is signed
// with, so that many do not find it (ADR-0036, decision 24).
func TestSignatureAlert(t *testing.T) {
	w := newWatched(t)
	key, err := zone.NewKey("shop.example")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := zone.SignerOf("shop.example", key.Public)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := w.st.Pool().Exec(bg, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.New()
	exec(`INSERT INTO zones (id, account_id, name, serial, leads, signing, created_at, updated_at) VALUES ($1, $2, 'shop.example', 1, 'used', 'on', now(), now())`, id, w.account)
	exec(`INSERT INTO zone_keys (zone_id, dnskey, private, created_at) VALUES ($1, $2, '\x00', now())`, id, key.Public)
	registry := func(ds ...string) {
		t.Helper()
		exec(`UPDATE zones SET found_signers = COALESCE($2, '{}'::text[]) WHERE id = $1`, id, ds)
		w.minutes(2)
	}
	registry([]string{}...)
	w.want("the registry knows of no key")
	registry("4711 13 2 ABAB", ds.String())
	w.want("one of the keys fits")
	w.emails = nil
	registry("4711 13 2 ABAB")
	w.want("another key", "Large parts of the internet do not find the domain shop.example: the registry has another key for it (DNSSEC) than it is signed with.")
	if len(w.emails) != 1 || !strings.Contains(w.emails[0].text, "What helps with a key (DNSSEC)") || !strings.Contains(w.emails[0].text, "/panel/projects/"+w.account.String()+"/domains\n") {
		t.Errorf("emails %+v", w.emails)
	}
	exec(`UPDATE zones SET signing = '' WHERE id = $1`, id)
	w.minutes(1)
	w.want("not signed", "Large parts of the internet do not find the domain shop.example: the registry says that it is signed (DNSSEC), and it is not.")
	exec(`UPDATE zones SET leads = 'no_longer' WHERE id = $1`, id)
	w.minutes(1)
	w.want("it leads elsewhere")
}

// TestMailAlert: whoever behaves like a spammer is told of, to its owner and, as the
// server's good name is theirs, to the staff (ADR-0038, decision 11).
func TestMailAlert(t *testing.T) {
	w := newWatched(t)
	var annas uuid.UUID
	if err := w.st.Pool().QueryRow(bg, "INSERT INTO organizations (name, kind) VALUES ('Annas', 'customer') RETURNING id").Scan(&annas); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE hosting_accounts SET customer_id = $1 WHERE id = '" + w.account.String() + "'",
		`WITH u AS (INSERT INTO users (email, name, webauthn_handle) VALUES ('anna', 'Anna', 'a') RETURNING id)
			INSERT INTO memberships (user_id, organization_id, role) SELECT id, $1, 'owner' FROM u`,
	} {
		if _, err := w.st.Pool().Exec(bg, q, annas); err != nil {
			t.Fatal(err)
		}
	}
	w.people[annas] = []notices.Person{{Email: "anna", Customer: &annas, Role: auth.CustomerOwner}}
	report := func(stops ...*agentv1.MailStop) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.MailServerReport{Stops: stops})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, revision, generation, spec, state, report)
			VALUES ($1, 'mail_server', $1, 1, 1, '', 'ready', $2) ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = excluded.report`, w.node, b); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.New()
	report(
		&agentv1.MailStop{Id: id.String(), Account: "shop", MailboxId: "b1", Sender: "anna@example.com", Reason: agentv1.MailStopReason_MAIL_STOP_REASON_NETWORKS, Networks: 23},
		&agentv1.MailStop{Id: uuid.NewString(), Account: "gone", Sender: "gone", Reason: agentv1.MailStopReason_MAIL_STOP_REASON_SPAM},
	)
	w.minutes(2)
	const says = "The mailbox anna@example.com cannot send mail for now: within an hour, it was used from 23 networks, so others know its password"
	w.want("a stopped mailbox", says+".")
	var to []string
	for _, e := range w.emails {
		to = append(to, e.to)
		if e.subject != says || !strings.Contains(e.text, "https://panel.test/panel/projects/"+w.account.String()+"/email") || !strings.Contains(e.text, "Give a mailbox new passwords") {
			t.Errorf("%s got %q: %s", e.to, e.subject, e.text)
		}
	}
	if slices.Sort(to); !slices.Equal(to, []string{"anna", "olive"}) {
		t.Errorf("told %q", to)
	}
	w.emails = nil
	w.minutes(10)
	if len(w.emails) != 0 {
		t.Errorf("told again: %v", w.emails)
	}

	// Once somebody let it go, it is over, whatever the server still says.
	if _, err := w.st.Pool().Exec(bg, `INSERT INTO mail_let_go (stop_id, node_id, account_id, sender, send_held, by_staff, at) VALUES ($1, $2, $3, 'anna@example.com', false, true, $4)`,
		id, w.node, w.account, w.now); err != nil {
		t.Fatal(err)
	}
	w.minutes(2)
	if open, _ := w.alerts(); len(open) != 0 {
		t.Errorf("still open: %q", open)
	}
}

// TestMailListAlert: a server's address that is on a list of senders of spam is told of
// (ADR-0038, decision 17).
func TestMailListAlert(t *testing.T) {
	w := newWatched(t)
	const listed, home, clean, silent = agentv1.MailListState_MAIL_LIST_STATE_LISTED, agentv1.MailListState_MAIL_LIST_STATE_NO_SENDER, agentv1.MailListState_MAIL_LIST_STATE_CLEAN, agentv1.MailListState_MAIL_LIST_STATE_SILENT
	report := func(zen, cop agentv1.MailListState) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.MailServerReport{Lists: []*agentv1.MailListing{
			{List: "zen.spamhaus.org", Address: "203.0.113.5", State: zen}, {List: "bl.spamcop.net", Address: "203.0.113.5", State: cop}, {List: "other.example", Address: "203.0.113.5", State: listed},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, revision, generation, spec, state, report)
			VALUES ($1, 'mail_server', $1, 1, 1, '', 'ready', $2) ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = excluded.report`, w.node, b); err != nil {
			t.Fatal(err)
		}
	}
	report(clean, silent)
	w.minutes(2)
	if open, _ := w.alerts(); len(open) != 0 {
		t.Errorf("on no list: %q", open)
	}
	report(home, clean)
	w.minutes(2)
	w.want("an address of homes", "Spamhaus has the address 203.0.113.5 as one from which no mail should come. Many providers refuse mail from it.")
	report(listed, listed)
	w.minutes(2)
	w.want("on two lists", "The address 203.0.113.5 is on lists of senders of spam: Spamhaus and SpamCop. Many providers refuse mail from it.")
	if len(w.emails) == 0 || !strings.Contains(w.emails[0].text, "- PSBL: https://psbl.org/remove") || !strings.Contains(w.emails[0].text, "/console/servers/") {
		t.Errorf("told %v", w.emails)
	}
	report(clean, clean)
	w.minutes(2)
	if open, _ := w.alerts(); len(open) != 0 {
		t.Errorf("still open: %q", open)
	}
}

// TestFilesAlert: a project with files that look harmful is told of, until somebody took
// them away or said that they belong there (ADR-0041, decision 7).
func TestFilesAlert(t *testing.T) {
	w := newWatched(t)
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	report := func(findings ...*agentv1.FileFinding) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.FileCheckReport{Findings: findings})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, revision, generation, spec, state, report)
			VALUES ($1, 'account', $2, 1, 1, '', 'ready', $3) ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = excluded.report`, w.node, w.account, b); err != nil {
			t.Fatal(err)
		}
	}
	changed := &agentv1.FileFinding{Path: "sites/a/public/index.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_CHANGED, Sha256: one}
	harmful := &agentv1.FileFinding{Path: "sites/a/public/x.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_HARMFUL, Signs: []agentv1.FileSign{agentv1.FileSign_FILE_SIGN_RUNS_REQUEST}, Sha256: two}
	report()
	w.minutes(2)
	if open, _ := w.alerts(); len(open) != 0 {
		t.Errorf("without any: %q", open)
	}
	report(changed)
	w.minutes(2)
	w.want("one that somebody changed", "The project shop has a file that nobody published, or that somebody changed: sites/a/public/index.php.")
	report(changed, harmful)
	w.minutes(2)
	w.want("one that looks harmful", "The project shop has a file that looks harmful: sites/a/public/x.php, and 1 more.")
	if len(w.emails) == 0 || !strings.Contains(w.emails[len(w.emails)-1].text, "/panel/projects/"+w.account.String()+"/security") || !strings.Contains(w.emails[len(w.emails)-1].text, "closes no hole") {
		t.Errorf("told %v", w.emails)
	}
	accept := func(f *agentv1.FileFinding, sum string) {
		t.Helper()
		if err := w.st.Queries().AcceptFile(bg, db.AcceptFileParams{AccountID: w.account, Path: f.GetPath(), Sha256: sum, At: w.now}); err != nil {
			t.Fatal(err)
		}
	}
	accept(changed, one)
	accept(harmful, one) // as it was before it changed
	w.minutes(2)
	w.want("one that belongs there", "The project shop has a file that looks harmful: sites/a/public/x.php.")
	accept(harmful, two)
	w.minutes(2)
	if open, _ := w.alerts(); len(open) != 0 {
		t.Errorf("still open: %q", open)
	}
}

// newCustomer gives the project to a customer that is new, who hears of alerts.
func (w *watched) newCustomer() uuid.UUID {
	w.Helper()
	var id uuid.UUID
	if err := w.st.Pool().QueryRow(bg, "INSERT INTO organizations (name, kind, new_until) VALUES ('Mallorys', 'customer', $1) RETURNING id", w.now.Add(30*24*time.Hour)).Scan(&id); err != nil {
		w.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE hosting_accounts SET customer_id = $1 WHERE id = '" + w.account.String() + "'",
		`WITH u AS (INSERT INTO users (email, name, webauthn_handle) VALUES ('mallory', 'Mallory', 'm') RETURNING id)
			INSERT INTO memberships (user_id, organization_id, role) SELECT id, $1, 'owner' FROM u`,
	} {
		if _, err := w.st.Pool().Exec(bg, q, id); err != nil {
			w.Fatal(err)
		}
	}
	w.people[id] = []notices.Person{{Email: "mallory", Customer: &id, Role: auth.CustomerOwner}}
	return id
}

// told are those who got emails since the last time, in order.
func (w *watched) told() []string {
	to := []string{}
	for _, e := range w.emails {
		to = append(to, e.to)
	}
	w.emails = nil
	slices.Sort(to)
	return to
}

// TestBusyNewcomers: a new customer's project that keeps the processor busy for hours is told to
// the staff, and to nobody else (ADR-0052, decision 11).
func TestBusyNewcomers(t *testing.T) {
	w := newWatched(t)
	customer := w.newCustomer()
	// It may use one processor.
	hours := func(n int, share float64) {
		t.Helper()
		for range n * 60 {
			w.harm = &agentv1.ProjectSample{Cpu: durationpb.New(time.Duration(share * float64(time.Minute)))}
			w.minutes(1)
		}
		w.harm = nil
	}
	hours(2, 1)
	w.want("for two hours")
	hours(1, 1)
	const says = "The project shop, whose customer is new, has used 98% of its share of the processor for 3 hours."
	open, _ := w.alerts()
	if len(open) != 1 || !strings.HasPrefix(open[0], "The project shop, whose customer is new, has used ") {
		t.Fatalf("for three hours: %q, want one like %q", open, says)
	}
	if len(w.emails) != 1 || !strings.Contains(w.emails[0].text, "https://panel.test/panel/projects/"+w.account.String()) || !strings.Contains(w.emails[0].text, "digs for coins") {
		t.Errorf("told %+v", w.emails)
	}
	if to := w.told(); !slices.Equal(to, []string{"olive"}) {
		t.Errorf("told %q", to)
	}
	// Whoever reads the alerts of a project, but none of servers, is the customer.
	seen := func(ctx context.Context) int {
		t.Helper()
		res, err := w.svc.ListAlerts(ctx, &monitorv1.ListAlertsRequest{AccountId: w.account.String()})
		if err != nil {
			t.Fatal(err)
		}
		return len(res.GetAlerts())
	}
	theirs := auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New()})
	if n := seen(owner()); n != 1 {
		t.Errorf("the staff see %d", n)
	}
	if n := seen(theirs); n != 0 {
		t.Errorf("the customer sees %d", n)
	}
	hours(1, 0.6)
	if open, _ := w.alerts(); len(open) != 1 {
		t.Errorf("a little less: %q", open)
	}
	hours(3, 0.2)
	w.want("quiet again")
	w.emails = nil

	// Nobody minds what those do whom the host knows.
	if err := w.st.Queries().SetCustomerNew(bg, db.SetCustomerNewParams{ID: customer}); err != nil {
		t.Fatal(err)
	}
	hours(4, 1)
	w.want("known")
	w.noEmail("known")
}

// TestFalsePageAlert: the staff hear of a page that pretends to be somebody else's, and of
// anything harmful at a new customer's (ADR-0052, decision 12).
func TestFalsePageAlert(t *testing.T) {
	w := newWatched(t)
	customer := w.newCustomer()
	report := func(findings ...*agentv1.FileFinding) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.FileCheckReport{Findings: findings})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, revision, generation, spec, state, report)
			VALUES ($1, 'account', $2, 1, 1, '', 'ready', $3) ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = excluded.report`, w.node, w.account, b); err != nil {
			t.Fatal(err)
		}
		w.minutes(7) // two emails are five minutes apart
	}
	of := func(sign agentv1.FileSign, path string) *agentv1.FileFinding {
		return &agentv1.FileFinding{Path: path, Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_HARMFUL, Signs: []agentv1.FileSign{sign}, Sha256: strings.Repeat("1", 64)}
	}
	shell, page := of(agentv1.FileSign_FILE_SIGN_RUNS_REQUEST, "a/x.php"), of(agentv1.FileSign_FILE_SIGN_FALSE_PAGE, "b/login.html")
	report(shell)
	w.want("a new customer's", "The project shop has a file that looks harmful: a/x.php.")
	if to := w.told(); !slices.Equal(to, []string{"mallory", "olive"}) {
		t.Errorf("told %q", to)
	}
	report()
	w.told()
	if err := w.st.Queries().SetCustomerNew(bg, db.SetCustomerNewParams{ID: customer}); err != nil {
		t.Fatal(err)
	}
	report(shell)
	if to := w.told(); !slices.Equal(to, []string{"mallory"}) {
		t.Errorf("of one whom the host knows, told %q", to)
	}
	report()
	w.told()
	report(shell, page)
	w.want("a false page", "The project shop has a page that asks for a password or a card under the name of somebody else: b/login.html, and 1 more.")
	if to := w.told(); !slices.Equal(to, []string{"mallory", "olive"}) {
		t.Errorf("of a false page, told %q", to)
	}
}

// What a site's server read of how it can be shown is kept, if it is what it should be, and only from its own server.
func TestSiteFace(t *testing.T) {
	h := newHarness(t)
	n, other := h.node("one"), h.node("two")
	shop := h.site("shop", h.project("tulips", n))
	say := func(node uuid.UUID, at time.Time, f *agentv1.SiteFace) {
		t.Helper()
		if err := h.svc.Record(bg, node, &agentv1.MetricsReport{SiteChecks: []*agentv1.SiteCheck{{SiteId: shop.String(), At: timestamppb.New(at), Face: f}}}); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() db.SiteFacesRow {
		t.Helper()
		rows, err := h.st.Queries().SiteFaces(bg, []uuid.UUID{shop})
		if err != nil || len(rows) != 1 {
			t.Fatalf("%v, %v", rows, err)
		}
		return rows[0]
	}
	if f := kept(); f.LookedAt != nil || f.Framed {
		t.Errorf("before: %+v", f)
	}
	say(n, h.now, &agentv1.SiteFace{Page: "https://tulips.example/", Framed: true, Image: "https://tulips.example/og.jpg", Icon: "https://tulips.example/i.png", Color: "#aabbcc", Wordpress: true})
	if f := kept(); f.LookedAt == nil || !f.Framed || f.Page != "https://tulips.example/" || f.Image != "https://tulips.example/og.jpg" || f.Color != "#aabbcc" || f.Wordpress {
		// The harness makes static sites: those have no WordPress, whatever their server says.
		t.Errorf("kept: %+v", f)
	}
	say(other, h.now.Add(time.Minute), &agentv1.SiteFace{Page: "https://evil.test/", Framed: true})
	say(n, h.now.Add(2*time.Minute), nil)
	if f := kept(); f.Page != "https://tulips.example/" {
		t.Errorf("after others spoke: %+v", f)
	}
	say(n, h.now.Add(3*time.Minute), &agentv1.SiteFace{Page: "javascript:alert(1)", Framed: true, Image: "https://user:pw@tulips.example/", Icon: "https://tulips.example:8443/", Color: "red;}"})
	if f := kept(); f.Page != "" || f.Image != "" || f.Icon != "" || f.Color != "" {
		t.Errorf("nonsense was kept: %+v", f)
	}
}
